package services

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// SlackNotifier Slack 通知发送器
type SlackNotifier struct {
	client *http.Client
}

// SlackConfig Slack 配置
type SlackConfig struct {
	WebhookURL      string `json:"webhook_url"`
	MessageTemplate string `json:"message_template"`
}

// NewSlackNotifier 创建 Slack 通知发送器
func NewSlackNotifier() *SlackNotifier {
	return &SlackNotifier{
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// Send 发送 Slack 通知
func (n *SlackNotifier) Send(config SlackConfig, data NotificationData) error {
	if config.WebhookURL == "" {
		return fmt.Errorf("Webhook URL 不能为空")
	}

	// 替换模板变量
	message := replaceTemplateVariables(config.MessageTemplate, data)

	// 构建请求体
	payload := map[string]interface{}{
		"text": message,
		"blocks": []map[string]interface{}{
			{
				"type": "section",
				"text": map[string]string{
					"type": "mrkdwn",
					"text": message,
				},
			},
		},
	}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("序列化请求失败: %w", err)
	}

	// 发送请求
	resp, err := n.client.Post(config.WebhookURL, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		return fmt.Errorf("发送请求失败: %w", err)
	}
	defer resp.Body.Close()

	// 检查响应
	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("Slack Webhook 返回错误状态码 %d: %s", resp.StatusCode, string(bodyBytes))
	}

	return nil
}

// SendTest 发送测试通知
func (n *SlackNotifier) SendTest(config SlackConfig) error {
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

// ParseSlackConfig 解析 Slack 配置
func ParseSlackConfig(configJSON string) (*SlackConfig, error) {
	var config SlackConfig
	if err := json.Unmarshal([]byte(configJSON), &config); err != nil {
		return nil, fmt.Errorf("解析 Slack 配置失败: %w", err)
	}
	return &config, nil
}
