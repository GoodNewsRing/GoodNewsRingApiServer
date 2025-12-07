package handlers

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

type ProductNotificationHandler struct {
	service             *services.ProductNotificationService
	notificationService *services.NotificationService
}

func NewProductNotificationHandler() *ProductNotificationHandler {
	return &ProductNotificationHandler{
		service:             services.NewProductNotificationService(),
		notificationService: services.NewNotificationService(),
	}
}

// GetProductNotifications 获取产品的所有通知配置
func (h *ProductNotificationHandler) GetProductNotifications(c *gin.Context) {
	productIDStr := c.Param("id")
	productID, err := strconv.ParseUint(productIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的产品ID"})
		return
	}

	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	notifications, err := h.service.GetProductNotifications(uint(productID), userID.(uint))
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"notifications": notifications,
	})
}

// GetNotificationByID 根据ID获取通知配置
func (h *ProductNotificationHandler) GetNotificationByID(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的通知配置ID"})
		return
	}

	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	notification, err := h.service.GetNotificationByID(uint(id), userID.(uint))
	if err != nil {
		if err.Error() == "通知配置不存在" {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		} else {
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"notification": notification,
	})
}

// CreateNotification 创建通知配置
func (h *ProductNotificationHandler) CreateNotification(c *gin.Context) {
	productIDStr := c.Param("id")
	productID, err := strconv.ParseUint(productIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的产品ID"})
		return
	}

	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	var req struct {
		Name        string                  `json:"name" binding:"required"`
		Type        models.NotificationType `json:"type" binding:"required"`
		Enabled     bool                    `json:"enabled"`
		Config      json.RawMessage         `json:"config" binding:"required"`
		Description string                  `json:"description"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}

	notification := &models.ProductNotification{
		ProductID:   uint(productID),
		Name:        req.Name,
		Type:        req.Type,
		Enabled:     req.Enabled,
		Config:      string(req.Config),
		Description: req.Description,
	}

	err = h.service.CreateNotification(notification, userID.(uint))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"message":      "通知配置创建成功",
		"notification": notification,
	})
}

// UpdateNotification 更新通知配置
func (h *ProductNotificationHandler) UpdateNotification(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的通知配置ID"})
		return
	}

	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	var req struct {
		Name        string                  `json:"name" binding:"required"`
		Type        models.NotificationType `json:"type" binding:"required"`
		Enabled     bool                    `json:"enabled"`
		Config      json.RawMessage         `json:"config" binding:"required"`
		Description string                  `json:"description"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}

	updates := &models.ProductNotification{
		Name:        req.Name,
		Type:        req.Type,
		Enabled:     req.Enabled,
		Config:      string(req.Config),
		Description: req.Description,
	}

	err = h.service.UpdateNotification(uint(id), updates, userID.(uint))
	if err != nil {
		if err.Error() == "通知配置不存在" {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		} else {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "通知配置更新成功",
	})
}

// DeleteNotification 删除通知配置
func (h *ProductNotificationHandler) DeleteNotification(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的通知配置ID"})
		return
	}

	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	err = h.service.DeleteNotification(uint(id), userID.(uint))
	if err != nil {
		if err.Error() == "通知配置不存在" {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		} else {
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "通知配置删除成功",
	})
}

// TestNotification 测试通知配置
func (h *ProductNotificationHandler) TestNotification(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的通知配置ID"})
		return
	}

	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	notification, err := h.service.GetNotificationByID(uint(id), userID.(uint))
	if err != nil {
		if err.Error() == "通知配置不存在" {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		} else {
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		}
		return
	}

	// 发送测试通知
	err = h.notificationService.SendTestNotification(notification)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "测试通知发送失败: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "测试通知发送成功",
		"type":    notification.Type,
	})
}

// TestNotificationConfig 测试通知配置（无需保存）
func (h *ProductNotificationHandler) TestNotificationConfig(c *gin.Context) {
	var req struct {
		Type   models.NotificationType `json:"type" binding:"required"`
		Config json.RawMessage         `json:"config" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}

	// 创建一个临时的通知配置对象
	tempNotification := &models.ProductNotification{
		Type:   req.Type,
		Config: string(req.Config),
	}

	// 发送测试通知
	err := h.notificationService.SendTestNotification(tempNotification)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "测试通知发送失败: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "测试通知发送成功",
		"type":    req.Type,
	})
}
