package services

import (
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/robfig/cron/v3"
	"gorm.io/gorm"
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
	// 注意：不能用 time.Now().Truncate(24h)，它按 UTC 零点截断，
	// 在非 UTC 时区（例如东八区）会把当地时间 8:00 之前的执行算到「昨天」。
	today := startOfLocalDay(time.Now())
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

// startOfLocalDay 返回给定时间所在本地自然日的零点。
func startOfLocalDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// GetGitHubTaskStats 获取GitHub任务统计信息
func (s *ScheduledTaskService) GetGitHubTaskStats() (map[string]interface{}, error) {
	// 获取GitHub任务的总执行次数
	var totalExecutions int64
	if err := database.DB.Model(&models.ScheduledTaskLog{}).
		Joins("JOIN scheduled_tasks ON scheduled_task_logs.task_id = scheduled_tasks.id").
		Where("scheduled_tasks.type = ?", models.TaskTypeGitHubSync).
		Count(&totalExecutions).Error; err != nil {
		return nil, fmt.Errorf("获取GitHub任务总执行次数失败: %v", err)
	}

	// 获取GitHub任务的成功次数
	var successCount int64
	if err := database.DB.Model(&models.ScheduledTaskLog{}).
		Joins("JOIN scheduled_tasks ON scheduled_task_logs.task_id = scheduled_tasks.id").
		Where("scheduled_tasks.type = ? AND scheduled_task_logs.status = ?", models.TaskTypeGitHubSync, "success").
		Count(&successCount).Error; err != nil {
		return nil, fmt.Errorf("获取GitHub任务成功次数失败: %v", err)
	}

	// 获取GitHub任务的失败次数
	var errorCount int64
	if err := database.DB.Model(&models.ScheduledTaskLog{}).
		Joins("JOIN scheduled_tasks ON scheduled_task_logs.task_id = scheduled_tasks.id").
		Where("scheduled_tasks.type = ? AND scheduled_task_logs.status = ?", models.TaskTypeGitHubSync, "error").
		Count(&errorCount).Error; err != nil {
		return nil, fmt.Errorf("获取GitHub任务失败次数失败: %v", err)
	}

	return map[string]interface{}{
		"total_executions": totalExecutions,
		"success_count":    successCount,
		"error_count":      errorCount,
	}, nil
}

// GetTaskByID 获取单个任务详情
func (s *ScheduledTaskService) GetTaskByID(taskID uint) (*models.ScheduledTask, error) {
	var task models.ScheduledTask
	if err := database.DB.First(&task, taskID).Error; err != nil {
		return nil, fmt.Errorf("任务不存在: %v", err)
	}
	return &task, nil
}

// GetTaskLogs 获取任务执行日志
func (s *ScheduledTaskService) GetTaskLogs(taskID uint, page, pageSize int, logID *uint) (map[string]interface{}, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}

	query := database.DB.Model(&models.ScheduledTaskLog{}).
		Where("task_id = ?", taskID)
	if logID != nil {
		query = query.Where("id = ?", *logID)
	}

	// 获取总数
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, fmt.Errorf("获取日志总数失败: %v", err)
	}

	// 分页查询
	var logs []models.ScheduledTaskLog
	offset := (page - 1) * pageSize
	if err := query.Order("created_at DESC").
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

// GetGitHubTaskLogs 获取所有GitHub定时任务的执行日志
func (s *ScheduledTaskService) GetGitHubTaskLogs(page, pageSize int) (map[string]interface{}, error) {
	// 设置默认值
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}

	// 直接查询所有GitHub任务的日志，包括已删除任务的日志
	// 使用JOIN查询，并使用Unscoped()来包含软删除的任务
	query := database.DB.Model(&models.ScheduledTaskLog{}).
		Joins("JOIN scheduled_tasks ON scheduled_task_logs.task_id = scheduled_tasks.id").
		Where("scheduled_tasks.type = ?", models.TaskTypeGitHubSync).
		Preload("Task", func(db *gorm.DB) *gorm.DB {
			return db.Unscoped() // 包含软删除的任务
		})

	// 获取总数
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, fmt.Errorf("获取日志总数失败: %v", err)
	}

	// 分页查询
	var logs []models.ScheduledTaskLog
	offset := (page - 1) * pageSize
	if err := query.Order("scheduled_task_logs.created_at DESC").
		Limit(pageSize).
		Offset(offset).
		Find(&logs).Error; err != nil {
		return nil, fmt.Errorf("获取日志失败: %v", err)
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
	// 清理旧的单个指标任务
	//
	// 注意：这里**不能**再删除「所有非批量任务」。历史上它这么做过，导致每次
	// 进程启动都把系统默认任务软删一遍再重建，任务表每次重启增长 4~5 行
	// （2026-12-19 在演示库上实测到 5 条重复的 daily_digest 记录）。
	// 旧逻辑的真实目标只是「删掉 per-metric 的旧 http_pull 任务」，
	// 由 cleanupLegacyHttpPullTasks 里的 type = http_pull 精确匹配完成。
	if err := s.cleanupLegacyHttpPullTasks(); err != nil {
		return fmt.Errorf("清理旧的HTTP Pull任务失败: %v", err)
	}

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

// cleanupLegacyHttpPullTasks 清理旧的单个指标HTTP Pull任务和其他不需要的任务
func (s *ScheduledTaskService) cleanupLegacyHttpPullTasks() error {
	// 只删历史上「每个指标一个」的 http_pull 任务；其余系统任务原地保留，
	// 由 createSystemDefaultTasks 更新而不是重建，避免软删行无限增长。
	result := database.DB.Where("type = ?", "http_pull").Delete(&models.ScheduledTask{})
	if result.Error != nil {
		return fmt.Errorf("删除旧任务失败: %v", result.Error)
	}

	if result.RowsAffected > 0 {
		fmt.Printf("已清理 %d 个旧任务\n", result.RowsAffected)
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
			CronExpr:    "0 */5 * * * *", // 每5分钟执行一次
			Status:      models.TaskStatusActive,
			Config:      `{"batch_size": 10, "timeout": 300}`,
		},
		{
			Name:        "日志清理任务",
			Type:        models.TaskTypeLogCleanup,
			Description: "自动清理一个月之前的任务执行日志",
			CronExpr:    "0 0 2 * * *", // 每天凌晨2点执行
			Status:      models.TaskStatusActive,
			Config:      `{"retention_days": 30}`,
		},
		{
			Name:        "每日摘要发送任务",
			Type:        models.TaskTypeDailyDigest,
			Description: "每分钟扫描到点的摘要配置，按产品通知渠道发送昨日摘要",
			CronExpr:    "0 * * * * *", // 每分钟第 0 秒执行
			Status:      models.TaskStatusActive,
			Config:      `{}`,
		},
		{
			Name:        "游客数据重置任务",
			Type:        models.TaskTypeGuestDataReset,
			Description: "每天零点重置游客账号的所有数据，保持体验环境干净",
			CronExpr:    "0 0 0 * * *", // 每天零点执行
			Status:      models.TaskStatusActive,
			Config:      `{}`,
		},
	}

	for _, task := range defaultTasks {
		// 已存在则原地更新（描述/表达式/状态以代码为准），不软删重建。
		var existingTask models.ScheduledTask
		where := database.DB.Where("name = ? AND type = ?", task.Name, task.Type).First(&existingTask)
		if where.Error == nil {
			// 只同步展示与调度相关的字段，不动运行统计（run_count 等）。
			updates := map[string]interface{}{
				"description": task.Description,
				"cron_expr":   task.CronExpr,
				"config":      task.Config,
			}
			if err := database.DB.Model(&models.ScheduledTask{}).
				Where("id = ?", existingTask.ID).Updates(updates).Error; err != nil {
				return fmt.Errorf("更新默认任务失败: %v", err)
			}
			continue
		}
		if err := database.DB.Create(&task).Error; err != nil {
			return fmt.Errorf("创建默认任务失败: %v", err)
		}
	}

	return nil
}

// createHttpPullTasks 创建统一的HTTP Pull批量任务
func (s *ScheduledTaskService) createHttpPullTasks() error {
	// 只创建一个HTTP Pull批量任务
	task := models.ScheduledTask{
		Name:        "HTTP Pull 批量任务",
		Type:        models.TaskTypeHttpPullBatch,
		Description: "批量拉取所有HTTP Pull指标数据",
		CronExpr:    "0 */5 * * * *", // 每5分钟执行一次
		Status:      models.TaskStatusActive,
		Config:      `{"max_concurrency": 10, "timeout": 300}`,
	}

	// 检查任务是否已存在
	var existingTask models.ScheduledTask
	if err := database.DB.Where("name = ? AND type = ?", task.Name, task.Type).
		First(&existingTask).Error; err == nil {
		return nil // 任务已存在，跳过
	}

	// 创建新任务
	if err := database.DB.Create(&task).Error; err != nil {
		return fmt.Errorf("创建HTTP Pull批量任务失败: %v", err)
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

// UpdateTaskCron 更新任务的cron表达式
func (s *ScheduledTaskService) UpdateTaskCron(taskID uint, cronExpr string) error {
	// 验证cron表达式格式
	if err := s.validateCronExpression(cronExpr); err != nil {
		return fmt.Errorf("cron表达式格式错误: %v", err)
	}

	// 查找任务
	var task models.ScheduledTask
	if err := database.DB.First(&task, taskID).Error; err != nil {
		return fmt.Errorf("任务不存在: %v", err)
	}

	// 更新cron表达式
	task.CronExpr = cronExpr

	// 计算下次执行时间
	parser := cron.NewParser(cron.Second | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	if schedule, err := parser.Parse(cronExpr); err == nil {
		nextRun := schedule.Next(time.Now())
		task.NextRunAt = &nextRun
	}

	// 保存到数据库
	if err := database.DB.Save(&task).Error; err != nil {
		return fmt.Errorf("更新任务失败: %v", err)
	}

	// 重新加载调度器中的任务
	if err := s.reloadScheduler(); err != nil {
		log.Printf("重新加载调度器失败: %v", err)
		// 不返回错误，因为数据库已经更新成功
	}

	return nil
}

// validateCronExpression 验证cron表达式格式
func (s *ScheduledTaskService) validateCronExpression(cronExpr string) error {
	// 检查是否是6段式（包含秒）
	parts := strings.Fields(cronExpr)
	if len(parts) != 6 {
		return fmt.Errorf("cron表达式必须包含6个字段（秒 分 时 日 月 周）")
	}

	// 使用支持秒的cron解析器验证表达式
	parser := cron.NewParser(cron.Second | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	_, err := parser.Parse(cronExpr)
	if err != nil {
		return err
	}

	return nil
}

// DeleteTask 删除任务
func (s *ScheduledTaskService) DeleteTask(taskID uint) error {
	// 检查任务是否存在
	var task models.ScheduledTask
	if err := database.DB.First(&task, taskID).Error; err != nil {
		return fmt.Errorf("任务不存在")
	}

	// 软删除任务
	if err := database.DB.Delete(&task).Error; err != nil {
		return fmt.Errorf("删除任务失败: %v", err)
	}

	// 重新加载调度器以移除已删除的任务
	if err := s.reloadScheduler(); err != nil {
		log.Printf("删除任务后重新加载调度器失败: %v", err)
		// 不返回错误，因为任务已经删除成功
	}

	log.Printf("任务 %d (%s) 删除成功", task.ID, task.Name)
	return nil
}

// reloadScheduler 重新加载调度器
func (s *ScheduledTaskService) reloadScheduler() error {
	// 获取全局调度器实例
	scheduler := GetGlobalScheduler()
	if scheduler == nil {
		log.Println("全局调度器实例不存在，跳过重新加载")
		return nil
	}

	// 调用调度器的重新加载方法
	if err := scheduler.ReloadTasks(); err != nil {
		return fmt.Errorf("重新加载调度器失败: %v", err)
	}

	log.Println("定时任务调度器重新加载成功")
	return nil
}

// ClearTaskLogs 清空任务日志
func (s *ScheduledTaskService) ClearTaskLogs(taskID uint) error {
	// 检查任务是否存在
	var task models.ScheduledTask
	if err := database.DB.First(&task, taskID).Error; err != nil {
		return fmt.Errorf("任务不存在")
	}

	// 删除该任务的所有日志
	result := database.DB.Where("task_id = ?", taskID).Delete(&models.ScheduledTaskLog{})
	if result.Error != nil {
		return fmt.Errorf("清空任务日志失败: %v", result.Error)
	}

	log.Printf("任务 %d (%s) 的日志已清空，共删除 %d 条记录", task.ID, task.Name, result.RowsAffected)
	return nil
}

// ClearAllGitHubTaskLogs 清空所有GitHub任务日志
func (s *ScheduledTaskService) ClearAllGitHubTaskLogs() error {
	// 删除所有GitHub任务的日志
	result := database.DB.Where("task_id IN (SELECT id FROM scheduled_tasks WHERE type = ?)",
		models.TaskTypeGitHubSync).Delete(&models.ScheduledTaskLog{})
	if result.Error != nil {
		return fmt.Errorf("清空GitHub任务日志失败: %v", result.Error)
	}

	log.Printf("所有GitHub任务的日志已清空，共删除 %d 条记录", result.RowsAffected)
	return nil
}

// CleanupOldTaskLogs 清理一个月之前的任务日志
func (s *ScheduledTaskService) CleanupOldTaskLogs() (int64, error) {
	// 计算一个月前的时间
	oneMonthAgo := time.Now().AddDate(0, -1, 0)

	// 删除一个月之前的日志
	result := database.DB.Where("created_at < ?", oneMonthAgo).Delete(&models.ScheduledTaskLog{})
	if result.Error != nil {
		return 0, fmt.Errorf("清理旧任务日志失败: %v", result.Error)
	}

	log.Printf("已清理 %d 条一个月之前的任务日志", result.RowsAffected)
	return result.RowsAffected, nil
}
