package handlers

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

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
	if err != nil {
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

	// 解析请求体
	var requestData map[string]interface{}
	if err := c.ShouldBindJSON(&requestData); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid JSON data"})
		return
	}

	// 从配置中获取数值字段名
	var config map[string]interface{}
	if err := json.Unmarshal([]byte(metric.Config), &config); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Invalid metric configuration"})
		return
	}

	valueField, exists := config["valueField"]
	if !exists {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Value field not configured"})
		return
	}

	// 提取数值
	value, exists := requestData[valueField.(string)]
	if !exists {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Value field not found in request data"})
		return
	}

	// 转换为float64
	var floatValue float64
	switch v := value.(type) {
	case float64:
		floatValue = v
	case float32:
		floatValue = float64(v)
	case int:
		floatValue = float64(v)
	case int64:
		floatValue = float64(v)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid value type, must be numeric"})
		return
	}

	// 获取消息（可选）
	message := ""
	if msg, exists := requestData["message"]; exists {
		if msgStr, ok := msg.(string); ok {
			message = msgStr
		}
	}

	// 创建指标报告
	report := &models.MetricReport{
		MetricID:  metric.ID,
		ProductID: metric.ProductID,
		UserID:    1, // 使用系统用户ID，或者可以从配置中获取
		Value:     floatValue,
		Message:   message,
	}

	if err := h.metricService.ReportMetric(report); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save metric data"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "Metric data received successfully",
		"report":  report,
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
			if token.(string) == webhookToken {
				return &metric, nil
			}
		}
	}

	return nil, err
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
