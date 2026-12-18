package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// InvitationStatus 邀请状态
type InvitationStatus string

const (
	InvitationStatusPending  InvitationStatus = "pending"  // 待处理
	InvitationStatusAccepted InvitationStatus = "accepted" // 已接受
	InvitationStatusRejected InvitationStatus = "rejected" // 已拒绝
	InvitationStatusExpired  InvitationStatus = "expired"  // 已过期
	InvitationStatusCanceled InvitationStatus = "canceled" // 已取消
)

// ProductInvitation 产品邀请模型
type ProductInvitation struct {
	ID           uint             `json:"id" gorm:"primaryKey"`
	UUID         string           `json:"uuid" gorm:"type:varchar(36);uniqueIndex;not null"`      // 邀请唯一标识
	ProductID    uint             `json:"product_id" gorm:"not null;index"`                       // 产品ID
	InviterID    uint             `json:"inviter_id" gorm:"not null;index"`                       // 邀请者ID
	InviteeEmail string           `json:"invitee_email" gorm:"type:varchar(255);not null;index"`  // 被邀请者邮箱
	InviteeID    *uint            `json:"invitee_id" gorm:"index"`                                // 被邀请者ID（如果已注册）
	Role         string           `json:"role" gorm:"type:varchar(50);default:'member'"`          // 邀请角色
	Status       InvitationStatus `json:"status" gorm:"type:varchar(20);default:'pending';index"` // 邀请状态
	Message      string           `json:"message" gorm:"type:text"`                               // 邀请消息
	ExpiresAt    time.Time        `json:"expires_at" gorm:"not null;index"`                       // 过期时间
	AcceptedAt   *time.Time       `json:"accepted_at"`                                            // 接受时间
	RejectedAt   *time.Time       `json:"rejected_at"`                                            // 拒绝时间
	CreatedAt    time.Time        `json:"created_at"`
	UpdatedAt    time.Time        `json:"updated_at"`
	DeletedAt    gorm.DeletedAt   `json:"deleted_at" gorm:"index"`

	// 关联关系
	Product Product `json:"product" gorm:"foreignKey:ProductID"`
	Inviter User    `json:"inviter" gorm:"foreignKey:InviterID"`
	Invitee *User   `json:"invitee" gorm:"foreignKey:InviteeID"`
}

// BeforeCreate 创建前钩子，生成UUID
func (pi *ProductInvitation) BeforeCreate(tx *gorm.DB) error {
	if pi.UUID == "" {
		pi.UUID = uuid.New().String()
	}
	return nil
}

// IsExpired 检查邀请是否已过期
func (pi *ProductInvitation) IsExpired() bool {
	return time.Now().After(pi.ExpiresAt)
}

// CanAccept 检查邀请是否可以接受
func (pi *ProductInvitation) CanAccept() bool {
	return pi.Status == InvitationStatusPending && !pi.IsExpired()
}

// CanReject 检查邀请是否可以拒绝
func (pi *ProductInvitation) CanReject() bool {
	return pi.Status == InvitationStatusPending && !pi.IsExpired()
}

// Accept 接受邀请
func (pi *ProductInvitation) Accept(userID uint) error {
	if !pi.CanAccept() {
		return gorm.ErrInvalidData
	}

	now := time.Now()
	pi.Status = InvitationStatusAccepted
	pi.InviteeID = &userID
	pi.AcceptedAt = &now

	return nil
}

// Reject 拒绝邀请
func (pi *ProductInvitation) Reject() error {
	if !pi.CanReject() {
		return gorm.ErrInvalidData
	}

	now := time.Now()
	pi.Status = InvitationStatusRejected
	pi.RejectedAt = &now

	return nil
}

// Cancel 取消邀请
func (pi *ProductInvitation) Cancel() error {
	if pi.Status != InvitationStatusPending {
		return gorm.ErrInvalidData
	}

	pi.Status = InvitationStatusCanceled
	return nil
}

// UpdateExpiredStatus 更新过期状态
func (pi *ProductInvitation) UpdateExpiredStatus() bool {
	if pi.Status == InvitationStatusPending && pi.IsExpired() {
		pi.Status = InvitationStatusExpired
		return true
	}
	return false
}
