package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

// errMetricNotFound 表示没有指标配置匹配给定的 webhook token。
var errMetricNotFound = errors.New("metric not found for webhook token")

type WebhookHandler struct {
	metricService *services.MetricService
}

func NewWebhookHandler() *WebhookHandler {
	return &WebhookHandler{
		metricService: services.NewMetricService(),
	}
}

// HandleMetricWebhook 处理指标推送webhook
func (h *WebhookHandler) HandleMetricWebhook(c *gin.Context) {
	webhookToken := c.Param("token")
	if webhookToken == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Missing webhook token"})
		return
	}

	// 查找对应的指标
	metric, err := h.findMetricByWebhookToken(webhookToken)
	if err != nil || metric == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Invalid webhook token"})
		return
	}

	// 验证认证令牌
	authToken := c.GetHeader("Authorization")
	if authToken == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Missing authorization header"})
		return
	}

	// 移除 "Bearer " 前缀（如果存在）
	if strings.HasPrefix(authToken, "Bearer ") {
		authToken = strings.TrimPrefix(authToken, "Bearer ")
	}

	if !h.validateAuthToken(metric, authToken) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid authorization token"})
		return
	}

	// 根据HTTP方法处理不同的数据源
	var floatValue float64
	var message string

	if c.Request.Method == "POST" {
		// POST方法：从JSON body中提取数据
		floatValue, message, err = h.extractValueFromPOST(c, metric)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	} else if c.Request.Method == "GET" {
		// GET方法：从query string中提取数据
		floatValue, message, err = h.extractValueFromGET(c, metric)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	} else {
		c.JSON(http.StatusMethodNotAllowed, gin.H{"error": "Only POST and GET methods are supported"})
		return
	}

	// 创建指标报告
	report := &models.MetricReport{
		MetricID:  metric.ID,
		ProductID: metric.ProductID,
		// 上报人记产品 owner 而不是写死的 1：1 号用户通常是 Guest，而游客数据重置
		// 任务按 user_id 清理上报，会把真实产品的历史数据删掉（2026-12-18 线上发生过）。
		UserID:  services.ReportUserIDForProduct(metric.ProductID),
		Value:   floatValue,
		Message: message,
	}

	if err := h.metricService.ReportMetric(report); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save metric data"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "Metric data received successfully",
		"data": gin.H{
			"id":         report.ID,
			"metric_id":  report.MetricID,
			"value":      report.Value,
			"message":    report.Message,
			"created_at": report.CreatedAt,
		},
	})
}

// findMetricByWebhookToken 根据webhook token查找指标
func (h *WebhookHandler) findMetricByWebhookToken(webhookToken string) (*models.Metric, error) {
	// 这里需要查询数据库，找到config中包含指定webhookToken的指标
	// 由于GORM不直接支持JSON字段查询，我们需要使用原生SQL或者遍历所有http_api类型的指标

	// 先获取所有http_api类型的指标
	metrics, err := h.metricService.GetMetricsByType("http_api")
	if err != nil {
		return nil, err
	}

	// 遍历查找匹配的webhook token
	for _, metric := range metrics {
		var config map[string]interface{}
		if err := json.Unmarshal([]byte(metric.Config), &config); err != nil {
			continue
		}

		if token, exists := config["webhookToken"]; exists {
			// config 是任意 JSON，webhookToken 不一定是字符串；用类型断言而非裸 .(string)，
			// 否则一个数字/对象 token 会 panic。
			if s, ok := token.(string); ok && s == webhookToken {
				return &metric, nil
			}
		}
	}

	// 没有匹配的指标要如实返回错误，调用方据此回 404。此前这里返回 nil, nil，
	// 调用方只检查 err，随后对 nil metric 解引用会 panic。
	return nil, errMetricNotFound
}

// validateAuthToken 验证认证令牌
func (h *WebhookHandler) validateAuthToken(metric *models.Metric, authToken string) bool {
	var config map[string]interface{}
	if err := json.Unmarshal([]byte(metric.Config), &config); err != nil {
		return false
	}

	expectedToken, exists := config["authToken"]
	if !exists {
		return false
	}

	return expectedToken.(string) == authToken
}

// extractValueFromPath 从嵌套的map中提取指定路径的值
func (h *WebhookHandler) extractValueFromPath(data map[string]interface{}, path string) (interface{}, bool) {
	// 如果路径不包含点，直接返回顶级字段
	if !strings.Contains(path, ".") {
		value, exists := data[path]
		return value, exists
	}

	// 分割路径
	parts := strings.Split(path, ".")
	current := data

	// 逐级访问嵌套字段
	for i, part := range parts {
		if i == len(parts)-1 {
			// 最后一级，返回值
			value, exists := current[part]
			return value, exists
		}

		// 中间级，继续向下访问
		next, exists := current[part]
		if !exists {
			return nil, false
		}

		// 检查是否为map类型
		nextMap, ok := next.(map[string]interface{})
		if !ok {
			return nil, false
		}

		current = nextMap
	}

	return nil, false
}

// extractValueFromPOST 从POST请求的JSON body中提取数值
func (h *WebhookHandler) extractValueFromPOST(c *gin.Context, metric *models.Metric) (float64, string, error) {
	// 解析请求体
	var requestData map[string]interface{}
	if err := c.ShouldBindJSON(&requestData); err != nil {
		return 0, "", fmt.Errorf("Invalid JSON data: %v", err)
	}

	// 从配置中获取数值字段名
	var config map[string]interface{}
	if err := json.Unmarshal([]byte(metric.Config), &config); err != nil {
		return 0, "", fmt.Errorf("Invalid metric configuration: %v", err)
	}

	valueField, exists := config["valueField"]
	if !exists {
		return 0, "", fmt.Errorf("Value field not configured")
	}

	// 提取数值（支持JSON路径）
	value, exists := h.extractValueFromPath(requestData, valueField.(string))
	if !exists {
		return 0, "", fmt.Errorf("Value field '%s' not found in request data", valueField.(string))
	}

	// 转换为float64
	floatValue, err := h.convertToFloat64(value)
	if err != nil {
		return 0, "", err
	}

	// 获取消息（可选）
	message := ""
	if msg, exists := requestData["message"]; exists {
		if msgStr, ok := msg.(string); ok {
			message = msgStr
		}
	}

	return floatValue, message, nil
}

// extractValueFromGET 从GET请求的query string中提取数值
func (h *WebhookHandler) extractValueFromGET(c *gin.Context, metric *models.Metric) (float64, string, error) {
	// 从配置中获取query参数名
	var config map[string]interface{}
	if err := json.Unmarshal([]byte(metric.Config), &config); err != nil {
		return 0, "", fmt.Errorf("Invalid metric configuration: %v", err)
	}

	valueParam, exists := config["valueParam"]
	if !exists {
		return 0, "", fmt.Errorf("Value parameter not configured")
	}

	// 从query string中获取数值
	valueStr := c.Query(valueParam.(string))
	if valueStr == "" {
		return 0, "", fmt.Errorf("Value parameter '%s' not found in query string", valueParam.(string))
	}

	// 转换为float64
	floatValue, err := h.parseFloat64(valueStr)
	if err != nil {
		return 0, "", fmt.Errorf("Invalid value format: %v", err)
	}

	// 获取消息（可选）
	message := c.Query("message")

	return floatValue, message, nil
}

// convertToFloat64 将interface{}转换为float64
func (h *WebhookHandler) convertToFloat64(value interface{}) (float64, error) {
	switch v := value.(type) {
	case float64:
		return v, nil
	case float32:
		return float64(v), nil
	case int:
		return float64(v), nil
	case int64:
		return float64(v), nil
	case string:
		return h.parseFloat64(v)
	default:
		return 0, fmt.Errorf("Invalid value type, must be numeric")
	}
}

// parseFloat64 解析字符串为float64
func (h *WebhookHandler) parseFloat64(str string) (float64, error) {
	// 尝试解析为float64
	if floatVal, err := strconv.ParseFloat(str, 64); err == nil {
		return floatVal, nil
	}

	// 尝试解析为int64然后转换
	if intVal, err := strconv.ParseInt(str, 10, 64); err == nil {
		return float64(intVal), nil
	}

	return 0, fmt.Errorf("cannot parse '%s' as number", str)
}
