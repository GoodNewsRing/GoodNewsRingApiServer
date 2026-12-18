package services

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 第三批渠道（2026-12-14）：Zulip / Matrix / Mastodon / Twilio SMS。
//
// 实测结论：
//   - Zulip：鉴权失败 401 + {"result":"error","msg":"Not logged in","code":"UNAUTHORIZED"}
//   - Twilio：鉴权失败 401 + {"code":20003,"message":"Authentication Error","status":401}
//   - Matrix / Mastodon：标准协议，响应体是事件/状态的 JSON

var (
	mastodonDefaultBase = ""
	twilioAPIBaseURL    = "https://api.twilio.com"
)

// zulipBusinessError 检查 Zulip 的 {"result":"error"} 响应。
var zulipBusinessError businessErrorChecker = func(body []byte) string {
	var res struct {
		Result string `json:"result"`
		Msg    string `json:"msg"`
		Code   string `json:"code"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return ""
	}
	if res.Result == "" || res.Result == "success" {
		return ""
	}
	msg := res.Msg
	if msg == "" {
		msg = res.Code
	}
	return "Zulip 返回错误: " + msg
}

// twilioBusinessError 检查 Twilio 的错误对象。
var twilioBusinessError businessErrorChecker = func(body []byte) string {
	var res struct {
		Code    *int   `json:"code"`
		Message string `json:"message"`
		SID     string `json:"sid"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.Code == nil {
		return ""
	}
	// 成功创建消息也会带 sid；只有出现错误 message 且无 sid 时才算失败。
	if res.SID == "" && res.Message != "" {
		return fmt.Sprintf("Twilio 返回错误 code=%d: %s", *res.Code, res.Message)
	}
	return ""
}

// sendZulipNotification 发送 Zulip 消息（Basic Auth: 邮箱 + API Key）。
func (s *NotificationService) sendZulipNotification(notification *models.ProductNotification, title, content string) error {
	var config models.ZulipConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Zulip 配置失败: %v", err)
	}
	server := strings.TrimRight(strings.TrimSpace(config.Server), "/")
	if server == "" || config.Email == "" || config.APIKey == "" || config.Stream == "" {
		return NewNonRetryableError("INVALID_CONFIG", "Zulip 需要服务地址、机器人邮箱、API Key 与频道名", nil)
	}
	topic := firstNonEmpty(config.Topic, "goodnewsring")

	form := url.Values{}
	form.Set("type", "stream")
	form.Set("to", config.Stream)
	form.Set("topic", topic)
	form.Set("content", fmt.Sprintf("**%s**\n%s", serverChanTitle(title), content))

	return s.sendFormCheckedBasicAuth(server+"/api/v1/messages", form, config.Email, config.APIKey, zulipBusinessError)
}

// sendMatrixNotification 发送 Matrix 房间消息。
func (s *NotificationService) sendMatrixNotification(notification *models.ProductNotification, title, content string) error {
	var config models.MatrixConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Matrix 配置失败: %v", err)
	}
	homeserver := strings.TrimRight(strings.TrimSpace(config.Homeserver), "/")
	if homeserver == "" || config.AccessToken == "" || config.RoomID == "" {
		return NewNonRetryableError("INVALID_CONFIG", "Matrix 需要 Homeserver、Access Token 与 Room ID", nil)
	}

	// 用户 PUT 到 /rooms/{roomId}/send/m.room.message/{txnId}，用 query 里的 access_token 认证。
	stackEnd := fmt.Sprintf("%s/_matrix/client/v3/rooms/%s/send/m.room.message/%d",
		homeserver, url.PathEscape(config.RoomID), time.Now().UnixMilli())
	endpoint := stackEnd + "?access_token=" + url.QueryEscape(config.AccessToken)
	payload := map[string]interface{}{
		"msgtype": "m.text",
		"body":    fmt.Sprintf("%s\n\n%s", serverChanTitle(title), content),
	}
	return s.sendHTTPRequestWithHeadersChecked(endpoint, payload, map[string]string{"Content-Type": "application/json"}, nil)
}

// sendMastodonNotification 发送 Mastodon 嘟文。
func (s *NotificationService) sendMastodonNotification(notification *models.ProductNotification, title, content string) error {
	var config models.MastodonConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Mastodon 配置失败: %v", err)
	}
	instance := strings.TrimRight(strings.TrimSpace(config.Instance), "/")
	if instance == "" || config.AccessToken == "" {
		return NewNonRetryableError("INVALID_CONFIG", "Mastodon 需要实例地址与访问令牌", nil)
	}

	payload := map[string]interface{}{
		"status": fmt.Sprintf("%s\n\n%s", serverChanTitle(title), content),
	}
	if config.Visibility != "" {
		payload["visibility"] = config.Visibility
	}
	headers := map[string]string{"Authorization": "Bearer " + config.AccessToken}
	return s.sendHTTPRequestWithHeadersChecked(instance+"/api/v1/statuses", payload, headers, nil)
}

// sendTwilioSMSNotification 发送 Twilio 短信。
func (s *NotificationService) sendTwilioSMSNotification(notification *models.ProductNotification, title, content string) error {
	var config models.TwilioSMSConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Twilio 配置失败: %v", err)
	}
	if config.AccountSID == "" || config.AuthToken == "" || config.From == "" || len(config.To) == 0 {
		return NewNonRetryableError("INVALID_CONFIG", "Twilio 需要 Account SID、Auth Token、发送号码与接收号码", nil)
	}

	// 短信没有标题，正文截断到 320 字，避免被拆成多条计费。
	body := fmt.Sprintf("%s: %s", serverChanTitle(title), content)
	runes := []rune(body)
	if len(runes) > 320 {
		body = string(runes[:320])
	}

	base := strings.TrimRight(twilioAPIBaseURL, "/")
	endpoint := fmt.Sprintf("%s/2010-04-01/Accounts/%s/Messages.json", base, url.PathEscape(config.AccountSID))

	var lastErr error
	for _, to := range config.To {
		form := url.Values{}
		form.Set("From", config.From)
		form.Set("To", to)
		form.Set("Body", body)
		if err := s.sendFormCheckedBasicAuth(endpoint, form, config.AccountSID, config.AuthToken, twilioBusinessError); err != nil {
			lastErr = err
			break
		}
	}
	return lastErr
}

// sendFormCheckedBasicAuth 发送带 Basic Auth 的表单 POST。
func (s *NotificationService) sendFormCheckedBasicAuth(endpoint string, form url.Values, username, password string, check businessErrorChecker) error {
	req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return NewNonRetryableError("REQUEST_ERROR", fmt.Sprintf("创建请求失败: %v", err), err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(username, password)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return NewRetryableError("NETWORK_ERROR", fmt.Sprintf("发送请求失败: %v", err), err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	// 接受全部 2xx：个别渠道（如 Pushsafer）成功时返回非标准状态码 250。
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
			return NewRetryableError("SERVER_ERROR",
				fmt.Sprintf("通知发送失败，状态码: %d, 响应: %s", resp.StatusCode, string(body)), nil)
		}
		return NewNonRetryableError("CLIENT_ERROR",
			fmt.Sprintf("通知发送失败，状态码: %d, 响应: %s", resp.StatusCode, string(body)), nil)
	}
	if check != nil {
		if msg := check(body); msg != "" {
			return NewNotificationError("BUSINESS_ERROR", msg, isRateLimitBusinessError(msg))
		}
	}
	return nil
}
