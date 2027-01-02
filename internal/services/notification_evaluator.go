package services

import (
	"encoding/json"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// NotificationEvaluator 通知评估器
type NotificationEvaluator struct {
	db                  *gorm.DB
	notificationService *NotificationService
	recordService       *NotificationRecordService
	templateRenderer    *TemplateRenderer
}

// NewNotificationEvaluator 创建通知评估器
func NewNotificationEvaluator() *NotificationEvaluator {
	return &NotificationEvaluator{
		db:                  database.DB,
		notificationService: NewNotificationService(),
		recordService:       NewNotificationRecordService(),
		templateRenderer:    NewTemplateRenderer(),
	}
}

// NewNotificationEvaluatorWithDB 使用指定数据库创建评估器（用于测试）
func NewNotificationEvaluatorWithDB(db *gorm.DB) *NotificationEvaluator {
	return &NotificationEvaluator{
		db:                  db,
		notificationService: NewNotificationService(),
		recordService:       NewNotificationRecordServiceWithDB(db),
		templateRenderer:    NewTemplateRenderer(),
	}
}

// QuietHoursHold 一次指标变化被夜间勿扰窗口推迟的完整记录。
//
// 求值器是唯一知道「为什么这条没马上发」的地方，事件表要回答同一个问题就必须
// 由它把结论交回来。只回一个 bool 不够：用户看到的是「3 个渠道将在 08:00 补发」，
// 需要渠道名与补发时刻。
type QuietHoursHold struct {
	// Channels 被推迟的渠道名（可读，展示用）。
	Channels []string
	// ResumeAt 最早的那个补发时刻（各渠道窗口不同时取最早，用户最先收到的就是它）。
	ResumeAt time.Time
}

// add 合并一次推迟。ResumeAt 取最早：日报与事件解释说的是「最早什么时候会响」，
// 取最晚会让用户误以为要等到最后一家的窗口结束。
func (h *QuietHoursHold) add(channel string, resume time.Time) {
	if h == nil {
		return
	}
	h.Channels = append(h.Channels, channel)
	if resume.IsZero() {
		return
	}
	if h.ResumeAt.IsZero() || resume.Before(h.ResumeAt) {
		h.ResumeAt = resume
	}
}

// EvaluateAndSend 评估触发条件并发送通知
//
// 只有计入「变化」的指标才扇出外部通知：指标被禁用、或本次上报没有变化
// （如首条上报、数值被改写为同值）时一律不通知。此前这里不看 Enabled，
// 也不看 Change，禁用指标仍会持续向群机器人推送，和「禁用指标只入库」的契约矛盾。
//
// 返回值是本次被夜间勿扰推迟的渠道汇总；没有推迟时返回 nil。
func (e *NotificationEvaluator) EvaluateAndSend(metric models.Metric, report models.MetricReport) *QuietHoursHold {
	if !metric.Enabled || report.Change == 0 {
		return nil
	}

	// 获取产品信息
	var product models.Product
	if err := e.db.First(&product, metric.ProductID).Error; err != nil {
		log.Printf("获取产品信息失败: %v", err)
		return nil
	}

	// 获取该产品的所有启用的通知配置
	var notifications []models.ProductNotification
	if err := e.db.Where("product_id = ? AND enabled = ?", metric.ProductID, true).Find(&notifications).Error; err != nil {
		log.Printf("获取通知配置失败: %v", err)
		return nil
	}

	if len(notifications) == 0 {
		return nil
	}

	// 计算旧值
	oldValue := report.Value - report.Change

	var hold *QuietHoursHold
	// 「作为后备」的渠道这一次不抢跑：主力渠道正常时它完全不该发，否则用户配的
	// 「主 → 备」就变成了「两条都发」。判断条件是「有启用的渠道把
	// fallback_notification_id 指向我」，不是「我自己配了后备」——后者只说明
	// 「我坏了有人补」，与我要不要发无关。放在循环外一次查清，避免每个渠道查一次库。
	fallbackOnly := make(map[uint]bool)
	if ids, err := e.fallbackTargets(metric.ProductID); err != nil {
		log.Printf("获取后备渠道关系失败: %v", err)
	} else {
		fallbackOnly = ids
	}

	// 为每个通知配置评估并发送
	for i := range notifications {
		notification := &notifications[i]
		// 只看指定指标的通知，遇到别的指标变化直接跳过。
		if notification.MetricID != nil && *notification.MetricID != 0 && *notification.MetricID != metric.ID {
			continue
		}
		// 作为别的渠道后备的渠道不在这里抢跑：主力渠道正常时它完全不该发，
		// 否则用户配的「主 → 备」就变成了「两条都发」。只有主力这次真的失败、
		// 且 DeliverWithFallback 走到它，它才会收到这条消息。
		//
		// 判断条件是「有渠道把 fallback_notification_id 指向我」，不是「我自己
		// 配了后备」：自己配了后备只说明「我坏了有人补」，与我要不要发无关。
		if fallbackOnly[notification.ID] {
			continue
		}
		if resume, held := e.evaluateAndSendSingle(*notification, metric, report, product, oldValue); held {
			if hold == nil {
				hold = &QuietHoursHold{}
			}
			hold.add(notification.Name, resume)
		}
	}
	return hold
}

// evaluateAndSendSingle 评估单个通知配置并发送。
//
// 第二个返回值 held 表示「命中条件但被夜间勿扰窗口推迟」，resume 是补发时刻。
// 调用方用它拼出一条 status=quiet_hours 的事件判定：不能让「推迟」在事件表里
// 显示成「没响」——用户第二天收到的消息必须能追溯回这条事件。
func (e *NotificationEvaluator) evaluateAndSendSingle(
	notification models.ProductNotification,
	metric models.Metric,
	report models.MetricReport,
	product models.Product,
	oldValue float64,
) (resume time.Time, held bool) {
	// 检查触发条件
	if !e.CheckTriggerCondition(notification, oldValue, report.Value) {
		return time.Time{}, false
	}

	// 渲染模板
	title, content := e.renderNotificationContent(notification, product, metric, oldValue, report.Value)

	// 记录请求内容
	requestPayload, _ := json.Marshal(map[string]interface{}{
		"title":   title,
		"content": content,
	})

	// 静默期检查与建占位必须原子：先查最近活动、再落 pending 占位。
	// 否则两条并发事件都查不到对方刚建的占位，各发一次。
	// 锁按 (配置, 指标) 分片，只串行同一渠道对同一指标的判定，不影响其它渠道。
	unlock := notificationCooldownLock(notification.ID, metric.ID)
	if e.CheckCooldown(notification.ID, metric.ID, notification.CooldownMinutes) {
		unlock()
		log.Printf("通知被静默期抑制 (配置ID: %d, 指标ID: %d)", notification.ID, metric.ID)
		return time.Time{}, false
	}

	// 创建占位记录
	//
	// 本地执行型渠道（browser_push）不在服务端投递：送达发生在用户浏览器里
	// （前端 browser_ping 动作与本地测试按钮）。记录直接落中性终态 local_exec，
	// 既不留一条永远 failed 的假失败，也不冒充 success 污染送达统计。
	// 仍在静默期内计数（占位记录参与 getLastActivityTime），行为与外部渠道一致。
	status := models.NotificationStatusPending
	if IsLocalExecChannel(&notification) {
		status = models.NotificationStatusLocalExec
	}
	record := &models.NotificationRecord{
		NotificationConfigID: notification.ID,
		MetricID:             metric.ID,
		MetricReportID:       report.ID,
		Status:               status,
		RequestPayload:       string(requestPayload),
	}
	if IsLocalExecChannel(&notification) {
		record.ResponsePayload = LocalExecNote
	}

	// 夜间勿扰：此刻是用户明说「别吵」的钟点。已渲染的标题/正文原样存进记录，
	// 补发时间推到窗口结束，由 retry worker 在窗口结束时按首次发送投递。
	// 与静默期不同：静默期是「这条不发了」，勿扰是「这条晚点发」——夜里涨的那 20 颗
	// 星标不能凭空消失，否则用户第二天只会看到「什么都没发生」。
	//
	// 占位必须是 deferred 而不是 pending：GetPendingRetries 会把超 5 分钟的 pending
	// 当作「发送中途崩溃」立刻重试，那就等于没勿扰。
	//
	// 同一夜同一指标只留一条：第 2、3 次变化改写已有记录的标题/正文与数值，
	// 而不是各建一条。否则早上会收到「3 点涨了」「4 点涨了」……一串，比不开勿扰还吵。
	quietResume := quietResumeAt(&notification, time.Now())
	if !quietResume.IsZero() && status != models.NotificationStatusLocalExec {
		if pending, ferr := e.recordService.FindPendingDeferred(notification.ID, metric.ID, time.Now()); ferr == nil && pending != nil {
			if uerr := e.recordService.UpdateDeferredPayload(pending.ID, string(requestPayload), report.ID, report.Change); uerr != nil {
				log.Printf("勿扰记录折叠失败 (记录ID: %d): %v", pending.ID, uerr)
			}
			unlock()
			// 折叠进已有记录：补发时刻以那条记录为准（同一夜只留一条，
			// 事件表说的「何时补发」必须与真正会发送的时刻一致）。
			if pending.NextRetryAt != nil {
				return *pending.NextRetryAt, true
			}
			return quietResume, true
		}
		status = models.NotificationStatusDeferred
		record.Status = status
		record.NextRetryAt = &quietResume
		// 记录上写明「为什么这条此刻没发、几点会补发」：补发失败时用户点开
		// 这条 failed 记录，需要能和「我设了勿扰」对上——否则只看到
		// 「渠道连续 1 次失败」，会以为渠道在白天也一直是坏的。
		record.ResponsePayload = DeferredRecordNote(quietResume)
		// 首条记录自己就是第一次变化：次数记 1、变化量记本次。
		// 后到的变化由 UpdateDeferredPayload 累加，补发时才能说「昨夜共 N 次」。
		record.DeferredCount = 1
		record.DeferredChange = report.Change
	}

	// 保存占位记录后立刻放锁；发送本身不持锁（外部渠道可能很慢）。
	if err := e.recordService.CreateRecord(record); err != nil {
		unlock()
		log.Printf("创建通知记录失败: %v", err)
		return time.Time{}, false
	}
	unlock()

	// 本地执行型渠道到此为止：不调 SendNotification、不进重试、不写渠道告警。
	if IsLocalExecChannel(&notification) {
		return time.Time{}, false
	}

	// 勿扰窗口内只落 deferred 记录，不调用外部渠道：叫醒用户的代价不可逆。
	// 把补发时刻交给调用方：事件表要写「3 个渠道将在 08:00 送达」，
	// 否则第二天用户收到的消息在事件页里查无此条。
	if record.Status == models.NotificationStatusDeferred {
		return quietResume, true
	}

	// 发送通知。配了后备渠道时这一行可能真的换了条渠道送出去：
	// 用户设「微信为主、邮件兜底」，微信挂了就该由邮件送达这一次，而不是
	// 把这条增长留在一条 failed 记录里等重试耗尽。
	outcome := DeliverWithFallback(e.db, e.notificationService, &notification, title, content)
	err := outcomeErr(outcome)

	if err != nil {
		// 兜底：即便某条路径漏了 IsLocalExecChannel 判定，落到这里的是「本地执行型
		// 渠道」标志错误时也不能算失败——它会被写成 failed 并触发渠道告警。
		// 标成中性终态直接返回，不重试、不告警。
		if IsLocalExecOnlyError(err) {
			e.recordService.MarkAsLocalExec(record.ID, LocalExecNote)
			return time.Time{}, false
		}
		// 发送失败，判断是否可重试。必须与 retry_worker 用同一个判断函数：
		// 此前这里是第二份手写实现，两套规则（"invalid" vs "invalid configuration"）
		// 会让 4xx 首次判为可重试、进重试队列后又立即判失败。
		if IsRetryableError(err) {
			// 计算下次重试时间
			nextRetryAt := e.calculateNextRetryTime(0, notification.RetryInterval)
			// MarkAsRetrying 内部会 retry_count + 1 并把状态改为 retrying，
			// 这里只补错误信息，不再重复写 retry_count。
			e.recordService.MarkAsRetrying(record.ID, nextRetryAt)
			e.recordService.UpdateRecord(record.ID, map[string]interface{}{
				"error_message": err.Error(),
			})
		} else {
			// 不可重试的错误，直接标记为失败
			e.recordService.MarkAsFailed(record.ID, err.Error())
			// 首次发送就遇到不可重试错误（如 webhook 配错、机器人被删），
			// 不会进重试队列，必须在这里把「渠道已坏」告警出来。
			// 冷却窗口保证后续同类失败不会刷屏。
			if _, alertErr := NewChannelAlertServiceWithDB(e.db).NotifyChannelFailure(record.ID); alertErr != nil {
				log.Printf("渠道失败告警写入失败 (记录ID: %d): %v", record.ID, alertErr)
			}
		}
		if outcome.PrimaryFailed && len(outcome.Traces) > 0 {
			// 主力失败、后备也没送到（或后备被跳过）：记录上要留住试过谁。
			// 否则用户看到一条 failed，只能知道「这个渠道」，不知道兜底也试过了。
			e.recordService.UpdateRecord(record.ID, map[string]interface{}{
				"fallback_attempts": MarshalFallbackTraces(outcome.Traces),
			})
		}
		log.Printf("发送通知失败 (配置ID: %d): %v", notification.ID, err)
	} else {
		// 发送成功。若实际是后备渠道送达的，记录上必须写清「谁送的」与「谁坏了」：
		// 记成主渠道自己成功，等于把一条坏渠道藏在一堆 success 里。
		payload := "success"
		if outcome.PrimaryFailed {
			landing := &FallbackLanding{
				PrimaryName:     notificationDisplayName(&notification),
				PrimaryType:     string(notification.Type),
				DeliveredByName: notificationDisplayName(outcome.Notification),
				PrimaryFailed:   true,
				Attempts:        outcome.Traces,
			}
			payload = landing.Summary()
			e.recordService.UpdateRecord(record.ID, map[string]interface{}{
				"delivered_by_notification_id": outcome.Notification.ID,
				"fallback_attempts":            MarshalFallbackTraces(outcome.Traces),
			})
		}
		e.recordService.MarkAsSuccess(record.ID, payload)
	}
	return time.Time{}, false
}

// fallbackTargets 返回「被同产品某条启用渠道声明为后备」的渠道 ID 集合。
//
// 这些渠道在常规评估里不发：它们的职责是「主力坏了补一条」，不是自己也发一遍。
// 它们仍可能收到消息——只有 DeliverWithFallback 在主力失败时才会走到它们。
func (e *NotificationEvaluator) fallbackTargets(productID uint) (map[uint]bool, error) {
	out := make(map[uint]bool)
	var rows []struct{ FallbackNotificationID uint }
	if err := e.db.Model(&models.ProductNotification{}).
		Select("fallback_notification_id").
		Where("product_id = ? AND enabled = ? AND fallback_notification_id IS NOT NULL AND fallback_notification_id > 0",
			productID, true).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.FallbackNotificationID != 0 {
			out[r.FallbackNotificationID] = true
		}
	}
	return out, nil
}

// CheckTriggerCondition 检查是否满足触发条件。
// 判定统一走 models.EvaluateTriggerCondition：产品通知把自身的
// TriggerType/TriggerThreshold 折成一个 TriggerCondition 再求值，
// 与指标提醒共用同一套 any/absolute/relative 语义。
func (e *NotificationEvaluator) CheckTriggerCondition(config models.ProductNotification, oldValue, newValue float64) bool {
	changeValue := newValue - oldValue

	// 如果没有变化，不触发
	if changeValue == 0 {
		return false
	}

	triggerType := config.TriggerType
	if triggerType == "" {
		triggerType = models.TriggerTypeAnyChange
	}

	triggered, _ := models.TriggerCondition{
		Type:      notificationConditionType(triggerType),
		Threshold: config.TriggerThreshold,
	}.Evaluate(oldValue, newValue)
	return triggered
}

// CheckCooldown 检查是否在静默期内。
//
// 只以「真正发送成功」的最后时间计算静默期：此前用的是最后一条记录时间，
// 持续失败的配置会因为每次重试刷新记录时间而永不进入静默期，等于静默期失效。
func (e *NotificationEvaluator) CheckCooldown(configID, metricID uint, cooldownMinutes int) bool {
	if cooldownMinutes <= 0 {
		return false // 没有设置静默期
	}

	lastSentTime, err := e.recordService.getLastActivityTime(configID, metricID)
	if err != nil || lastSentTime == nil {
		return false // 没有发送记录，不在静默期
	}

	cooldownEnd := lastSentTime.Add(time.Duration(cooldownMinutes) * time.Minute)
	return time.Now().Before(cooldownEnd)
}

// renderNotificationContent 渲染通知内容
func (e *NotificationEvaluator) renderNotificationContent(
	notification models.ProductNotification,
	product models.Product,
	metric models.Metric,
	oldValue, newValue float64,
) (string, string) {
	// 创建模板变量
	vars := e.templateRenderer.CreateVariables(
		product.Name,
		metric.Name,
		oldValue,
		newValue,
		metric.Unit,
	)
	// 通知要能把人带到现场：带上产品大屏（公开）与产品页（登录）链接。
	vars.DashboardURL = DashboardURLForProduct(product.ID)
	vars.ProductURL = ProductURLForProduct(product.ID)

	// 渲染标题
	titleTemplate := notification.TitleTemplate
	if titleTemplate == "" {
		titleTemplate = e.templateRenderer.GetDefaultTitleTemplate()
	}
	title, _ := e.templateRenderer.RenderTemplate(titleTemplate, vars)

	// 渲染内容
	contentTemplate := notification.ContentTemplate
	if contentTemplate == "" {
		contentTemplate = e.templateRenderer.GetDefaultContentTemplate()
	}
	content, _ := e.templateRenderer.RenderTemplate(contentTemplate, vars)

	// 未配置前端地址时链接为空，默认模板里的「**大屏**: ${dashboard_url}」会
	// 变成「**大屏**: 」这种残句。这里只清掉「值为空的变量所在那一行」，
	// 用户自定义模板里的其它内容原样保留。
	if vars.DashboardURL == "" || vars.ProductURL == "" {
		content = dropEmptyLinkLines(content)
	}

	return title, content
}

// dropEmptyLinkLines 清掉独占一行、且冒号后为空的「大屏:」「产品链接:」行。
// 只在对应变量为空时被调用；用「行首到冒号之间只出现链接类标题」的白名单，
// 避免误伤用户模板里有意留空的其它行。
func dropEmptyLinkLines(content string) string {
	lines := strings.Split(content, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if isEmptyLinkLine(trimmed) {
			continue
		}
		kept = append(kept, line)
	}
	return strings.TrimRight(strings.Join(kept, "\n"), "\n")
}

func isEmptyLinkLine(trimmed string) bool {
	idx := strings.LastIndex(trimmed, ":")
	if idx < 0 {
		return false
	}
	value := strings.TrimSpace(trimmed[idx+1:])
	if value != "" && value != "-" {
		return false
	}
	label := strings.ToLower(strings.Trim(trimmed[:idx], "* "))
	for _, ok := range []string{"大屏", "产品链接", "链接", "dashboard", "link", "url"} {
		if strings.Contains(label, ok) {
			return true
		}
	}
	return false
}

// isRetryableError 保留给测试与内部调用，判断规则统一走 IsRetryableError。
// 此前这里另写了一份模式匹配（"invalid webhook URL" / "状态码: 4"），
// 与 retry_worker 的规则不一致，导致同一条错误在两条链路里结论相反。
func (e *NotificationEvaluator) isRetryableError(err error) bool {
	return IsRetryableError(err)
}

// calculateNextRetryTime 计算下次重试时间（指数退避）
func (e *NotificationEvaluator) calculateNextRetryTime(retryCount int, baseInterval int) time.Time {
	if baseInterval <= 0 {
		baseInterval = 30 // 默认30秒
	}

	// 指数退避：baseInterval * 2^retryCount
	multiplier := 1 << retryCount // 2^retryCount
	intervalSeconds := baseInterval * multiplier

	// 最大间隔限制为1小时
	if intervalSeconds > 3600 {
		intervalSeconds = 3600
	}

	return time.Now().Add(time.Duration(intervalSeconds) * time.Second)
}

// contains 检查字符串是否包含子串
func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(substr) == 0 ||
		(len(s) > 0 && len(substr) > 0 && findSubstring(s, substr)))
}

func findSubstring(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// dispatchMetricChangeNotifications 通知扇出的实现。测试可替换它以断言是否
// 被调用，而不必真的发 HTTP。
//
// hook 是同步路径（测试/后台重试）的回调：异步生产路径拿不到返回值，
// 由调用方在起 goroutine 之前预置一个自己的回调来收「被勿扰推迟」的结论。
var dispatchMetricChangeNotifications = func(metric models.Metric, report *models.MetricReport, hook func(*QuietHoursHold)) {
	hold := NewNotificationEvaluator().EvaluateAndSend(metric, *report)
	if hook != nil {
		hook(hold)
	}
}

// asyncNotificationDispatchEnabled 控制扇出是否异步。生产环境异步执行，避免
// 上报接口被外部渠道的超时拖死；测试里默认同步，便于断言副作用。
var asyncNotificationDispatchEnabled = false

// EnableAsyncNotificationDispatch 由 main 在服务启动时调用。测试不调用，
// 因此默认同步的断言不受影响。
func EnableAsyncNotificationDispatch() {
	asyncNotificationDispatchEnabled = true
}

// SendMetricChangeNotifications 发送指标变更通知（同步执行，供测试与后台重试复用）。
// hook 可为 nil；非 nil 时在扇出结束后被调用一次，参数是本次被夜间勿扰推迟的
// 渠道汇总（没有推迟时为 nil）。
func SendMetricChangeNotifications(metric models.Metric, report *models.MetricReport, hook func(*QuietHoursHold)) {
	if !asyncNotificationDispatchEnabled {
		dispatchMetricChangeNotifications(metric, report, hook)
		return
	}
	// 异步但调用方要求结论：同步等一次扇出。这条路径只出现在「同步调用方」
	// （已废弃的兼容入口）上，生产上报接口走的是下面那条。
	holdCh := make(chan *QuietHoursHold, 1)
	metricCopy, reportCopy := metric, *report
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("通知扇出异常: %v", r)
				holdCh <- nil
			}
		}()
		dispatchMetricChangeNotifications(metricCopy, &reportCopy, func(h *QuietHoursHold) { holdCh <- h })
	}()
	if hook != nil {
		hook(<-holdCh)
	}
}

// SendMetricChangeNotificationsAsync 在生产路径使用：把通知扇出扔到后台，
// 上报接口只负责落库、建事件、推 WS。
//
// hook 必须在起 goroutine 之前预置好：异步路径没有返回值，事件表要写
// 「被勿扰推迟」只能靠这个回调。回调在后台 goroutine 里执行，**不要**在里面
// 读写 HTTP handler 的局部变量后继续使用它们——只允许往已经建好的共享状态
// （如带锁的结构体、channel）里写。
func SendMetricChangeNotificationsAsync(metric models.Metric, report *models.MetricReport, hook func(*QuietHoursHold)) {
	if !asyncNotificationDispatchEnabled {
		dispatchMetricChangeNotifications(metric, report, hook)
		return
	}
	metricCopy, reportCopy := metric, *report
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("通知扇出异常: %v", r)
				if hook != nil {
					hook(nil)
				}
			}
		}()
		dispatchMetricChangeNotifications(metricCopy, &reportCopy, hook)
	}()
}

// TriggerConditionResult 触发条件检查结果
type TriggerConditionResult struct {
	Triggered     bool    `json:"triggered"`
	TriggerType   string  `json:"trigger_type"`
	Threshold     float64 `json:"threshold"`
	ChangeValue   float64 `json:"change_value"`
	ChangePercent float64 `json:"change_percent"`
	Reason        string  `json:"reason"`
}

// CheckTriggerConditionWithDetails 检查触发条件并返回详细结果。
//
// 判定与 Reason 都来自 models.TriggerCondition.Evaluate，不再另写一份 switch：
// 之前这里与 CheckTriggerCondition 各有一套「any/absolute/relative」实现，
// 详情接口的结论可能和真实发送的结论不一致。
func (e *NotificationEvaluator) CheckTriggerConditionWithDetails(config models.ProductNotification, oldValue, newValue float64) TriggerConditionResult {
	changeValue := newValue - oldValue
	var changePercent float64
	if oldValue != 0 {
		changePercent = (changeValue / oldValue) * 100
	} else if changeValue > 0 {
		changePercent = 100
	}

	result := TriggerConditionResult{
		TriggerType:   config.TriggerType,
		Threshold:     config.TriggerThreshold,
		ChangeValue:   changeValue,
		ChangePercent: changePercent,
	}

	condType := notificationConditionType(config.TriggerType)
	triggered, reason := models.TriggerCondition{
		Type:      condType,
		Threshold: config.TriggerThreshold,
	}.Evaluate(oldValue, newValue)
	result.Triggered = triggered
	result.Reason = reason
	return result
}

// notificationConditionType 把通知配置的 trigger_type 折成 TriggerCondition 类型。
// any_change 是通知侧历史写法，与 any 等价；空值默认 any；未知值兜底 any。
func notificationConditionType(triggerType string) string {
	switch triggerType {
	case models.TriggerTypeAnyChange:
		return models.TriggerConditionTypeAny
	case models.TriggerTypeAbsolute, models.TriggerTypeRelative,
		models.TriggerConditionTypeAny, models.TriggerConditionTypeDecrease,
		models.TriggerConditionTypeCompare:
		return triggerType
	default:
		return models.TriggerConditionTypeAny
	}
}

// notificationCooldownLock 按 (配置ID, 指标ID) 分片加锁，串行「检查静默期 → 建占位」。
// 分片数取 4096，避免 map 无限增长；不同渠道互不阻塞。
var notificationCooldownLocks = make([]sync.Mutex, 4096)

func notificationCooldownLock(configID, metricID uint) func() {
	idx := (configID*31 + metricID) % uint(len(notificationCooldownLocks))
	notificationCooldownLocks[idx].Lock()
	return notificationCooldownLocks[idx].Unlock
}
