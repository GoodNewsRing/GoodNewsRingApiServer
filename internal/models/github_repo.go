package models

import (
	"time"

	"gorm.io/gorm"
)

// GitHubRepo GitHub仓库信息表
type GitHubRepo struct {
	ID            uint           `json:"id" gorm:"primaryKey"`
	Owner         string         `json:"owner" gorm:"type:varchar(255);not null"`        // 仓库所有者
	Name          string         `json:"name" gorm:"type:varchar(255);not null"`         // 仓库名称
	FullName      string         `json:"full_name" gorm:"type:varchar(500);uniqueIndex"` // 完整名称 owner/name
	Description   string         `json:"description" gorm:"type:text"`                   // 仓库描述
	Language      string         `json:"language" gorm:"type:varchar(100)"`              // 主要编程语言
	Stars         int            `json:"stars" gorm:"default:0"`                         // Star数量
	Forks         int            `json:"forks" gorm:"default:0"`                         // Fork数量
	Watchers      int            `json:"watchers" gorm:"default:0"`                      // Watch数量
	Issues        int            `json:"issues" gorm:"default:0"`                        // 开放Issue数量
	PullReqs      int            `json:"pull_reqs" gorm:"default:0"`                     // 开放PR数量
	Size          int            `json:"size" gorm:"default:0"`                          // 仓库大小(KB)
	DefaultBranch string         `json:"default_branch" gorm:"type:varchar(100)"`        // 默认分支
	IsPrivate     bool           `json:"is_private" gorm:"default:false"`                // 是否私有
	IsFork        bool           `json:"is_fork" gorm:"default:false"`                   // 是否为Fork
	IsArchived    bool           `json:"is_archived" gorm:"default:false"`               // 是否已归档
	CreatedAt     time.Time      `json:"created_at"`                                     // 创建时间
	UpdatedAt     time.Time      `json:"updated_at"`                                     // 更新时间
	DeletedAt     gorm.DeletedAt `json:"deleted_at" gorm:"index"`                        // 软删除
	LastFetchAt   time.Time      `json:"last_fetch_at"`                                  // 最后抓取时间
	FetchCount    int            `json:"fetch_count" gorm:"default:0"`                   // 抓取次数

	// 404检查相关字段
	IsNotFound    bool       `json:"is_not_found" gorm:"default:false"` // 是否404
	NotFoundAt    *time.Time `json:"not_found_at"`                      // 404发现时间
	NotFoundCount int        `json:"not_found_count" gorm:"default:0"`  // 404次数
	LastCheckAt   *time.Time `json:"last_check_at"`                     // 最后检查时间
}

// TableName 指定表名
func (GitHubRepo) TableName() string {
	return "github_repos"
}

// GitHubRepoHistory GitHub仓库历史数据表，用于记录指标变化
type GitHubRepoHistory struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	RepoID    uint           `json:"repo_id" gorm:"not null"`    // 关联的仓库ID
	Stars     int            `json:"stars" gorm:"default:0"`     // 当时的Star数量
	Forks     int            `json:"forks" gorm:"default:0"`     // 当时的Fork数量
	Watchers  int            `json:"watchers" gorm:"default:0"`  // 当时的Watch数量
	Issues    int            `json:"issues" gorm:"default:0"`    // 当时的开放Issue数量
	PullReqs  int            `json:"pull_reqs" gorm:"default:0"` // 当时的开放PR数量
	CreatedAt time.Time      `json:"created_at"`                 // 记录时间
	UpdatedAt time.Time      `json:"updated_at"`                 // 更新时间
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`    // 软删除

	// 关联关系
	Repo GitHubRepo `json:"repo" gorm:"foreignKey:RepoID"`
}

// TableName 指定表名
func (GitHubRepoHistory) TableName() string {
	return "github_repo_histories"
}

// ScreenEvent 大屏事件表，用于存储需要在大屏上显示的事件
type ScreenEvent struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	ProductID uint           `json:"product_id" gorm:"not null"`                   // 关联的产品ID
	MetricID  uint           `json:"metric_id" gorm:"not null"`                    // 关联的指标ID
	EventType string         `json:"event_type" gorm:"type:varchar(100);not null"` // 事件类型：github_star, github_fork等
	Title     string         `json:"title" gorm:"type:varchar(500);not null"`      // 事件标题
	Message   string         `json:"message" gorm:"type:text"`                     // 事件消息
	OldValue  float64        `json:"old_value"`                                    // 变化前的值
	NewValue  float64        `json:"new_value"`                                    // 变化后的值
	Change    float64        `json:"change" gorm:"column:change_value"`            // 变化量
	IsRead    bool           `json:"is_read" gorm:"default:false"`                 // 是否已读
	AudioFile string         `json:"audio_file" gorm:"type:varchar(500)"`          // 音频文件路径
	CreatedAt time.Time      `json:"created_at"`                                   // 创建时间
	UpdatedAt time.Time      `json:"updated_at"`                                   // 更新时间
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`                      // 软删除

	// 关联关系
	Product Product `json:"product" gorm:"foreignKey:ProductID"`
	Metric  Metric  `json:"metric" gorm:"foreignKey:MetricID"`
}

// TableName 指定表名
func (ScreenEvent) TableName() string {
	return "screen_events"
}

// IsRecentlyFetched 检查是否在指定时间内已经抓取过
func (r *GitHubRepo) IsRecentlyFetched(duration time.Duration) bool {
	return time.Since(r.LastFetchAt) < duration
}

// GetFullName 获取完整的仓库名称
func (r *GitHubRepo) GetFullName() string {
	if r.FullName != "" {
		return r.FullName
	}
	return r.Owner + "/" + r.Name
}

// ShouldSkipFetch 检查是否应该跳过抓取（基于404状态）
func (r *GitHubRepo) ShouldSkipFetch() bool {
	if !r.IsNotFound {
		return false
	}

	// 如果404次数超过3次，且最后检查时间在1小时内，则跳过
	if r.NotFoundCount >= 3 && r.LastCheckAt != nil && time.Since(*r.LastCheckAt) < time.Hour {
		return true
	}

	return false
}

// MarkAsNotFound 标记仓库为404状态
func (r *GitHubRepo) MarkAsNotFound() {
	r.IsNotFound = true
	now := time.Now()
	r.NotFoundAt = &now
	r.NotFoundCount++
	r.LastCheckAt = &now
	r.LastFetchAt = now // 设置最后抓取时间，避免零值导致的数据库错误
}

// MarkAsFound 标记仓库为可访问状态
func (r *GitHubRepo) MarkAsFound() {
	r.IsNotFound = false
	r.NotFoundCount = 0
	now := time.Now()
	r.LastCheckAt = &now
	// 清除NotFoundAt字段，设置为nil
	r.NotFoundAt = nil
}
