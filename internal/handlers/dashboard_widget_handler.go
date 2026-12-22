package handlers

import (
	"net/http"
	"strconv"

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
