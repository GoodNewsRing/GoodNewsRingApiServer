package services

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// NotificationError 通知错误类型
type NotificationError struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
	Original  error  `json:"-"`
}

func (e *NotificationError) Error() string {
	return e.Message
}

// NewRetryableError 创建可重试错误
func NewRetryableError(code, message string, original error) *NotificationError {
	return &NotificationError{
		Code:      code,
		Message:   message,
		Retryable: true,
		Original:  original,
	}
}

// NewNonRetryableError 创建不可重试错误
func NewNonRetryableError(code, message string, original error) *NotificationError {
	return &NotificationError{
		Code:      code,
		Message:   message,
		Retryable: false,
		Original:  original,
	}
}

// IsRetryableError 判断错误是否可重试
func IsRetryableError(err error) bool {
	if notifErr, ok := err.(*NotificationError); ok {
		return notifErr.Retryable
	}
	// 对于非 NotificationError，根据错误信息判断
	errStr := err.Error()
	
	// 不可重试的错误模式
	nonRetryablePatterns := []string{
		"解析",
		"配置失败",
		"invalid",
		"不支持",
	}
	
	for _, pattern := range nonRetryablePatterns {
		if strings.Contains(strings.ToLower(errStr), strings.ToLower(pattern)) {
			return false
		}
	}
	
	return true
}

type NotificationService struct{}

func NewNotificationService() *NotificationService {
	return &NotificationService{}
}

// SendNotification 发送通知
func (s *NotificationService) SendNotification(notification *models.ProductNotification, title, content string) error {
	switch notification.Type {
	case models.NotificationTypeWorkWechat:
		return s.sendWorkWechatNotification(notification, title, content)
	case models.NotificationTypeDingTalk:
		return s.sendDingTalkNotification(notification, title, content)
	case models.NotificationTypeFeishu:
		return s.sendFeishuNotification(notification, title, content)
	case models.NotificationTypeServerChan:
		return s.sendServerChanNotification(notification, title, content)
	case models.NotificationTypeWebHook:
		return s.sendWebHookNotification(notification, title, content)
	case models.NotificationTypeEmail:
		return s.sendEmailNotification(notification, title, content)
	case models.NotificationTypeTelegram:
		return s.sendTelegramNotification(notification, title, content)
	case models.NotificationTypeSlack:
		return s.sendSlackNotification(notification, title, content)
	case models.NotificationTypeDiscord:
		return s.sendDiscordNotification(notification, title, content)
	case models.NotificationTypeBrowserPush:
		// 浏览器推送由前端处理，后端不需要发送
		return nil
	default:
		return fmt.Errorf("不支持的通知类型: %s", notification.Type)
	}
}

// sendWorkWechatNotification 发送企业微信通知
func (s *NotificationService) sendWorkWechatNotification(notification *models.ProductNotification, title, content string) error {
	var config models.WorkWechatConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析企业微信配置失败: %v", err)
	}

	// 按照企业微信官方文档格式发送markdown消息
	// 文档: https://developer.work.weixin.qq.com/document/path/91770
	message := map[string]interface{}{
		"msgtype": "markdown",
		"markdown": map[string]interface{}{
			"content": fmt.Sprintf("# %s\n\n%s", title, content),
		},
	}

	return s.sendHTTPRequest(config.WebhookURL, message)
}

// sendDingTalkNotification 发送钉钉群通知
// 文档: https://open.dingtalk.com/document/orgapp/custom-robot-access
func (s *NotificationService) sendDingTalkNotification(notification *models.ProductNotification, title, content string) error {
	var config models.DingTalkConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析钉钉配置失败: %v", err)
	}

	webhookURL := config.WebhookURL

	// 如果有密钥，需要计算签名（加签方式）
	if config.Secret != "" {
		timestamp := time.Now().UnixMilli()
		// 拼接字符串：timestamp + "\n" + secret
		stringToSign := fmt.Sprintf("%d\n%s", timestamp, config.Secret)

		// 使用HmacSHA256算法计算签名，密钥是secret
		h := hmac.New(sha256.New, []byte(config.Secret))
		h.Write([]byte(stringToSign))
		signature := base64.StdEncoding.EncodeToString(h.Sum(nil))

		// 将签名和时间戳添加到URL参数中
		webhookURL += "&timestamp=" + strconv.FormatInt(timestamp, 10) + "&sign=" + url.QueryEscape(signature)
	}

	// 钉钉支持markdown格式
	message := map[string]interface{}{
		"msgtype": "markdown",
		"markdown": map[string]interface{}{
			"title": title,
			"text":  fmt.Sprintf("### %s\n\n%s", title, content),
		},
	}

	return s.sendHTTPRequest(webhookURL, message)
}

// sendFeishuNotification 发送飞书群通知
// 文档: https://open.feishu.cn/document/client-docs/bot-v3/add-custom-bot
func (s *NotificationService) sendFeishuNotification(notification *models.ProductNotification, title, content string) error {
	var config models.FeishuConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析飞书配置失败: %v", err)
	}

	// 飞书使用text类型的消息，支持markdown格式
	message := map[string]interface{}{
		"msg_type": "text",
		"content": map[string]interface{}{
			"text": fmt.Sprintf("%s\n\n%s", title, content),
		},
	}

	// 如果配置了签名密钥，需要在消息体中添加签名和时间戳
	if config.Secret != "" {
		timestamp := time.Now().Unix()
		// 拼接字符串：timestamp + "\n" + secret
		stringToSign := fmt.Sprintf("%d\n%s", timestamp, config.Secret)

		// 使用HmacSHA256计算签名，密钥是secret
		h := hmac.New(sha256.New, []byte(config.Secret))
		h.Write([]byte(stringToSign))
		signature := base64.StdEncoding.EncodeToString(h.Sum(nil))

		// 将签名和时间戳添加到消息体中
		message["timestamp"] = strconv.FormatInt(timestamp, 10)
		message["sign"] = signature
	}

	return s.sendHTTPRequest(config.WebhookURL, message)
}

// sendServerChanNotification 发送Server酱通知
// 文档: https://sct.ftqq.com/sendkey
func (s *NotificationService) sendServerChanNotification(notification *models.ProductNotification, title, content string) error {
	var config models.ServerChanConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析Server酱配置失败: %v", err)
	}

	// Server酱 Turbo版API
	webhookURL := fmt.Sprintf("https://sctapi.ftqq.com/%s.send", config.SendKey)

	// 使用JSON格式发送，支持markdown
	message := map[string]interface{}{
		"title": title,
		"desp":  content,
	}

	return s.sendHTTPRequest(webhookURL, message)
}

// sendHTTPRequest 发送HTTP请求
func (s *NotificationService) sendHTTPRequest(webhookURL string, message interface{}) error {
	return s.sendHTTPRequestWithHeaders(webhookURL, message, nil)
}

// sendHTTPRequestWithHeaders 发送带自定义头部的HTTP请求
func (s *NotificationService) sendHTTPRequestWithHeaders(webhookURL string, message interface{}, headers map[string]string) error {
	// 验证 URL 格式
	if webhookURL == "" {
		return NewNonRetryableError("INVALID_URL", "webhook URL 不能为空", nil)
	}
	
	parsedURL, err := url.Parse(webhookURL)
	if err != nil || parsedURL.Scheme == "" || parsedURL.Host == "" {
		return NewNonRetryableError("INVALID_URL", fmt.Sprintf("无效的 webhook URL: %s", webhookURL), err)
	}

	jsonData, err := json.Marshal(message)
	if err != nil {
		return NewNonRetryableError("SERIALIZE_ERROR", fmt.Sprintf("序列化消息失败: %v", err), err)
	}

	req, err := http.NewRequest("POST", webhookURL, bytes.NewBuffer(jsonData))
	if err != nil {
		return NewNonRetryableError("REQUEST_ERROR", fmt.Sprintf("创建请求失败: %v", err), err)
	}

	req.Header.Set("Content-Type", "application/json")

	// 添加自定义头部
	for key, value := range headers {
		req.Header.Set(key, value)
	}

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		// 网络错误通常是可重试的
		return NewRetryableError("NETWORK_ERROR", fmt.Sprintf("发送请求失败: %v", err), err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusOK {
		// 根据状态码判断是否可重试
		if resp.StatusCode >= 500 || resp.StatusCode == 429 {
			// 5xx 服务器错误和 429 限流是可重试的
			return NewRetryableError("SERVER_ERROR", 
				fmt.Sprintf("通知发送失败，状态码: %d, 响应: %s", resp.StatusCode, string(body)), nil)
		}
		// 4xx 客户端错误（除了429）是不可重试的
		return NewNonRetryableError("CLIENT_ERROR",
			fmt.Sprintf("通知发送失败，状态码: %d, 响应: %s", resp.StatusCode, string(body)), nil)
	}

	return nil
}

// SendTestNotification 发送测试通知
func (s *NotificationService) SendTestNotification(notification *models.ProductNotification) error {
	title := "🔔 捷音坊 - 通知测试"

	// 如果没有配置名称，说明是临时测试
	configName := notification.Name
	if configName == "" {
		configName = "临时配置（未保存）"
	}

	// 构建丰富的测试消息内容
	content := fmt.Sprintf(`## 测试通知

**系统来源**: 捷音坊 (GoodNewsRing)
**通知配置**: %s
**通知类型**: %s
**测试时间**: %s

---

✅ 恭喜！您的通知配置已成功测试！

如果您收到这条消息，说明通知渠道已正确配置并可以正常工作。

**提示**: 
- 实际指标变更通知将包含详细的产品和指标信息
- 您可以在捷音坊系统中配置不同的通知条件和触发规则

🎉 感谢使用捷音坊！`,
		configName,
		s.getNotificationTypeName(notification.Type),
		time.Now().Format("2006-01-02 15:04:05"))

	return s.SendNotification(notification, title, content)
}

// getNotificationTypeName 获取通知类型的中文名称
func (s *NotificationService) getNotificationTypeName(notificationType models.NotificationType) string {
	switch notificationType {
	case models.NotificationTypeWorkWechat:
		return "企业微信"
	case models.NotificationTypeDingTalk:
		return "钉钉群"
	case models.NotificationTypeFeishu:
		return "飞书群"
	case models.NotificationTypeServerChan:
		return "Server酱"
	case models.NotificationTypeWebHook:
		return "WebHook"
	case models.NotificationTypeEmail:
		return "邮件"
	case models.NotificationTypeTelegram:
		return "Telegram"
	case models.NotificationTypeSlack:
		return "Slack"
	case models.NotificationTypeDiscord:
		return "Discord"
	case models.NotificationTypeBrowserPush:
		return "浏览器推送"
	default:
		return string(notificationType)
	}
}

// SendMetricChangeNotification 发送指标变更通知
func (s *NotificationService) SendMetricChangeNotification(notification *models.ProductNotification, productName, metricName string, oldValue, newValue float64, unit string) error {
	title := fmt.Sprintf("指标变更通知 - %s", productName)

	changeType := "增加"
	if newValue < oldValue {
		changeType = "减少"
	}

	content := fmt.Sprintf(`**产品**: %s
**指标**: %s
**变更**: %s %.2f%s → %.2f%s
**变更幅度**: %.2f%s
**时间**: %s`,
		productName,
		metricName,
		changeType,
		oldValue, unit,
		newValue, unit,
		newValue-oldValue, unit,
		time.Now().Format("2006-01-02 15:04:05"))

	return s.SendNotification(notification, title, content)
}


// sendWebHookNotification 发送自定义 WebHook 通知
func (s *NotificationService) sendWebHookNotification(notification *models.ProductNotification, title, content string) error {
	var config WebHookConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 WebHook 配置失败: %v", err)
	}

	notifier := NewWebHookNotifier()
	data := NotificationData{
		MetricName:  title,
		ProductName: "",
		OldValue:    "",
		NewValue:    "",
		Change:      "",
		Timestamp:   time.Now().Format("2006-01-02 15:04:05"),
	}

	// 如果有模板，使用模板；否则使用默认内容
	if config.BodyTemplate == "" {
		config.BodyTemplate = fmt.Sprintf(`{"title": "%s", "content": "%s"}`, title, content)
	}

	return notifier.Send(config, data)
}

// sendEmailNotification 发送邮件通知
func (s *NotificationService) sendEmailNotification(notification *models.ProductNotification, title, content string) error {
	var config EmailConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析邮件配置失败: %v", err)
	}

	// 使用通知配置中的模板，如果没有则使用默认
	if config.SubjectTemplate == "" {
		config.SubjectTemplate = title
	}
	if config.BodyTemplate == "" {
		config.BodyTemplate = content
	}

	notifier := NewEmailNotifier()
	data := NotificationData{
		MetricName:  title,
		ProductName: "",
		Timestamp:   time.Now().Format("2006-01-02 15:04:05"),
	}

	return notifier.Send(config, data)
}

// sendTelegramNotification 发送 Telegram 通知
func (s *NotificationService) sendTelegramNotification(notification *models.ProductNotification, title, content string) error {
	var config TelegramConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Telegram 配置失败: %v", err)
	}

	// 使用通知配置中的模板，如果没有则使用默认
	if config.MessageTemplate == "" {
		config.MessageTemplate = fmt.Sprintf("*%s*\n\n%s", title, content)
	}

	notifier := NewTelegramNotifier()
	data := NotificationData{
		MetricName:  title,
		ProductName: "",
		Timestamp:   time.Now().Format("2006-01-02 15:04:05"),
	}

	return notifier.Send(config, data)
}

// sendSlackNotification 发送 Slack 通知
func (s *NotificationService) sendSlackNotification(notification *models.ProductNotification, title, content string) error {
	var config SlackConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Slack 配置失败: %v", err)
	}

	// 使用通知配置中的模板，如果没有则使用默认
	if config.MessageTemplate == "" {
		config.MessageTemplate = fmt.Sprintf("*%s*\n\n%s", title, content)
	}

	notifier := NewSlackNotifier()
	data := NotificationData{
		MetricName:  title,
		ProductName: "",
		Timestamp:   time.Now().Format("2006-01-02 15:04:05"),
	}

	return notifier.Send(config, data)
}

// sendDiscordNotification 发送 Discord 通知
func (s *NotificationService) sendDiscordNotification(notification *models.ProductNotification, title, content string) error {
	var config DiscordConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Discord 配置失败: %v", err)
	}

	// 使用通知配置中的模板，如果没有则使用默认
	if config.EmbedTitle == "" {
		config.EmbedTitle = title
	}
	if config.MessageTemplate == "" {
		config.MessageTemplate = content
	}

	notifier := NewDiscordNotifier()
	data := NotificationData{
		MetricName:  title,
		ProductName: "",
		Timestamp:   time.Now().Format("2006-01-02 15:04:05"),
	}

	return notifier.Send(config, data)
}
