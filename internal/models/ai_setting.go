package models

import (
	"time"

	"gorm.io/gorm"
)

// AISetting 平台级大模型配置（单例表，取 ID=1）。
//
// 管理员在 /admin/ai 配置一个 OpenAI 兼容的 Chat Completions 服务（OpenAI、
// DeepSeek、通义、Kimi、本地 vLLM / Ollama 等都可以），所有用户的对话式助手
// 共用这一份配置。APIKey 以 AES-GCM 密文存储，任何接口都不返回明文。
type AISetting struct {
	ID      uint   `json:"id" gorm:"primaryKey"`
	Enabled bool   `json:"enabled" gorm:"default:false"`
	BaseURL string `json:"base_url" gorm:"type:varchar(500)"` // 例如 https://api.openai.com/v1
	Model   string `json:"model" gorm:"type:varchar(100)"`
	// APIKey 是加密后的密文；json:"-" 保证它不会随结构体序列化出去。
	APIKey      string  `json:"-" gorm:"type:text"`
	Temperature float64 `json:"temperature" gorm:"default:0.3"`
	MaxTokens   int     `json:"max_tokens" gorm:"default:800"`
	// SystemExtraPrompt 允许管理员追加自己的系统提示词（品牌语气、禁止项等）。
	SystemExtraPrompt string         `json:"system_extra_prompt" gorm:"type:text"`
	UpdatedBy         uint           `json:"updated_by" gorm:"default:0"`
	CreatedAt         time.Time      `json:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at"`
	DeletedAt         gorm.DeletedAt `json:"deleted_at" gorm:"index"`
}

// TableName 指定表名
func (AISetting) TableName() string {
	return "ai_settings"
}

// HasAPIKey 表示是否已经配置过 API Key（不暴露任何密钥片段）。
func (s *AISetting) HasAPIKey() bool {
	return s != nil && s.APIKey != ""
}
