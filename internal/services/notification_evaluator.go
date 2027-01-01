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

// EvaluateAndSend 评估触发条件并发送通知
//
// 只有计入「变化」的指标才扇出外部通知：指标被禁用、或本次上报没有变化
// （如首条上报、数值被改写为同值）时一律不通知。此前这里不看 Enabled，
// 也不看 Change，禁用指标仍会持续向群机器人推送，和「禁用指标只入库」的契约矛盾。
func (e *NotificationEvaluator) EvaluateAndSend(metric models.Metric, report models.MetricReport) {
	if !metric.Enabled || report.Change == 0 {
		return
	}

	// 获取产品信息
	var product models.Product
	if err := e.db.First(&product, metric.ProductID).Error; err != nil {
		log.Printf("获取产品信息失败: %v", err)
		return
	}

	// 获取该产品的所有启用的通知配置
	var notifications []models.ProductNotification
	if err := e.db.Where("product_id = ? AND enabled = ?", metric.ProductID, true).Find(&notifications).Error; err != nil {
		log.Printf("获取通知配置失败: %v", err)
		return
	}

	if len(notifications) == 0 {
		return
	}

	// 计算旧值
	oldValue := report.Value - report.Change

	// 为每个通知配置评估并发送
	for _, notification := range notifications {
		// 只看指定指标的通知，遇到别的指标变化直接跳过。
		if notification.MetricID != nil && *notification.MetricID != 0 && *notification.MetricID != metric.ID {
			continue
		}
		e.evaluateAndSendSingle(notification, metric, report, product, oldValue)
	}
}

// evaluateAndSendSingle 评估单个通知配置并发送
func (e *NotificationEvaluator) evaluateAndSendSingle(
	notification models.ProductNotification,
	metric models.Metric,
	report models.MetricReport,
	product models.Product,
	oldValue float64,
) {
	// 检查触发条件
	if !e.CheckTriggerCondition(notification, oldValue, report.Value) {
		return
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
		return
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
	if resume := quietResumeAt(&notification, time.Now()); !resume.IsZero() && status != models.NotificationStatusLocalExec {
		if pending, ferr := e.recordService.FindPendingDeferred(notification.ID, metric.ID, time.Now()); ferr == nil && pending != nil {
			if uerr := e.recordService.UpdateDeferredPayload(pending.ID, string(requestPayload), report.ID); uerr != nil {
				log.Printf("勿扰记录折叠失败 (记录ID: %d): %v", pending.ID, uerr)
			}
			unlock()
			return
		}
		status = models.NotificationStatusDeferred
		record.Status = status
		record.NextRetryAt = &resume
	}

	// 保存占位记录后立刻放锁；发送本身不持锁（外部渠道可能很慢）。
	if err := e.recordService.CreateRecord(record); err != nil {
		unlock()
		log.Printf("创建通知记录失败: %v", err)
		return
	}
	unlock()

	// 本地执行型渠道到此为止：不调 SendNotification、不进重试、不写渠道告警。
	if IsLocalExecChannel(&notification) {
		return
	}

	// 勿扰窗口内只落 deferred 记录，不调用外部渠道：叫醒用户的代价不可逆。
	if record.Status == models.NotificationStatusDeferred {
		return
	}

	// 发送通知
	err := e.notificationService.SendNotification(&notification, title, content)

	if err != nil {
		// 兜底：即便某条路径漏了 IsLocalExecChannel 判定，落到这里的是「本地执行型
		// 渠道」标志错误时也不能算失败——它会被写成 failed 并触发渠道告警。
		// 标成中性终态直接返回，不重试、不告警。
		if IsLocalExecOnlyError(err) {
			e.recordService.MarkAsLocalExec(record.ID, LocalExecNote)
			return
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
		log.Printf("发送通知失败 (配置ID: %d): %v", notification.ID, err)
	} else {
		// 发送成功
		e.recordService.MarkAsSuccess(record.ID, "success")
	}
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
var dispatchMetricChangeNotifications = func(metric models.Metric, report *models.MetricReport) {
	evaluator := NewNotificationEvaluator()
	evaluator.EvaluateAndSend(metric, *report)
}

// asyncNotificationDispatchEnabled 控制扇出是否异步。生产环境异步执行，避免
// 上报接口被外部渠道的超时拖死；测试里默认同步，便于断言副作用。
var asyncNotificationDispatchEnabled = false

// EnableAsyncNotificationDispatch 由 main 在服务启动时调用。测试不调用，
// 因此默认同步的断言不受影响。
func EnableAsyncNotificationDispatch() {
	asyncNotificationDispatchEnabled = true
}

// SendMetricChangeNotifications 发送指标变更通知（同步执行，供测试与后台重试复用）
func SendMetricChangeNotifications(metric models.Metric, report *models.MetricReport) {
	dispatchMetricChangeNotifications(metric, report)
}

// SendMetricChangeNotificationsAsync 在生产路径使用：把通知扇出扔到后台，
// 上报接口只负责落库、建事件、推 WS。
func SendMetricChangeNotificationsAsync(metric models.Metric, report *models.MetricReport) {
	if !asyncNotificationDispatchEnabled {
		dispatchMetricChangeNotifications(metric, report)
		return
	}
	metricCopy, reportCopy := metric, *report
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("通知扇出异常: %v", r)
			}
		}()
		dispatchMetricChangeNotifications(metricCopy, &reportCopy)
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
