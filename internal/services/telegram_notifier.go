package services

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// telegramAPIBaseURL 是 Telegram Bot API 的基础地址。
// 作为包级变量而非常量，便于测试把请求指向 httptest.Server，不影响生产行为。
var telegramAPIBaseURL = "https://api.telegram.org"

// TelegramNotifier Telegram 通知发送器
type TelegramNotifier struct {
	client *http.Client
}

// TelegramConfig Telegram 配置
type TelegramConfig struct {
	BotToken        string `json:"bot_token"`
	ChatID          string `json:"chat_id"`
	MessageTemplate string `json:"message_template"`
}

// NewTelegramNotifier 创建 Telegram 通知发送器
func NewTelegramNotifier() *TelegramNotifier {
	return &TelegramNotifier{
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// Send 发送 Telegram 通知
func (n *TelegramNotifier) Send(config TelegramConfig, data NotificationData) error {
	if config.BotToken == "" {
		return fmt.Errorf("Bot Token 不能为空")
	}
	if config.ChatID == "" {
		return fmt.Errorf("Chat ID 不能为空")
	}

	// 替换模板变量
	message := replaceTemplateVariables(config.MessageTemplate, data)

	// 构建 API URL
	apiURL := fmt.Sprintf("%s/bot%s/sendMessage", telegramAPIBaseURL, config.BotToken)

	// 构建请求体
	payload := map[string]interface{}{
		"chat_id":    config.ChatID,
		"text":       message,
		"parse_mode": "Markdown",
	}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("序列化请求失败: %w", err)
	}

	// 发送请求
	resp, err := n.client.Post(apiURL, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		return fmt.Errorf("发送请求失败: %w", err)
	}
	defer resp.Body.Close()

	// 检查响应
	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("Telegram API 返回错误: %s", string(bodyBytes))
	}

	// 解析响应
	var result struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err == nil && !result.OK {
		return fmt.Errorf("Telegram API 错误: %s", result.Description)
	}

	return nil
}

// SendTest 发送测试通知
func (n *TelegramNotifier) SendTest(config TelegramConfig) error {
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

// ParseTelegramConfig 解析 Telegram 配置
func ParseTelegramConfig(configJSON string) (*TelegramConfig, error) {
	var config TelegramConfig
	if err := json.Unmarshal([]byte(configJSON), &config); err != nil {
		return nil, fmt.Errorf("解析 Telegram 配置失败: %w", err)
	}
	return &config, nil
}
