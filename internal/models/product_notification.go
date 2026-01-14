package models

import (
	"time"

	"gorm.io/gorm"
)

// NotificationType 通知类型枚举
type NotificationType string

const (
	NotificationTypeWorkWechat  NotificationType = "work_wechat"  // 企业微信
	NotificationTypeDingTalk    NotificationType = "dingtalk"     // 钉钉群
	NotificationTypeFeishu      NotificationType = "feishu"       // 飞书群
	NotificationTypeServerChan  NotificationType = "serverchan"   // Server酱
	NotificationTypeWebHook     NotificationType = "webhook"      // 自定义 WebHook
	NotificationTypeEmail       NotificationType = "email"        // 邮件
	NotificationTypeTelegram    NotificationType = "telegram"     // Telegram
	NotificationTypeSlack       NotificationType = "slack"        // Slack
	NotificationTypeDiscord     NotificationType = "discord"      // Discord
	NotificationTypeBrowserPush NotificationType = "browser_push" // 浏览器推送
)

// TriggerType 触发条件类型常量
const (
	TriggerTypeAnyChange = "any_change" // 任意变化
	TriggerTypeAbsolute  = "absolute"   // 绝对阈值
	TriggerTypeRelative  = "relative"   // 相对阈值（百分比）
)

// ProductNotification 产品通知配置
type ProductNotification struct {
	ID          uint             `json:"id" gorm:"primaryKey"`
	ProductID   uint             `json:"product_id" gorm:"not null;index"`
	Name        string           `json:"name" gorm:"type:varchar(255);not null"` // 通知配置名称
	Type        NotificationType `json:"type" gorm:"type:varchar(50);not null"`  // 通知类型
	Enabled     bool             `json:"enabled" gorm:"default:true"`            // 是否启用
	Config      string           `json:"config" gorm:"type:text"`                // 通知配置JSON
	Description string           `json:"description" gorm:"type:text"`           // 描述

	// 触发条件配置
	TriggerType      string  `json:"trigger_type" gorm:"type:varchar(20);default:'any_change'"` // 触发类型
	TriggerThreshold float64 `json:"trigger_threshold" gorm:"default:0"`                        // 触发阈值

	// 静默期配置（分钟）
	CooldownMinutes int `json:"cooldown_minutes" gorm:"default:0"`

	// 自定义模板
	TitleTemplate   string `json:"title_template" gorm:"type:text"`   // 标题模板
	ContentTemplate string `json:"content_template" gorm:"type:text"` // 内容模板

	// 重试配置
	MaxRetries    int `json:"max_retries" gorm:"default:3"`     // 最大重试次数
	RetryInterval int `json:"retry_interval" gorm:"default:30"` // 初始重试间隔（秒）

	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	Product Product `json:"product" gorm:"foreignKey:ProductID"`

	// 统计字段（计算字段，不存储在数据库）
	TotalSent    int64      `json:"total_sent" gorm:"-"`
	SuccessCount int64      `json:"success_count" gorm:"-"`
	FailureCount int64      `json:"failure_count" gorm:"-"`
	LastSentAt   *time.Time `json:"last_sent_at" gorm:"-"`
	SuccessRate  float64    `json:"success_rate" gorm:"-"`
	IsHealthy    bool       `json:"is_healthy" gorm:"-"`
}

// WorkWechatConfig 企业微信通知配置
type WorkWechatConfig struct {
	WebhookURL string `json:"webhook_url"` // 企业微信机器人Webhook URL
}

// DingTalkConfig 钉钉群通知配置
type DingTalkConfig struct {
	WebhookURL string `json:"webhook_url"` // 钉钉群机器人Webhook URL
	Secret     string `json:"secret"`      // 钉钉群机器人密钥（可选）
}

// FeishuConfig 飞书群通知配置
type FeishuConfig struct {
	WebhookURL string `json:"webhook_url"` // 飞书群机器人Webhook URL
	Secret     string `json:"secret"`      // 飞书群机器人密钥（可选）
}

// ServerChanConfig Server酱通知配置
type ServerChanConfig struct {
	SendKey string `json:"send_key"` // Server酱SendKey
}

// TableName 指定表名
func (ProductNotification) TableName() string {
	return "product_notifications"
}
