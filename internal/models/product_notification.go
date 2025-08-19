package models

import (
	"time"

	"gorm.io/gorm"
)

// NotificationType 通知类型枚举
type NotificationType string

const (
	NotificationTypeWechat    NotificationType = "wechat"    // 微信群
	NotificationTypeDingTalk  NotificationType = "dingtalk"  // 钉钉群
	NotificationTypeFeishu    NotificationType = "feishu"    // 飞书群
	NotificationTypeServerChan NotificationType = "serverchan" // Server酱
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
	CreatedAt   time.Time        `json:"created_at"`
	UpdatedAt   time.Time        `json:"updated_at"`
	DeletedAt   gorm.DeletedAt   `json:"deleted_at" gorm:"index"`

	// 关联关系
	Product Product `json:"product" gorm:"foreignKey:ProductID"`
}

// WechatConfig 微信群通知配置
type WechatConfig struct {
	WebhookURL string `json:"webhook_url"` // 微信群机器人Webhook URL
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
