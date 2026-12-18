package models

import (
	"time"

	"gorm.io/gorm"
)

// Tenant 是一个租户（通常对应一个企业客户）。
//
// 隔离模型说明：本系统以 Product 为数据边界——指标、提醒、通知、大屏事件、
// 报表全部挂在产品下，因此租户隔离只需保证「产品归属租户、用户只属于一个租户」，
// 再由统一的产品访问校验（middleware.CanAccessProduct）拒绝跨租户访问。
type Tenant struct {
	ID   uint   `json:"id" gorm:"primaryKey"`
	Name string `json:"name" gorm:"type:varchar(255);not null;unique"`
	// Slug 是租户的稳定标识，可用于生成登录入口、审计日志等。
	Slug string `json:"slug" gorm:"type:varchar(64);unique"`
	// Status 预留启用/停用状态；停用后该租户的用户拒绝登录。
	Status    string         `json:"status" gorm:"type:varchar(32);default:'active';index"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`
}

// TenantStatusActive 是租户的可用状态。
const TenantStatusActive = "active"
