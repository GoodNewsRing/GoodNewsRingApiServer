package handlers

import (
	"net/http"
	"strconv"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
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
		Status:  c.Query("status"),
		Trigger: c.Query("trigger"),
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

	// 失败行要能一眼说清「这次丢了什么」，摘要只对 failed 记录生成。
	// 用并行 map（recordID -> summary）而不是塞进记录本体，避免改变已有字段语义。
	summaries := services.BuildFailureSummaries(database.DB, records)

	// 兜底结论：记录页要能直接看出「主力失败了，但这条由后备送达」与「全都失败」。
	// success 记录也可能带兜底痕迹（主力失败、后备成功），所以这里不做状态过滤。
	fallbacks := services.DescribeFallbackLandings(database.DB, records)

	c.JSON(http.StatusOK, gin.H{
		"records":           records,
		"total":             total,
		"page":              page,
		"page_size":         pageSize,
		"failure_summaries": summaries,
		"fallbacks":         fallbacks,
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

// RetryRecord 对一条失败通知手动重发一次。
// POST /api/notification-records/:id/retry
func (h *NotificationRecordHandler) RetryRecord(c *gin.Context) {
	idStr := c.Param("id")
	recordID, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的记录ID"})
		return
	}

	record, err := h.recordService.RetryRecordNow(uint(recordID))
	if err != nil {
		// 业务拒绝（正在发送/已成功/无内容）用 400，并保留原错误文案。
		if ne, ok := err.(*services.NotificationError); ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": ne.Message})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "重发失败: " + err.Error()})
		return
	}

	// 本地执行型渠道没有「服务端重发」这回事：RetryRecordNow 直接把它收成
	// local_exec 中性终态。若这里按「非 success 即失败」返回，用户会收到
	// 「重发失败：渠道仍不可用」——而它一次都没坏过。分开表达，把说明带回去。
	if record.Status == models.NotificationStatusLocalExec {
		c.JSON(http.StatusOK, gin.H{
			"record":     record,
			"delivered":  false,
			"local_exec": true,
			"note":       record.ResponsePayload,
		})
		return
	}

	// 重发本身失败（如渠道仍不可用）要明确告诉用户，而不是返回 200 让人以为成了。
	if record.Status != models.NotificationStatusSuccess {
		c.JSON(http.StatusOK, gin.H{
			"record":    record,
			"delivered": false,
			"error":     record.ErrorMessage,
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"record":    record,
		"delivered": true,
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

	resp := gin.H{"record": record}
	if record.Status == models.NotificationStatusFailed {
		resp["failure_summary"] = services.BuildFailureSummary(database.DB, record)
	}
	// 单条详情也带兜底结论：主力失败但后备送达时，它是一条 success 记录，
	// 只靠 response_payload 里的一句话不足以让前端稳定渲染。
	if landing := services.DescribeRecordFallback(database.DB, record); landing != nil {
		resp["fallback"] = landing
	}

	c.JSON(http.StatusOK, resp)
}
