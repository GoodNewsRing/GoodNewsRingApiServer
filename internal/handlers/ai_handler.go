package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

// AIHandler 暴露 AI 助手配置（管理员）与对话能力（登录用户）。
type AIHandler struct {
	aiSetting *services.AISettingService
	assistant *services.AIAssistantService
}

func NewAIHandler() *AIHandler {
	return &AIHandler{
		aiSetting: services.NewAISettingService(),
		assistant: services.NewAIAssistantService(),
	}
}

// GetPublicStatus 告知前端是否展示「AI 助手」入口。公开访问。
// 只返回启用状态与模型名，不暴露 Base URL / 提示词 / 密钥。
// tools 只列可执行（写）工具：只读数据是后端注入的，列出来会让前端引导误以为
// 用户可以「让 AI 去查询」。
func (h *AIHandler) GetPublicStatus(c *gin.Context) {
	enabled, model := h.aiSetting.PublicInfo()
	c.JSON(http.StatusOK, gin.H{
		"enabled": enabled,
		"model":   model,
		"tools":   services.WritableTools(),
	})
}

// AdminGetSetting 管理员读取当前的 AI 配置（密钥永远不回显）。
func (h *AIHandler) AdminGetSetting(c *gin.Context) {
	setting, err := h.aiSetting.GetSetting()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	var updatedBy *models.User
	if setting.UpdatedBy != 0 {
		var user models.User
		if err := database.DB.Select("id", "username").First(&user, setting.UpdatedBy).Error; err == nil {
			updatedBy = &user
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"setting": gin.H{
			"enabled":             setting.Enabled,
			"base_url":            setting.BaseURL,
			"model":               setting.Model,
			"temperature":         setting.Temperature,
			"max_tokens":          setting.MaxTokens,
			"system_extra_prompt": setting.SystemExtraPrompt,
			// 只提示「是否已配置」，不返回任何密钥片段或长度。
			"api_key_configured": setting.HasAPIKey(),
			"updated_by":         updatedBy,
			"updated_at":         setting.UpdatedAt,
		},
	})
}

// AdminUpdateSetting 管理员保存 AI 配置。
func (h *AIHandler) AdminUpdateSetting(c *gin.Context) {
	userID, _ := c.Get("user_id")
	var req services.AISettingUpdate
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数格式错误: " + err.Error()})
		return
	}
	var uid uint
	if v, ok := userID.(uint); ok {
		uid = v
	}
	setting, err := h.aiSetting.UpdateSetting(req, uid)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"setting": gin.H{
			"enabled":             setting.Enabled,
			"base_url":            setting.BaseURL,
			"model":               setting.Model,
			"temperature":         setting.Temperature,
			"max_tokens":          setting.MaxTokens,
			"system_extra_prompt": setting.SystemExtraPrompt,
			"api_key_configured":  setting.HasAPIKey(),
		},
	})
}

// AdminTestSetting 用一条极短的请求验证连通性（不会写库、不回显密钥）。
func (h *AIHandler) AdminTestSetting(c *gin.Context) {
	reply, err := h.aiSetting.TestConnection()
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"ok": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "message": "连接成功", "model_reply": reply})
}

// Plan 对话规划：模型输出说明 + 待授权动作。写操作不落库。
func (h *AIHandler) Plan(c *gin.Context) {
	user, err := currentJWTUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	var req services.AIPlanRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数格式错误"})
		return
	}
	if strings.TrimSpace(req.Message) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "消息不能为空"})
		return
	}
	plan, err := h.assistant.Plan(user, rawUserToken(c), req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, plan)
}

// Execute 用户授权后执行规划里的动作。
func (h *AIHandler) Execute(c *gin.Context) {
	user, err := currentJWTUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	var req struct {
		Actions        []services.AIAction `json:"actions"`
		ConversationID uint                 `json:"conversation_id"`
		MessageID      uint                 `json:"message_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数格式错误"})
		return
	}
	result := h.assistant.ExecuteInConversation(
		user, rawUserToken(c), req.ConversationID, req.MessageID, req.Actions,
	)
	c.JSON(http.StatusOK, result)
}

// rawUserToken 取本次请求的原始 Bearer 凭证。AI 助手用它以「用户本人身份」
// 回调 /api，权限由 API 中间件裁决；取不到时返回空串，Execute 会拒绝所有写操作。
func rawUserToken(c *gin.Context) string {
	if v, ok := c.Get("raw_token"); ok {
		raw, _ := v.(string)
		return raw
	}
	return ""
}

// currentJWTUser 只接受交互式登录用户（JWT）。AI 助手会代表用户写配置，
// 不开放给 API Token：token 的作用域语义与「对话授权」叠在一起容易越权。
func currentJWTUser(c *gin.Context) (models.User, error) {
	authType, _ := c.Get("auth_type")
	if authType != "jwt" {
		return models.User{}, errors.New("该功能需要登录用户会话")
	}
	userVal, ok := c.Get("user")
	if !ok {
		return models.User{}, errors.New("用户未登录")
	}
	user, ok := userVal.(models.User)
	if !ok {
		return models.User{}, errors.New("用户信息格式错误")
	}
	return user, nil
}

// AdminGetUsage 返回近 N 天的 AI 调用用量摘要（管理员看板）。
//
// 只统计「次数/token/失败率/延迟」，不返回 prompt 或 response 正文：
// 那些内容里有用户的产品信息与对话记录。
func (h *AIHandler) AdminGetUsage(c *gin.Context) {
	days := 7
	if v := c.Query("days"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 90 {
			days = n
		}
	}
	summary, err := services.AIUsageSummary(days)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取 AI 用量失败"})
		return
	}
	c.JSON(http.StatusOK, summary)
}
