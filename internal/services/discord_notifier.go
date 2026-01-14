package services

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// DiscordNotifier Discord 通知发送器
type DiscordNotifier struct {
	client *http.Client
}

// DiscordConfig Discord 配置
type DiscordConfig struct {
	WebhookURL      string `json:"webhook_url"`
	EmbedTitle      string `json:"embed_title"`
	EmbedColor      string `json:"embed_color"`
	MessageTemplate string `json:"message_template"`
}

// NewDiscordNotifier 创建 Discord 通知发送器
func NewDiscordNotifier() *DiscordNotifier {
	return &DiscordNotifier{
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// Send 发送 Discord 通知
func (n *DiscordNotifier) Send(config DiscordConfig, data NotificationData) error {
	if config.WebhookURL == "" {
		return fmt.Errorf("Webhook URL 不能为空")
	}

	// 替换模板变量
	message := replaceTemplateVariables(config.MessageTemplate, data)
	title := replaceTemplateVariables(config.EmbedTitle, data)
	if title == "" {
		title = "指标变化提醒"
	}

	// 解析颜色
	color := parseDiscordColor(config.EmbedColor)

	// 构建 Embed
	embed := map[string]interface{}{
		"title":       title,
		"description": message,
		"color":       color,
		"timestamp":   time.Now().Format(time.RFC3339),
		"fields": []map[string]interface{}{
			{
				"name":   "指标",
				"value":  data.MetricName,
				"inline": true,
			},
			{
				"name":   "产品",
				"value":  data.ProductName,
				"inline": true,
			},
			{
				"name":   "变化",
				"value":  fmt.Sprintf("%s → %s (%s)", data.OldValue, data.NewValue, data.Change),
				"inline": false,
			},
		},
		"footer": map[string]string{
			"text": "GoodNewsRing 指标监控",
		},
	}

	// 构建请求体
	payload := map[string]interface{}{
		"embeds": []map[string]interface{}{embed},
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

	// Discord Webhook 成功时返回 204 No Content
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("Discord Webhook 返回错误状态码 %d: %s", resp.StatusCode, string(bodyBytes))
	}

	return nil
}

// SendTest 发送测试通知
func (n *DiscordNotifier) SendTest(config DiscordConfig) error {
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

// parseDiscordColor 解析 Discord 颜色
func parseDiscordColor(colorStr string) int {
	if colorStr == "" {
		return 5793266 // Discord 默认蓝色 #5865F2
	}

	// 移除 # 前缀
	colorStr = strings.TrimPrefix(colorStr, "#")

	// 解析十六进制颜色
	color, err := strconv.ParseInt(colorStr, 16, 64)
	if err != nil {
		return 5793266 // 默认颜色
	}

	return int(color)
}

// ParseDiscordConfig 解析 Discord 配置
func ParseDiscordConfig(configJSON string) (*DiscordConfig, error) {
	var config DiscordConfig
	if err := json.Unmarshal([]byte(configJSON), &config); err != nil {
		return nil, fmt.Errorf("解析 Discord 配置失败: %w", err)
	}
	return &config, nil
}
