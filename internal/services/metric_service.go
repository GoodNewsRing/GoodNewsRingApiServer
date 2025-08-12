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