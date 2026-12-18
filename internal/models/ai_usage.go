package models

import (
	"time"

	"gorm.io/gorm"
)

// AIUsageKind 区分一次模型调用的用途。
//
// 三种用途的成本与频率差异很大：plan 是用户可感知的交互、summary 只在长对话里
// 偶发、memory 是后台增强。混在一起统计，就看不出「钱花在哪」。
type AIUsageKind string

const (
	AIUsagePlan    AIUsageKind = "plan"    // 生成计划（用户交互）
	AIUsageSummary AIUsageKind = "summary" // 会话摘要折叠
	AIUsageMemory  AIUsageKind = "memory"  // 长期记忆提炼
	AIUsageTest    AIUsageKind = "test"    // 管理员连接测试
)

// AIUsageLog 记录每一次大模型调用（一行一次），用于配额策略与成本核算。
//
// 为什么落在数据库而不是日志：管理台要按「今日调用 / 失败率 / token 估算成本」
// 聚合，日志文件做不到这个查询；而调用频率远低于指标上报，量级不成问题。
// 不存 prompt / response 正文：那里面可能有用户的产品信息与对话内容。
type AIUsageLog struct {
	ID     uint        `json:"id" gorm:"primaryKey"`
	Kind   AIUsageKind `json:"kind" gorm:"type:varchar(20);not null;index"`
	UserID uint        `json:"user_id" gorm:"not null;default:0;index"`
	// ConversationID 为 0 表示不挂在具体会话上（例如连接测试）。
	ConversationID uint   `json:"conversation_id" gorm:"not null;default:0;index"`
	Model          string `json:"model" gorm:"type:varchar(100)"`
	// Attempts 是本次调用总共尝试了几次：1 表示一次成功，>1 表示经历过重试。
	Attempts       int     `json:"attempts" gorm:"default:1"`
	PromptTokens   int     `json:"prompt_tokens" gorm:"default:0"`
	CompletionTokens int    `json:"completion_tokens" gorm:"default:0"`
	TotalTokens    int     `json:"total_tokens" gorm:"default:0"`
	LatencyMs      int64   `json:"latency_ms" gorm:"default:0"`
	OK             bool    `json:"ok" gorm:"default:false;index"`
	// ErrorMessage 只存服务端返回的错误摘要（不含密钥），用于排查。
	ErrorMessage string         `json:"error_message" gorm:"type:text"`
	CreatedAt    time.Time      `json:"created_at" gorm:"index"`
	DeletedAt    gorm.DeletedAt `json:"deleted_at" gorm:"index"`
}

func (AIUsageLog) TableName() string { return "ai_usage_logs" }
