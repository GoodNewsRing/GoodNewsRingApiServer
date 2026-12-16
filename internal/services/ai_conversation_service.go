package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// AIConversationService 负责 AI 对话的云端持久化与长期记忆。
//
// 隔离原则与 AI 写链一致：所有查询都带 tenant_id + user_id，
// 任何人拿到别人的 conversation_id 也读不到（找不到即 404，不泄露是否存在）。
type AIConversationService struct{}

func NewAIConversationService() *AIConversationService {
	return &AIConversationService{}
}

// conversationScope 是归属过滤条件：租户 + 用户。
func conversationScope(q *gorm.DB, tenantID, userID uint) *gorm.DB {
	return q.Where("tenant_id = ? AND user_id = ?", tenantID, userID)
}

// Create 新建一个会话。productID 可为 0（产品详情页之外的浮窗）。
func (s *AIConversationService) Create(tenantID, userID, productID uint, title string) (*models.AIConversation, error) {
	conv := &models.AIConversation{
		TenantID:      tenantID,
		UserID:        userID,
		ProductID:     productID,
		Title:         strings.TrimSpace(title),
		LastMessageAt: time.Now(),
	}
	if conv.Title == "" {
		conv.Title = "新对话"
	}
	if err := database.DB.Create(conv).Error; err != nil {
		return nil, fmt.Errorf("创建对话失败: %v", err)
	}
	return conv, nil
}

// Get 读取会话（带归属校验），并预加载全部消息。
func (s *AIConversationService) Get(tenantID, userID, convID uint) (*models.AIConversation, error) {
	var conv models.AIConversation
	err := conversationScope(database.DB, tenantID, userID).
		Preload("Messages", func(db *gorm.DB) *gorm.DB {
			return db.Order("created_at ASC, id ASC")
		}).
		First(&conv, convID).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("对话不存在")
		}
		return nil, err
	}
	return &conv, nil
}

// List 列出当前用户最近的会话，可按产品过滤。
func (s *AIConversationService) List(tenantID, userID, productID uint, limit int) ([]models.AIConversation, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	q := conversationScope(database.DB, tenantID, userID)
	if productID != 0 {
		// 产品页只要该产品的对话；0 表示只要全局对话。
		q = q.Where("product_id = ?", productID)
	}
	var list []models.AIConversation
	if err := q.Order("last_message_at DESC").Limit(limit).
		Select("id, tenant_id, user_id, product_id, title, summary, last_message_at, created_at, updated_at").
		Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// Delete 软删除会话（记忆保留，可继续被其他对话使用）。
func (s *AIConversationService) Delete(tenantID, userID, convID uint) error {
	res := conversationScope(database.DB.Model(&models.AIConversation{}), tenantID, userID).
		Where("id = ?", convID).Delete(&models.AIConversation{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errors.New("对话不存在")
	}
	return nil
}

// AppendUserMessage 记录一条用户消息，并更新会话时间与标题（首条消息做标题）。
func (s *AIConversationService) AppendUserMessage(tenantID, userID, convID uint, content string) error {
	conv, err := s.Get(tenantID, userID, convID)
	if err != nil {
		return err
	}
	msg := &models.AIMessage{
		ConversationID: conv.ID,
		Role:           models.AIRoleUser,
		Content:        content,
	}
	if err := database.DB.Create(msg).Error; err != nil {
		return err
	}
	updates := map[string]interface{}{"last_message_at": time.Now()}
	// 会话还没有助手回复、且标题是默认值时，用首条用户消息做标题。
	var cnt int64
	database.DB.Model(&models.AIMessage{}).Where("conversation_id = ?", conv.ID).Count(&cnt)
	if cnt == 1 && (conv.Title == "" || conv.Title == "新对话") {
		updates["title"] = truncateRunes(strings.TrimSpace(content), 40)
	}
	return database.DB.Model(&models.AIConversation{}).Where("id = ?", conv.ID).Updates(updates).Error
}

// AppendAssistantMessage 记录助手回复（含待执行动作与警告）。
func (s *AIConversationService) AppendAssistantMessage(tenantID, userID, convID uint, content string, actions []AIAction, warnings []string) (*models.AIMessage, error) {
	if _, err := s.Get(tenantID, userID, convID); err != nil {
		return nil, err
	}
	actionsJSON := "[]"
	if len(actions) > 0 {
		b, _ := json.Marshal(actions)
		actionsJSON = string(b)
	}
	warningsJSON := "[]"
	if len(warnings) > 0 {
		b, _ := json.Marshal(warnings)
		warningsJSON = string(b)
	}
	msg := &models.AIMessage{
		ConversationID: convID,
		Role:           models.AIRoleAssistant,
		Content:        content,
		Actions:        actionsJSON,
		Warnings:       warningsJSON,
	}
	if err := database.DB.Create(msg).Error; err != nil {
		return nil, err
	}
	database.DB.Model(&models.AIConversation{}).Where("id = ?", convID).
		Update("last_message_at", time.Now())
	return msg, nil
}

// AttachExecution 把执行结果写回指定助手消息（用户点「授权并执行」之后）。
func (s *AIConversationService) AttachExecution(tenantID, userID, convID, messageID uint, result *AIExecuteResult) error {
	if _, err := s.Get(tenantID, userID, convID); err != nil {
		return err
	}
	b, _ := json.Marshal(result)
	res := database.DB.Model(&models.AIMessage{}).
		Where("id = ? AND conversation_id = ?", messageID, convID).
		Update("executed", string(b))
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errors.New("消息不存在")
	}
	return nil
}

// HistoryForModel 返回喂给模型的最近若干轮（纯 user/assistant 文本）。
// 超过 keep 轮时，更早的部分只通过 Summary 注入，避免上下文无限增长。
func (s *AIConversationService) HistoryForModel(conv *models.AIConversation, keep int) []AIChatMessage {
	if conv == nil || len(conv.Messages) == 0 {
		return nil
	}
	if keep <= 0 {
		keep = 12
	}
	msgs := conv.Messages
	if len(msgs) > keep {
		msgs = msgs[len(msgs)-keep:]
	}
	out := make([]AIChatMessage, 0, len(msgs))
	for _, m := range msgs {
		content := strings.TrimSpace(m.Content)
		if content == "" {
			continue
		}
		out = append(out, AIChatMessage{Role: string(m.Role), Content: content})
	}
	return out
}

// ---- 长期记忆 ----

// MemoriesFor 取当前用户在某产品下的记忆（含全局记忆 productID=0）。
func (s *AIConversationService) MemoriesFor(tenantID, userID, productID uint, limit int) []models.AIMemory {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	q := database.DB.Where("tenant_id = ? AND user_id = ?", tenantID, userID)
	if productID != 0 {
		q = q.Where("product_id IN (0, ?)", productID)
	} else {
		q = q.Where("product_id = 0")
	}
	var list []models.AIMemory
	q.Order("updated_at DESC").Limit(limit).Find(&list)
	return list
}

// SaveMemory 新增一条记忆（去重：同用户同产品同内容不重复写）。
func (s *AIConversationService) SaveMemory(mem *models.AIMemory) error {
	mem.Content = strings.TrimSpace(mem.Content)
	if mem.Content == "" {
		return errors.New("记忆内容不能为空")
	}
	if mem.Kind == "" {
		mem.Kind = models.AIMemoryFact
	}
	var existing int64
	database.DB.Model(&models.AIMemory{}).
		Where("tenant_id = ? AND user_id = ? AND product_id = ? AND content = ?",
			mem.TenantID, mem.UserID, mem.ProductID, mem.Content).Count(&existing)
	if existing > 0 {
		return nil
	}
	return database.DB.Create(mem).Error
}

// DeleteMemory 删除记忆（带归属校验）。
func (s *AIConversationService) DeleteMemory(tenantID, userID, memID uint) error {
	res := database.DB.Where("tenant_id = ? AND user_id = ?", tenantID, userID).
		Delete(&models.AIMemory{}, memID)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errors.New("记忆不存在")
	}
	return res.Error
}

// memoryPromptLines 把记忆拼成可注入系统提示的文本。
func memoryPromptLines(mems []models.AIMemory) string {
	if len(mems) == 0 {
		return ""
	}
	var b strings.Builder
	for _, m := range mems {
		kind := "事实"
		switch m.Kind {
		case models.AIMemoryPreference:
			kind = "偏好"
		case models.AIMemorySummary:
			kind = "历史摘要"
		}
		b.WriteString("- [" + kind + "] " + m.Content + "\n")
	}
	return b.String()
}
