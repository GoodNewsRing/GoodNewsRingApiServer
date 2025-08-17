package services

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

type HttpPullService struct {
	metricService *MetricService
}

func NewHttpPullService() *HttpPullService {
	return &HttpPullService{
		metricService: NewMetricService(),
	}
}

// HttpPullConfig HTTP拉取配置
type HttpPullConfig struct {
	Mode              string            `json:"mode"`              // "pull"
	ApiUrl            string            `json:"apiUrl"`            // API地址
	ResponseValuePath string            `json:"responseValuePath"` // 响应值路径，如 "value" 或 "data.value"
	PullInterval      string            `json:"pullInterval"`      // 拉取间隔，如 "5hour", "30min"
	Headers           map[string]string `json:"headers"`           // 请求头
	AuthToken         string            `json:"authToken"`         // 认证令牌
}

// PullMetricData 拉取指标数据
func (s *HttpPullService) PullMetricData(metricID uint) error {
	// 获取指标信息
	metric, err := s.metricService.GetMetricByID(metricID)
	if err != nil {
		return fmt.Errorf("获取指标信息失败: %v", err)
	}

	// 检查指标是否启用
	if !metric.Enabled {
		return fmt.Errorf("指标已禁用: %d", metricID)
	}

	// 检查指标类型
	if metric.Type != "http_api" {
		return fmt.Errorf("指标类型不是http_api: %s", metric.Type)
	}

	// 解析配置
	var config HttpPullConfig
	if err := json.Unmarshal([]byte(metric.Config), &config); err != nil {
		return fmt.Errorf("解析指标配置失败: %v", err)
	}

	// 检查是否为pull模式
	if config.Mode != "pull" {
		return fmt.Errorf("指标不是pull模式: %s", config.Mode)
	}

	// 拉取数据
	value, err := s.fetchDataFromAPI(config)
	if err != nil {
		return fmt.Errorf("拉取API数据失败: %v", err)
	}

	// 创建指标报告
	report := &models.MetricReport{
		MetricID:  metricID,
		ProductID: metric.ProductID,
		UserID:    1, // 系统用户ID，可以考虑创建一个专门的系统用户
		Value:     value,
		Message:   "Auto pulled from HTTP API",
	}

	if err := s.metricService.ReportMetric(report); err != nil {
		return fmt.Errorf("保存指标数据失败: %v", err)
	}

	return nil
}

// fetchDataFromAPI 从API获取数据
func (s *HttpPullService) fetchDataFromAPI(config HttpPullConfig) (float64, error) {
	// 创建HTTP请求
	req, err := http.NewRequest("GET", config.ApiUrl, nil)
	if err != nil {
		return 0, fmt.Errorf("创建HTTP请求失败: %v", err)
	}

	// 设置请求头
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "GoodNewsRing-HttpPull/1.0")
	if config.AuthToken != "" {
		req.Header.Set("Authorization", "Bearer "+config.AuthToken)
	}
	for key, value := range config.Headers {
		req.Header.Set(key, value)
	}

	// 创建带超时的客户端
	client := &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        100,
			MaxIdleConnsPerHost: 10,
			IdleConnTimeout:     90 * time.Second,
		},
	}

	// 发送请求
	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("发送HTTP请求失败: %v", err)
	}
	defer resp.Body.Close()

	// 检查响应状态
	if resp.StatusCode != http.StatusOK {
		// 读取错误响应体以获取更多信息
		body, _ := io.ReadAll(resp.Body)
		return 0, fmt.Errorf("API返回错误状态: %d, 响应: %s", resp.StatusCode, string(body))
	}

	// 读取响应体
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, fmt.Errorf("读取响应体失败: %v", err)
	}

	// 检查响应体是否为空
	if len(body) == 0 {
		return 0, fmt.Errorf("API返回空响应")
	}

	// 解析JSON响应
	var responseData interface{}
	if err := json.Unmarshal(body, &responseData); err != nil {
		return 0, fmt.Errorf("解析JSON响应失败: %v, 响应内容: %s", err, string(body))
	}

	// 根据路径提取值
	value, err := s.extractValueFromResponse(responseData, config.ResponseValuePath)
	if err != nil {
		return 0, fmt.Errorf("提取响应值失败: %v, 响应数据: %v", err, responseData)
	}

	return value, nil
}

// extractValueFromResponse 从响应中提取值
func (s *HttpPullService) extractValueFromResponse(data interface{}, path string) (float64, error) {
	if path == "" {
		return 0, fmt.Errorf("响应值路径为空")
	}

	// 分割路径
	parts := strings.Split(path, ".")
	current := data

	// 逐级访问
	for _, part := range parts {
		switch v := current.(type) {
		case map[string]interface{}:
			if val, exists := v[part]; exists {
				current = val
			} else {
				return 0, fmt.Errorf("路径 %s 不存在", part)
			}
		default:
			return 0, fmt.Errorf("无法访问路径 %s", part)
		}
	}

	// 转换为float64
	switch v := current.(type) {
	case float64:
		return v, nil
	case int:
		return float64(v), nil
	case string:
		if val, err := strconv.ParseFloat(v, 64); err == nil {
			return val, nil
		}
		return 0, fmt.Errorf("无法将字符串 %s 转换为数字", v)
	default:
		return 0, fmt.Errorf("无法将类型 %T 转换为数字", v)
	}
}

// GetHttpPullMetrics 获取所有HTTP Pull类型的指标
func (s *HttpPullService) GetHttpPullMetrics() ([]models.Metric, error) {
	var metrics []models.Metric

	// 查询所有启用的http_api类型指标
	if err := database.DB.Where("type = ? AND enabled = ?", "http_api", true).Find(&metrics).Error; err != nil {
		return nil, fmt.Errorf("查询HTTP Pull指标失败: %v", err)
	}

	// 过滤出pull模式的指标
	var pullMetrics []models.Metric
	for _, metric := range metrics {
		var config HttpPullConfig
		if err := json.Unmarshal([]byte(metric.Config), &config); err != nil {
			continue // 跳过配置错误的指标
		}
		if config.Mode == "pull" {
			pullMetrics = append(pullMetrics, metric)
		}
	}

	return pullMetrics, nil
}

// ParsePullInterval 解析拉取间隔
func (s *HttpPullService) ParsePullInterval(interval string) (time.Duration, error) {
	if interval == "" {
		return 5 * time.Minute, nil // 默认5分钟
	}

	// 解析间隔字符串，如 "5hour", "30min", "10s"
	if strings.HasSuffix(interval, "hour") {
		hours, err := strconv.Atoi(strings.TrimSuffix(interval, "hour"))
		if err != nil {
			return 0, fmt.Errorf("无效的小时格式: %s", interval)
		}
		return time.Duration(hours) * time.Hour, nil
	}

	if strings.HasSuffix(interval, "min") {
		minutes, err := strconv.Atoi(strings.TrimSuffix(interval, "min"))
		if err != nil {
			return 0, fmt.Errorf("无效的分钟格式: %s", interval)
		}
		return time.Duration(minutes) * time.Minute, nil
	}

	if strings.HasSuffix(interval, "s") {
		seconds, err := strconv.Atoi(strings.TrimSuffix(interval, "s"))
		if err != nil {
			return 0, fmt.Errorf("无效的秒格式: %s", interval)
		}
		return time.Duration(seconds) * time.Second, nil
	}

	return 0, fmt.Errorf("无效的间隔格式: %s", interval)
}
