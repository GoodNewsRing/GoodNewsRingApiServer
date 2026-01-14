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

	// 检查是否超过最大重试次数
	maxRetries := notification.MaxRetries
	if maxRetries <= 0 {
		maxRetries = 3 // 默认3次
	}

	if record.RetryCount >= maxRetries {
		log.Printf("通知已达最大重试次数 (记录ID: %d, 重试次数: %d)", record.ID, record.RetryCount)
		w.recordService.MarkAsFailed(record.ID, "已达最大重试次数")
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
	err := w.notificationService.SendNotification(&notification, payload.Title, payload.Content)

	if err != nil {
		// 发送失败
		log.Printf("重试发送失败 (记录ID: %d, 重试次数: %d): %v", record.ID, record.RetryCount+1, err)

		// 判断是否可重试
		if !IsRetryableError(err) {
			// 不可重试的错误，直接标记为失败
			w.recordService.MarkAsFailed(record.ID, err.Error())
			return
		}

		// 检查是否还有重试机会
		if record.RetryCount+1 >= maxRetries {
			w.recordService.MarkAsFailed(record.ID, err.Error())
			return
		}

		// 计算下次重试时间
		retryInterval := notification.RetryInterval
		if retryInterval <= 0 {
			retryInterval = 30
		}
		nextRetryAt := w.CalculateNextRetryTime(record.RetryCount+1, retryInterval)

		// 更新记录
		w.recordService.UpdateRecord(record.ID, map[string]interface{}{
			"retry_count":   record.RetryCount + 1,
			"next_retry_at": nextRetryAt,
			"error_message": err.Error(),
		})
	} else {
		// 发送成功
		log.Printf("重试发送成功 (记录ID: %d, 重试次数: %d)", record.ID, record.RetryCount+1)
		w.recordService.MarkAsSuccess(record.ID, "重试成功")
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
