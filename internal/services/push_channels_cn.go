package services

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 第四批渠道（2026-12-14）：Qmsg酱（QQ）/ PushMe / Webex / PagerDuty / Opsgenie / Slack Bot。
//
// 实测结论：
//   - Qmsg v3：`/v3/send/{key}`，无效 Key 400 + {"success":false,"message":"key不存在"}
//   - PushMe：无效 Key 200 + 纯文本「请检查push_key是否正确!」
//   - Webex：无效 token 401 + {"message":"...","errors":[...]}
//   - PagerDuty：无效 routing key 400 + 纯文本 "Invalid routing key"
//   - Slack Bot：无效 token 200 + {"ok":false,"error":"invalid_auth"}

var (
	webexAPIBaseURL      = "https://webexapis.com"
	pagerDutyAPIURL      = "https://events.pagerduty.com/v2/enqueue"
	opsGenieUSAPIBaseURL = "https://api.opsgenie.com"
	opsGenieEUAPIBaseURL = "https://api.eu.opsgenie.com"
	slackBotAPIURL       = "https://slack.com/api/chat.postMessage"
	qmsgAPIBaseURL       = "https://qmsg.zendee.cn"
	pushMeAPIURL         = "https://push.i-i.me/"
)

// qmsgBusinessError 检查 Qmsg 的 {"success":false}。
var qmsgBusinessError businessErrorChecker = func(body []byte) string {
	var res struct {
		Success *bool  `json:"success"`
		Message string `json:"message"`
		Code    *int   `json:"code"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.Success == nil {
		return ""
	}
	if *res.Success {
		return ""
	}
	msg := res.Message
	if msg == "" && res.Code != nil {
		msg = fmt.Sprintf("code=%d", *res.Code)
	}
	return "Qmsg 返回错误: " + msg
}

// pushMeBusinessError 检查 PushMe 的纯文本错误。
var pushMeBusinessError businessErrorChecker = func(body []byte) string {
	text := strings.TrimSpace(string(body))
	if strings.HasPrefix(text, "{") {
		// 成功时返回 JSON。
		return ""
	}
	if text == "" {
		return ""
	}
	return "PushMe 返回错误: " + truncateRunes(text, 120)
}

// webexBusinessError 检查 Webex 的 errors 数组。
var webexBusinessError businessErrorChecker = func(body []byte) string {
	var res struct {
		Message string `json:"message"`
		Errors  []struct {
			Description string `json:"description"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return ""
	}
	if len(res.Errors) == 0 && res.Message == "" {
		return ""
	}
	msg := res.Message
	if msg == "" && len(res.Errors) > 0 {
		msg = res.Errors[0].Description
	}
	if msg == "" {
		return ""
	}
	return "Webex 返回错误: " + msg
}

// pagerDutyBusinessError 检查 PagerDuty 的纯文本错误与 {"status":"invalid event"}。
var pagerDutyBusinessError businessErrorChecker = func(body []byte) string {
	text := strings.TrimSpace(string(body))
	if strings.HasPrefix(text, "{") {
		var res struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(body, &res); err == nil && res.Status != "" && res.Status != "success" {
			return "PagerDuty 返回错误: " + res.Status
		}
		return ""
	}
	if text == "" {
		return ""
	}
	return "PagerDuty 返回错误: " + truncateRunes(text, 120)
}

// opsGenieBusinessError 检查 Opsgenie 的 {"result": "..."}。
var opsGenieBusinessError businessErrorChecker = func(body []byte) string {
	var res struct {
		Result  string          `json:"result"`
		Message string          `json:"message"`
		Errors  json.RawMessage `json:"errors"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return ""
	}
	if strings.EqualFold(res.Result, "success") || res.Result == "" {
		return ""
	}
	msg := res.Message
	if msg == "" {
		msg = string(res.Errors)
	}
	return "Opsgenie 返回错误: " + truncateRunes(msg, 160)
}

// slackBotBusinessError 检查 Slack 的 {"ok":false,"error":"..."}。
var slackBotBusinessError businessErrorChecker = func(body []byte) string {
	var res struct {
		OK    *bool  `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.OK == nil {
		return ""
	}
	if *res.OK {
		return ""
	}
	msg := res.Error
	if msg == "" {
		msg = "unknown"
	}
	return "Slack 返回错误: " + msg
}

// sendQmsgNotification 发送 Qmsg（QQ）消息。
func (s *NotificationService) sendQmsgNotification(notification *models.ProductNotification, title, content string) error {
	var config models.QmsgConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Qmsg 配置失败: %v", err)
	}
	key := strings.TrimSpace(config.Key)
	if key == "" {
		return NewNonRetryableError("INVALID_CONFIG", "Qmsg Key 不能为空", nil)
	}

	// Qmsg 只接受表单参数（msg=），JSON body 会报「消息不能为空」。
	typ := firstNonEmpty(config.Type, "send")
	endpoint := fmt.Sprintf("%s/v3/%s/%s", strings.TrimRight(qmsgAPIBaseURL, "/"), typ, url.PathEscape(key))
	form := url.Values{}
	form.Set("msg", fmt.Sprintf("%s\n\n%s", serverChanTitle(title), content))
	if config.QQ != "" {
		form.Set("qq", config.QQ)
	}
	return s.sendFormChecked(endpoint, form, nil, qmsgBusinessError)
}

// sendPushMeNotification 发送 PushMe 消息。
func (s *NotificationService) sendPushMeNotification(notification *models.ProductNotification, title, content string) error {
	var config models.PushMeConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 PushMe 配置失败: %v", err)
	}
	if strings.TrimSpace(config.PushKey) == "" {
		return NewNonRetryableError("INVALID_CONFIG", "PushMe PushKey 不能为空", nil)
	}
	payload := map[string]interface{}{
		"push_key": config.PushKey,
		"title":    serverChanTitle(title),
		"content":  content,
	}
	return s.sendHTTPRequestWithHeadersChecked(pushMeAPIURL, payload, nil, pushMeBusinessError)
}

// sendWebexNotification 发送 Webex 消息。
func (s *NotificationService) sendWebexNotification(notification *models.ProductNotification, title, content string) error {
	var config models.WebexConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Webex 配置失败: %v", err)
	}
	if strings.TrimSpace(config.AccessToken) == "" || strings.TrimSpace(config.RoomID) == "" {
		return NewNonRetryableError("INVALID_CONFIG", "Webex 需要 Access Token 与 Room ID", nil)
	}
	payload := map[string]interface{}{
		"roomId":   config.RoomID,
		"markdown": fmt.Sprintf("**%s**\n%s", serverChanTitle(title), content),
	}
	headers := map[string]string{"Authorization": "Bearer " + config.AccessToken}
	return s.sendHTTPRequestWithHeadersChecked(strings.TrimRight(webexAPIBaseURL, "/")+"/v1/messages", payload, headers, webexBusinessError)
}

// sendPagerDutyNotification 发送 PagerDuty 告警事件。
func (s *NotificationService) sendPagerDutyNotification(notification *models.ProductNotification, title, content string) error {
	var config models.PagerDutyConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 PagerDuty 配置失败: %v", err)
	}
	if strings.TrimSpace(config.RoutingKey) == "" {
		return NewNonRetryableError("INVALID_CONFIG", "PagerDuty Routing Key 不能为空", nil)
	}
	payload := map[string]interface{}{
		"routing_key":  config.RoutingKey,
		"event_action": "trigger",
		"payload": map[string]interface{}{
			"summary":  fmt.Sprintf("%s: %s", serverChanTitle(title), content),
			"source":   "GoodNewsRing",
			"severity": firstNonEmpty(config.Severity, "info"),
		},
	}
	return s.sendHTTPRequestWithHeadersChecked(pagerDutyAPIURL, payload, nil, pagerDutyBusinessError)
}

// sendOpsGenieNotification 发送 Opsgenie 告警。
func (s *NotificationService) sendOpsGenieNotification(notification *models.ProductNotification, title, content string) error {
	var config models.OpsGenieConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Opsgenie 配置失败: %v", err)
	}
	if strings.TrimSpace(config.APIKey) == "" {
		return NewNonRetryableError("INVALID_CONFIG", "Opsgenie API Key 不能为空", nil)
	}
	base := opsGenieUSAPIBaseURL
	if strings.EqualFold(config.Region, "eu") {
		base = opsGenieEUAPIBaseURL
	}
	payload := map[string]interface{}{
		"message":     serverChanTitle(title),
		"description": content,
		"alias":       "goodnewsring",
		"source":      "GoodNewsRing",
	}
	if config.Priority != "" {
		payload["priority"] = config.Priority
	}
	headers := map[string]string{"Authorization": "GenieKey " + config.APIKey}
	return s.sendHTTPRequestWithHeadersChecked(strings.TrimRight(base, "/")+"/v2/alerts", payload, headers, opsGenieBusinessError)
}

// sendSlackBotNotification 发送 Slack Bot 消息（可发到任意频道）。
func (s *NotificationService) sendSlackBotNotification(notification *models.ProductNotification, title, content string) error {
	var config models.SlackBotConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Slack Bot 配置失败: %v", err)
	}
	if strings.TrimSpace(config.BotToken) == "" || strings.TrimSpace(config.Channel) == "" {
		return NewNonRetryableError("INVALID_CONFIG", "Slack Bot 需要 Bot Token 与频道", nil)
	}
	payload := map[string]interface{}{
		"channel": config.Channel,
		"text":    fmt.Sprintf("*%s*\n%s", serverChanTitle(title), content),
	}
	headers := map[string]string{
		"Authorization": "Bearer " + config.BotToken,
		"Content-Type":  "application/json",
	}
	return s.sendHTTPRequestWithHeadersChecked(slackBotAPIURL, payload, headers, slackBotBusinessError)
}

// truncateRunes 按字符截断，避免把中文切成乱码。
func truncateRunes(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit]) + "…"
}
