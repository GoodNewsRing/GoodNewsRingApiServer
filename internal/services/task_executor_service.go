package services

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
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
	case models.TaskTypeHttpPullBatch:
		output, err = s.executeHttpPullBatchTask(task)
	case models.TaskTypeLogCleanup:
		output, err = s.executeLogCleanupTask(task)
	case models.TaskTypeGuestDataReset:
		output, err = s.executeGuestDataResetTask(task)
	case models.TaskTypeDailyDigest:
		output, err = s.executeDailyDigestTask(task)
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

	// 执行日志清理（无论任务成功还是失败都要清理）
	s.cleanupOldLogs()

	return err
}

// recordDetailedTaskLog 记录详细的任务日志（用于仓库级别的日志记录）
func (s *TaskExecutorService) recordDetailedTaskLog(taskID uint, status, output, errorMsg string, startTime, endTime time.Time) {
	taskLog := models.ScheduledTaskLog{
		TaskID:    taskID,
		Status:    status,
		StartTime: startTime,
		EndTime:   endTime,
		Duration:  endTime.Sub(startTime).Milliseconds(),
		Output:    output,
		Error:     errorMsg,
	}

	if err := database.DB.Create(&taskLog).Error; err != nil {
		log.Printf("保存详细任务日志失败: %v", err)
	}
}

// cleanupOldLogs 清理过期的任务日志
func (s *TaskExecutorService) cleanupOldLogs() {
	// 获取日志保留天数配置
	// AppConfig 在 LoadConfig 之前可能为 nil（例如单元测试），这里做防御性判空。
	retentionDays := 30
	if config.AppConfig != nil {
		retentionDays = config.AppConfig.LogRetentionDays
	}
	if retentionDays <= 0 {
		retentionDays = 30 // 默认30天
	}

	// 计算截止时间
	cutoffTime := time.Now().AddDate(0, 0, -retentionDays)

	log.Printf("开始清理 %s 之前的任务日志", cutoffTime.Format("2006-01-02 15:04:05"))

	// 先统计要删除的日志数量
	var count int64
	if err := database.DB.Model(&models.ScheduledTaskLog{}).Where("created_at < ?", cutoffTime).Count(&count).Error; err != nil {
		log.Printf("统计过期日志数量失败: %v", err)
		return
	}

	if count == 0 {
		log.Printf("没有需要清理的过期日志")
		return
	}

	// 执行删除操作
	result := database.DB.Where("created_at < ?", cutoffTime).Delete(&models.ScheduledTaskLog{})
	if result.Error != nil {
		log.Printf("清理过期日志失败: %v", result.Error)
		return
	}

	log.Printf("成功清理 %d 条过期日志（保留期: %d 天）", result.RowsAffected, retentionDays)

	// 检查日志表大小（可选的监控信息）
	s.checkLogTableSize()
}

// checkLogTableSize 检查日志表大小
func (s *TaskExecutorService) checkLogTableSize() {
	var count int64
	if err := database.DB.Model(&models.ScheduledTaskLog{}).Count(&count).Error; err != nil {
		log.Printf("检查日志表大小失败: %v", err)
		return
	}

	log.Printf("当前日志表记录数: %d", count)

	// 如果日志数量过多，发出警告
	if count > 1000000 { // 100万条记录
		log.Printf("警告: 日志表记录数过多 (%d)，建议检查日志保留期配置", count)
	}
}

// CleanupOldLogsPublic 公共的日志清理方法（用于测试和手动清理）
func (s *TaskExecutorService) CleanupOldLogsPublic() {
	s.cleanupOldLogs()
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
		repoStartTime := time.Now()

		// 获取产品信息
		var product models.Product
		if err := database.DB.First(&product, productID).Error; err != nil {
			errorCount++
			errors = append(errors, fmt.Sprintf("获取产品 %d 信息失败: %v", productID, err))

			// 记录仓库级别的错误日志
			s.recordDetailedTaskLog(task.ID, "error",
				fmt.Sprintf("产品 %d: 获取产品信息失败", productID),
				fmt.Sprintf("获取产品 %d 信息失败: %v", productID, err),
				repoStartTime, time.Now())
			continue
		}

		if product.GithubRepo == "" {
			// 记录跳过的仓库日志
			s.recordDetailedTaskLog(task.ID, "success",
				fmt.Sprintf("产品 %s: 跳过（无GitHub仓库配置）", product.Name),
				"", repoStartTime, time.Now())
			continue
		}

		// 同步GitHub数据
		repo, err := s.githubService.FetchRepoInfoWithUserToken(product.GithubRepo, productID)
		if err != nil {
			errorCount++
			errors = append(errors, fmt.Sprintf("同步GitHub仓库 %s 失败: %v", product.GithubRepo, err))

			// 仓库级告警：一个仓库坏掉时该产品的 GitHub 指标全部停更，按产品记一条。
			ReportPullFailureBestEffort(database.DB, PullFailureEvent{
				ProductID: productID,
				Source:    models.PullSourceGitHubSync,
				Repo:      product.GithubRepo,
				Err:       err,
			})

			// 记录仓库级别的错误日志
			s.recordDetailedTaskLog(task.ID, "error",
				fmt.Sprintf("仓库 %s: 同步失败", product.GithubRepo),
				fmt.Sprintf("同步GitHub仓库 %s 失败: %v", product.GithubRepo, err),
				repoStartTime, time.Now())
			continue
		}

		// 同步成功：若该产品此前处于「同步连续失败」告警，这里写「已恢复」并闭环。
		ReportPullSuccessBestEffort(database.DB, PullFailureEvent{
			ProductID: productID,
			Source:    models.PullSourceGitHubSync,
			Repo:      product.GithubRepo,
		})

		// 统计当前仓库的指标处理结果
		repoSuccessCount := 0
		repoErrorCount := 0
		var repoErrors []string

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

			// 报告人记产品 owner 而不是写死的 1：租户隔离后，user_id=1 可能是别人
			// 或根本不存在，报表按用户聚合时会串号。
			report := &models.MetricReport{
				MetricID:  metric.ID,
				ProductID: metric.ProductID,
				UserID:    product.OwnerID,
				Value:     value,
				Message:   "Auto synced from GitHub",
			}

			metricService := NewMetricService()
			if err := metricService.ReportMetric(report); err != nil {
				errorCount++
				repoErrorCount++
				errorMsg := fmt.Sprintf("保存指标 %s 数据失败: %v", metric.Name, err)
				errors = append(errors, errorMsg)
				repoErrors = append(repoErrors, errorMsg)
			} else {
				successCount++
				repoSuccessCount++
			}
		}

		// 记录仓库级别的详细日志
		repoEndTime := time.Now()
		status := "success"
		var repoErrorMsg string

		if repoErrorCount > 0 {
			status = "error"
			repoErrorMsg = fmt.Sprintf("部分指标处理失败: %v", repoErrors)
		}

		output := fmt.Sprintf("仓库 %s: 处理 %d 个指标，成功 %d 个，失败 %d 个 | Stars: %d, Forks: %d, Watchers: %d, Issues: %d, PRs: %d",
			product.GithubRepo, len(productMetricList), repoSuccessCount, repoErrorCount,
			repo.Stars, repo.Forks, repo.Watchers, repo.Issues, repo.PullReqs)

		s.recordDetailedTaskLog(task.ID, status, output, repoErrorMsg, repoStartTime, repoEndTime)
	}

	output := fmt.Sprintf("GitHub同步完成: 成功 %d 个，失败 %d 个", successCount, errorCount)
	if len(errors) > 0 {
		output += fmt.Sprintf("\n错误详情: %v", errors)
		return output, fmt.Errorf("部分GitHub同步失败")
	}

	return output, nil
}

// executeHttpPullBatchTask 执行HTTP批量拉取任务
func (s *TaskExecutorService) executeHttpPullBatchTask(task *models.ScheduledTask) (string, error) {
	// 解析任务配置
	var config struct {
		MaxConcurrency int `json:"max_concurrency"` // 最大并发数，默认为10
		Timeout        int `json:"timeout"`         // 超时时间（秒），默认为300
	}
	if err := json.Unmarshal([]byte(task.Config), &config); err != nil {
		return "", fmt.Errorf("解析任务配置失败: %v", err)
	}

	// 设置默认并发数
	if config.MaxConcurrency <= 0 {
		config.MaxConcurrency = 10
	}

	// 获取所有HTTP Pull类型的指标
	pullMetrics, err := s.httpPullService.GetHttpPullMetrics()
	if err != nil {
		return "", fmt.Errorf("获取HTTP Pull指标失败: %v", err)
	}

	// 过滤出需要处理的指标
	var metricsToProcess []models.Metric
	now := time.Now()

	for _, metric := range pullMetrics {
		// 解析指标配置
		var metricConfig struct {
			Mode         string `json:"mode"`
			PullInterval string `json:"pullInterval"`
		}
		if err := json.Unmarshal([]byte(metric.Config), &metricConfig); err != nil {
			log.Printf("跳过配置错误的指标 %d: %v", metric.ID, err)
			continue
		}

		if metricConfig.Mode != "pull" {
			continue // 跳过非pull模式的指标
		}

		// 解析拉取间隔
		interval, err := s.httpPullService.ParsePullInterval(metricConfig.PullInterval)
		if err != nil {
			log.Printf("跳过间隔配置错误的指标 %d: %v", metric.ID, err)
			continue
		}

		// 检查是否需要拉取（基于最后拉取时间和拉取间隔）
		if !s.shouldPullMetric(&metric, interval, now) {
			continue
		}

		metricsToProcess = append(metricsToProcess, metric)
	}

	if len(metricsToProcess) == 0 {
		return "HTTP批量拉取任务完成: 无需处理的指标", nil
	}

	log.Printf("开始批量处理 %d 个指标，最大并发: %d", len(metricsToProcess), config.MaxConcurrency)

	// 使用并发处理指标
	return s.processPullMetricsConcurrently(metricsToProcess, config.MaxConcurrency, now)
}

// processPullMetricsConcurrently 并发处理拉取指标
func (s *TaskExecutorService) processPullMetricsConcurrently(metrics []models.Metric, maxConcurrency int, now time.Time) (string, error) {
	// 创建工作通道和结果通道
	metricChan := make(chan models.Metric, len(metrics))
	resultChan := make(chan struct {
		success    bool
		error      string
		metricID   uint
		metricName string
	}, len(metrics))

	// 将指标放入通道
	for _, metric := range metrics {
		metricChan <- metric
	}
	close(metricChan)

	// 启动工作协程
	for i := 0; i < maxConcurrency; i++ {
		go func() {
			for metric := range metricChan {
				success := true
				var errorMsg string

				// 拉取指标数据
				if err := s.httpPullService.PullMetricData(metric.ID); err != nil {
					success = false
					errorMsg = err.Error()
					log.Printf("拉取指标 %s(ID:%d) 失败: %v", metric.Name, metric.ID, err)
					// 失败进站内信：连续 3 次或数据源明确报错才报，按 24h 去重。
					// 包在 goroutine 里，钩子内部只写库不做网络请求，不会拖慢其它指标。
					ReportPullFailureBestEffort(database.DB, PullFailureEvent{
						ProductID:  metric.ProductID,
						MetricID:   metric.ID,
						MetricName: metric.Name,
						Source:     models.PullSourceHttpPull,
						Err:        err,
					})
				} else {
					// 更新最后拉取时间
					metric.LastPullAt = &now
					if err := database.DB.Save(&metric).Error; err != nil {
						log.Printf("更新指标 %s(ID:%d) 最后拉取时间失败: %v", metric.Name, metric.ID, err)
					}
					log.Printf("成功拉取指标 %s(ID:%d)", metric.Name, metric.ID)
					// 成功也记：处于告警状态的拉取恢复后要写「已恢复」并闭环旧告警。
					ReportPullSuccessBestEffort(database.DB, PullFailureEvent{
						ProductID:  metric.ProductID,
						MetricID:   metric.ID,
						MetricName: metric.Name,
						Source:     models.PullSourceHttpPull,
					})
				}

				resultChan <- struct {
					success    bool
					error      string
					metricID   uint
					metricName string
				}{success, errorMsg, metric.ID, metric.Name}
			}
		}()
	}

	// 收集结果
	var successCount, errorCount int
	var errors []string

	for i := 0; i < len(metrics); i++ {
		result := <-resultChan
		if result.success {
			successCount++
		} else {
			errorCount++
			errors = append(errors, fmt.Sprintf("指标%s(ID:%d): %s", result.metricName, result.metricID, result.error))
		}
	}

	output := fmt.Sprintf("HTTP批量拉取任务完成: 处理 %d 个指标，成功 %d 个，失败 %d 个",
		len(metrics), successCount, errorCount)

	if len(errors) > 0 {
		// 限制错误信息长度，避免日志过长
		if len(errors) > 10 {
			output += fmt.Sprintf("\n错误详情(前10个): %v", errors[:10])
			output += fmt.Sprintf("\n...还有 %d 个错误", len(errors)-10)
		} else {
			output += fmt.Sprintf("\n错误详情: %v", errors)
		}

		if errorCount > 0 {
			return output, fmt.Errorf("部分HTTP拉取失败: %d/%d", errorCount, len(metrics))
		}
	}

	return output, nil
}

// shouldPullMetric 判断是否应该拉取指标数据
func (s *TaskExecutorService) shouldPullMetric(metric *models.Metric, interval time.Duration, now time.Time) bool {
	// 如果从未拉取过，则需要拉取
	if metric.LastPullAt == nil {
		return true
	}

	// 检查距离上次拉取是否已经超过间隔时间
	return now.Sub(*metric.LastPullAt) >= interval
}

// executeLogCleanupTask 执行日志清理任务
func (s *TaskExecutorService) executeLogCleanupTask(task *models.ScheduledTask) (string, error) {
	// 解析任务配置
	var config struct {
		RetentionDays int `json:"retention_days"`
	}
	if err := json.Unmarshal([]byte(task.Config), &config); err != nil {
		return "", fmt.Errorf("解析任务配置失败: %v", err)
	}

	// 设置默认保留天数
	if config.RetentionDays <= 0 {
		config.RetentionDays = 30 // 默认30天
	}

	// 计算截止时间
	cutoffTime := time.Now().AddDate(0, 0, -config.RetentionDays)

	log.Printf("开始清理 %s 之前的任务日志，保留期: %d 天", cutoffTime.Format("2006-01-02 15:04:05"), config.RetentionDays)

	// 先统计要删除的日志数量
	var count int64
	if err := database.DB.Model(&models.ScheduledTaskLog{}).Where("created_at < ?", cutoffTime).Count(&count).Error; err != nil {
		return "", fmt.Errorf("统计过期日志数量失败: %v", err)
	}

	if count == 0 {
		return fmt.Sprintf("日志清理完成: 无需清理的日志（保留期: %d 天）", config.RetentionDays), nil
	}

	// 执行删除操作
	result := database.DB.Where("created_at < ?", cutoffTime).Delete(&models.ScheduledTaskLog{})
	if result.Error != nil {
		return "", fmt.Errorf("清理过期日志失败: %v", result.Error)
	}

	output := fmt.Sprintf("日志清理完成: 成功清理 %d 条过期日志（保留期: %d 天）", result.RowsAffected, config.RetentionDays)
	log.Printf("%s", output)

	// 检查剩余日志数量
	var remainingCount int64
	if err := database.DB.Model(&models.ScheduledTaskLog{}).Count(&remainingCount).Error; err == nil {
		output += fmt.Sprintf("，剩余日志: %d 条", remainingCount)
		log.Printf("当前日志表记录数: %d", remainingCount)

		// 如果日志数量仍然过多，发出警告
		if remainingCount > 1000000 { // 100万条记录
			log.Printf("警告: 日志表记录数仍然过多 (%d)，建议调整日志保留期配置", remainingCount)
		}
	}

	return output, nil
}

// executeGuestDataResetTask 执行游客数据重置任务
func (s *TaskExecutorService) executeGuestDataResetTask(task *models.ScheduledTask) (string, error) {
	log.Printf("开始执行游客数据重置任务")

	// 查找Guest用户
	var guestUser models.User
	if err := database.DB.Where("username = ?", "Guest").First(&guestUser).Error; err != nil {
		return "", fmt.Errorf("未找到Guest用户: %v", err)
	}

	log.Printf("找到Guest用户: ID=%d, Email=%s", guestUser.ID, guestUser.Email)

	// 开始事务
	tx := database.DB.Begin()
	if tx.Error != nil {
		return "", fmt.Errorf("开始事务失败: %v", tx.Error)
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	var deletedProducts, deletedMetrics, deletedMembers, deletedReports, deletedPinnedProducts int64

	// 1. 查找并删除游客创建的产品（及其关联数据）
	var guestProducts []models.Product
	if err := tx.Where("owner_id = ?", guestUser.ID).Find(&guestProducts).Error; err != nil {
		tx.Rollback()
		return "", fmt.Errorf("查询游客产品失败: %v", err)
	}

	for _, product := range guestProducts {
		// 删除产品关联的指标
		var metricsCount int64
		if err := tx.Model(&models.Metric{}).Where("product_id = ?", product.ID).Count(&metricsCount).Error; err == nil {
			if err := tx.Where("product_id = ?", product.ID).Delete(&models.Metric{}).Error; err != nil {
				tx.Rollback()
				return "", fmt.Errorf("删除产品指标失败: %v", err)
			}
			deletedMetrics += metricsCount
		}

		// 删除产品团队成员关系
		var membersCount int64
		if err := tx.Model(&models.ProductMember{}).Where("product_id = ?", product.ID).Count(&membersCount).Error; err == nil {
			if err := tx.Where("product_id = ?", product.ID).Delete(&models.ProductMember{}).Error; err != nil {
				tx.Rollback()
				return "", fmt.Errorf("删除产品成员关系失败: %v", err)
			}
			deletedMembers += membersCount
		}

		// 删除产品的指标上报记录
		if err := tx.Where("product_id = ?", product.ID).Delete(&models.MetricReport{}).Error; err != nil {
			tx.Rollback()
			return "", fmt.Errorf("删除产品指标上报记录失败: %v", err)
		}

		// 删除产品的通知记录
		if err := tx.Where("product_id = ?", product.ID).Delete(&models.ProductNotification{}).Error; err != nil {
			tx.Rollback()
			return "", fmt.Errorf("删除产品通知记录失败: %v", err)
		}

		// 删除所有用户对此产品的pin记录
		var pinnedCount int64
		if err := tx.Model(&models.PinnedProduct{}).Where("product_id = ?", product.ID).Count(&pinnedCount).Error; err == nil {
			if err := tx.Where("product_id = ?", product.ID).Delete(&models.PinnedProduct{}).Error; err != nil {
				tx.Rollback()
				return "", fmt.Errorf("删除产品pin记录失败: %v", err)
			}
			deletedPinnedProducts += pinnedCount
		}

		// 删除产品本身
		if err := tx.Delete(&product).Error; err != nil {
			tx.Rollback()
			return "", fmt.Errorf("删除产品失败: %v", err)
		}
		deletedProducts++
	}

	// 2. 删除游客作为成员的产品关系
	var memberCount int64
	if err := tx.Model(&models.ProductMember{}).Where("user_id = ?", guestUser.ID).Count(&memberCount).Error; err == nil {
		if err := tx.Where("user_id = ?", guestUser.ID).Delete(&models.ProductMember{}).Error; err != nil {
			tx.Rollback()
			return "", fmt.Errorf("删除游客成员关系失败: %v", err)
		}
		deletedMembers += memberCount
	}

	// 3. 清理孤儿上报记录
	//
	// MetricReport 没有 reporter_id 字段，user_id 记的是「谁触发了上报」，不能据此
	// 判断数据归谁：GitHub 定时同步 / HTTP Pull / Push webhook / 手动同步历史上都把
	// user_id 写死成 1（见 event_service.go、http_pull_service.go、webhook_handler.go），
	// Guest 恰好是 id=1 时这些系统上报都会落进 Guest 名下（线上 Guest 就是 id=1）。
	// 真实产品上的上报一律保留，否则每零点都会把线上大屏的历史曲线删空
	//（2026-12-18 线上实际发生过：删掉了 107 条真实数据）。
	// 这里只清理「所属产品已不存在（含软删）」的孤儿上报。
	orphanCond := func(tx *gorm.DB) *gorm.DB {
		return tx.Where("product_id NOT IN (?)", tx.Model(&models.Product{}).Select("id"))
	}
	var orphanCount int64
	_ = orphanCond(tx.Model(&models.MetricReport{})).Count(&orphanCount)
	if err := orphanCond(tx).Delete(&models.MetricReport{}).Error; err != nil {
		tx.Rollback()
		return "", fmt.Errorf("清理孤儿指标上报记录失败: %v", err)
	}
	deletedReports += orphanCount

	// 4. 删除游客用户自己pin的产品记录
	var guestPinnedCount int64
	if err := tx.Model(&models.PinnedProduct{}).Where("user_id = ?", guestUser.ID).Count(&guestPinnedCount).Error; err == nil {
		if err := tx.Where("user_id = ?", guestUser.ID).Delete(&models.PinnedProduct{}).Error; err != nil {
			tx.Rollback()
			return "", fmt.Errorf("删除游客pin产品记录失败: %v", err)
		}
		deletedPinnedProducts += guestPinnedCount
	}

	// 5. 重置游客用户的最后登录时间
	now := time.Now()
	guestUser.LastLoginAt = &now
	if err := tx.Save(&guestUser).Error; err != nil {
		tx.Rollback()
		return "", fmt.Errorf("更新游客用户信息失败: %v", err)
	}

	// 提交事务
	if err := tx.Commit().Error; err != nil {
		return "", fmt.Errorf("提交事务失败: %v", err)
	}

	output := fmt.Sprintf("游客数据重置完成: 删除产品 %d 个，删除指标 %d 个，删除成员关系 %d 个，删除上报记录 %d 条，删除pin记录 %d 条",
		deletedProducts, deletedMetrics, deletedMembers, deletedReports, deletedPinnedProducts)
	log.Printf("%s", output)

	return output, nil
}

// executeDailyDigestTask 每分钟扫一遍「到点的摘要配置」，命中的产品各发一条摘要。
//
// 为什么是「每分钟扫」而不是「每个产品一个 cron 项」：产品的发送时间由用户在
// 通知配置里改，改一次就重建 cron 项会让调度表随配置漂移；按分钟比对 HH:MM
// 是无状态且自愈的——配置改了下一分钟自然生效。
func (s *TaskExecutorService) executeDailyDigestTask(task *models.ScheduledTask) (string, error) {
	svc := NewDigestService()
	dues, err := svc.DigestDueProducts(time.Now())
	if err != nil {
		return "", fmt.Errorf("查询待发摘要失败: %v", err)
	}
	if len(dues) == 0 {
		return "无需发送的摘要", nil
	}
	// 三种「发出去」的形态必须分开计数，不能合并成一个 sent：
	//   serverSent  → 服务端真的把消息交给外部渠道（用户一定能在收件箱里看到）
	//   localOnly   → 浏览器推送这类本地执行渠道，服务端不投递也不该判失败
	//   deferred*   → 夜间勿扰，窗口结束由 worker 补发
	// 旧实现一个 sent 兜底会把「只开了浏览器推送」的产品算成发送成功：
	// 任务日志说「摘要发送完成: 成功 1 个」，而服务端一条都没发出去。
	serverSent, localOnlyProducts, localOnlyChannels := 0, 0, 0
	failed, deferredProducts, deferredChannels := 0, 0, 0
	var errs []string
	for _, productID := range dues {
		res, err := svc.SendDigestForProduct(productID, time.Now())
		if err != nil {
			failed++
			if len(errs) < 3 {
				errs = append(errs, fmt.Sprintf("产品 %d: %v", productID, err))
			}
			continue
		}
		if res == nil {
			continue
		}
		if res.DeferredDigests > 0 {
			deferredChannels += res.DeferredDigests
		}
		if res.LocalOnly > 0 {
			localOnlyChannels += res.LocalOnly
		}
		// 「服务端送达」只看 ServerDelivered：本地执行渠道的送达由浏览器完成，
		// 服务端没有证据，把它算进「成功」就是在日志里说假话。
		if res.ServerDelivered > 0 {
			serverSent++
			continue
		}
		if res.LocalOnly > 0 && res.Failed == 0 {
			// 整产品的日报只有本地执行渠道：既不是服务端发送成功，也不是失败。
			localOnlyProducts++
			continue
		}
		if res.DeferredDigests > 0 && res.DeliveryError == "" {
			// 整产品的日报都被勿扰推迟：没有一条真正送达，不算成功。
			deferredProducts++
			continue
		}
		// 剩下的情况必须如实分开，不能笼统塞进一个「失败」：
		//   - 有渠道真失败了（Failed>0）：这是渠道坏了，要把它的错误原文带出来；
		//   - 既没有送达也没有失败：所有本该投递的渠道都被禁用/关掉了日报，
		//     产品级是「没有可投递的渠道」，不是「发送失败」。
		if res.Failed > 0 {
			failed++
			if len(errs) < 3 {
				msg := fmt.Sprintf("产品 %d: %d 个渠道发送失败", productID, res.Failed)
				if res.DeliveryError != "" {
					msg += "（" + res.DeliveryError + "）"
				}
				errs = append(errs, msg)
			}
			continue
		}
		failed++
		if len(errs) < 3 {
			errs = append(errs, fmt.Sprintf("产品 %d: 没有服务端可投递的日报渠道", productID))
		}
	}
	output := fmt.Sprintf("摘要发送完成: 服务端送达 %d 个产品，本地执行 %d 个产品，失败 %d 个",
		serverSent, localOnlyProducts, failed)
	if localOnlyChannels > 0 {
		// 本地执行不是失败也不是服务端送达：任务日志必须说清，否则运维只看失败的
		// 那个数字，会以为浏览器推送渠道每次日报都失败。
		output += fmt.Sprintf("（其中 %d 个渠道由浏览器本地送达，服务端未投递）", localOnlyChannels)
	}
	if deferredChannels > 0 {
		// 推迟不是失败：说清楚「没立即发是因为勿扰，窗口结束会补」，
		// 否则任务日志里「成功 1 个」加上渠道没收到，读起来像发了但其实没发。
		output += fmt.Sprintf("，另有 %d 个产品（%d 个渠道）因夜间勿扰推迟到窗口结束补发",
			deferredProducts, deferredChannels)
	}
	if len(errs) > 0 {
		output += "；" + strings.Join(errs, "；")
	}
	if serverSent == 0 && localOnlyProducts == 0 && deferredProducts == 0 && failed > 0 {
		return output, fmt.Errorf("所有摘要均发送失败")
	}
	return output, nil
}
