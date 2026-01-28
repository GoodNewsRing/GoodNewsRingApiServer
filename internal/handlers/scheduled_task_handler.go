package handlers

import (
	"net/http"
	"strconv"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

type ScheduledTaskHandler struct {
	taskService *services.ScheduledTaskService
}

func NewScheduledTaskHandler() *ScheduledTaskHandler {
	return &ScheduledTaskHandler{
		taskService: services.NewScheduledTaskService(),
	}
}

// GetTaskList 获取任务列表
func (h *ScheduledTaskHandler) GetTaskList(c *gin.Context) {
	var req services.TaskListRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误: " + err.Error()})
		return
	}

	response, err := h.taskService.GetTaskList(req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    response,
	})
}

// GetTaskByID 获取单个任务详情
func (h *ScheduledTaskHandler) GetTaskByID(c *gin.Context) {
	taskIDStr := c.Param("task_id")
	taskID, err := strconv.ParseUint(taskIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "任务ID格式错误"})
		return
	}

	task, err := h.taskService.GetTaskByID(uint(taskID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    task,
	})
}

// GetTaskStats 获取任务统计信息
func (h *ScheduledTaskHandler) GetTaskStats(c *gin.Context) {
	stats, err := h.taskService.GetTaskStats()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    stats,
	})
}

// GetGitHubTaskStats 获取GitHub任务统计信息
func (h *ScheduledTaskHandler) GetGitHubTaskStats(c *gin.Context) {
	stats, err := h.taskService.GetGitHubTaskStats()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    stats,
	})
}

// GetTaskLogs 获取任务执行日志
func (h *ScheduledTaskHandler) GetTaskLogs(c *gin.Context) {
	taskIDStr := c.Param("task_id")
	taskID, err := strconv.ParseUint(taskIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "任务ID格式错误"})
		return
	}

	var logID *uint
	logIDStr := c.Query("log_id")
	if logIDStr != "" {
		parsedLogID, err := strconv.ParseUint(logIDStr, 10, 32)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "日志ID格式错误"})
			return
		}
		parsedLogIDUint := uint(parsedLogID)
		logID = &parsedLogIDUint
	}

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))

	response, err := h.taskService.GetTaskLogs(uint(taskID), page, pageSize, logID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    response,
	})
}

// GetGitHubTaskLogs 获取所有GitHub定时任务的执行日志
func (h *ScheduledTaskHandler) GetGitHubTaskLogs(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))

	response, err := h.taskService.GetGitHubTaskLogs(page, pageSize)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    response,
	})
}

// UpdateTaskCron 更新任务的cron表达式
func (h *ScheduledTaskHandler) UpdateTaskCron(c *gin.Context) {
	taskIDStr := c.Param("task_id")
	taskID, err := strconv.ParseUint(taskIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "任务ID格式错误"})
		return
	}

	var req struct {
		CronExpr string `json:"cron_expr" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误: " + err.Error()})
		return
	}

	if err := h.taskService.UpdateTaskCron(uint(taskID), req.CronExpr); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "任务执行周期更新成功",
	})
}

// DeleteTask 删除任务
func (h *ScheduledTaskHandler) DeleteTask(c *gin.Context) {
	taskIDStr := c.Param("task_id")
	taskID, err := strconv.ParseUint(taskIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "任务ID格式错误"})
		return
	}

	if err := h.taskService.DeleteTask(uint(taskID)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "任务删除成功",
	})
}

// ClearTaskLogs 清空任务日志
func (h *ScheduledTaskHandler) ClearTaskLogs(c *gin.Context) {
	taskIDStr := c.Param("task_id")
	taskID, err := strconv.ParseUint(taskIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "任务ID格式错误"})
		return
	}

	if err := h.taskService.ClearTaskLogs(uint(taskID)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "任务日志清空成功",
	})
}

// ClearAllGitHubTaskLogs 清空所有GitHub任务日志
func (h *ScheduledTaskHandler) ClearAllGitHubTaskLogs(c *gin.Context) {
	if err := h.taskService.ClearAllGitHubTaskLogs(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "所有GitHub任务日志清空成功",
	})
}

// CleanupOldTaskLogs 清理旧的任务日志（一个月之前的）
func (h *ScheduledTaskHandler) CleanupOldTaskLogs(c *gin.Context) {
	count, err := h.taskService.CleanupOldTaskLogs()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "旧任务日志清理成功",
		"data": map[string]interface{}{
			"deleted_count": count,
		},
	})
}
