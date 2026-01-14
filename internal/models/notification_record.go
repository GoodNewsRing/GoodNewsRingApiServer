package models

import (
	"time"

	"gorm.io/gorm"
)

// NotificationStatus 通知状态常量
const (
	NotificationStatusPending  = "pending"  // 待发送
	NotificationStatusSuccess  = "success"  // 发送成功
	NotificationStatusFailed   = "failed"   // 发送失败（已达最大重试次数）
	NotificationStatusRetrying = "retrying" // 重试中
)

// NotificationRecord 通知发送记录
type NotificationRecord struct {
	ID                   uint           `json:"id" gorm:"primaryKey"`
	NotificationConfigID uint           `json:"notification_config_id" gorm:"not null;index"`
	MetricID             uint           `json:"metric_id" gorm:"index"`
	MetricReportID       uint           `json:"metric_report_id" gorm:"index"`
	Status               string         `json:"status" gorm:"type:varchar(20);not null;default:'pending';index"`
	RequestPayload       string         `json:"request_payload" gorm:"type:text"`
	ResponsePayload      string         `json:"response_payload" gorm:"type:text"`
	ErrorMessage         string         `json:"error_message" gorm:"type:text"`
	RetryCount           int            `json:"retry_count" gorm:"default:0"`
	NextRetryAt          *time.Time     `json:"next_retry_at" gorm:"index"`
	CreatedAt            time.Time      `json:"created_at"`
	UpdatedAt            time.Time      `json:"updated_at"`
	DeletedAt            gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	NotificationConfig ProductNotification `json:"notification_config" gorm:"foreignKey:NotificationConfigID"`
	Metric             Metric              `json:"metric" gorm:"foreignKey:MetricID"`
}

// TableName 指定表名
func (NotificationRecord) TableName() string {
	return "notification_records"
}

// IsRetryable 判断是否可以重试
func (r *NotificationRecord) IsRetryable(maxRetries int) bool {
	return r.Status == NotificationStatusRetrying && r.RetryCount < maxRetries
}

// IsPermanentlyFailed 判断是否永久失败
func (r *NotificationRecord) IsPermanentlyFailed() bool {
	return r.Status == NotificationStatusFailed
}

// NotificationStats 通知统计信息
type NotificationStats struct {
	TotalSent    int64     `json:"total_sent"`
	SuccessCount int64     `json:"success_count"`
	FailureCount int64     `json:"failure_count"`
	RetryingCount int64    `json:"retrying_count"`
	LastSentAt   *time.Time `json:"last_sent_at"`
	SuccessRate  float64   `json:"success_rate"`
	IsHealthy    bool      `json:"is_healthy"`
}

// CalculateSuccessRate 计算成功率
func (s *NotificationStats) CalculateSuccessRate() {
	if s.TotalSent > 0 {
		s.SuccessRate = float64(s.SuccessCount) / float64(s.TotalSent) * 100
	} else {
		s.SuccessRate = 0
	}
}

// DetermineHealth 判断健康状态（成功率 >= 80% 或无发送记录视为健康）
func (s *NotificationStats) DetermineHealth() {
	s.IsHealthy = s.TotalSent == 0 || s.SuccessRate >= 80
}
