package models

import (
	"time"

	"gorm.io/gorm"
)

// AIConversation 是一次 AI 助手对话会话，持久化在云端数据库。
//
// 为什么要落库而不是只放前端内存：
//   - 换设备/刷新/关标签页都能续上，不丢上下文；
//   - 服务端可以按用户与租户隔离历史（别人看不到、AI 也读不到）；
//   - 记忆（AIMemory）需要挂在一个稳定的会话主体上。
//
// 归属：TenantID + UserID。查询一律带这两个条件，避免 IDOR。
type AIConversation struct {
	ID       uint `json:"id" gorm:"primaryKey"`
	TenantID uint `json:"tenant_id" gorm:"not null;default:0;index"`
	UserID   uint `json:"user_id" gorm:"not null;index"`
	// ProductID 非 0 表示这条对话绑定在某个产品详情里打开的浮窗。
	ProductID uint   `json:"product_id" gorm:"not null;default:0;index"`
	Title     string `json:"title" gorm:"type:varchar(200)"`
	// Summary 是滚动摘要：会话变长后，较早的轮次被压成一段摘要，节省 token。
	Summary string `json:"summary" gorm:"type:text"`
	// LastMessageAt 用于列表排序与「最近会话」。
	LastMessageAt time.Time      `json:"last_message_at" gorm:"index"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
	DeletedAt     gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	Messages []AIMessage `json:"messages,omitempty" gorm:"foreignKey:ConversationID"`
}

// TableName 固定表名，便于迁移与运维。
func (AIConversation) TableName() string { return "ai_conversations" }

// AIMessageRole 是消息角色。
type AIMessageRole string

const (
	AIRoleUser      AIMessageRole = "user"
	AIRoleAssistant AIMessageRole = "assistant"
)

// AIMessage 是一条对话消息。
//
// Actions 保存模型给出的待执行动作 JSON：用户授权后前端回传，服务端逐条重校验，
// 所以历史里留着它即可复现「当时模型建议了什么」。
type AIMessage struct {
	ID             uint          `json:"id" gorm:"primaryKey"`
	ConversationID uint          `json:"conversation_id" gorm:"not null;index"`
	Role           AIMessageRole `json:"role" gorm:"type:varchar(20);not null"`
	Content        string        `json:"content" gorm:"type:text"`
	// Actions 是 JSON 数组（待执行动作）；普通用户消息为空。
	Actions string `json:"actions" gorm:"type:text"`
	// Executed 是执行结果 JSON（授权后写入）；未执行为空。
	Executed string `json:"executed" gorm:"type:text"`
	// Warnings 是规划阶段被剔除动作的说明（JSON 数组）。
	Warnings  string         `json:"warnings" gorm:"type:text"`
	CreatedAt time.Time      `json:"created_at" gorm:"index"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`
}

func (AIMessage) TableName() string { return "ai_messages" }

// AIMemoryKind 区分记忆类型。
type AIMemoryKind string

const (
	// AIMemoryFact 用户明确表达的稳定事实（例如「我们的主仓库是 xxx」）。
	AIMemoryFact AIMemoryKind = "fact"
	// AIMemoryPreference 偏好（例如「播报用中文，语气活泼」）。
	AIMemoryPreference AIMemoryKind = "preference"
	// AIMemorySummary 会话滚动摘要（由服务端压缩生成）。
	AIMemorySummary AIMemoryKind = "summary"
)

// AIMemory 是跨会话长期记忆。
//
// 与 AIMessage 的区别：消息是「某一次对话说过什么」，记忆是「关于这个用户/产品
// 长期成立的事实」。记忆在每次规划时被检索注入系统提示，让 Agent「记得」用户。
//
// 只存事实文本，不存任何凭据；写入必须来自用户本人或明确的摘要压缩。
type AIMemory struct {
	ID       uint          `json:"id" gorm:"primaryKey"`
	TenantID uint          `json:"tenant_id" gorm:"not null;default:0;index"`
	UserID   uint          `json:"user_id" gorm:"not null;index"`
	ProductID uint         `json:"product_id" gorm:"not null;default:0;index"`
	Kind     AIMemoryKind `json:"kind" gorm:"type:varchar(20);not null;index"`
	Content  string        `json:"content" gorm:"type:text"`
	// SourceConversationID 记录这条记忆从哪次对话提炼出来，便于追溯与清理。
	SourceConversationID uint           `json:"source_conversation_id" gorm:"default:0"`
	CreatedAt            time.Time      `json:"created_at"`
	UpdatedAt            time.Time      `json:"updated_at"`
	DeletedAt            gorm.DeletedAt `json:"deleted_at" gorm:"index"`
}

func (AIMemory) TableName() string { return "ai_memories" }
