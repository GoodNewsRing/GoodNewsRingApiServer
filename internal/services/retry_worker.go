package services

import (
	"encoding/json"
	"log"
	"sync"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// RetryWorker 重试工作器
type RetryWorker struct {
	db                  *gorm.DB
	recordService       *NotificationRecordService
	notificationService *NotificationService
	templateRenderer    *TemplateRenderer
	ticker              *time.Ticker
	stopChan            chan struct{}
	wg                  sync.WaitGroup
	running             bool
	mu                  sync.Mutex
}

// NewRetryWorker 创建重试工作器
func NewRetryWorker() *RetryWorker {
	return &RetryWorker{
		db:                  database.DB,
		recordService:       NewNotificationRecordService(),
		notificationService: NewNotificationService(),
		templateRenderer:    NewTemplateRenderer(),
		stopChan:            make(chan struct{}),
	}
}

// NewRetryWorkerWithDB 使用指定数据库创建重试工作器（用于测试）
func NewRetryWorkerWithDB(db *gorm.DB) *RetryWorker {
	return &RetryWorker{
		db:                  db,
		recordService:       NewNotificationRecordServiceWithDB(db),
		notificationService: NewNotificationService(),
		templateRenderer:    NewTemplateRenderer(),
		stopChan:            make(chan struct{}),
	}
}

// Start 启动重试工作器
func (w *RetryWorker) Start(interval time.Duration) {
	w.mu.Lock()
	if w.running {
		w.mu.Unlock()
		return
	}
	w.running = true
	w.ticker = time.NewTicker(interval)
	w.mu.Unlock()

	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		log.Println("RetryWorker 已启动")

		for {
			select {
			case <-w.ticker.C:
				w.ProcessRetries()
			case <-w.stopChan:
				log.Println("RetryWorker 正在停止...")
				return
			}
		}
	}()
}

// Stop 停止重试工作器
func (w *RetryWorker) Stop() {
	w.mu.Lock()
	if !w.running {
		w.mu.Unlock()
		return
	}
	w.running = false
	w.mu.Unlock()

	if w.ticker != nil {
		w.ticker.Stop()
	}
	close(w.stopChan)
	w.wg.Wait()
	log.Println("RetryWorker 已停止")
}

// ProcessRetries 处理待重试的通知
func (w *RetryWorker) ProcessRetries() {
	records, err := w.recordService.GetPendingRetries()
	if err != nil {
		log.Printf("获取待重试记录失败: %v", err)
		return
	}

	if len(records) == 0 {
		return
	}

	log.Printf("发现 %d 条待重试通知", len(records))

	for _, record := range records {
		// 原子领取（CAS）：传入自己读到的旧状态，只有行仍处于该状态时才抢到。
		claimed, err := w.recordService.ClaimForRetry(record.ID, record.Status, time.Now().Add(5*time.Minute))
		if err != nil || !claimed {
			continue
		}
		w.processRetry(&record)
	}
}

// processRetry 处理单条重试
func (w *RetryWorker) processRetry(record *models.NotificationRecord) {
	// 获取通知配置
	var notification models.ProductNotification
	if err := w.db.First(&notification, record.NotificationConfigID).Error; err != nil {
		log.Printf("获取通知配置失败 (记录ID: %d): %v", record.ID, err)
		w.recordService.MarkAsFailed(record.ID, "通知配置不存在")
		return
	}

	// 本地执行型渠道：服务端从不投递，历史记录（修复前残留的 retrying 行）
	// 到这里必须收成中性终态，不能重试、更不能写渠道告警。
	if IsLocalExecChannel(&notification) {
		// 日报的本地执行记录要说日报自己的话：用户点开的是「昨晚那份摘要」，
		// 通用说明回答不了「那我为什么没在浏览器外收到」。其余触发沿用通用说明。
		if record.Trigger == models.NotificationTriggerDigest {
			w.recordService.MarkAsLocalExec(record.ID, DigestLocalOnlyNote)
		} else {
			w.recordService.MarkAsLocalExec(record.ID, LocalExecNote)
		}
		return
	}

	// 检查是否超过最大重试次数
	maxRetries := notification.MaxRetries
	if maxRetries <= 0 {
		maxRetries = 3 // 默认3次
	}

	// ClaimForRetry 领取时已把 retry_count +1，这里以 +1 后的次数判断是否还有机会。
	// 勿扰窗口里推迟的记录是「首次发送」，领取时没有加次数，判断也必须按首次算：
	attempt := record.RetryCount + 1
	if record.Status != models.NotificationStatusDeferred && attempt >= maxRetries {
		log.Printf("通知已达最大重试次数 (记录ID: %d, 重试次数: %d)", record.ID, record.RetryCount)
		// 保留上一次真实错误：「已达最大重试次数」只是结论，用户要修的是
		// 「connection refused / 状态码 401」这类根因，把它覆盖掉等于没说。
		w.recordService.MarkAsFailed(record.ID, failureWithLastError(record.ErrorMessage, "已达最大重试次数"))
		// 渠道彻底发不出去时，必须让用户知道——否则监控系统自己坏了也静默。
		w.notifyChannelFailure(record.ID)
		return
	}

	// 解析请求内容
	var payload struct {
		Title   string `json:"title"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal([]byte(record.RequestPayload), &payload); err != nil {
		log.Printf("解析请求内容失败 (记录ID: %d): %v", record.ID, err)
		w.recordService.MarkAsFailed(record.ID, "请求内容格式错误")
		return
	}

	// 重试发送
	//
	// 勿扰补发不是「重试」而是「首次发送一条攒了一夜的消息」：正文里必须说清
	// 它是攒的（几次变化、合计多少、原发生在什么时候），否则用户看到「+40」
	// 会以为 2 点那条 +10 丢了。普通重试（失败后重发）不改正文——那条消息
	// 本来就是即时通知，加「推迟」会误导。
	originalContent := payload.Content
	payload.Content = deferredBriefing(record, payload.Content, time.Now())
	briefed := payload.Content != originalContent
	// 重试同样走兜底链：主渠道重试三次都没救回来，用户配的后备渠道还在那儿。
	// 兜底只在「这次投递」里发生一次，不会把重试次数消耗在任何一条渠道上。
	outcome := DeliverWithFallback(w.db, w.notificationService, &notification, payload.Title, payload.Content)
	err := outcomeErr(outcome)

	if err != nil {
		// 发送失败
		log.Printf("重试发送失败 (记录ID: %d, 重试次数: %d): %v", record.ID, record.RetryCount+1, err)

		// 补发失败要把正文退回原样：这一轮之后记录状态不再是 deferred，
		// 重试链再捞到它时（status=retrying）那句「夜间勿扰推迟」的前提已不成立，
		// 留着就会跟着一条普通重试发出去。折叠次数与合计留在列里，账不丢。
		if briefed {
			restore, _ := json.Marshal(map[string]interface{}{"title": payload.Title, "content": originalContent})
			w.recordService.UpdateRecord(record.ID, map[string]interface{}{"request_payload": string(restore)})
		}

		// 走过兜底链却没送达：把试过的渠道留在记录上，用户点开这条 failed 时
		// 才知道「后备也试过了」，而不是以为系统根本没试后备。
		if len(outcome.Traces) > 0 {
			w.recordService.UpdateRecord(record.ID, map[string]interface{}{
				"fallback_attempts": MarshalFallbackTraces(outcome.Traces),
			})
		}

		// 本地执行型标志错误同样不算失败（兜底，防配置在重试中途被改成浏览器推送）。
		if IsLocalExecOnlyError(err) {
			w.recordService.MarkAsLocalExec(record.ID, LocalExecNote)
			return
		}

		// 判断是否可重试
		if !IsRetryableError(err) {
			// 不可重试的错误，直接标记为失败
			w.recordService.MarkAsFailed(record.ID, err.Error())
			w.notifyChannelFailure(record.ID)
			return
		}

		// 检查是否还有重试机会（勿扰补发是首次发送，无论 attempt 都要给第一次机会）
		if record.Status != models.NotificationStatusDeferred && attempt >= maxRetries {
			w.recordService.MarkAsFailed(record.ID, err.Error())
			w.notifyChannelFailure(record.ID)
			return
		}

		// 计算下次重试时间
		retryInterval := notification.RetryInterval
		if retryInterval <= 0 {
			retryInterval = 30
		}
		nextRetryAt := w.CalculateNextRetryTime(record.RetryCount+1, retryInterval)

		// 更新记录。
		// 状态必须是 retrying：记录如果是 pending 或其它状态，只写 retry_count 会
		// 让 GetPendingRetries（status=retrying）再也捞不到它，重试链就此中断。
		// retry_count 已在领取时自增，这里只写状态、下次时间与错误。
		w.recordService.UpdateRecord(record.ID, map[string]interface{}{
			"status":        models.NotificationStatusRetrying,
			"next_retry_at": nextRetryAt,
			"error_message": err.Error(),
		})
	} else {
		// 发送成功
		log.Printf("重试发送成功 (记录ID: %d, 重试次数: %d)", record.ID, record.RetryCount+1)
		payloadNote := "重试成功"
		if outcome.PrimaryFailed {
			landing := &FallbackLanding{
				PrimaryName:     notificationDisplayName(&notification),
				PrimaryType:     string(notification.Type),
				DeliveredByName: notificationDisplayName(outcome.Notification),
				PrimaryFailed:   true,
				Attempts:        outcome.Traces,
			}
			payloadNote = landing.Summary()
			w.recordService.UpdateRecord(record.ID, map[string]interface{}{
				"delivered_by_notification_id": outcome.Notification.ID,
				"fallback_attempts":            MarshalFallbackTraces(outcome.Traces),
			})
		}
		w.recordService.MarkAsSuccess(record.ID, payloadNote)
	}
}

// notifyChannelFailure 把「渠道永久失败」写成站内系统消息。
// 失败只记日志，不能让告警逻辑反过来打断重试 worker 的收尾。
func (w *RetryWorker) notifyChannelFailure(recordID uint) {
	alert := NewChannelAlertServiceWithDB(w.db)
	if _, err := alert.NotifyChannelFailure(recordID); err != nil {
		log.Printf("渠道失败告警写入失败 (记录ID: %d): %v", recordID, err)
	}
}

// CalculateNextRetryTime 计算下次重试时间（指数退避）
func (w *RetryWorker) CalculateNextRetryTime(retryCount int, baseInterval int) time.Time {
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

// IsRunning 检查工作器是否正在运行
func (w *RetryWorker) IsRunning() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.running
}

// 全局重试工作器实例
var globalRetryWorker *RetryWorker
var retryWorkerOnce sync.Once

// GetRetryWorker 获取全局重试工作器实例
func GetRetryWorker() *RetryWorker {
	retryWorkerOnce.Do(func() {
		globalRetryWorker = NewRetryWorker()
	})
	return globalRetryWorker
}

// StartRetryWorker 启动全局重试工作器
func StartRetryWorker() {
	worker := GetRetryWorker()
	worker.Start(30 * time.Second) // 每30秒检查一次
}

// StopRetryWorker 停止全局重试工作器
func StopRetryWorker() {
	if globalRetryWorker != nil {
		globalRetryWorker.Stop()
	}
}
