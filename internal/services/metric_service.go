package services

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

type MetricService struct{}

func NewMetricService() *MetricService {
	return &MetricService{}
}

func (s *MetricService) CreateMetric(metric *models.Metric) error {
	// 如果是HTTP API类型的指标，需要处理配置
	if metric.Type == "http_api" {
		if err := s.processHttpApiMetricConfig(metric); err != nil {
			return err
		}
	}

	// 创建指标
	if err := database.DB.Create(metric).Error; err != nil {
		return err
	}

	// 注意：HTTP Pull任务现在由统一的批量任务处理，不再为每个指标单独创建任务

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

// GetMetricsByType 根据类型获取指标
func (s *MetricService) GetMetricsByType(metricType string) ([]models.Metric, error) {
	var metrics []models.Metric
	err := database.DB.Where("type = ?", metricType).Find(&metrics).Error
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

// AudioConfig 音频配置结构
type AudioConfig struct {
	AudioFile  string `json:"audio_file"`
	AudioType  string `json:"audio_type"` // builtin, custom
	AlertType  string `json:"alert_type"` // speech, audio
	SpeechText string `json:"speech_text"`
	VoiceType  string `json:"voice_type"`
	HasCustom  bool   `json:"has_custom"` // 是否有自定义配置
}

// getAudioConfigForMetric 获取指标的音频配置
func (s *MetricService) getAudioConfigForMetric(metricID uint, change, oldValue, newValue float64) *AudioConfig {
	// 获取该指标的所有启用的提醒配置
	alertService := NewMetricAlertService()
	alerts, err := alertService.GetAlertsByMetricID(metricID)
	if err != nil {
		// 如果获取失败，返回默认配置
		return s.getDefaultAudioConfig(metricID)
	}

	// 查找符合触发条件的提醒配置
	for _, alert := range alerts {
		if !alert.Enabled {
			continue
		}

		// 检查触发条件
		triggered, err := alertService.CheckTriggerCondition(alert.TriggerCondition, newValue, oldValue)
		if err != nil || !triggered {
			continue
		}

		// 找到符合条件的提醒配置
		config := &AudioConfig{
			AlertType: alert.AlertType,
			HasCustom: true,
		}

		if alert.AlertType == "speech" {
			// 语音播报 - 替换变量
			variables := s.createAlertVariables(metricID, newValue, change)
			config.SpeechText = alertService.ReplaceVariables(alert.SpeechText, variables)
			config.VoiceType = alert.VoiceType
		} else if alert.AlertType == "audio" {
			// 音频播放
			config.AudioFile = alert.AudioFile
			config.AudioType = alert.AudioType
		}

		return config
	}

	// 没有找到自定义配置，返回默认配置
	return s.getDefaultAudioConfig(metricID)
}

// getDefaultAudioConfig 获取默认音频配置
func (s *MetricService) getDefaultAudioConfig(metricID uint) *AudioConfig {
	// 获取指标的默认音频文件
	var metric models.Metric
	if err := database.DB.First(&metric, metricID).Error; err != nil {
		return &AudioConfig{
			AudioFile: "",
			AudioType: "builtin",
			AlertType: "audio",
			HasCustom: false,
		}
	}

	return &AudioConfig{
		AudioFile: metric.AudioFile,
		AudioType: "builtin",
		AlertType: "audio",
		HasCustom: false,
	}
}

// createAlertVariables 创建提醒变量
func (s *MetricService) createAlertVariables(metricID uint, currentValue, changeValue float64) models.AlertVariables {
	// 获取指标信息
	var metric models.Metric
	database.DB.Preload("Product").First(&metric, metricID)

	variables := models.AlertVariables{
		MetricName:   metric.Name,
		ProductName:  "",
		CurrentValue: currentValue,
		ChangeValue:  changeValue,
		Timestamp:    time.Now().Format("2006-01-02 15:04:05"),
	}

	// 如果有产品信息，添加产品名称
	if metric.Product.ID != 0 {
		variables.ProductName = metric.Product.Name
	}

	// 如果是GitHub相关指标，尝试从配置中获取仓库名称
	if strings.HasPrefix(metric.Type, "github_") && metric.Config != "" {
		// 尝试解析配置中的仓库信息
		var config map[string]interface{}
		if err := json.Unmarshal([]byte(metric.Config), &config); err == nil {
			if repoName, ok := config["repo_name"].(string); ok && repoName != "" {
				variables.RepoName = repoName
			} else if repoURL, ok := config["repo_url"].(string); ok && repoURL != "" {
				// 从URL中提取仓库名称
				if strings.Contains(repoURL, "github.com/") {
					parts := strings.Split(repoURL, "github.com/")
					if len(parts) > 1 {
						variables.RepoName = strings.TrimSuffix(parts[1], ".git")
					}
				}
			}
		}
	}

	return variables
}

func (s *MetricService) ReportMetric(report *models.MetricReport) error {
	// 获取上一次的报告来计算变化量
	var lastReport models.MetricReport
	if err := database.DB.Where("metric_id = ?", report.MetricID).Order("created_at DESC").First(&lastReport).Error; err == nil {
		report.Change = report.Value - lastReport.Value
	} else {
		report.Change = 0
	}

	// 保存到数据库
	if err := database.DB.Create(report).Error; err != nil {
		return err
	}

	// 获取指标信息用于WebSocket通知
	var metric models.Metric
	if err := database.DB.First(&metric, report.MetricID).Error; err != nil {
		// 如果获取指标信息失败，仍然返回成功（数据已保存）
		return nil
	}

	// 创建screen event（如果有变化）
	if report.Change != 0 {
		screenEventService := NewScreenEventService()
		oldValue := report.Value - report.Change
		eventType := "metric_update"
		if report.Change > 0 {
			eventType = "metric_increase"
		} else {
			eventType = "metric_decrease"
		}

		// 检查是否有自定义的语音提醒配置
		audioConfig := s.getAudioConfigForMetric(report.MetricID, report.Change, oldValue, report.Value)

		// 转换为map以避免循环依赖
		var configInterface interface{}
		if audioConfig != nil {
			configInterface = map[string]interface{}{
				"alert_type":  audioConfig.AlertType,
				"audio_file":  audioConfig.AudioFile,
				"audio_type":  audioConfig.AudioType,
				"speech_text": audioConfig.SpeechText,
				"voice_type":  audioConfig.VoiceType,
				"has_custom":  audioConfig.HasCustom,
			}
		}

		err := screenEventService.CreateScreenEventWithAudioConfig(
			metric.ProductID,
			report.MetricID,
			eventType,
			metric.Name,
			oldValue,
			report.Value,
			report.Change,
			configInterface,
		)
		if err != nil {
			// 记录错误但不影响主流程
			fmt.Printf("创建screen event失败: %v\n", err)
		}
	}

	// 发送WebSocket通知
	if GlobalWebSocketBroadcaster != nil {
		updateMsg := map[string]interface{}{
			"type":        "metric_update",
			"metric_id":   report.MetricID,
			"metric_name": metric.Name,
			"new_value":   report.Value,
			"change":      report.Change,
			"message":     report.Message,
			"timestamp":   report.CreatedAt,
		}

		GlobalWebSocketBroadcaster(metric.ProductID, updateMsg)
	}

	// 发送外部通知（如果有变化）
	if report.Change != 0 {
		s.sendMetricChangeNotifications(metric, report)
	}

	return nil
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

	// 注意：HTTP Pull任务现在由统一的批量任务处理，不再为每个指标单独管理任务

	return nil
}

// DeleteMetric 删除指标（软删除）
func (s *MetricService) DeleteMetric(metricID uint) error {
	// 获取指标信息
	var metric models.Metric
	if err := database.DB.First(&metric, metricID).Error; err != nil {
		return err
	}

	// 注意：HTTP Pull任务现在由统一的批量任务处理，不再为每个指标单独管理任务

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

// processHttpApiMetricConfig 处理HTTP API指标的配置
func (s *MetricService) processHttpApiMetricConfig(metric *models.Metric) error {
	if metric.Config == "" {
		return nil
	}

	// 解析配置JSON
	var metricConfig map[string]interface{}
	if err := json.Unmarshal([]byte(metric.Config), &metricConfig); err != nil {
		return fmt.Errorf("invalid config JSON: %v", err)
	}

	// 检查是否是推送模式
	mode, exists := metricConfig["mode"]
	if !exists || mode != "push" {
		return nil // 不是推送模式，不需要处理
	}

	// 生成webhook URL和认证令牌
	webhookToken, err := s.generateSecureToken()
	if err != nil {
		return fmt.Errorf("failed to generate webhook token: %v", err)
	}

	authToken, err := s.generateSecureToken()
	if err != nil {
		return fmt.Errorf("failed to generate auth token: %v", err)
	}

	// 构建webhook URL
	serverPort := config.AppConfig.ServerPort
	webhookURL := fmt.Sprintf("http://localhost:%d/api/webhooks/metrics/%s", serverPort, webhookToken)

	// 更新配置
	metricConfig["webhookUrl"] = webhookURL
	metricConfig["authToken"] = authToken
	metricConfig["webhookToken"] = webhookToken // 用于URL路径

	// 将更新后的配置转换回JSON
	updatedConfigBytes, err := json.Marshal(metricConfig)
	if err != nil {
		return fmt.Errorf("failed to marshal updated config: %v", err)
	}

	metric.Config = string(updatedConfigBytes)
	return nil
}

// generateSecureToken 生成安全的随机令牌
func (s *MetricService) generateSecureToken() (string, error) {
	bytes := make([]byte, 32) // 256位
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

// sendMetricChangeNotifications 发送指标变更通知
func (s *MetricService) sendMetricChangeNotifications(metric models.Metric, report *models.MetricReport) {
	// 获取产品信息
	var product models.Product
	if err := database.DB.First(&product, metric.ProductID).Error; err != nil {
		fmt.Printf("获取产品信息失败: %v\n", err)
		return
	}

	// 获取该产品的所有启用的通知配置
	var notifications []models.ProductNotification
	if err := database.DB.Where("product_id = ? AND enabled = ?", metric.ProductID, true).Find(&notifications).Error; err != nil {
		fmt.Printf("获取通知配置失败: %v\n", err)
		return
	}

	if len(notifications) == 0 {
		return // 没有配置通知
	}

	// 创建通知服务实例
	notificationService := NewNotificationService()

	// 计算旧值
	oldValue := report.Value - report.Change

	// 为每个通知配置发送通知
	for _, notification := range notifications {
		err := notificationService.SendMetricChangeNotification(
			&notification,
			product.Name,
			metric.Name,
			oldValue,
			report.Value,
			metric.Unit,
		)
		if err != nil {
			fmt.Printf("发送通知失败 (配置ID: %d): %v\n", notification.ID, err)
		}
	}
}

// 注意：以下方法已废弃，HTTP Pull任务现在由统一的批量任务处理
// 保留这些方法的注释以便理解旧的实现方式
