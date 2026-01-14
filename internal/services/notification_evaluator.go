package services

import (
	"encoding/json"
	"fmt"
	"log"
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
func (e *NotificationEvaluator) EvaluateAndSend(metric models.Metric, report models.MetricReport) {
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

	// 检查静默期
	if e.CheckCooldown(notification.ID, metric.ID, notification.CooldownMinutes) {
		log.Printf("通知被静默期抑制 (配置ID: %d, 指标ID: %d)", notification.ID, metric.ID)
		return
	}

	// 创建通知记录
	record := &models.NotificationRecord{
		NotificationConfigID: notification.ID,
		MetricID:             metric.ID,
		MetricReportID:       report.ID,
		Status:               models.NotificationStatusPending,
	}

	// 渲染模板
	title, content := e.renderNotificationContent(notification, product, metric, oldValue, report.Value)

	// 记录请求内容
	requestPayload, _ := json.Marshal(map[string]interface{}{
		"title":   title,
		"content": content,
	})
	record.RequestPayload = string(requestPayload)

	// 保存记录
	if err := e.recordService.CreateRecord(record); err != nil {
		log.Printf("创建通知记录失败: %v", err)
		return
	}

	// 发送通知
	err := e.notificationService.SendNotification(&notification, title, content)

	if err != nil {
		// 发送失败，判断是否可重试
		if e.isRetryableError(err) {
			// 计算下次重试时间
			nextRetryAt := e.calculateNextRetryTime(0, notification.RetryInterval)
			e.recordService.MarkAsRetrying(record.ID, nextRetryAt)
			record.ErrorMessage = err.Error()
			e.recordService.UpdateRecord(record.ID, map[string]interface{}{
				"error_message": err.Error(),
			})
		} else {
			// 不可重试的错误，直接标记为失败
			e.recordService.MarkAsFailed(record.ID, err.Error())
		}
		log.Printf("发送通知失败 (配置ID: %d): %v", notification.ID, err)
	} else {
		// 发送成功
		e.recordService.MarkAsSuccess(record.ID, "success")
	}
}

// CheckTriggerCondition 检查是否满足触发条件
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

	switch triggerType {
	case models.TriggerTypeAnyChange:
		// 任意正向变化都触发
		return changeValue > 0

	case models.TriggerTypeAbsolute:
		// 变化量超过阈值才触发
		return changeValue >= config.TriggerThreshold

	case models.TriggerTypeRelative:
		// 变化百分比超过阈值才触发
		if oldValue == 0 {
			// 从0开始的变化，如果有正向变化就触发
			return changeValue > 0
		}
		changePercent := (changeValue / oldValue) * 100
		return changePercent >= config.TriggerThreshold

	default:
		// 未知类型，默认触发
		return changeValue > 0
	}
}

// CheckCooldown 检查是否在静默期内
func (e *NotificationEvaluator) CheckCooldown(configID, metricID uint, cooldownMinutes int) bool {
	if cooldownMinutes <= 0 {
		return false // 没有设置静默期
	}

	lastSentTime, err := e.recordService.GetLastNotificationTime(configID, metricID)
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

	return title, content
}

// isRetryableError 判断错误是否可重试
func (e *NotificationEvaluator) isRetryableError(err error) bool {
	errStr := err.Error()

	// 不可重试的错误类型
	nonRetryablePatterns := []string{
		"invalid webhook URL",
		"invalid configuration",
		"解析",
		"配置失败",
		"状态码: 4", // 4xx 错误（除了 429）
	}

	for _, pattern := range nonRetryablePatterns {
		if contains(errStr, pattern) && !contains(errStr, "状态码: 429") {
			return false
		}
	}

	return true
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

// SendMetricChangeNotifications 发送指标变更通知（替代原有方法）
func SendMetricChangeNotifications(metric models.Metric, report *models.MetricReport) {
	evaluator := NewNotificationEvaluator()
	evaluator.EvaluateAndSend(metric, *report)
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

// CheckTriggerConditionWithDetails 检查触发条件并返回详细结果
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

	if changeValue == 0 {
		result.Triggered = false
		result.Reason = "无变化"
		return result
	}

	triggerType := config.TriggerType
	if triggerType == "" {
		triggerType = models.TriggerTypeAnyChange
	}

	switch triggerType {
	case models.TriggerTypeAnyChange:
		result.Triggered = changeValue > 0
		if result.Triggered {
			result.Reason = "检测到正向变化"
		} else {
			result.Reason = "变化为负值"
		}

	case models.TriggerTypeAbsolute:
		result.Triggered = changeValue >= config.TriggerThreshold
		result.Reason = fmt.Sprintf("变化量 %.2f %s 阈值 %.2f",
			changeValue,
			map[bool]string{true: ">=", false: "<"}[result.Triggered],
			config.TriggerThreshold)

	case models.TriggerTypeRelative:
		if oldValue == 0 {
			result.Triggered = changeValue > 0
			result.Reason = "基准值为0，检测到正向变化"
		} else {
			result.Triggered = changePercent >= config.TriggerThreshold
			result.Reason = fmt.Sprintf("变化百分比 %.2f%% %s 阈值 %.2f%%",
				changePercent,
				map[bool]string{true: ">=", false: "<"}[result.Triggered],
				config.TriggerThreshold)
		}

	default:
		result.Triggered = changeValue > 0
		result.Reason = "未知触发类型，默认检测正向变化"
	}

	return result
}
