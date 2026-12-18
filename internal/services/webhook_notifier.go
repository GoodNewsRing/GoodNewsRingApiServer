package services

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// WebHookNotifier WebHook 通知发送器
type WebHookNotifier struct {
	client *http.Client
}

// WebHookConfig WebHook 配置
type WebHookConfig struct {
	URL          string            `json:"url"`
	Method       string            `json:"method"`
	Headers      map[string]string `json:"headers"`
	BodyTemplate string            `json:"body_template"`
}

// NewWebHookNotifier 创建 WebHook 通知发送器
func NewWebHookNotifier() *WebHookNotifier {
	return &WebHookNotifier{
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// Send 发送 WebHook 通知
func (n *WebHookNotifier) Send(config WebHookConfig, data NotificationData) error {
	// 替换模板变量
	body := replaceTemplateVariables(config.BodyTemplate, data)

	// 确定 HTTP 方法
	method := config.Method
	if method == "" {
		method = "POST"
	}

	// 创建请求
	var req *http.Request
	var err error

	if method == "GET" {
		req, err = http.NewRequest(method, config.URL, nil)
	} else {
		req, err = http.NewRequest(method, config.URL, bytes.NewBufferString(body))
	}

	if err != nil {
		return fmt.Errorf("创建请求失败: %w", err)
	}

	// 设置默认 Content-Type
	if method != "GET" {
		req.Header.Set("Content-Type", "application/json")
	}

	// 设置自定义请求头
	for key, value := range config.Headers {
		req.Header.Set(key, replaceTemplateVariables(value, data))
	}

	// 发送请求
	resp, err := n.client.Do(req)
	if err != nil {
		return fmt.Errorf("发送请求失败: %w", err)
	}
	defer resp.Body.Close()

	// 检查响应状态
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("WebHook 返回错误状态码 %d: %s", resp.StatusCode, string(bodyBytes))
	}

	return nil
}

// ResolveWebHookMethod turns a blank method into POST and leaves every other
// value unchanged, including a lowercase "get".
func ResolveWebHookMethod(method string) string {
	if method == "" {
		return "POST"
	}
	return method
}

// SendTest 发送测试通知
func (n *WebHookNotifier) SendTest(config WebHookConfig) error {
	testData := NotificationData{
		MetricName:    "测试指标",
		ProductName:   "测试产品",
		OldValue:      "100",
		NewValue:      "150",
		Change:        "+50",
		ChangePercent: "50%",
		Timestamp:     time.Now().Format("2006-01-02 15:04:05"),
	}
	return n.Send(config, testData)
}

// NotificationData 通知数据
type NotificationData struct {
	MetricName    string `json:"metric_name"`
	ProductName   string `json:"product_name"`
	OldValue      string `json:"old_value"`
	NewValue      string `json:"new_value"`
	Change        string `json:"change"`
	ChangePercent string `json:"change_percent"`
	Timestamp     string `json:"timestamp"`
	Unit          string `json:"unit"`
}

// replaceTemplateVariables 替换模板变量
func replaceTemplateVariables(template string, data NotificationData) string {
	replacements := map[string]string{
		"{{metric_name}}":    data.MetricName,
		"{{product_name}}":   data.ProductName,
		"{{old_value}}":      data.OldValue,
		"{{new_value}}":      data.NewValue,
		"{{change}}":         data.Change,
		"{{change_percent}}": data.ChangePercent,
		"{{timestamp}}":      data.Timestamp,
		"{{unit}}":           data.Unit,
		// 兼容旧格式
		"${metric_name}":    data.MetricName,
		"${product_name}":   data.ProductName,
		"${old_value}":      data.OldValue,
		"${new_value}":      data.NewValue,
		"${change_value}":   data.Change,
		"${change_percent}": data.ChangePercent,
		"${timestamp}":      data.Timestamp,
		"${unit}":           data.Unit,
	}

	result := template
	for placeholder, value := range replacements {
		result = strings.ReplaceAll(result, placeholder, value)
	}
	return result
}

// ParseWebHookConfig 解析 WebHook 配置
func ParseWebHookConfig(configJSON string) (*WebHookConfig, error) {
	var config WebHookConfig
	if err := json.Unmarshal([]byte(configJSON), &config); err != nil {
		return nil, fmt.Errorf("解析 WebHook 配置失败: %w", err)
	}
	return &config, nil
}
