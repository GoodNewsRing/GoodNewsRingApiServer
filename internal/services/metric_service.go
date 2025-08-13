package services

import (
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

type MetricService struct{}

func NewMetricService() *MetricService {
	return &MetricService{}
}

func (s *MetricService) CreateMetric(metric *models.Metric) error {
	return database.DB.Create(metric).Error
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
