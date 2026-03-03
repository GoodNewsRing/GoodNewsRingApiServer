package handlers

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/utils"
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

// GetUserSettings 获取指定产品的大屏设置（产品级共享）
// @Summary 获取产品大屏设置
// @Description 获取指定产品的大屏设置（产品成员共享）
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
	productIDStr := c.Param("id")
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

	// 获取产品级设置
	settings, err := h.service.GetUserSettings(userID.(uint), uint(productID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取设置失败: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, settings)
}

// UpdateUserSettings 更新指定产品的大屏设置（产品级共享）
// @Summary 更新产品大屏设置
// @Description 更新指定产品的大屏设置（产品成员共享）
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
	productIDStr := c.Param("id")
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

	// 更新产品级设置
	settings, err := h.service.UpdateUserSettings(userID.(uint), uint(productID), &req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新设置失败: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, settings)
}

// ResetUserSettings 重置指定产品的大屏设置为默认值（产品级共享）
// @Summary 重置产品大屏设置
// @Description 重置指定产品的大屏设置为默认值（产品成员共享）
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
	productIDStr := c.Param("id")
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
		VoiceType:           stringPtr("zh-CN-XiaoxiaoNeural"),
		VoiceSpeed:          float32Ptr(1.0),
		VoiceVolume:         float32Ptr(1.0),
		ThemeID:             stringPtr("tech-blue"),
		AutoRefresh:         boolPtr(true),
		RefreshInterval:     intPtr(30),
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

// UploadBackgroundImage 上传大屏背景图片
// @Summary 上传大屏背景图片
// @Description 上传用户在指定产品的大屏背景图片
// @Tags 产品大屏设置
// @Accept multipart/form-data
// @Produce json
// @Param product_id path int true "产品ID"
// @Param image formData file true "背景图片文件"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Router /api/products/{product_id}/dashboard/background-image [post]
func (h *ProductDashboardUserSettingsHandler) UploadBackgroundImage(c *gin.Context) {
	// 获取当前用户ID
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	// 获取产品ID
	productIDStr := c.Param("id")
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

	// 获取上传的文件
	file, err := c.FormFile("image")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择要上传的图片"})
		return
	}

	// 验证图片
	validationResult := utils.ValidateImageFile(file)
	if !validationResult.Valid {
		c.JSON(http.StatusBadRequest, gin.H{"error": validationResult.Error})
		return
	}

	// 创建上传目录
	uploadDir := "uploads/dashboard-backgrounds"
	if err := os.MkdirAll(uploadDir, 0755); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "创建上传目录失败"})
		return
	}

	// 生成文件名
	ext := utils.GetImageExtension(validationResult.MimeType)
	filename := fmt.Sprintf("%d_%d_%d%s", productID, userID.(uint), time.Now().UnixNano(), ext)
	filePath := filepath.Join(uploadDir, filename)

	// 打开上传的文件
	src, err := file.Open()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "无法读取上传文件"})
		return
	}
	defer src.Close()

	// 创建目标文件
	dst, err := os.Create(filePath)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "无法创建文件"})
		return
	}
	defer dst.Close()

	// 复制文件内容
	if _, err := io.Copy(dst, src); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存文件失败"})
		return
	}

	// 生成访问URL
	imageURL := "/" + filePath

	// 更新用户设置中的背景图片URL
	req := &models.ProductDashboardUserSettingsRequest{
		BackgroundImageURL:     &imageURL,
		BackgroundImageEnabled: boolPtr(true),
	}

	settings, err := h.service.UpdateUserSettings(userID.(uint), uint(productID), req)
	if err != nil {
		// 如果更新失败，删除已上传的文件
		os.Remove(filePath)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新设置失败: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"url":      imageURL,
		"settings": settings,
	})
}

// DeleteBackgroundImage 删除大屏背景图片
// @Summary 删除大屏背景图片
// @Description 删除用户在指定产品的大屏背景图片
// @Tags 产品大屏设置
// @Accept json
// @Produce json
// @Param product_id path int true "产品ID"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Router /api/products/{product_id}/dashboard/background-image [delete]
func (h *ProductDashboardUserSettingsHandler) DeleteBackgroundImage(c *gin.Context) {
	// 获取当前用户ID
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	// 获取产品ID
	productIDStr := c.Param("id")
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

	// 获取当前设置
	currentSettings, err := h.service.GetUserSettings(userID.(uint), uint(productID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取设置失败: " + err.Error()})
		return
	}

	// 如果有本地文件，删除它
	if currentSettings.BackgroundImageURL != "" {
		// 检查是否是本地文件
		if filepath.HasPrefix(currentSettings.BackgroundImageURL, "/uploads/") {
			localPath := currentSettings.BackgroundImageURL[1:] // 移除开头的 /
			os.Remove(localPath)                                // 忽略删除错误
		}
	}

	// 清空背景图片设置
	emptyURL := ""
	req := &models.ProductDashboardUserSettingsRequest{
		BackgroundImageURL:     &emptyURL,
		BackgroundImageEnabled: boolPtr(false),
	}

	settings, err := h.service.UpdateUserSettings(userID.(uint), uint(productID), req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新设置失败: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":  "背景图片已删除",
		"settings": settings,
	})
}
