package models

import (
	"time"

	"gorm.io/gorm"
)

type Metric struct {
	ID          uint           `json:"id" gorm:"primaryKey"`
	ProductID   uint           `json:"product_id" gorm:"not null"`
	Name        string         `json:"name" gorm:"not null"`
	Description string         `json:"description"`
	Type        string         `json:"type" gorm:"not null"` // github_star, github_fork, github_watch, github_issue, github_pr, custom
	Unit        string         `json:"unit"` // 单位，如 "个", "次" 等
	AudioFile   string         `json:"audio_file"` // 音频文件路径
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `json:"deleted_at" gorm:"index"`
	
	// 关联关系
	Product      Product        `json:"product" gorm:"foreignKey:ProductID"`
	Reports      []MetricReport `json:"reports" gorm:"foreignKey:MetricID"`
}

type MetricReport struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	MetricID  uint           `json:"metric_id" gorm:"not null"`
	ProductID uint           `json:"product_id" gorm:"not null"`
	UserID    uint           `json:"user_id" gorm:"not null"`
	Value     float64        `json:"value" gorm:"not null"`
	Change    float64        `json:"change"` // 变化量
	Message   string         `json:"message"` // 变化描述
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`
	
	// 关联关系
	Metric  Metric `json:"metric" gorm:"foreignKey:MetricID"`
	Product Product `json:"product" gorm:"foreignKey:ProductID"`
	User    User    `json:"user" gorm:"foreignKey:UserID"`
} 