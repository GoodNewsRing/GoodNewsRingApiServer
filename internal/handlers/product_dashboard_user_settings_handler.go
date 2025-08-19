package handlers

import (
	"net/http"
	"strconv"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

type ProductDashboardUserSettingsHandler struct {
	service *services.ProductDashboardUserSettingsService
}

func NewProductDashboardUserSettingsHandler() *ProductDashboardUserSettingsHandler {
	return &ProductDashboardUserSettingsHandler{
		service: services.NewProductDashboardUserSettingsService(),
	}
}

// GetUserSettings 获取用户在指定产品的大屏设置
// @Summary 获取用户大屏设置
// @Description 获取用户在指定产品的大屏设置
// @Tags 产品大屏设置
// @Accept json
// @Produce json
// @Param product_id path int true "产品ID"
// @Success 200 {object} models.ProductDashboardUserSettingsResponse
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Router /api/products/{product_id}/dashboard/settings [get]
func (h *ProductDashboardUserSettingsHandler) GetUserSettings(c *gin.Context) {
	// 获取当前用户ID
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	// 获取产品ID
	productIDStr := c.Param("product_id")
	productID, err := strconv.ParseUint(productIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的产品ID"})
		return
	}

	// 验证用户权限
	if err := h.service.ValidateProductAccess(userID.(uint), uint(productID)); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}

	// 获取用户设置
	settings, err := h.service.GetUserSettings(userID.(uint), uint(productID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取设置失败: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, settings)
}

// UpdateUserSettings 更新用户在指定产品的大屏设置
// @Summary 更新用户大屏设置
// @Description 更新用户在指定产品的大屏设置
// @Tags 产品大屏设置
// @Accept json
// @Produce json
// @Param product_id path int true "产品ID"
// @Param settings body models.ProductDashboardUserSettingsRequest true "设置信息"
// @Success 200 {object} models.ProductDashboardUserSettingsResponse
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Router /api/products/{product_id}/dashboard/settings [put]
func (h *ProductDashboardUserSettingsHandler) UpdateUserSettings(c *gin.Context) {
	// 获取当前用户ID
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	// 获取产品ID
	productIDStr := c.Param("product_id")
	productID, err := strconv.ParseUint(productIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的产品ID"})
		return
	}

	// 验证用户权限
	if err := h.service.ValidateProductAccess(userID.(uint), uint(productID)); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}

	// 解析请求体
	var req models.ProductDashboardUserSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}

	// 更新用户设置
	settings, err := h.service.UpdateUserSettings(userID.(uint), uint(productID), &req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新设置失败: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, settings)
}

// ResetUserSettings 重置用户在指定产品的大屏设置为默认值
// @Summary 重置用户大屏设置
// @Description 重置用户在指定产品的大屏设置为默认值
// @Tags 产品大屏设置
// @Accept json
// @Produce json
// @Param product_id path int true "产品ID"
// @Success 200 {object} models.ProductDashboardUserSettingsResponse
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Router /api/products/{product_id}/dashboard/settings/reset [post]
func (h *ProductDashboardUserSettingsHandler) ResetUserSettings(c *gin.Context) {
	// 获取当前用户ID
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	// 获取产品ID
	productIDStr := c.Param("product_id")
	productID, err := strconv.ParseUint(productIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的产品ID"})
		return
	}

	// 验证用户权限
	if err := h.service.ValidateProductAccess(userID.(uint), uint(productID)); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}

	// 重置为默认设置
	defaultReq := &models.ProductDashboardUserSettingsRequest{
		VoiceEnabled:        boolPtr(true),
		VoiceType:          stringPtr("zh-CN-XiaoxiaoNeural"),
		VoiceSpeed:         float32Ptr(1.0),
		VoiceVolume:        float32Ptr(1.0),
		ThemeID:            stringPtr("tech-blue"),
		AutoRefresh:        boolPtr(true),
		RefreshInterval:    intPtr(30),
		NotificationEnabled: boolPtr(true),
	}

	settings, err := h.service.UpdateUserSettings(userID.(uint), uint(productID), defaultReq)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "重置设置失败: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, settings)
}

// 辅助函数
func boolPtr(b bool) *bool {
	return &b
}

func stringPtr(s string) *string {
	return &s
}

func float32Ptr(f float32) *float32 {
	return &f
}

func intPtr(i int) *int {
	return &i
}
