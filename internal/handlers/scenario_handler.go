package handlers

import (
	"net/http"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

// ScenarioHandler 暴露预设接入场景：列表 + 一键应用。
type ScenarioHandler struct {
	scenarioService *services.ScenarioService
}

func NewScenarioHandler() *ScenarioHandler {
	return &ScenarioHandler{scenarioService: services.NewScenarioService()}
}

// ListScenarios 返回全部预设场景定义（含字段与步骤），供引导页渲染。
func (h *ScenarioHandler) ListScenarios(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"scenarios": h.scenarioService.ListScenarios()})
}

// GetScenario 返回单个场景定义。
func (h *ScenarioHandler) GetScenario(c *gin.Context) {
	def, ok := services.ScenarioByKey(c.Param("key"))
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "场景不存在"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"scenario": def})
}

// ApplyScenario 按场景一键创建产品/指标/提醒/通知。
func (h *ScenarioHandler) ApplyScenario(c *gin.Context) {
	user, ok := c.Get("user")
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}
	u, ok := user.(models.User)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "用户信息格式错误"})
		return
	}

	// 只允许交互式登录用户与用户级 API Token；产品/指标级 token 不能新建产品。
	// token_type 只在 API Token 认证时写入，JWT 会话下该键不存在，不能据此误判。
	if authType, _ := c.Get("auth_type"); authType == "api_token" {
		if tokenType, _ := c.Get("token_type"); tokenType != string(models.ApiTokenTypeUser) {
			c.JSON(http.StatusForbidden, gin.H{"error": "该操作需要用户级凭证"})
			return
		}
	}

	var req services.ScenarioApplyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数格式错误: " + err.Error()})
		return
	}

	result, err := h.scenarioService.ApplyScenario(u.ID, u.TenantID, c.Param("key"), req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"result": result})
}
