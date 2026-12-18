package services

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// pushbulletAPIURL / simplepushAPIURL 做成包级变量，便于测试指向 httptest.Server。
var (
	pushbulletAPIURL = "https://api.pushbullet.com/v2/pushes"
	simplepushAPIURL = "https://simplepu.sh/"
)

// pushbulletBusinessError 检查 Pushbullet 401 响应体里的 invalid_access_token。
var pushbulletBusinessError businessErrorChecker = func(body []byte) string {
	var res struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		ErrorCode string `json:"error_code"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return ""
	}
	if res.ErrorCode == "" && res.Error.Message == "" {
		return "" // 成功体没有 error 字段
	}
	if res.ErrorCode == "" {
		return "Pushbullet 返回错误: " + res.Error.Message
	}
	msg := res.Error.Message
	if msg == "" {
		msg = res.ErrorCode
	}
	return fmt.Sprintf("Pushbullet 返回错误 %s: %s", res.ErrorCode, msg)
}

// sendPushbulletNotification 发送 Pushbullet 推送。
func (s *NotificationService) sendPushbulletNotification(notification *models.ProductNotification, title, content string) error {
	var config models.PushbulletConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Pushbullet 配置失败: %v", err)
	}
	if strings.TrimSpace(config.AccessToken) == "" {
		return NewNonRetryableError("INVALID_CONFIG", "Pushbullet Access Token 不能为空", nil)
	}

	payload := map[string]interface{}{
		"type":  "note",
		"title": serverChanTitle(title),
		"body":  content,
	}
	if config.DeviceIDen != "" {
		payload["device_iden"] = config.DeviceIDen
	}
	if config.ChannelTag != "" {
		payload["channel_tag"] = config.ChannelTag
	}

	headers := map[string]string{"Access-Token": config.AccessToken}
	return s.sendHTTPRequestWithHeadersChecked(pushbulletAPIURL, payload, headers, pushbulletBusinessError)
}

// sendSimplepushNotification 发送 Simplepush 推送（表单参数）。
func (s *NotificationService) sendSimplepushNotification(notification *models.ProductNotification, title, content string) error {
	var config models.SimplepushConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Simplepush 配置失败: %v", err)
	}
	if strings.TrimSpace(config.Key) == "" {
		return NewNonRetryableError("INVALID_CONFIG", "Simplepush Key 不能为空", nil)
	}

	payload := map[string]interface{}{
		"key":   config.Key,
		"title": serverChanTitle(title),
		"msg":   content,
	}
	if config.Event != "" {
		payload["event"] = config.Event
	}
	return s.sendJSONToEndpoint(simplepushAPIURL, payload, "", "", nil, nil)
}
