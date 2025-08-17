package models

import (
	"time"

	"gorm.io/gorm"
)

type User struct {
	ID          uint           `json:"id" gorm:"primaryKey"`
	Username    string         `json:"username" gorm:"type:varchar(255);uniqueIndex;not null"`
	Email       string         `json:"email" gorm:"type:varchar(255);uniqueIndex;not null"`
	Avatar      string         `json:"avatar" gorm:"type:text"`
	GithubID    string         `json:"github_id" gorm:"type:varchar(255);uniqueIndex"`
	ApiToken    string         `json:"api_token" gorm:"type:varchar(255);uniqueIndex"`
	IsAdmin     bool           `json:"is_admin" gorm:"default:false"`  // 是否为管理员
	IsBanned    bool           `json:"is_banned" gorm:"default:false"` // 是否被封禁
	LastLoginAt *time.Time     `json:"last_login_at"`                  // 最后登录时间
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	OwnedProducts  []Product       `json:"owned_products" gorm:"foreignKey:OwnerID"`
	ProductMembers []ProductMember `json:"product_members" gorm:"foreignKey:UserID"`
	MetricReports  []MetricReport  `json:"metric_reports" gorm:"foreignKey:UserID"`
}
