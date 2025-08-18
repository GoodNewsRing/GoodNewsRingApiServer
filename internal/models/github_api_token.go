package models

import (
	"time"

	"gorm.io/gorm"
)

// GitHubApiToken GitHub API Token模型
type GitHubApiToken struct {
	ID          uint           `json:"id" gorm:"primaryKey"`
	UserID      uint           `json:"user_id" gorm:"not null;index"`                    // 所属用户ID
	Name        string         `json:"name" gorm:"type:varchar(255);not null"`          // Token名称/描述
	Token       string         `json:"token" gorm:"type:varchar(255);not null"`         // GitHub API Token（加密存储）
	IsActive    bool           `json:"is_active" gorm:"default:true"`                   // 是否启用
	LastUsedAt  *time.Time     `json:"last_used_at,omitempty" gorm:"default:null"`      // 最后使用时间
	LastTestAt  *time.Time     `json:"last_test_at,omitempty" gorm:"default:null"`      // 最后测试时间
	TestStatus  string         `json:"test_status" gorm:"type:varchar(50);default:''"`  // 测试状态：success, failed, pending, never
	TestMessage string         `json:"test_message" gorm:"type:text"`                   // 测试结果消息
	RateLimit   int            `json:"rate_limit" gorm:"default:0"`                     // API速率限制
	RateUsed    int            `json:"rate_used" gorm:"default:0"`                      // 已使用的API次数
	RateReset   *time.Time     `json:"rate_reset,omitempty" gorm:"default:null"`        // 速率限制重置时间
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	User User `json:"user" gorm:"foreignKey:UserID"`
}

// GitHubApiTokenUsageLog GitHub API Token使用日志
type GitHubApiTokenUsageLog struct {
	ID         uint      `json:"id" gorm:"primaryKey"`
	TokenID    uint      `json:"token_id" gorm:"not null;index"`                  // Token ID
	UserID     uint      `json:"user_id" gorm:"not null;index"`                   // 使用者ID
	Action     string    `json:"action" gorm:"type:varchar(100);not null"`        // 操作类型：fetch_repo, test_token等
	RepoURL    string    `json:"repo_url" gorm:"type:varchar(500)"`               // 相关仓库URL
	Success    bool      `json:"success" gorm:"default:false"`                    // 是否成功
	ErrorMsg   string    `json:"error_msg" gorm:"type:text"`                      // 错误消息
	RateLimit  int       `json:"rate_limit" gorm:"default:0"`                     // 当时的速率限制
	RateUsed   int       `json:"rate_used" gorm:"default:0"`                      // 当时已使用次数
	ResponseMs int       `json:"response_ms" gorm:"default:0"`                    // 响应时间（毫秒）
	CreatedAt  time.Time `json:"created_at"`

	// 关联关系
	Token GitHubApiToken `json:"token" gorm:"foreignKey:TokenID"`
	User  User           `json:"user" gorm:"foreignKey:UserID"`
}

// TableName 指定表名
func (GitHubApiToken) TableName() string {
	return "github_api_tokens"
}

func (GitHubApiTokenUsageLog) TableName() string {
	return "github_api_token_usage_logs"
}

// IsValid 检查Token是否有效（启用且测试通过）
func (t *GitHubApiToken) IsValid() bool {
	return t.IsActive && t.TestStatus == "success"
}

// IsRateLimited 检查是否达到速率限制
func (t *GitHubApiToken) IsRateLimited() bool {
	if t.RateLimit == 0 {
		return false
	}
	if t.RateReset != nil && time.Now().After(*t.RateReset) {
		return false
	}
	return t.RateUsed >= t.RateLimit
}

// UpdateRateLimit 更新速率限制信息
func (t *GitHubApiToken) UpdateRateLimit(limit, used int, reset *time.Time) {
	t.RateLimit = limit
	t.RateUsed = used
	t.RateReset = reset
}

// UpdateTestResult 更新测试结果
func (t *GitHubApiToken) UpdateTestResult(status, message string) {
	now := time.Now()
	t.LastTestAt = &now
	t.TestStatus = status
	t.TestMessage = message
}

// MarkUsed 标记Token被使用
func (t *GitHubApiToken) MarkUsed() {
	now := time.Now()
	t.LastUsedAt = &now
}
