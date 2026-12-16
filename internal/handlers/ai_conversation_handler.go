package handlers

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

// AIConversationHandler 暴露 AI 对话的云端持久化与长期记忆接口。
//
// 全部挂在 authenticated 组下，且只接受 JWT 会话（与 /ai/plan、/ai/execute 一致）：
// API Token 的作用域语义与「对话授权」叠加容易越权，这里同样拒绝。
type AIConversationHandler struct {
	convService *services.AIConversationService
	assistant   *services.AIAssistantService
}

func NewAIConversationHandler() *AIConversationHandler {
	return &AIConversationHandler{
		convService: services.NewAIConversationService(),
		assistant:   services.NewAIAssistantService(),
	}
}

// List 列出当前用户最近的会话；?product_id= 可按产品过滤。
func (h *AIConversationHandler) List(c *gin.Context) {
	user, err := currentJWTUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	productID := uint(0)
	if v := c.Query("product_id"); v != "" {
		productID = parseUintQuery(v)
	}
	list, err := h.convService.List(user.TenantID, user.ID, productID, 30)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"conversations": list})
}

// Create 新建空会话。
func (h *AIConversationHandler) Create(c *gin.Context) {
	user, err := currentJWTUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	var req struct {
		ProductID uint   `json:"product_id"`
		Title     string `json:"title"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		// 允许空 body：直接开新对话。
		req = struct {
			ProductID uint   `json:"product_id"`
			Title     string `json:"title"`
		}{}
	}
	conv, err := h.convService.Create(user.TenantID, user.ID, req.ProductID, req.Title)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"conversation": conv})
}

// Get 读取一个会话及其全部消息。
func (h *AIConversationHandler) Get(c *gin.Context) {
	user, err := currentJWTUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	convID := parseUintParam(c, "id")
	if convID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的对话 ID"})
		return
	}
	conv, err := h.convService.Get(user.TenantID, user.ID, convID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "对话不存在"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"conversation": conv})
}

// Delete 删除会话（软删除）。
func (h *AIConversationHandler) Delete(c *gin.Context) {
	user, err := currentJWTUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	convID := parseUintParam(c, "id")
	if convID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的对话 ID"})
		return
	}
	if err := h.convService.Delete(user.TenantID, user.ID, convID); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// ListMemories 列出当前用户的长期记忆。
func (h *AIConversationHandler) ListMemories(c *gin.Context) {
	user, err := currentJWTUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	productID := uint(0)
	if v := c.Query("product_id"); v != "" {
		productID = parseUintQuery(v)
	}
	mems := h.convService.MemoriesFor(user.TenantID, user.ID, productID, 50)
	c.JSON(http.StatusOK, gin.H{"memories": mems})
}

// CreateMemory 用户主动添加一条记忆（例如「以后播报都用活泼语气」）。
func (h *AIConversationHandler) CreateMemory(c *gin.Context) {
	user, err := currentJWTUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	var req struct {
		ProductID uint   `json:"product_id"`
		Kind      string `json:"kind"`
		Content   string `json:"content"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数格式错误"})
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "记忆内容不能为空"})
		return
	}
	kind := models.AIMemoryKind(req.Kind)
	switch kind {
	case models.AIMemoryFact, models.AIMemoryPreference, models.AIMemorySummary:
	default:
		kind = models.AIMemoryFact
	}
	mem, err := h.assistant.SaveMemoryForUser(user, req.ProductID, kind, req.Content, 0)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"memory": mem})
}

// DeleteMemory 删除一条记忆。
func (h *AIConversationHandler) DeleteMemory(c *gin.Context) {
	user, err := currentJWTUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	memID := parseUintParam(c, "id")
	if memID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的记忆 ID"})
		return
	}
	if err := h.convService.DeleteMemory(user.TenantID, user.ID, memID); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// parseUintParam 读取路径参数里的无符号整数。
func parseUintParam(c *gin.Context, name string) uint {
	v, err := strconv.ParseUint(c.Param(name), 10, 32)
	if err != nil {
		return 0
	}
	return uint(v)
}

// parseUintQuery 读取查询参数里的无符号整数。
func parseUintQuery(v string) uint {
	n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 32)
	if err != nil {
		return 0
	}
	return uint(n)
}
