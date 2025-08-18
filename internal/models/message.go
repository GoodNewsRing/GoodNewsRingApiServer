package models

import (
	"time"

	"gorm.io/gorm"
)

// MessageType 消息类型
type MessageType string

const (
	MessageTypeProductInvitation MessageType = "product_invitation" // 产品邀请
	MessageTypeSystem           MessageType = "system"             // 系统消息
	MessageTypeNotification     MessageType = "notification"       // 通知消息
)

// MessageStatus 消息状态
type MessageStatus string

const (
	MessageStatusUnread MessageStatus = "unread" // 未读
	MessageStatusRead   MessageStatus = "read"   // 已读
)

// Message 站内消息模型
type Message struct {
	ID          uint           `json:"id" gorm:"primaryKey"`
	Type        MessageType    `json:"type" gorm:"type:varchar(50);not null"`                    // 消息类型
	SenderID    *uint          `json:"sender_id" gorm:"index"`                                   // 发送者ID，系统消息可为空
	ReceiverID  uint           `json:"receiver_id" gorm:"not null;index"`                       // 接收者ID
	Title       string         `json:"title" gorm:"type:varchar(255);not null"`                 // 消息标题
	Content     string         `json:"content" gorm:"type:text;not null"`                       // 消息内容
	Status      MessageStatus  `json:"status" gorm:"type:varchar(20);default:'unread';index"`   // 消息状态
	RelatedID   *uint          `json:"related_id" gorm:"index"`                                  // 关联ID（如邀请ID、产品ID等）
	RelatedType string         `json:"related_type" gorm:"type:varchar(50)"`                    // 关联类型（如invitation、product等）
	ExtraData   string         `json:"extra_data" gorm:"type:json"`                             // 额外数据（JSON格式）
	ExpiresAt   *time.Time     `json:"expires_at"`                                              // 过期时间（邀请消息等可能有过期时间）
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	Sender   *User `json:"sender" gorm:"foreignKey:SenderID"`
	Receiver User  `json:"receiver" gorm:"foreignKey:ReceiverID"`
}

// IsExpired 检查消息是否已过期
func (m *Message) IsExpired() bool {
	if m.ExpiresAt == nil {
		return false
	}
	return time.Now().After(*m.ExpiresAt)
}

// MarkAsRead 标记消息为已读
func (m *Message) MarkAsRead() {
	m.Status = MessageStatusRead
}

// IsProductInvitation 检查是否为产品邀请消息
func (m *Message) IsProductInvitation() bool {
	return m.Type == MessageTypeProductInvitation
}
