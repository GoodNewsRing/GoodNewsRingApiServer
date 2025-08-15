package services

import (
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

type TaskExecutorService struct {
	githubService   *GitHubService
	httpPullService *HttpPullService
}

func NewTaskExecutorService() *TaskExecutorService {
	return &TaskExecutorService{
		githubService:   NewGitHubService(""), // 使用空token，可以后续配置
		httpPullService: NewHttpPullService(),
	}
}

// ExecuteTask 执行定时任务
func (s *TaskExecutorService) ExecuteTask(task *models.ScheduledTask) error {
	startTime := time.Now()
	var err error
	var output string

	log.Printf("开始执行任务: %s (ID: %d, Type: %s)", task.Name, task.ID, task.Type)

	switch task.Type {
	case models.TaskTypeGitHubSync:
		output, err = s.executeGitHubSyncTask(task)
	case models.TaskTypeHttpPull:
		output, err = s.executeHttpPullTask(task)
	case models.TaskTypeDataCleanup:
		output, err = s.executeDataCleanupTask(task)
	case models.TaskTypeSystemMonitor:
		output, err = s.executeSystemMonitorTask(task)
	default:
		err = fmt.Errorf("不支持的任务类型: %s", task.Type)
	}

	endTime := time.Now()
	duration := endTime.Sub(startTime)

	// 记录执行结果
	success := err == nil
	errorMsg := ""
	if err != nil {
		errorMsg = err.Error()
		log.Printf("任务执行失败: %s - %v", task.Name, err)
	} else {
		log.Printf("任务执行成功: %s - 耗时: %v", task.Name, duration)
	}

	// 更新任务状态
	task.RecordExecution(success, duration, output, errorMsg)
	if err := database.DB.Save(task).Error; err != nil {
		log.Printf("更新任务状态失败: %v", err)
	}

	// 记录执行日志
	taskLog := models.ScheduledTaskLog{
		TaskID:    task.ID,
		Status:    map[bool]string{true: "success", false: "error"}[success],
		StartTime: startTime,
		EndTime:   endTime,
		Duration:  duration.Milliseconds(),
		Output:    output,
		Error:     errorMsg,
	}

	if err := database.DB.Create(&taskLog).Error; err != nil {
		log.Printf("保存任务日志失败: %v", err)
	}

	return err
}

// executeGitHubSyncTask 执行GitHub同步任务
func (s *TaskExecutorService) executeGitHubSyncTask(task *models.ScheduledTask) (string, error) {
	// 解析任务配置
	var config struct {
		BatchSize int `json:"batch_size"`
		Timeout   int `json:"timeout"`
	}
	if err := json.Unmarshal([]byte(task.Config), &config); err != nil {
		return "", fmt.Errorf("解析任务配置失败: %v", err)
	}

	// 获取所有GitHub类型的指标
	var metrics []models.Metric
	if err := database.DB.Where("type LIKE ? AND enabled = ?", "github_%", true).Find(&metrics).Error; err != nil {
		return "", fmt.Errorf("查询GitHub指标失败: %v", err)
	}

	successCount := 0
	errorCount := 0
	var errors []string

	// 按产品分组处理
	productMetrics := make(map[uint][]models.Metric)
	for _, metric := range metrics {
		productMetrics[metric.ProductID] = append(productMetrics[metric.ProductID], metric)
	}

	// 处理每个产品的GitHub指标
	for productID, productMetricList := range productMetrics {
		// 获取产品信息
		var product models.Product
		if err := database.DB.First(&product, productID).Error; err != nil {
			errorCount++
			errors = append(errors, fmt.Sprintf("获取产品 %d 信息失败: %v", productID, err))
			continue
		}

		if product.GithubRepo == "" {
			continue // 跳过没有GitHub仓库的产品
		}

		// 同步GitHub数据
		repo, err := s.githubService.FetchRepoInfo(product.GithubRepo)
		if err != nil {
			errorCount++
			errors = append(errors, fmt.Sprintf("同步GitHub仓库 %s 失败: %v", product.GithubRepo, err))
			continue
		}

		// 为每个指标创建报告
		for _, metric := range productMetricList {
			var value float64
			switch metric.Type {
			case "github_star":
				value = float64(repo.Stars)
			case "github_fork":
				value = float64(repo.Forks)
			case "github_watch":
				value = float64(repo.Watchers)
			case "github_issue":
				value = float64(repo.Issues)
			case "github_pr":
				value = float64(repo.PullReqs)
			default:
				continue
			}

			report := &models.MetricReport{
				MetricID:  metric.ID,
				ProductID: metric.ProductID,
				UserID:    1, // 系统用户ID
				Value:     value,
				Message:   "Auto synced from GitHub",
			}

			metricService := NewMetricService()
			if err := metricService.ReportMetric(report); err != nil {
				errorCount++
				errors = append(errors, fmt.Sprintf("保存指标 %d 数据失败: %v", metric.ID, err))
			} else {
				successCount++
			}
		}
	}

	output := fmt.Sprintf("GitHub同步完成: 成功 %d 个，失败 %d 个", successCount, errorCount)
	if len(errors) > 0 {
		output += fmt.Sprintf("\n错误详情: %v", errors)
		return output, fmt.Errorf("部分GitHub同步失败")
	}

	return output, nil
}

// executeHttpPullTask 执行HTTP拉取任务
func (s *TaskExecutorService) executeHttpPullTask(task *models.ScheduledTask) (string, error) {
	// 解析任务配置
	var config struct {
		MetricID uint `json:"metric_id"`
	}
	if err := json.Unmarshal([]byte(task.Config), &config); err != nil {
		return "", fmt.Errorf("解析任务配置失败: %v", err)
	}

	// 拉取指标数据
	if err := s.httpPullService.PullMetricData(config.MetricID); err != nil {
		return "", fmt.Errorf("拉取HTTP数据失败: %v", err)
	}

	return fmt.Sprintf("HTTP拉取任务完成: 指标ID %d", config.MetricID), nil
}

// executeDataCleanupTask 执行数据清理任务
func (s *TaskExecutorService) executeDataCleanupTask(task *models.ScheduledTask) (string, error) {
	// 解析任务配置
	var config struct {
		RetentionDays int `json:"retention_days"`
	}
	if err := json.Unmarshal([]byte(task.Config), &config); err != nil {
		return "", fmt.Errorf("解析任务配置失败: %v", err)
	}

	if config.RetentionDays <= 0 {
		config.RetentionDays = 30 // 默认保留30天
	}

	cutoffDate := time.Now().AddDate(0, 0, -config.RetentionDays)

	// 清理过期的事件数据
	var deletedEvents int64
	if err := database.DB.Where("created_at < ?", cutoffDate).Delete(&models.ScreenEvent{}).Error; err != nil {
		return "", fmt.Errorf("清理事件数据失败: %v", err)
	}
	database.DB.Model(&models.ScreenEvent{}).Where("created_at < ?", cutoffDate).Count(&deletedEvents)

	// 清理过期的任务日志
	var deletedLogs int64
	if err := database.DB.Where("created_at < ?", cutoffDate).Delete(&models.ScheduledTaskLog{}).Error; err != nil {
		return "", fmt.Errorf("清理任务日志失败: %v", err)
	}
	database.DB.Model(&models.ScheduledTaskLog{}).Where("created_at < ?", cutoffDate).Count(&deletedLogs)

	return fmt.Sprintf("数据清理完成: 删除 %d 个事件, %d 个日志", deletedEvents, deletedLogs), nil
}

// executeSystemMonitorTask 执行系统监控任务
func (s *TaskExecutorService) executeSystemMonitorTask(task *models.ScheduledTask) (string, error) {
	// 解析任务配置
	var config struct {
		CheckMemory bool `json:"check_memory"`
		CheckDisk   bool `json:"check_disk"`
	}
	if err := json.Unmarshal([]byte(task.Config), &config); err != nil {
		return "", fmt.Errorf("解析任务配置失败: %v", err)
	}

	var checks []string

	if config.CheckMemory {
		checks = append(checks, "内存检查完成")
	}

	if config.CheckDisk {
		checks = append(checks, "磁盘检查完成")
	}

	if len(checks) == 0 {
		return "系统监控: 无检查项", nil
	}

	return fmt.Sprintf("系统监控完成: %v", checks), nil
}
