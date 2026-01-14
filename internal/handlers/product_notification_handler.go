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
	templateRenderer    *services.TemplateRenderer
}

func NewProductNotificationHandler() *ProductNotificationHandler {
	return &ProductNotificationHandler{
		service:             services.NewProductNotificationService(),
		notificationService: services.NewNotificationService(),
		templateRenderer:    services.NewTemplateRenderer(),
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
		Name            string                  `json:"name" binding:"required"`
		Type            models.NotificationType `json:"type" binding:"required"`
		Enabled         bool                    `json:"enabled"`
		Config          json.RawMessage         `json:"config" binding:"required"`
		Description     string                  `json:"description"`
		TriggerType     string                  `json:"trigger_type"`
		TriggerThreshold float64                `json:"trigger_threshold"`
		CooldownMinutes int                     `json:"cooldown_minutes"`
		TitleTemplate   string                  `json:"title_template"`
		ContentTemplate string                  `json:"content_template"`
		MaxRetries      int                     `json:"max_retries"`
		RetryInterval   int                     `json:"retry_interval"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}

	// 验证触发类型
	if req.TriggerType != "" && req.TriggerType != models.TriggerTypeAnyChange &&
		req.TriggerType != models.TriggerTypeAbsolute && req.TriggerType != models.TriggerTypeRelative {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的触发类型，支持: any_change, absolute, relative"})
		return
	}

	// 验证模板语法
	if req.TitleTemplate != "" {
		if err := h.templateRenderer.ValidateTemplate(req.TitleTemplate); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "标题模板错误: " + err.Error()})
			return
		}
	}
	if req.ContentTemplate != "" {
		if err := h.templateRenderer.ValidateTemplate(req.ContentTemplate); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "内容模板错误: " + err.Error()})
			return
		}
	}

	// 设置默认值
	triggerType := req.TriggerType
	if triggerType == "" {
		triggerType = models.TriggerTypeAnyChange
	}
	maxRetries := req.MaxRetries
	if maxRetries <= 0 {
		maxRetries = 3
	}
	retryInterval := req.RetryInterval
	if retryInterval <= 0 {
		retryInterval = 30
	}

	notification := &models.ProductNotification{
		ProductID:       uint(productID),
		Name:            req.Name,
		Type:            req.Type,
		Enabled:         req.Enabled,
		Config:          string(req.Config),
		Description:     req.Description,
		TriggerType:     triggerType,
		TriggerThreshold: req.TriggerThreshold,
		CooldownMinutes: req.CooldownMinutes,
		TitleTemplate:   req.TitleTemplate,
		ContentTemplate: req.ContentTemplate,
		MaxRetries:      maxRetries,
		RetryInterval:   retryInterval,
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
		Name            string                  `json:"name" binding:"required"`
		Type            models.NotificationType `json:"type" binding:"required"`
		Enabled         bool                    `json:"enabled"`
		Config          json.RawMessage         `json:"config" binding:"required"`
		Description     string                  `json:"description"`
		TriggerType     string                  `json:"trigger_type"`
		TriggerThreshold float64                `json:"trigger_threshold"`
		CooldownMinutes int                     `json:"cooldown_minutes"`
		TitleTemplate   string                  `json:"title_template"`
		ContentTemplate string                  `json:"content_template"`
		MaxRetries      int                     `json:"max_retries"`
		RetryInterval   int                     `json:"retry_interval"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}

	// 验证触发类型
	if req.TriggerType != "" && req.TriggerType != models.TriggerTypeAnyChange &&
		req.TriggerType != models.TriggerTypeAbsolute && req.TriggerType != models.TriggerTypeRelative {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的触发类型，支持: any_change, absolute, relative"})
		return
	}

	// 验证模板语法
	if req.TitleTemplate != "" {
		if err := h.templateRenderer.ValidateTemplate(req.TitleTemplate); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "标题模板错误: " + err.Error()})
			return
		}
	}
	if req.ContentTemplate != "" {
		if err := h.templateRenderer.ValidateTemplate(req.ContentTemplate); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "内容模板错误: " + err.Error()})
			return
		}
	}

	// 设置默认值
	triggerType := req.TriggerType
	if triggerType == "" {
		triggerType = models.TriggerTypeAnyChange
	}
	maxRetries := req.MaxRetries
	if maxRetries <= 0 {
		maxRetries = 3
	}
	retryInterval := req.RetryInterval
	if retryInterval <= 0 {
		retryInterval = 30
	}

	updates := &models.ProductNotification{
		Name:            req.Name,
		Type:            req.Type,
		Enabled:         req.Enabled,
		Config:          string(req.Config),
		Description:     req.Description,
		TriggerType:     triggerType,
		TriggerThreshold: req.TriggerThreshold,
		CooldownMinutes: req.CooldownMinutes,
		TitleTemplate:   req.TitleTemplate,
		ContentTemplate: req.ContentTemplate,
		MaxRetries:      maxRetries,
		RetryInterval:   retryInterval,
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

// TestTemplate 测试模板渲染预览
// POST /api/notifications/test-template
func (h *ProductNotificationHandler) TestTemplate(c *gin.Context) {
	var req struct {
		TitleTemplate   string  `json:"title_template"`
		ContentTemplate string  `json:"content_template"`
		ProductName     string  `json:"product_name"`
		MetricName      string  `json:"metric_name"`
		OldValue        float64 `json:"old_value"`
		NewValue        float64 `json:"new_value"`
		Unit            string  `json:"unit"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}

	// 验证模板语法
	if req.TitleTemplate != "" {
		if err := h.templateRenderer.ValidateTemplate(req.TitleTemplate); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "标题模板错误: " + err.Error()})
			return
		}
	}
	if req.ContentTemplate != "" {
		if err := h.templateRenderer.ValidateTemplate(req.ContentTemplate); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "内容模板错误: " + err.Error()})
			return
		}
	}

	// 使用默认值填充空字段
	productName := req.ProductName
	if productName == "" {
		productName = "示例产品"
	}
	metricName := req.MetricName
	if metricName == "" {
		metricName = "GitHub Stars"
	}
	oldValue := req.OldValue
	if oldValue == 0 {
		oldValue = 100
	}
	newValue := req.NewValue
	if newValue == 0 {
		newValue = 150
	}

	// 创建模板变量
	vars := h.templateRenderer.CreateVariables(productName, metricName, oldValue, newValue, req.Unit)

	// 渲染标题
	titleTemplate := req.TitleTemplate
	if titleTemplate == "" {
		titleTemplate = h.templateRenderer.GetDefaultTitleTemplate()
	}
	renderedTitle, err := h.templateRenderer.RenderTemplate(titleTemplate, vars)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "标题渲染失败: " + err.Error()})
		return
	}

	// 渲染内容
	contentTemplate := req.ContentTemplate
	if contentTemplate == "" {
		contentTemplate = h.templateRenderer.GetDefaultContentTemplate()
	}
	renderedContent, err := h.templateRenderer.RenderTemplate(contentTemplate, vars)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "内容渲染失败: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"title":   renderedTitle,
		"content": renderedContent,
		"variables": gin.H{
			"product_name":   vars.ProductName,
			"metric_name":    vars.MetricName,
			"old_value":      vars.OldValue,
			"new_value":      vars.NewValue,
			"change_value":   vars.ChangeValue,
			"change_percent": vars.ChangePercent,
			"unit":           vars.Unit,
			"timestamp":      vars.Timestamp,
		},
	})
}
