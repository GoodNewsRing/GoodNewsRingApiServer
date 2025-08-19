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
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

type NotificationService struct{}

func NewNotificationService() *NotificationService {
	return &NotificationService{}
}

// SendNotification 发送通知
func (s *NotificationService) SendNotification(notification *models.ProductNotification, title, content string) error {
	switch notification.Type {
	case models.NotificationTypeWechat:
		return s.sendWechatNotification(notification, title, content)
	case models.NotificationTypeDingTalk:
		return s.sendDingTalkNotification(notification, title, content)
	case models.NotificationTypeFeishu:
		return s.sendFeishuNotification(notification, title, content)
	case models.NotificationTypeServerChan:
		return s.sendServerChanNotification(notification, title, content)
	default:
		return fmt.Errorf("不支持的通知类型: %s", notification.Type)
	}
}

// sendWechatNotification 发送微信群通知
func (s *NotificationService) sendWechatNotification(notification *models.ProductNotification, title, content string) error {
	var config models.WechatConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析微信配置失败: %v", err)
	}

	message := map[string]interface{}{
		"msgtype": "markdown",
		"markdown": map[string]interface{}{
			"content": fmt.Sprintf("## %s\n\n%s", title, content),
		},
	}

	return s.sendHTTPRequest(config.WebhookURL, message)
}

// sendDingTalkNotification 发送钉钉群通知
func (s *NotificationService) sendDingTalkNotification(notification *models.ProductNotification, title, content string) error {
	var config models.DingTalkConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析钉钉配置失败: %v", err)
	}

	webhookURL := config.WebhookURL

	// 如果有密钥，需要计算签名
	if config.Secret != "" {
		timestamp := time.Now().UnixNano() / 1e6
		stringToSign := fmt.Sprintf("%d\n%s", timestamp, config.Secret)
		
		h := hmac.New(sha256.New, []byte(config.Secret))
		h.Write([]byte(stringToSign))
		signature := base64.StdEncoding.EncodeToString(h.Sum(nil))
		
		webhookURL += "&timestamp=" + strconv.FormatInt(timestamp, 10) + "&sign=" + url.QueryEscape(signature)
	}

	message := map[string]interface{}{
		"msgtype": "markdown",
		"markdown": map[string]interface{}{
			"title": title,
			"text":  fmt.Sprintf("## %s\n\n%s", title, content),
		},
	}

	return s.sendHTTPRequest(webhookURL, message)
}

// sendFeishuNotification 发送飞书群通知
func (s *NotificationService) sendFeishuNotification(notification *models.ProductNotification, title, content string) error {
	var config models.FeishuConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析飞书配置失败: %v", err)
	}

	message := map[string]interface{}{
		"msg_type": "interactive",
		"card": map[string]interface{}{
			"elements": []map[string]interface{}{
				{
					"tag": "div",
					"text": map[string]interface{}{
						"content": content,
						"tag":     "lark_md",
					},
				},
			},
			"header": map[string]interface{}{
				"title": map[string]interface{}{
					"content": title,
					"tag":     "plain_text",
				},
			},
		},
	}

	// 如果有密钥，需要计算签名
	headers := make(map[string]string)
	if config.Secret != "" {
		timestamp := strconv.FormatInt(time.Now().Unix(), 10)
		stringToSign := timestamp + "\n" + config.Secret
		
		h := hmac.New(sha256.New, []byte(stringToSign))
		signature := base64.StdEncoding.EncodeToString(h.Sum(nil))
		
		headers["X-Lark-Request-Timestamp"] = timestamp
		headers["X-Lark-Request-Nonce"] = "random_nonce"
		headers["X-Lark-Signature"] = signature
	}

	return s.sendHTTPRequestWithHeaders(config.WebhookURL, message, headers)
}

// sendServerChanNotification 发送Server酱通知
func (s *NotificationService) sendServerChanNotification(notification *models.ProductNotification, title, content string) error {
	var config models.ServerChanConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析Server酱配置失败: %v", err)
	}

	webhookURL := fmt.Sprintf("https://sctapi.ftqq.com/%s.send", config.SendKey)

	data := url.Values{}
	data.Set("title", title)
	data.Set("desp", content)

	req, err := http.NewRequest("POST", webhookURL, bytes.NewBufferString(data.Encode()))
	if err != nil {
		return fmt.Errorf("创建请求失败: %v", err)
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("发送请求失败: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("Server酱通知发送失败，状态码: %d, 响应: %s", resp.StatusCode, string(body))
	}

	return nil
}

// sendHTTPRequest 发送HTTP请求
func (s *NotificationService) sendHTTPRequest(webhookURL string, message interface{}) error {
	return s.sendHTTPRequestWithHeaders(webhookURL, message, nil)
}

// sendHTTPRequestWithHeaders 发送带自定义头部的HTTP请求
func (s *NotificationService) sendHTTPRequestWithHeaders(webhookURL string, message interface{}, headers map[string]string) error {
	jsonData, err := json.Marshal(message)
	if err != nil {
		return fmt.Errorf("序列化消息失败: %v", err)
	}

	req, err := http.NewRequest("POST", webhookURL, bytes.NewBuffer(jsonData))
	if err != nil {
		return fmt.Errorf("创建请求失败: %v", err)
	}

	req.Header.Set("Content-Type", "application/json")
	
	// 添加自定义头部
	for key, value := range headers {
		req.Header.Set(key, value)
	}

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("发送请求失败: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("通知发送失败，状态码: %d, 响应: %s", resp.StatusCode, string(body))
	}

	return nil
}

// SendTestNotification 发送测试通知
func (s *NotificationService) SendTestNotification(notification *models.ProductNotification) error {
	title := "测试通知"
	content := fmt.Sprintf("这是来自 %s 的测试通知，发送时间：%s", 
		notification.Name, 
		time.Now().Format("2006-01-02 15:04:05"))
	
	return s.SendNotification(notification, title, content)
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
