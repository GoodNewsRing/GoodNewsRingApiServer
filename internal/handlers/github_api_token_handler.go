package handlers

import (
	"net/http"
	"strconv"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

// GitHubApiTokenHandler GitHub API Token处理器
type GitHubApiTokenHandler struct {
	tokenService *services.GitHubApiTokenService
}

// NewGitHubApiTokenHandler 创建新的GitHub API Token处理器
func NewGitHubApiTokenHandler() *GitHubApiTokenHandler {
	return &GitHubApiTokenHandler{
		tokenService: services.NewGitHubApiTokenService(),
	}
}

// CreateToken 创建新的GitHub API Token
func (h *GitHubApiTokenHandler) CreateToken(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	var req struct {
		Name  string `json:"name" binding:"required"`
		Token string `json:"token" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	token, err := h.tokenService.CreateToken(userID.(uint), req.Name, req.Token)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"message": "GitHub API Token创建成功",
		"token":   token,
	})
}

// GetTokens 获取用户的所有GitHub API Token
func (h *GitHubApiTokenHandler) GetTokens(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	tokens, err := h.tokenService.GetUserTokens(userID.(uint))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"tokens": tokens,
	})
}

// UpdateToken 更新GitHub API Token
func (h *GitHubApiTokenHandler) UpdateToken(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	tokenIDStr := c.Param("id")
	tokenID, err := strconv.ParseUint(tokenIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的Token ID"})
		return
	}

	var req struct {
		Name     string `json:"name" binding:"required"`
		IsActive bool   `json:"is_active"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	err = h.tokenService.UpdateToken(uint(tokenID), userID.(uint), req.Name, req.IsActive)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "Token更新成功",
	})
}

// DeleteToken 删除GitHub API Token
func (h *GitHubApiTokenHandler) DeleteToken(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	tokenIDStr := c.Param("id")
	tokenID, err := strconv.ParseUint(tokenIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的Token ID"})
		return
	}

	err = h.tokenService.DeleteToken(uint(tokenID), userID.(uint))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "Token删除成功",
	})
}

// TestToken 测试GitHub API Token有效性
func (h *GitHubApiTokenHandler) TestToken(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	tokenIDStr := c.Param("id")
	tokenID, err := strconv.ParseUint(tokenIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的Token ID"})
		return
	}

	token, err := h.tokenService.TestToken(uint(tokenID), userID.(uint))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": err.Error(),
			"token": token,
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "Token测试成功",
		"token":   token,
	})
}

// GetTokenUsageLogs 获取Token使用日志
func (h *GitHubApiTokenHandler) GetTokenUsageLogs(c *gin.Context) {
	_, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	tokenIDStr := c.Param("id")
	_, err := strconv.ParseUint(tokenIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的Token ID"})
		return
	}

	// 获取分页参数
	pageStr := c.DefaultQuery("page", "1")
	limitStr := c.DefaultQuery("limit", "20")

	page, err := strconv.Atoi(pageStr)
	if err != nil || page < 1 {
		page = 1
	}

	limit, err := strconv.Atoi(limitStr)
	if err != nil || limit < 1 || limit > 100 {
		limit = 20
	}

	_ = (page - 1) * limit // offset暂时不使用

	// TODO: 实现获取使用日志的逻辑
	// 这里需要在service中添加相应的方法

	c.JSON(http.StatusOK, gin.H{
		"logs":  []interface{}{},
		"page":  page,
		"limit": limit,
		"total": 0,
	})
}

// GetActiveTokens 获取用户的有效Token列表（不包含Token内容）
func (h *GitHubApiTokenHandler) GetActiveTokens(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	tokens, err := h.tokenService.GetActiveTokensForUser(userID.(uint))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 移除Token内容，只返回基本信息
	for i := range tokens {
		tokens[i].Token = ""
	}

	c.JSON(http.StatusOK, gin.H{
		"tokens": tokens,
		"count":  len(tokens),
	})
}
