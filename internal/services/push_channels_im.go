package services

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 第五批渠道（2026-12-14）：Pushsafer / 飞书应用消息 / 钉钉应用消息 / Discord Bot。
//
// 实测结论：
//   - Pushsafer：无效 key 400 + {"status":0,"error":"..."}
//   - 飞书应用消息：gettoken 失败 200 + {"code":10003,"msg":"invalid param"}
//   - 钉钉应用消息：gettoken 失败 400 + {"code":"invalidClientIdOrSecret"}
//   - Discord Bot：无效 token 401 + {"message":"401: Unauthorized"}

var (
	pushsaferAPIURL        = "https://www.pushsafer.com/api"
	feishuTenantTokenURL   = "https://open.feishu.cn/open-apis/auth/v3/tenant_access_token/internal"
	feishuMessageURL       = "https://open.feishu.cn/open-apis/im/v1/messages"
	dingTalkAccessTokenURL = "https://api.dingtalk.com/v1.0/oauth2/accessToken"
	dingTalkRobotSendURL   = "https://api.dingtalk.com/v1.0/robot/oToMessages/batchSend"
	discordBotAPIBase      = "https://discord.com/api/v10"
)

// pushsaferBusinessError 检查 {"status":0,"error":"..."}。
var pushsaferBusinessError businessErrorChecker = func(body []byte) string {
	var res struct {
		Status *int   `json:"status"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.Status == nil {
		return ""
	}
	if *res.Status == 1 {
		return ""
	}
	msg := res.Error
	if msg == "" {
		msg = "unknown"
	}
	return "Pushsafer 返回错误: " + msg
}

// feishuAppBusinessError 检查 {"code":<非0>,"msg":"..."}。
var feishuAppBusinessError businessErrorChecker = func(body []byte) string {
	var res struct {
		Code *int   `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.Code == nil {
		return ""
	}
	if *res.Code == 0 {
		return ""
	}
	return fmt.Sprintf("飞书返回错误 code=%d: %s", *res.Code, res.Msg)
}

// dingTalkAppBusinessError 检查 {"code":"...","message":"..."}。
var dingTalkAppBusinessError businessErrorChecker = func(body []byte) string {
	var res struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return ""
	}
	if res.Code == "" {
		return ""
	}
	return fmt.Sprintf("钉钉返回错误 %s: %s", res.Code, res.Message)
}

// sendPushsaferNotification 发送 Pushsafer 推送。
func (s *NotificationService) sendPushsaferNotification(notification *models.ProductNotification, title, content string) error {
	var config models.PushsaferConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Pushsafer 配置失败: %v", err)
	}
	if strings.TrimSpace(config.PrivateKey) == "" {
		return NewNonRetryableError("INVALID_CONFIG", "Pushsafer 私钥不能为空", nil)
	}
	form := url.Values{}
	form.Set("k", config.PrivateKey)
	form.Set("t", serverChanTitle(title))
	form.Set("m", content)
	if config.Device != "" {
		form.Set("d", config.Device)
	}
	return s.sendFormChecked(pushsaferAPIURL, form, nil, pushsaferBusinessError)
}

// sendFeishuAppNotification 发送飞书应用消息（tenant_access_token → im/v1/messages）。
func (s *NotificationService) sendFeishuAppNotification(notification *models.ProductNotification, title, content string) error {
	var config models.FeishuAppConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析飞书应用消息配置失败: %v", err)
	}
	if config.AppID == "" || config.AppSecret == "" || config.ReceiveID == "" {
		return NewNonRetryableError("INVALID_CONFIG", "飞书应用消息需要 AppID、AppSecret 与接收者 ID", nil)
	}

	// 1) 换取 tenant_access_token。
	tokenPayload := map[string]string{"app_id": config.AppID, "app_secret": config.AppSecret}
	tokenResp, err := postJSONToEndpoint(feishuTenantTokenURL, tokenPayload)
	if err != nil {
		return NewRetryableError("NETWORK_ERROR", fmt.Sprintf("获取飞书 tenant_access_token 失败: %v", err), err)
	}
	if tokenResp["code"].(float64) != 0 {
		return NewNonRetryableError("AUTH", fmt.Sprintf("飞书 gettoken 失败 code=%v: %v",
			tokenResp["code"], tokenResp["msg"]), nil)
	}
	accessToken, _ := tokenResp["tenant_access_token"].(string)
	if accessToken == "" {
		return NewNonRetryableError("AUTH", "飞书未返回 tenant_access_token", nil)
	}

	// 2) 发送文本消息。
	idType := firstNonEmpty(config.IDType, "open_id")
	endpoint := fmt.Sprintf("%s?receive_id_type=%s", feishuMessageURL, url.QueryEscape(idType))
	payload := map[string]interface{}{
		"receive_id": config.ReceiveID,
		"msg_type":   "text",
		"content":    fmt.Sprintf(`{"text":%q}`, fmt.Sprintf("%s\n\n%s", serverChanTitle(title), content)),
	}
	headers := map[string]string{"Authorization": "Bearer " + accessToken}
	return s.sendHTTPRequestWithHeadersChecked(endpoint, payload, headers, feishuAppBusinessError)
}

// sendDingTalkAppNotification 发送钉钉应用消息（accessToken → robot/oToMessages/batchSend）。
func (s *NotificationService) sendDingTalkAppNotification(notification *models.ProductNotification, title, content string) error {
	var config models.DingTalkAppConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析钉钉应用消息配置失败: %v", err)
	}
	if config.AppKey == "" || config.AppSecret == "" || config.AgentID == 0 || len(config.UserIDs) == 0 {
		return NewNonRetryableError("INVALID_CONFIG", "钉钉应用消息需要 AppKey、AppSecret、AgentID 与接收成员", nil)
	}

	tokenPayload := map[string]string{"appKey": config.AppKey, "appSecret": config.AppSecret}
	tokenResp, err := postJSONToEndpoint(dingTalkAccessTokenURL, tokenPayload)
	if err != nil {
		return NewRetryableError("NETWORK_ERROR", fmt.Sprintf("获取钉钉 accessToken 失败: %v", err), err)
	}
	accessToken, _ := tokenResp["accessToken"].(string)
	if accessToken == "" {
		return NewNonRetryableError("AUTH", fmt.Sprintf("钉钉 gettoken 失败 code=%v: %v",
			tokenResp["code"], tokenResp["message"]), nil)
	}

	payload := map[string]interface{}{
		"robotCode": config.AppKey,
		"userIds":   config.UserIDs,
		"msgParam":  fmt.Sprintf(`{"content":%q}`, fmt.Sprintf("%s\n\n%s", serverChanTitle(title), content)),
		"msgKey":    "sampleText",
	}
	headers := map[string]string{
		"x-acs-dingtalk-access-token": accessToken,
		"Content-Type":                "application/json",
	}
	return s.sendHTTPRequestWithHeadersChecked(dingTalkRobotSendURL, payload, headers, dingTalkAppBusinessError)
}

// sendDiscordBotNotification 发送 Discord Bot 消息（发到任意频道）。
func (s *NotificationService) sendDiscordBotNotification(notification *models.ProductNotification, title, content string) error {
	var config models.DiscordBotConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Discord Bot 配置失败: %v", err)
	}
	if strings.TrimSpace(config.BotToken) == "" || strings.TrimSpace(config.ChannelID) == "" {
		return NewNonRetryableError("INVALID_CONFIG", "Discord Bot 需要 Bot Token 与频道 ID", nil)
	}
	endpoint := fmt.Sprintf("%s/channels/%s/messages", strings.TrimRight(discordBotAPIBase, "/"), url.PathEscape(config.ChannelID))
	payload := map[string]interface{}{
		"embeds": []map[string]interface{}{{
			"title":       serverChanTitle(title),
			"description": content,
			"color":       5793266,
		}},
	}
	headers := map[string]string{
		"Authorization": "Bot " + config.BotToken,
		"Content-Type":  "application/json",
	}
	return s.sendHTTPRequestWithHeadersChecked(endpoint, payload, headers, nil)
}

// postJSONToEndpoint 发送 JSON POST 并解析返回的 JSON 对象（用于 gettoken 类接口）。
func postJSONToEndpoint(endpoint string, payload interface{}) (map[string]interface{}, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var out map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("响应不是 JSON")
	}
	return out, nil
}
