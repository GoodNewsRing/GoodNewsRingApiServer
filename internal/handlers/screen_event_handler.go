package handlers

import (
	"net/http"
	"strconv"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

// ScreenEventHandler 大屏事件API处理器
type ScreenEventHandler struct {
	screenEventService *services.ScreenEventService
	explainer          *services.EventExplainer
}

// NewScreenEventHandler 创建新的大屏事件处理器
func NewScreenEventHandler() *ScreenEventHandler {
	return &ScreenEventHandler{
		screenEventService: services.NewScreenEventService(),
		explainer:          services.NewEventExplainer(),
	}
}

// GetUnreadEvents 获取未读事件
func (h *ScreenEventHandler) GetUnreadEvents(c *gin.Context) {
	productIDStr := c.Param("product_id")
	productID, err := strconv.ParseUint(productIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	events, err := h.screenEventService.GetUnreadEvents(uint(productID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"events": events})
}

// GetRecentEvents 获取最近的事件
func (h *ScreenEventHandler) GetRecentEvents(c *gin.Context) {
	productIDStr := c.Param("product_id")
	productID, err := strconv.ParseUint(productIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	limitStr := c.DefaultQuery("limit", "50")
	limit, err := strconv.Atoi(limitStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid limit parameter"})
		return
	}

	events, err := h.screenEventService.GetRecentEvents(uint(productID), limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"events": h.explainer.BuildEventViews(events)})
}

// MarkEventAsRead 标记事件为已读
func (h *ScreenEventHandler) MarkEventAsRead(c *gin.Context) {
	eventIDStr := c.Param("event_id")
	eventID, err := strconv.ParseUint(eventIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid event ID"})
		return
	}

	if err := h.screenEventService.MarkEventAsRead(uint(eventID)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Event marked as read"})
}

// MarkAllEventsAsRead 标记所有事件为已读
func (h *ScreenEventHandler) MarkAllEventsAsRead(c *gin.Context) {
	productIDStr := c.Param("product_id")
	productID, err := strconv.ParseUint(productIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	if err := h.screenEventService.MarkAllEventsAsRead(uint(productID)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "All events marked as read"})
}

// DeleteEvent 删除事件
func (h *ScreenEventHandler) DeleteEvent(c *gin.Context) {
	eventIDStr := c.Param("event_id")
	eventID, err := strconv.ParseUint(eventIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid event ID"})
		return
	}

	if err := h.screenEventService.DeleteEvent(uint(eventID)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Event deleted"})
}

// GetEventsByDateRange 根据日期范围获取事件
func (h *ScreenEventHandler) GetEventsByDateRange(c *gin.Context) {
	productIDStr := c.Param("product_id")
	productID, err := strconv.ParseUint(productIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	startDateStr := c.Query("start_date")
	endDateStr := c.Query("end_date")

	if startDateStr == "" || endDateStr == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "start_date and end_date are required"})
		return
	}

	startDate, err := time.Parse("2006-01-02", startDateStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid start_date format, use YYYY-MM-DD"})
		return
	}

	endDate, err := time.Parse("2006-01-02", endDateStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid end_date format, use YYYY-MM-DD"})
		return
	}

	// 设置结束日期为当天的23:59:59
	endDate = endDate.Add(23*time.Hour + 59*time.Minute + 59*time.Second)

	events, err := h.screenEventService.GetEventsByDateRange(uint(productID), startDate, endDate)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"events": events})
}

// GetEventStats 获取事件统计信息
func (h *ScreenEventHandler) GetEventStats(c *gin.Context) {
	productIDStr := c.Param("product_id")
	productID, err := strconv.ParseUint(productIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	daysStr := c.DefaultQuery("days", "30")
	days, err := strconv.Atoi(daysStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid days parameter"})
		return
	}

	stats, err := h.screenEventService.GetEventStats(uint(productID), days)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"stats": stats})
}

// GetEventByID 根据ID获取事件详情
func (h *ScreenEventHandler) GetEventByID(c *gin.Context) {
	eventIDStr := c.Param("event_id")
	eventID, err := strconv.ParseUint(eventIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid event ID"})
		return
	}

	event, err := h.screenEventService.GetEventByID(uint(eventID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Event not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"event": h.explainer.ViewOf(event)})
}

// GetEventsByMetric 根据指标获取事件
func (h *ScreenEventHandler) GetEventsByMetric(c *gin.Context) {
	metricIDStr := c.Param("metric_id")
	metricID, err := strconv.ParseUint(metricIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid metric ID"})
		return
	}

	limitStr := c.DefaultQuery("limit", "50")
	limit, err := strconv.Atoi(limitStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid limit parameter"})
		return
	}

	events, err := h.screenEventService.GetEventsByMetric(uint(metricID), limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"events": events})
}

// GetEventsByType 根据事件类型获取事件
func (h *ScreenEventHandler) GetEventsByType(c *gin.Context) {
	productIDStr := c.Param("product_id")
	productID, err := strconv.ParseUint(productIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	eventType := c.Param("event_type")
	if eventType == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Event type is required"})
		return
	}

	limitStr := c.DefaultQuery("limit", "50")
	limit, err := strconv.Atoi(limitStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid limit parameter"})
		return
	}

	events, err := h.screenEventService.GetEventsByType(uint(productID), eventType, limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"events": events})
}

// CreateTestEvent 创建测试事件（用于开发测试）
func (h *ScreenEventHandler) CreateTestEvent(c *gin.Context) {
	productIDStr := c.Param("product_id")
	productID, err := strconv.ParseUint(productIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	var req struct {
		MetricID  uint    `json:"metric_id" binding:"required"`
		EventType string  `json:"event_type" binding:"required"`
		OldValue  float64 `json:"old_value"`
		NewValue  float64 `json:"new_value" binding:"required"`
		AudioFile string  `json:"audio_file"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	change := req.NewValue - req.OldValue
	metricName := "Test Metric"

	if err := h.screenEventService.CreateScreenEvent(
		uint(productID),
		req.MetricID,
		req.EventType,
		metricName,
		req.OldValue,
		req.NewValue,
		change,
		req.AudioFile,
	); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Test event created successfully"})
}

// GetMyUnreadEvents 跨产品收件箱：当前用户所有可访问产品的未读事件。
// GET /api/inbox/events
func (h *ScreenEventHandler) GetMyUnreadEvents(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}
	limit := 50
	if v := c.Query("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	events, err := h.screenEventService.GetUnreadEventsForUser(userID.(uint), limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	// 带上人话解释：收件箱是「一进来就知道今天发生了什么」的地方，
	// 只给 fired/cooldown 这类判定位等于没解释。解释由已有字段派生，不改事件本身。
	views := h.explainer.BuildInboxViews(events)
	c.JSON(http.StatusOK, gin.H{"events": views, "count": len(views)})
}

// MarkMyEventsRead 把当前用户可访问产品的未读事件全部标记为已读。
// PUT /api/inbox/read-all
func (h *ScreenEventHandler) MarkMyEventsRead(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}
	affected, err := h.screenEventService.MarkAllEventsReadForUser(userID.(uint))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "affected": affected})
}
