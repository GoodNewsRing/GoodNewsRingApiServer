package models

import (
	"time"

	"gorm.io/gorm"
)

type Metric struct {
	ID          uint           `json:"id" gorm:"primaryKey"`
	ProductID   uint           `json:"product_id" gorm:"not null"`
	Name        string         `json:"name" gorm:"type:varchar(255);not null"`
	Description string         `json:"description" gorm:"type:text"`
	Type        string         `json:"type" gorm:"type:varchar(100);not null"`     // github_star, github_fork, github_watch, github_issue, github_pr, custom, http_api
	Unit        string         `json:"unit" gorm:"type:varchar(50)"`               // 单位，如 "个", "次" 等
	AudioFile   string         `json:"audio_file" gorm:"type:varchar(500)"`        // 音频文件路径
	Enabled     bool           `json:"enabled" gorm:"default:true"`                // 是否启用
	Config      string         `json:"config" gorm:"type:text"`                    // 配置信息（JSON格式），如GitHub仓库URL等
	LastPullAt  *time.Time     `json:"last_pull_at,omitempty" gorm:"default:null"` // HTTP Pull指标的最后拉取时间
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	Product Product        `json:"product" gorm:"foreignKey:ProductID"`
	Reports []MetricReport `json:"reports" gorm:"foreignKey:MetricID"`
}

type MetricReport struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	MetricID  uint           `json:"metric_id" gorm:"not null"`
	ProductID uint           `json:"product_id" gorm:"not null"`
	UserID    uint           `json:"user_id" gorm:"not null"`
	Value     float64        `json:"value" gorm:"not null"`
	Change    float64        `json:"change"`                   // 变化量
	Message   string         `json:"message" gorm:"type:text"` // 变化描述
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	Metric  Metric  `json:"metric" gorm:"foreignKey:MetricID"`
	Product Product `json:"product" gorm:"foreignKey:ProductID"`
	User    User    `json:"user" gorm:"foreignKey:UserID"`
}
