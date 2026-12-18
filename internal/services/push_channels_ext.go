package services

import (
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

// 「尽可能支持所有通知信道」第二批（2026-12-14）。全部走统一的
// sendHTTPRequestChecked，错误形态已用真实接口实测：
//   - ntfy：成功 200 + {"event":"message"}；鉴权失败 401 + {"code":40101}
//   - Pushover：成功 200；token 错误 400 + {"errors":[...]}
//   - Gotify：成功 200；token 错误 401
//   - WxPusher：成功 200 + {"code":1000,"success":true}；token 错误 200 + {"code":1001}
//   - 企业微信应用消息：成功 200 + {"errcode":0}；corpid 错误 200 + {"errcode":40013}
//   - Google Chat：成功 200；webhook 错误 400
//   - Teams / Mattermost / Rocket.Chat：均只看状态码

var (
	ntfyAPIBaseURL       = "https://ntfy.sh"
	gotifyDefaultServer  = "" // 必填自建地址，无默认
	workWechatTokenURL   = "https://qyapi.weixin.qq.com/cgi-bin/gettoken"
	workWechatMessageURL = "https://qyapi.weixin.qq.com/cgi-bin/message/send"
	pushoverAPIURL       = "https://api.pushover.net/1/messages.json"
	wxPusherAPIURL       = "https://wxpusher.zjiecode.com/api/send/message"
)

// ntfyBusinessError 检查 ntfy 的鉴权错误体。
var ntfyBusinessError businessErrorChecker = func(body []byte) string {
	var res struct {
		Code  *int   `json:"code"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.Code == nil {
		return "" // 成功体没有 code 字段
	}
	if *res.Code == 0 {
		return ""
	}
	return fmt.Sprintf("ntfy 返回错误 code=%d: %s", *res.Code, res.Error)
}

var pushoverBusinessError businessErrorChecker = func(body []byte) string {
	var res struct {
		Status *int     `json:"status"`
		Errors []string `json:"errors"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.Status == nil {
		return ""
	}
	if *res.Status == 1 {
		return ""
	}
	return "Pushover 返回错误: " + strings.Join(res.Errors, "; ")
}

var wxPusherBusinessError businessErrorChecker = func(body []byte) string {
	var res struct {
		Code    *int   `json:"code"`
		Msg     string `json:"msg"`
		Success bool   `json:"success"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.Code == nil {
		return ""
	}
	// WxPusher 成功 code=1000。
	if *res.Code == 1000 && res.Success {
		return ""
	}
	return fmt.Sprintf("WxPusher 返回错误 code=%d: %s", *res.Code, res.Msg)
}

var workWechatBizBusinessError businessErrorChecker = func(body []byte) string {
	var res struct {
		ErrCode *int   `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.ErrCode == nil {
		return ""
	}
	if *res.ErrCode == 0 {
		return ""
	}
	return fmt.Sprintf("企业微信返回业务错误 errcode=%d: %s", *res.ErrCode, res.ErrMsg)
}

// sendNtfyNotification 发送 ntfy 推送。
func (s *NotificationService) sendNtfyNotification(notification *models.ProductNotification, title, content string) error {
	var config models.NtfyConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 ntfy 配置失败: %v", err)
	}
	topic := strings.TrimSpace(config.Topic)
	if topic == "" {
		return NewNonRetryableError("INVALID_CONFIG", "ntfy Topic 不能为空", nil)
	}

	server := strings.TrimRight(strings.TrimSpace(config.Server), "/")
	if server == "" {
		server = ntfyAPIBaseURL
	}
	endpoint := server + "/" + url.PathEscape(topic)

	// ntfy 支持 JSON 发布：{"topic","title","message","priority","tags"}。
	payload := map[string]interface{}{
		"topic":   topic,
		"title":   serverChanTitle(title),
		"message": content,
	}
	if config.Priority != "" {
		if p, err := strconv.Atoi(config.Priority); err == nil {
			payload["priority"] = p
		}
	}
	if config.Tags != "" {
		payload["tags"] = strings.Split(config.Tags, ",")
	}

	return s.sendJSONToEndpoint(endpoint, payload, config.Username, config.Password, nil, ntfyBusinessError)
}

// sendPushoverNotification 发送 Pushover 推送（表单参数）。
func (s *NotificationService) sendPushoverNotification(notification *models.ProductNotification, title, content string) error {
	var config models.PushoverConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Pushover 配置失败: %v", err)
	}
	if strings.TrimSpace(config.Token) == "" || strings.TrimSpace(config.User) == "" {
		return NewNonRetryableError("INVALID_CONFIG", "Pushover Token 与 User Key 不能为空", nil)
	}

	form := url.Values{}
	form.Set("token", config.Token)
	form.Set("user", config.User)
	form.Set("title", serverChanTitle(title))
	form.Set("message", content)
	if config.Device != "" {
		form.Set("device", config.Device)
	}
	if config.Sound != "" {
		form.Set("sound", config.Sound)
	}
	if config.Priority != 0 {
		form.Set("priority", strconv.Itoa(config.Priority))
	}

	return s.sendFormChecked(pushoverAPIURL, form, nil, pushoverBusinessError)
}

// sendGotifyNotification 发送 Gotify 推送（自建）。
func (s *NotificationService) sendGotifyNotification(notification *models.ProductNotification, title, content string) error {
	var config models.GotifyConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Gotify 配置失败: %v", err)
	}
	server := strings.TrimRight(strings.TrimSpace(config.Server), "/")
	token := strings.TrimSpace(config.Token)
	if server == "" || token == "" {
		return NewNonRetryableError("INVALID_CONFIG", "Gotify 服务地址与 Token 不能为空", nil)
	}

	endpoint := fmt.Sprintf("%s/message?token=%s", server, url.QueryEscape(token))
	payload := map[string]interface{}{
		"title":    serverChanTitle(title),
		"message":  content,
		"priority": 5,
	}
	return s.sendJSONToEndpoint(endpoint, payload, "", "", nil, nil)
}

// sendWxPusherNotification 发送 WxPusher（微信）。
func (s *NotificationService) sendWxPusherNotification(notification *models.ProductNotification, title, content string) error {
	var config models.WxPusherConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 WxPusher 配置失败: %v", err)
	}
	if strings.TrimSpace(config.AppToken) == "" {
		return NewNonRetryableError("INVALID_CONFIG", "WxPusher AppToken 不能为空", nil)
	}
	if len(config.UIDs) == 0 && len(config.TopicIDs) == 0 {
		return NewNonRetryableError("INVALID_CONFIG", "WxPusher 至少需要填写一个 UID 或主题 ID", nil)
	}

	payload := map[string]interface{}{
		"appToken":    config.AppToken,
		"content":     fmt.Sprintf("### %s\n\n%s", serverChanTitle(title), content),
		"summary":     serverChanTitle(title),
		"contentType": 3, // 3 = markdown
		"uids":        config.UIDs,
	}
	if len(config.TopicIDs) > 0 {
		payload["topicIds"] = config.TopicIDs
	}
	return s.sendJSONToEndpoint(wxPusherAPIURL, payload, "", "", nil, wxPusherBusinessError)
}

// sendWorkWechatAppNotification 发送企业微信应用消息。
// 与群机器人不同：先 gettoken 换 access_token，再向指定成员/部门发文本卡片。
func (s *NotificationService) sendWorkWechatAppNotification(notification *models.ProductNotification, title, content string) error {
	var config models.WorkWechatAppConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析企业微信应用消息配置失败: %v", err)
	}
	if config.CorpID == "" || config.Secret == "" || config.AgentID == 0 {
		return NewNonRetryableError("INVALID_CONFIG", "企业微信应用消息需要 corpid、secret 与 agentid", nil)
	}
	toUser := firstNonEmpty(config.ToUser, "@all")

	// 1) 获取 access_token。
	tokenURL := fmt.Sprintf("%s?corpid=%s&corpsecret=%s",
		workWechatTokenURL, url.QueryEscape(config.CorpID), url.QueryEscape(config.Secret))
	tokenResp, err := httpGetJSON(tokenURL)
	if err != nil {
		return NewRetryableError("NETWORK_ERROR", fmt.Sprintf("获取企业微信 access_token 失败: %v", err), err)
	}
	accessToken, ok := tokenResp["access_token"].(string)
	if !ok || accessToken == "" {
		// access_token 缺失通常是 corpid/secret 错误，重试不会变好。
		return NewNonRetryableError("AUTH", fmt.Sprintf("企业微信 gettoken 失败: errcode=%v errmsg=%v",
			tokenResp["errcode"], tokenResp["errmsg"]), nil)
	}

	// 2) 发送文本消息。
	payload := map[string]interface{}{
		"touser":  toUser,
		"msgtype": "text",
		"agentid": config.AgentID,
		"text": map[string]string{
			"content": fmt.Sprintf("%s\n\n%s", serverChanTitle(title), content),
		},
	}
	if config.ToParty != "" {
		payload["toparty"] = config.ToParty
	}
	if config.ToTag != "" {
		payload["totag"] = config.ToTag
	}
	endpoint := workWechatMessageURL + "?access_token=" + url.QueryEscape(accessToken)
	return s.sendJSONToEndpoint(endpoint, payload, "", "", nil, workWechatBizBusinessError)
}

// sendGoogleChatNotification 发送 Google Chat 消息。
func (s *NotificationService) sendGoogleChatNotification(notification *models.ProductNotification, title, content string) error {
	var config models.GoogleChatConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Google Chat 配置失败: %v", err)
	}
	if strings.TrimSpace(config.WebhookURL) == "" {
		return NewNonRetryableError("INVALID_CONFIG", "Google Chat Webhook URL 不能为空", nil)
	}
	payload := map[string]interface{}{
		"text": fmt.Sprintf("*%s*\n%s", serverChanTitle(title), content),
	}
	return s.sendJSONToEndpoint(config.WebhookURL, payload, "", "", nil, nil)
}

// sendMSTeamsNotification 发送 Microsoft Teams 消息。
func (s *NotificationService) sendMSTeamsNotification(notification *models.ProductNotification, title, content string) error {
	var config models.MSTeamsConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Teams 配置失败: %v", err)
	}
	if strings.TrimSpace(config.WebhookURL) == "" {
		return NewNonRetryableError("INVALID_CONFIG", "Teams Webhook URL 不能为空", nil)
	}
	// Incoming Webhook 用 MessageCard；Workflows 用 adaptive 简化结构，两者兼容 text。
	payload := map[string]interface{}{
		"@type":    "MessageCard",
		"@context": "https://schema.org/extensions",
		"summary":  serverChanTitle(title),
		"title":    serverChanTitle(title),
		"text":     content,
	}
	return s.sendJSONToEndpoint(config.WebhookURL, payload, "", "", nil, nil)
}

// sendMattermostNotification 发送 Mattermost 消息。
func (s *NotificationService) sendMattermostNotification(notification *models.ProductNotification, title, content string) error {
	var config models.MattermostConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Mattermost 配置失败: %v", err)
	}
	if strings.TrimSpace(config.WebhookURL) == "" {
		return NewNonRetryableError("INVALID_CONFIG", "Mattermost Webhook URL 不能为空", nil)
	}
	payload := map[string]interface{}{
		"text": fmt.Sprintf("#### %s\n%s", serverChanTitle(title), content),
	}
	if config.Channel != "" {
		payload["channel"] = config.Channel
	}
	if config.Username != "" {
		payload["username"] = config.Username
	}
	return s.sendJSONToEndpoint(config.WebhookURL, payload, "", "", nil, nil)
}

// sendRocketChatNotification 发送 Rocket.Chat 消息。
func (s *NotificationService) sendRocketChatNotification(notification *models.ProductNotification, title, content string) error {
	var config models.RocketChatConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析 Rocket.Chat 配置失败: %v", err)
	}
	if strings.TrimSpace(config.WebhookURL) == "" {
		return NewNonRetryableError("INVALID_CONFIG", "Rocket.Chat Webhook URL 不能为空", nil)
	}
	payload := map[string]interface{}{
		"text": fmt.Sprintf("*%s*\n%s", serverChanTitle(title), content),
	}
	if config.Channel != "" {
		payload["channel"] = config.Channel
	}
	return s.sendJSONToEndpoint(config.WebhookURL, payload, "", "", nil, nil)
}

// sendJSONToEndpoint 发送 JSON POST，可选 Basic Auth 与自定义头，并检查业务错误。
func (s *NotificationService) sendJSONToEndpoint(endpoint string, payload interface{}, username, password string, headers map[string]string, check businessErrorChecker) error {
	merged := map[string]string{}
	for k, v := range headers {
		merged[k] = v
	}
	// 私有主题需要 Basic Auth；匿名访问时两者都为空，不加头。
	if strings.TrimSpace(username) != "" || strings.TrimSpace(password) != "" {
		req, err := http.NewRequest(http.MethodPost, endpoint, nil)
		if err != nil {
			return NewNonRetryableError("REQUEST_ERROR", fmt.Sprintf("创建请求失败: %v", err), err)
		}
		req.SetBasicAuth(username, password)
		merged["Authorization"] = req.Header.Get("Authorization")
	}
	return s.sendHTTPRequestWithHeadersChecked(endpoint, payload, merged, check)
}

// sendFormChecked 发送 application/x-www-form-urlencoded POST（Pushover 用）。
func (s *NotificationService) sendFormChecked(endpoint string, form url.Values, headers map[string]string, check businessErrorChecker) error {
	req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return NewNonRetryableError("REQUEST_ERROR", fmt.Sprintf("创建请求失败: %v", err), err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return NewRetryableError("NETWORK_ERROR", fmt.Sprintf("发送请求失败: %v", err), err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	// 接受全部 2xx：个别渠道成功时返回非标准状态码（如 Pushsafer 的 250）。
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

// httpGetJSON 发送 GET 并解析 JSON 对象。
func httpGetJSON(endpoint string) (map[string]interface{}, error) {
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Get(endpoint)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var out map[string]interface{}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("响应不是 JSON: %s", string(body))
	}
	return out, nil
}
