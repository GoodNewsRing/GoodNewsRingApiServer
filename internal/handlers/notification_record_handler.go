package handlers

import (
	"net/http"
	"strconv"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

type NotificationRecordHandler struct {
	recordService *services.NotificationRecordService
}

func NewNotificationRecordHandler() *NotificationRecordHandler {
	return &NotificationRecordHandler{
		recordService: services.NewNotificationRecordService(),
	}
}

// GetNotificationRecords 获取通知配置的发送记录
// GET /api/notifications/:id/records
func (h *NotificationRecordHandler) GetNotificationRecords(c *gin.Context) {
	idStr := c.Param("id")
	configID, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的通知配置ID"})
		return
	}

	// 解析分页参数
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))

	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}

	// 解析过滤参数
	filter := &services.RecordFilter{
		Status: c.Query("status"),
	}

	// 解析时间范围
	if startTimeStr := c.Query("start_time"); startTimeStr != "" {
		if startTime, err := time.Parse(time.RFC3339, startTimeStr); err == nil {
			filter.StartTime = &startTime
		}
	}
	if endTimeStr := c.Query("end_time"); endTimeStr != "" {
		if endTime, err := time.Parse(time.RFC3339, endTimeStr); err == nil {
			filter.EndTime = &endTime
		}
	}

	// 获取记录
	records, total, err := h.recordService.GetRecordsByConfigID(uint(configID), page, pageSize, filter)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取通知记录失败: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"records":   records,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

// GetNotificationStats 获取通知配置的统计信息
// GET /api/notifications/:id/stats
func (h *NotificationRecordHandler) GetNotificationStats(c *gin.Context) {
	idStr := c.Param("id")
	configID, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的通知配置ID"})
		return
	}

	stats, err := h.recordService.GetConfigStats(uint(configID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取统计信息失败: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"stats": stats,
	})
}

// GetRecordByID 获取单条通知记录详情
// GET /api/notification-records/:id
func (h *NotificationRecordHandler) GetRecordByID(c *gin.Context) {
	idStr := c.Param("id")
	recordID, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的记录ID"})
		return
	}

	record, err := h.recordService.GetRecordByID(uint(recordID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "记录不存在"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"record": record,
	})
}
