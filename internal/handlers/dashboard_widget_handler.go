package handlers

import (
	"net/http"
	"strconv"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

// DashboardWidgetHandler 暴露首页看板卡片的 CRUD。
type DashboardWidgetHandler struct {
	svc *services.DashboardWidgetService
}

func NewDashboardWidgetHandler() *DashboardWidgetHandler {
	return &DashboardWidgetHandler{svc: services.NewDashboardWidgetService()}
}

// ListWidgets 返回当前用户自己的看板卡片。
func (h *DashboardWidgetHandler) ListWidgets(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}
	widgets, err := h.svc.GetUserWidgets(userID.(uint))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load widgets"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"widgets": widgets})
}

// CreateWidget 创建一张卡片。
func (h *DashboardWidgetHandler) CreateWidget(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}
	var in services.DashboardWidgetInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	widget, err := h.svc.CreateWidget(userID.(uint), in)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"widget": widget})
}

// UpdateWidget 更新一张卡片。
func (h *DashboardWidgetHandler) UpdateWidget(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid widget ID"})
		return
	}
	var in services.DashboardWidgetInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	widget, err := h.svc.UpdateWidget(userID.(uint), uint(id), in)
	if err != nil {
		if err.Error() == "看板卡片不存在" {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"widget": widget})
}

// DeleteWidget 删除一张卡片。
func (h *DashboardWidgetHandler) DeleteWidget(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid widget ID"})
		return
	}
	if err := h.svc.DeleteWidget(userID.(uint), uint(id)); err != nil {
		if err.Error() == "看板卡片不存在" {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete widget"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Widget deleted"})
}

// ReorderWidgets 批量调整顺序。
func (h *DashboardWidgetHandler) ReorderWidgets(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}
	var body struct {
		Orders []struct {
			ID    uint `json:"id"`
			Order int  `json:"order"`
		} `json:"orders"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.svc.ReorderWidgets(userID.(uint), body.Orders); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to reorder widgets"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Order updated"})
}

// GetCatalog 返回可用图表类型与当前用户可选的指标。
//
// AI / Claude Code 接入时先读这个：知道有哪 8 种图表、每种要几个指标，
// 以及当前用户能引用哪些 metric_id，就不用靠猜。
func (h *DashboardWidgetHandler) GetCatalog(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	type metricOption struct {
		ID          uint    `json:"id"`
		Name        string  `json:"name"`
		Unit        string  `json:"unit"`
		ProductID   uint    `json:"product_id"`
		ProductName string  `json:"product_name"`
		TargetValue float64 `json:"target_value"`
	}

	var metrics []metricOption
	database.DB.Model(&models.Metric{}).
		Select("metrics.id, metrics.name, metrics.unit, metrics.product_id, metrics.target_value, products.name AS product_name").
		Joins("JOIN products ON products.id = metrics.product_id").
		Joins("LEFT JOIN product_members ON products.id = product_members.product_id AND product_members.deleted_at IS NULL").
		Where("metrics.deleted_at IS NULL AND products.deleted_at IS NULL").
		Where("product_members.user_id = ? OR products.owner_id = ?", userID.(uint), userID.(uint)).
		Group("metrics.id").
		Order("products.name, metrics.name").
		Scan(&metrics)
	if metrics == nil {
		metrics = []metricOption{}
	}

	c.JSON(http.StatusOK, gin.H{
		"types":   services.WidgetTypeCatalog,
		"metrics": metrics,
	})
}

// ValidateWidgets 校验一批卡片配置（不落库），供 AI 在批量创建前自检。
func (h *DashboardWidgetHandler) ValidateWidgets(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}
	var body struct {
		Widgets []services.DashboardWidgetInput `json:"widgets"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	issues := h.svc.ValidateWidgets(userID.(uint), body.Widgets)
	hasError := false
	for _, i := range issues {
		if i.Level == "error" {
			hasError = true
			break
		}
	}
	c.JSON(http.StatusOK, gin.H{"ok": !hasError, "issues": issues})
}
