package services

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 本文件实现三个「填一个 Key 就能推到手机/微信」的轻量渠道：
//   - Bark（iOS，api.day.app，可自建）
//   - PushPlus（微信，pushplus.plus）
//   - PushDeer（微信，api2.pushdeer.com，可自建）
//
// 它们的共同特点是：错误配置时多数返回 HTTP 200 + 业务错误码，
// 因此发送后必须检查响应体（businessErrorChecker），否则会假成功。

// 端点做成包级变量，便于测试指向 httptest.Server。
var (
	barkAPIBaseURL     = "https://api.day.app"
	pushPlusAPIBaseURL = "https://www.pushplus.plus"
	pushDeerAPIBaseURL = "https://api2.pushdeer.com"
)

// barkBusinessError / pushPlusBusinessError / pushDeerBusinessError 解析响应体。
// 成功时 code=200（Bark）/ code=200（PushPlus）/ code=0（PushDeer）。
var barkBusinessError businessErrorChecker = func(body []byte) string {
	var res struct {
		Code    *int   `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.Code == nil {
		return ""
	}
	// Bark 成功 code=200；设备 Key 错误是 400。
	if *res.Code == 200 {
		return ""
	}
	return fmt.Sprintf("Bark 返回业务错误 code=%d: %s", *res.Code, res.Message)
}

var pushPlusBusinessError businessErrorChecker = func(body []byte) string {
	var res struct {
		Code *int   `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.Code == nil {
		return ""
	}
	// PushPlus 成功 code=200。
	if *res.Code == 200 {
		return ""
	}
	return fmt.Sprintf("PushPlus 返回业务错误 code=%d: %s", *res.Code, res.Msg)
}

var pushDeerBusinessError businessErrorChecker = func(body []byte) string {
	var res struct {
		Code    *int   `json:"code"`
		Error   string `json:"error"`
		Content struct {
			Result string `json:"result"` // ERROR / SUCCESS
			Desc   string `json:"desc"`
		} `json:"content"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.Code == nil {
		return ""
	}
	// PushDeer 成功 code=0；Key 错误是 80501。
	if *res.Code != 0 {
		msg := res.Error
		if msg == "" {
			msg = res.Content.Desc
		}
		return fmt.Sprintf("PushDeer 返回业务错误 code=%d: %s", *res.Code, msg)
	}
	// code=0 但 content.result=ERROR（某些版本用这个表达失败）。
	if strings.EqualFold(res.Content.Result, "ERROR") && res.Content.Desc != "" {
		return "PushDeer 发送失败: " + res.Content.Desc
	}
	return ""
}

// sendBarkNotification 发送 Bark 推送。
func (s *NotificationService) sendBarkNotification(notification *models.ProductNotification, title, content string) error {
	var config models.BarkConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Bark 配置失败: %v", err)
	}
	deviceKey := strings.TrimSpace(config.DeviceKey)
	if deviceKey == "" {
		return NewNonRetryableError("INVALID_CONFIG", "Bark Device Key 不能为空", nil)
	}

	// Bark 支持两种写法：POST JSON 或 GET 路径 /<key>/<title>/<body>。
	// 用 POST JSON：标题/正文里出现斜杠、表情时不会被 URL 编码破坏。
	base := strings.TrimRight(strings.TrimSpace(config.Server), "/")
	if base == "" {
		base = barkAPIBaseURL
	}
	endpoint := base + "/" + url.PathEscape(deviceKey)

	payload := map[string]interface{}{
		"title": serverChanTitle(title), // 复用单行/长度规整
		"body":  content,
	}
	if config.Group != "" {
		payload["group"] = config.Group
	}
	if config.Icon != "" {
		payload["icon"] = config.Icon
	}
	if config.Sound != "" {
		payload["sound"] = config.Sound
	}

	return s.sendHTTPRequestChecked(endpoint, payload, barkBusinessError)
}

// sendPushPlusNotification 发送 PushPlus 推送。
func (s *NotificationService) sendPushPlusNotification(notification *models.ProductNotification, title, content string) error {
	var config models.PushPlusConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 PushPlus 配置失败: %v", err)
	}
	token := strings.TrimSpace(config.Token)
	if token == "" {
		return NewNonRetryableError("INVALID_CONFIG", "PushPlus Token 不能为空", nil)
	}

	payload := map[string]interface{}{
		"token":    token,
		"title":    serverChanTitle(title),
		"content":  content,
		"template": firstNonEmpty(config.Template, "markdown"),
	}
	if config.Topic != "" {
		payload["topic"] = config.Topic
	}

	return s.sendHTTPRequestChecked(strings.TrimRight(pushPlusAPIBaseURL, "/")+"/send", payload, pushPlusBusinessError)
}

// sendPushDeerNotification 发送 PushDeer 推送。
func (s *NotificationService) sendPushDeerNotification(notification *models.ProductNotification, title, content string) error {
	var config models.PushDeerConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 PushDeer 配置失败: %v", err)
	}
	pushKey := strings.TrimSpace(config.PushKey)
	if pushKey == "" {
		return NewNonRetryableError("INVALID_CONFIG", "PushDeer PushKey 不能为空", nil)
	}

	base := strings.TrimRight(strings.TrimSpace(config.Endpoint), "/")
	if base == "" {
		base = pushDeerAPIBaseURL
	}
	payload := map[string]interface{}{
		"pushkey": pushKey,
		"text":    serverChanTitle(title),
		"desp":    content,
		"type":    "markdown",
	}

	return s.sendHTTPRequestChecked(base+"/message/push", payload, pushDeerBusinessError)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
