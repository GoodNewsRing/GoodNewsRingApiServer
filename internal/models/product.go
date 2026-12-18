package models

import (
	"time"

	"gorm.io/gorm"
)

type Product struct {
	ID           uint           `json:"id" gorm:"primaryKey"`
	Name         string         `json:"name" gorm:"type:varchar(255);not null"`
	Description  string         `json:"description" gorm:"type:text"`
	OwnerID      uint           `json:"owner_id" gorm:"not null"`
	TenantID     uint           `json:"tenant_id" gorm:"not null;default:0;index"`
	GithubRepo   string         `json:"github_repo" gorm:"type:varchar(500)"`
	HomepageURL  string         `json:"homepage_url" gorm:"type:varchar(500)"`
	WebhookToken string         `json:"webhook_token" gorm:"type:varchar(255);unique;index"` // GitHub Webhook认证Token
	CreatedAt    time.Time      `json:"created_at"`
	UpdatedAt    time.Time      `json:"updated_at"`
	DeletedAt    gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	Owner   User            `json:"owner" gorm:"foreignKey:OwnerID"`
	Members []ProductMember `json:"members" gorm:"foreignKey:ProductID"`
	Metrics []Metric        `json:"metrics" gorm:"foreignKey:ProductID"`
}

type ProductMember struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	ProductID uint           `json:"product_id" gorm:"not null"`
	UserID    uint           `json:"user_id" gorm:"not null"`
	Role      string         `json:"role" gorm:"type:varchar(50);default:'member'"` // owner, member
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	Product Product `json:"product" gorm:"foreignKey:ProductID"`
	User    User    `json:"user" gorm:"foreignKey:UserID"`
}
