package services

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

type ScheduledTaskService struct{}

func NewScheduledTaskService() *ScheduledTaskService {
	return &ScheduledTaskService{}
}

// TaskListRequest 任务列表请求参数
type TaskListRequest struct {
	Page     int                        `json:"page" form:"page"`
	PageSize int                        `json:"page_size" form:"page_size"`
	Status   models.ScheduledTaskStatus `json:"status" form:"status"`
	Type     models.ScheduledTaskType   `json:"type" form:"type"`
}

// TaskListResponse 任务列表响应
type TaskListResponse struct {
	Tasks      []models.ScheduledTask `json:"tasks"`
	Total      int64                  `json:"total"`
	Page       int                    `json:"page"`
	PageSize   int                    `json:"page_size"`
	TotalPages int                    `json:"total_pages"`
}

// GetTaskList 获取任务列表
func (s *ScheduledTaskService) GetTaskList(req TaskListRequest) (*TaskListResponse, error) {
	// 设置默认值
	if req.Page <= 0 {
		req.Page = 1
	}
	if req.PageSize <= 0 {
		req.PageSize = 20
	}
	if req.PageSize > 100 {
		req.PageSize = 100
	}

	query := database.DB.Model(&models.ScheduledTask{})

	// 状态过滤
	if req.Status != "" {
		query = query.Where("status = ?", req.Status)
	}

	// 类型过滤
	if req.Type != "" {
		query = query.Where("type = ?", req.Type)
	}

	// 获取总数
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, fmt.Errorf("获取任务总数失败: %v", err)
	}

	// 分页查询
	var tasks []models.ScheduledTask
	offset := (req.Page - 1) * req.PageSize
	if err := query.Order("created_at DESC").
		Offset(offset).
		Limit(req.PageSize).
		Find(&tasks).Error; err != nil {
		return nil, fmt.Errorf("获取任务列表失败: %v", err)
	}

	// 计算总页数
	totalPages := int((total + int64(req.PageSize) - 1) / int64(req.PageSize))

	return &TaskListResponse{
		Tasks:      tasks,
		Total:      total,
		Page:       req.Page,
		PageSize:   req.PageSize,
		TotalPages: totalPages,
	}, nil
}

// GetTaskStats 获取任务统计信息
func (s *ScheduledTaskService) GetTaskStats() (map[string]interface{}, error) {
	var totalTasks int64
	var activeTasks int64
	var errorTasks int64

	// 总任务数
	if err := database.DB.Model(&models.ScheduledTask{}).Count(&totalTasks).Error; err != nil {
		return nil, fmt.Errorf("获取总任务数失败: %v", err)
	}

	// 活跃任务数
	if err := database.DB.Model(&models.ScheduledTask{}).
		Where("status = ?", models.TaskStatusActive).
		Count(&activeTasks).Error; err != nil {
		return nil, fmt.Errorf("获取活跃任务数失败: %v", err)
	}

	// 错误任务数
	if err := database.DB.Model(&models.ScheduledTask{}).
		Where("status = ?", models.TaskStatusError).
		Count(&errorTasks).Error; err != nil {
		return nil, fmt.Errorf("获取错误任务数失败: %v", err)
	}

	// 今日执行次数
	today := time.Now().Truncate(24 * time.Hour)
	var todayExecutions int64
	if err := database.DB.Model(&models.ScheduledTaskLog{}).
		Where("created_at >= ?", today).
		Count(&todayExecutions).Error; err != nil {
		return nil, fmt.Errorf("获取今日执行次数失败: %v", err)
	}

	// 今日成功次数
	var todaySuccesses int64
	if err := database.DB.Model(&models.ScheduledTaskLog{}).
		Where("created_at >= ? AND status = ?", today, "success").
		Count(&todaySuccesses).Error; err != nil {
		return nil, fmt.Errorf("获取今日成功次数失败: %v", err)
	}

	return map[string]interface{}{
		"total_tasks":      totalTasks,
		"active_tasks":     activeTasks,
		"error_tasks":      errorTasks,
		"today_executions": todayExecutions,
		"today_successes":  todaySuccesses,
	}, nil
}

// GetTaskLogs 获取任务执行日志
func (s *ScheduledTaskService) GetTaskLogs(taskID uint, page, pageSize int) (map[string]interface{}, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}

	// 获取总数
	var total int64
	if err := database.DB.Model(&models.ScheduledTaskLog{}).
		Where("task_id = ?", taskID).
		Count(&total).Error; err != nil {
		return nil, fmt.Errorf("获取日志总数失败: %v", err)
	}

	// 分页查询
	var logs []models.ScheduledTaskLog
	offset := (page - 1) * pageSize
	if err := database.DB.Where("task_id = ?", taskID).
		Order("created_at DESC").
		Offset(offset).
		Limit(pageSize).
		Find(&logs).Error; err != nil {
		return nil, fmt.Errorf("获取任务日志失败: %v", err)
	}

	totalPages := int((total + int64(pageSize) - 1) / int64(pageSize))

	return map[string]interface{}{
		"logs":        logs,
		"total":       total,
		"page":        page,
		"page_size":   pageSize,
		"total_pages": totalPages,
	}, nil
}

// InitializeDefaultTasks 初始化默认任务
func (s *ScheduledTaskService) InitializeDefaultTasks() error {
	// 创建系统级默认任务
	if err := s.createSystemDefaultTasks(); err != nil {
		return fmt.Errorf("创建系统默认任务失败: %v", err)
	}

	// 为HTTP Pull指标创建定时任务
	if err := s.createHttpPullTasks(); err != nil {
		return fmt.Errorf("创建HTTP Pull任务失败: %v", err)
	}

	return nil
}

// createSystemDefaultTasks 创建系统级默认任务
func (s *ScheduledTaskService) createSystemDefaultTasks() error {
	defaultTasks := []models.ScheduledTask{
		{
			Name:        "GitHub数据同步",
			Type:        models.TaskTypeGitHubSync,
			Description: "定期同步GitHub仓库的star、fork等数据",
			CronExpr:    "0 */30 * * * *", // 每30分钟执行一次
			Status:      models.TaskStatusActive,
			Config:      `{"batch_size": 10, "timeout": 300}`,
		},
		{
			Name:        "数据清理",
			Type:        models.TaskTypeDataCleanup,
			Description: "清理过期的事件数据和日志",
			CronExpr:    "0 0 2 * * *", // 每天凌晨2点执行
			Status:      models.TaskStatusActive,
			Config:      `{"retention_days": 30}`,
		},
		{
			Name:        "系统监控",
			Type:        models.TaskTypeSystemMonitor,
			Description: "监控系统资源使用情况",
			CronExpr:    "0 */5 * * * *", // 每5分钟执行一次
			Status:      models.TaskStatusActive,
			Config:      `{"check_memory": true, "check_disk": true}`,
		},
	}

	for _, task := range defaultTasks {
		// 检查任务是否已存在
		var existingTask models.ScheduledTask
		if err := database.DB.Where("name = ? AND type = ?", task.Name, task.Type).
			First(&existingTask).Error; err == nil {
			continue // 任务已存在，跳过
		}

		// 创建新任务
		if err := database.DB.Create(&task).Error; err != nil {
			return fmt.Errorf("创建默认任务失败: %v", err)
		}
	}

	return nil
}

// createHttpPullTasks 为HTTP Pull指标创建定时任务
func (s *ScheduledTaskService) createHttpPullTasks() error {
	// 获取HTTP Pull服务
	httpPullService := NewHttpPullService()

	// 获取所有HTTP Pull类型的指标
	pullMetrics, err := httpPullService.GetHttpPullMetrics()
	if err != nil {
		return fmt.Errorf("获取HTTP Pull指标失败: %v", err)
	}

	for _, metric := range pullMetrics {
		// 解析指标配置以获取拉取间隔
		var config struct {
			Mode         string `json:"mode"`
			PullInterval string `json:"pullInterval"`
		}
		if err := json.Unmarshal([]byte(metric.Config), &config); err != nil {
			continue // 跳过配置错误的指标
		}

		// 解析拉取间隔
		interval, err := httpPullService.ParsePullInterval(config.PullInterval)
		if err != nil {
			continue // 跳过间隔配置错误的指标
		}

		// 生成cron表达式
		cronExpr := s.generateCronFromInterval(interval)

		// 生成任务名称
		taskName := fmt.Sprintf("HTTP Pull - %s", metric.Name)

		// 检查任务是否已存在
		var existingTask models.ScheduledTask
		if err := database.DB.Where("name = ? AND type = ?", taskName, models.TaskTypeHttpPull).
			First(&existingTask).Error; err == nil {
			continue // 任务已存在，跳过
		}

		// 创建新的HTTP Pull任务
		task := models.ScheduledTask{
			Name:        taskName,
			Type:        models.TaskTypeHttpPull,
			Description: fmt.Sprintf("定期拉取指标 %s 的HTTP API数据", metric.Name),
			CronExpr:    cronExpr,
			Status:      models.TaskStatusActive,
			Config:      fmt.Sprintf(`{"metric_id": %d}`, metric.ID),
		}

		if err := database.DB.Create(&task).Error; err != nil {
			return fmt.Errorf("创建HTTP Pull任务失败: %v", err)
		}
	}

	return nil
}

// generateCronFromInterval 从时间间隔生成cron表达式
func (s *ScheduledTaskService) generateCronFromInterval(interval time.Duration) string {
	if interval < time.Minute {
		// 小于1分钟的按秒执行
		seconds := int(interval.Seconds())
		return fmt.Sprintf("*/%d * * * * *", seconds)
	} else if interval < time.Hour {
		// 小于1小时的按分钟执行
		minutes := int(interval.Minutes())
		return fmt.Sprintf("0 */%d * * * *", minutes)
	} else {
		// 1小时及以上的按小时执行
		hours := int(interval.Hours())
		return fmt.Sprintf("0 0 */%d * * *", hours)
	}
}
