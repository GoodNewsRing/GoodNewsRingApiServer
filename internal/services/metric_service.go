package services

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

type MetricService struct{}

func NewMetricService() *MetricService {
	return &MetricService{}
}

func (s *MetricService) CreateMetric(metric *models.Metric) error {
	// 创建指标
	if err := database.DB.Create(metric).Error; err != nil {
		return err
	}

	// 如果是HTTP Pull类型的指标，创建对应的定时任务
	if err := s.manageHttpPullTask(metric, "create"); err != nil {
		// 记录错误但不影响指标创建
		fmt.Printf("创建HTTP Pull任务失败: %v\n", err)
	}

	return nil
}

func (s *MetricService) GetMetricByID(metricID uint) (*models.Metric, error) {
	var metric models.Metric
	if err := database.DB.Preload("Product").Preload("Reports").First(&metric, metricID).Error; err != nil {
		return nil, err
	}
	return &metric, nil
}

func (s *MetricService) GetProductMetrics(productID uint) ([]models.Metric, error) {
	var metrics []models.Metric
	err := database.DB.Preload("Reports").Where("product_id = ?", productID).Find(&metrics).Error
	return metrics, err
}

// GetProductMetricsWithLatestData 获取产品指标及其最新数据
func (s *MetricService) GetProductMetricsWithLatestData(productID uint) ([]models.Metric, error) {
	var metrics []models.Metric

	// 获取产品的所有启用的指标
	err := database.DB.Where("product_id = ? AND enabled = ?", productID, true).Find(&metrics).Error
	if err != nil {
		return nil, err
	}

	// 为每个指标获取最新的报告数据
	for i := range metrics {
		var latestReport models.MetricReport
		err := database.DB.Where("metric_id = ?", metrics[i].ID).
			Order("created_at DESC").
			First(&latestReport).Error

		if err == nil {
			// 如果找到了最新报告，将其添加到Reports中
			metrics[i].Reports = []models.MetricReport{latestReport}
		} else {
			// 如果没有找到报告，Reports为空
			metrics[i].Reports = []models.MetricReport{}
		}
	}

	return metrics, nil
}

func (s *MetricService) ReportMetric(report *models.MetricReport) error {
	// 获取上一次的报告来计算变化量
	var lastReport models.MetricReport
	if err := database.DB.Where("metric_id = ?", report.MetricID).Order("created_at DESC").First(&lastReport).Error; err == nil {
		report.Change = report.Value - lastReport.Value
	} else {
		report.Change = 0
	}

	return database.DB.Create(report).Error
}

func (s *MetricService) GetMetricHistory(metricID uint, days int) ([]models.MetricReport, error) {
	var reports []models.MetricReport
	startDate := time.Now().AddDate(0, 0, -days)

	err := database.DB.Where("metric_id = ? AND created_at >= ?", metricID, startDate).
		Order("created_at ASC").
		Find(&reports).Error

	return reports, err
}

func (s *MetricService) GetProductMetricsHistory(productID uint, days int) (map[uint][]models.MetricReport, error) {
	// 获取产品的所有指标
	metrics, err := s.GetProductMetrics(productID)
	if err != nil {
		return nil, err
	}

	history := make(map[uint][]models.MetricReport)
	startDate := time.Now().AddDate(0, 0, -days)

	for _, metric := range metrics {
		var reports []models.MetricReport
		err := database.DB.Where("metric_id = ? AND created_at >= ?", metric.ID, startDate).
			Order("created_at ASC").
			Find(&reports).Error
		if err != nil {
			return nil, err
		}
		history[metric.ID] = reports
	}

	return history, nil
}

// UpdateMetric 更新指标信息
func (s *MetricService) UpdateMetric(metricID uint, metric *models.Metric) error {
	// 获取原始指标信息
	var oldMetric models.Metric
	if err := database.DB.First(&oldMetric, metricID).Error; err != nil {
		return err
	}

	// 更新指标
	if err := database.DB.Model(&models.Metric{}).Where("id = ?", metricID).Updates(metric).Error; err != nil {
		return err
	}

	// 获取更新后的指标信息
	var updatedMetric models.Metric
	if err := database.DB.First(&updatedMetric, metricID).Error; err != nil {
		return err
	}

	// 管理HTTP Pull任务
	if err := s.manageHttpPullTask(&updatedMetric, "update"); err != nil {
		fmt.Printf("更新HTTP Pull任务失败: %v\n", err)
	}

	return nil
}

// DeleteMetric 删除指标（软删除）
func (s *MetricService) DeleteMetric(metricID uint) error {
	// 获取指标信息
	var metric models.Metric
	if err := database.DB.First(&metric, metricID).Error; err != nil {
		return err
	}

	// 删除对应的定时任务
	if err := s.manageHttpPullTask(&metric, "delete"); err != nil {
		fmt.Printf("删除HTTP Pull任务失败: %v\n", err)
	}

	// 删除指标
	return database.DB.Delete(&models.Metric{}, metricID).Error
}

// ToggleMetricStatus 切换指标状态（启用/禁用）
func (s *MetricService) ToggleMetricStatus(metricID uint, enabled bool) error {
	return database.DB.Model(&models.Metric{}).Where("id = ?", metricID).Update("enabled", enabled).Error
}

// GetUserActiveMetricsCount 获取用户的活跃指标数量（有数据上报的指标）
func (s *MetricService) GetUserActiveMetricsCount(userID uint) (int, error) {
	var count int64

	// 获取用户参与的所有产品ID
	var productIDs []uint
	err := database.DB.Model(&models.Product{}).
		Select("products.id").
		Joins("LEFT JOIN product_members ON products.id = product_members.product_id").
		Where("product_members.user_id = ? OR products.owner_id = ?", userID, userID).
		Group("products.id").
		Pluck("id", &productIDs).Error

	if err != nil {
		return 0, err
	}

	if len(productIDs) == 0 {
		return 0, nil
	}

	// 统计这些产品中有数据上报的指标数量
	err = database.DB.Model(&models.Metric{}).
		Joins("INNER JOIN metric_reports ON metrics.id = metric_reports.metric_id").
		Where("metrics.product_id IN ?", productIDs).
		Group("metrics.id").
		Count(&count).Error

	return int(count), err
}

// GetUserMonthlyGrowth 获取用户的本月增长百分比
func (s *MetricService) GetUserMonthlyGrowth(userID uint) (float64, error) {
	// 获取用户参与的所有产品ID
	var productIDs []uint
	err := database.DB.Model(&models.Product{}).
		Select("products.id").
		Joins("LEFT JOIN product_members ON products.id = product_members.product_id").
		Where("product_members.user_id = ? OR products.owner_id = ?", userID, userID).
		Group("products.id").
		Pluck("id", &productIDs).Error

	if err != nil {
		return 0, err
	}

	if len(productIDs) == 0 {
		return 0, nil
	}

	// 计算本月和上月的指标总值
	now := time.Now()
	thisMonthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	lastMonthStart := thisMonthStart.AddDate(0, -1, 0)

	// 本月的指标总值
	var thisMonthSum float64
	err = database.DB.Model(&models.MetricReport{}).
		Where("product_id IN ? AND created_at >= ?", productIDs, thisMonthStart).
		Select("COALESCE(SUM(value), 0)").
		Scan(&thisMonthSum).Error

	if err != nil {
		return 0, err
	}

	// 上月的指标总值
	var lastMonthSum float64
	err = database.DB.Model(&models.MetricReport{}).
		Where("product_id IN ? AND created_at >= ? AND created_at < ?", productIDs, lastMonthStart, thisMonthStart).
		Select("COALESCE(SUM(value), 0)").
		Scan(&lastMonthSum).Error

	if err != nil {
		return 0, err
	}

	// 计算增长百分比
	if lastMonthSum == 0 {
		if thisMonthSum > 0 {
			return 100.0, nil // 从0增长到有值，返回100%
		}
		return 0, nil
	}

	growth := ((thisMonthSum - lastMonthSum) / lastMonthSum) * 100
	return growth, nil
}

// GetUserRecentMetrics 获取用户最近创建的指标
func (s *MetricService) GetUserRecentMetrics(userID uint, limit int) ([]models.Metric, error) {
	var metrics []models.Metric

	// 获取用户参与的所有产品ID
	var productIDs []uint
	err := database.DB.Model(&models.Product{}).
		Select("products.id").
		Joins("LEFT JOIN product_members ON products.id = product_members.product_id").
		Where("product_members.user_id = ? OR products.owner_id = ?", userID, userID).
		Group("products.id").
		Pluck("id", &productIDs).Error

	if err != nil {
		return metrics, err
	}

	if len(productIDs) == 0 {
		return metrics, nil
	}

	err = database.DB.Preload("Product").
		Where("product_id IN ?", productIDs).
		Order("created_at DESC").
		Limit(limit).
		Find(&metrics).Error

	return metrics, err
}

// GetUserRecentReports 获取用户最近的指标报告
func (s *MetricService) GetUserRecentReports(userID uint, limit int) ([]models.MetricReport, error) {
	var reports []models.MetricReport

	err := database.DB.Preload("Metric").Preload("Metric.Product").
		Where("user_id = ?", userID).
		Order("created_at DESC").
		Limit(limit).
		Find(&reports).Error

	return reports, err
}

// manageHttpPullTask 管理HTTP Pull指标的定时任务
func (s *MetricService) manageHttpPullTask(metric *models.Metric, action string) error {
	// 检查是否为HTTP Pull类型的指标
	if metric.Type != "http_api" {
		return nil // 不是HTTP API类型，无需处理
	}

	// 解析配置
	var config struct {
		Mode         string `json:"mode"`
		PullInterval string `json:"pullInterval"`
	}
	if err := json.Unmarshal([]byte(metric.Config), &config); err != nil {
		return nil // 配置错误，跳过
	}

	if config.Mode != "pull" {
		return nil // 不是pull模式，无需处理
	}

	taskName := fmt.Sprintf("HTTP Pull - %s", metric.Name)

	switch action {
	case "create":
		return s.createHttpPullTaskForMetric(metric, taskName, config.PullInterval)
	case "update":
		return s.updateHttpPullTaskForMetric(metric, taskName, config.PullInterval)
	case "delete":
		return s.deleteHttpPullTaskForMetric(taskName)
	default:
		return fmt.Errorf("不支持的操作: %s", action)
	}
}

// createHttpPullTaskForMetric 为指标创建HTTP Pull任务
func (s *MetricService) createHttpPullTaskForMetric(metric *models.Metric, taskName, pullInterval string) error {
	// 检查任务是否已存在
	var existingTask models.ScheduledTask
	if err := database.DB.Where("name = ? AND type = ?", taskName, models.TaskTypeHttpPull).
		First(&existingTask).Error; err == nil {
		return nil // 任务已存在，跳过
	}

	// 解析拉取间隔
	httpPullService := NewHttpPullService()
	interval, err := httpPullService.ParsePullInterval(pullInterval)
	if err != nil {
		return fmt.Errorf("解析拉取间隔失败: %v", err)
	}

	// 生成cron表达式
	taskService := NewScheduledTaskService()
	cronExpr := taskService.generateCronFromInterval(interval)

	// 创建任务
	task := models.ScheduledTask{
		Name:        taskName,
		Type:        models.TaskTypeHttpPull,
		Description: fmt.Sprintf("定期拉取指标 %s 的HTTP API数据", metric.Name),
		CronExpr:    cronExpr,
		Status:      models.TaskStatusActive,
		Config:      fmt.Sprintf(`{"metric_id": %d}`, metric.ID),
	}

	return database.DB.Create(&task).Error
}

// updateHttpPullTaskForMetric 更新指标的HTTP Pull任务
func (s *MetricService) updateHttpPullTaskForMetric(metric *models.Metric, taskName, pullInterval string) error {
	// 查找现有任务
	var existingTask models.ScheduledTask
	if err := database.DB.Where("name = ? AND type = ?", taskName, models.TaskTypeHttpPull).
		First(&existingTask).Error; err != nil {
		// 任务不存在，创建新任务
		return s.createHttpPullTaskForMetric(metric, taskName, pullInterval)
	}

	// 解析拉取间隔
	httpPullService := NewHttpPullService()
	interval, err := httpPullService.ParsePullInterval(pullInterval)
	if err != nil {
		return fmt.Errorf("解析拉取间隔失败: %v", err)
	}

	// 生成新的cron表达式
	taskService := NewScheduledTaskService()
	cronExpr := taskService.generateCronFromInterval(interval)

	// 更新任务
	updates := map[string]interface{}{
		"name":        taskName,
		"description": fmt.Sprintf("定期拉取指标 %s 的HTTP API数据", metric.Name),
		"cron_expr":   cronExpr,
		"config":      fmt.Sprintf(`{"metric_id": %d}`, metric.ID),
	}

	return database.DB.Model(&existingTask).Updates(updates).Error
}

// deleteHttpPullTaskForMetric 删除指标的HTTP Pull任务
func (s *MetricService) deleteHttpPullTaskForMetric(taskName string) error {
	return database.DB.Where("name = ? AND type = ?", taskName, models.TaskTypeHttpPull).
		Delete(&models.ScheduledTask{}).Error
}
