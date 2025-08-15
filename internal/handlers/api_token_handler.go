package handlers

import (
	"net/http"
	"strconv"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

type ApiTokenHandler struct {
	apiTokenService *services.ApiTokenService
}

func NewApiTokenHandler() *ApiTokenHandler {
	return &ApiTokenHandler{
		apiTokenService: services.NewApiTokenService(),
	}
}

// CreateUserToken 创建用户级别的API Token
func (h *ApiTokenHandler) CreateUserToken(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	var req struct {
		Name        string                       `json:"name" binding:"required"`
		Permissions models.ApiTokenPermissions  `json:"permissions"`
		ExpiresAt   *time.Time                   `json:"expires_at,omitempty"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	token, err := h.apiTokenService.CreateUserToken(userID.(uint), req.Name, req.Permissions, req.ExpiresAt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create API token"})
		return
	}

	c.JSON(http.StatusCreated, gin.H{"token": token})
}

// CreateProductToken 创建产品级别的API Token
func (h *ApiTokenHandler) CreateProductToken(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	productIDStr := c.Param("product_id")
	productID, err := strconv.ParseUint(productIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	var req struct {
		Name        string                       `json:"name" binding:"required"`
		Permissions models.ApiTokenPermissions  `json:"permissions"`
		ExpiresAt   *time.Time                   `json:"expires_at,omitempty"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	token, err := h.apiTokenService.CreateProductToken(userID.(uint), uint(productID), req.Name, req.Permissions, req.ExpiresAt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusCreated, gin.H{"token": token})
}

// CreateMetricToken 创建指标级别的API Token
func (h *ApiTokenHandler) CreateMetricToken(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	metricIDStr := c.Param("metric_id")
	metricID, err := strconv.ParseUint(metricIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid metric ID"})
		return
	}

	var req struct {
		Name        string                       `json:"name" binding:"required"`
		Permissions models.ApiTokenPermissions  `json:"permissions"`
		ExpiresAt   *time.Time                   `json:"expires_at,omitempty"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	token, err := h.apiTokenService.CreateMetricToken(userID.(uint), uint(metricID), req.Name, req.Permissions, req.ExpiresAt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusCreated, gin.H{"token": token})
}

// GetUserTokens 获取用户的所有API Token
func (h *ApiTokenHandler) GetUserTokens(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	tokens, err := h.apiTokenService.GetUserTokens(userID.(uint))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get API tokens"})
		return
	}

	// 隐藏Token值，只返回部分信息用于显示
	for i := range tokens {
		if len(tokens[i].Token) > 8 {
			tokens[i].Token = tokens[i].Token[:8] + "..."
		}
	}

	c.JSON(http.StatusOK, gin.H{"tokens": tokens})
}

// RenewToken 重新生成API Token
func (h *ApiTokenHandler) RenewToken(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	tokenIDStr := c.Param("token_id")
	tokenID, err := strconv.ParseUint(tokenIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid token ID"})
		return
	}

	token, err := h.apiTokenService.RenewToken(uint(tokenID), userID.(uint))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to renew API token"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"token": token})
}

// DeactivateToken 停用API Token
func (h *ApiTokenHandler) DeactivateToken(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	tokenIDStr := c.Param("token_id")
	tokenID, err := strconv.ParseUint(tokenIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid token ID"})
		return
	}

	if err := h.apiTokenService.DeactivateToken(uint(tokenID), userID.(uint)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to deactivate API token"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "API token deactivated successfully"})
}

// DeleteToken 删除API Token
func (h *ApiTokenHandler) DeleteToken(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	tokenIDStr := c.Param("token_id")
	tokenID, err := strconv.ParseUint(tokenIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid token ID"})
		return
	}

	if err := h.apiTokenService.DeleteToken(uint(tokenID), userID.(uint)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete API token"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "API token deleted successfully"})
}
