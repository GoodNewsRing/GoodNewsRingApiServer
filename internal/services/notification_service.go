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

// NewNotificationError 按 retryable 直接构造错误。
func NewNotificationError(code, message string, retryable bool) *NotificationError {
	return &NotificationError{Code: code, Message: message, Retryable: retryable}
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

// LocalExecOnlyCode 是「本地执行型渠道不归服务端投递」的机器码。
// 它不是失败：服务端本就没有可执行的发送动作。消费方必须用 IsLocalExecOnlyError
// 识别它并走中性分支，而不是当成一次「本该送达却没送到」的失败。
const LocalExecOnlyCode = "BROWSER_PUSH_LOCAL"

// LocalExecNote 写进本地执行型渠道记录上的说明：为什么这条记录不是成功也不是失败。
const LocalExecNote = "本地执行型渠道：送达由浏览器在本地完成，服务端未投递也不应判失败"

// IsLocalExecOnlyError 判断一个发送错误是否只是「本地执行型渠道」的标志。
//
// 只认类型化错误的 Code，不做文案匹配：文案是给人看的，随时会改；
// 用文案判断会让任意一条恰好含「浏览器」字样的真错误被静默吞掉。
func IsLocalExecOnlyError(err error) bool {
	if err == nil {
		return false
	}
	notifErr, ok := err.(*NotificationError)
	if !ok {
		return false
	}
	return notifErr.Code == LocalExecOnlyCode
}

// IsLocalExecChannel 判断一条通知配置是否属于「只由前端本地执行」的渠道。
// 所有发送/重试/告警/体检的调用方都应先问这一句，再决定要不要走服务端链路。
func IsLocalExecChannel(notification *models.ProductNotification) bool {
	return notification.IsLocalExecOnly()
}

// isRateLimitBusinessError 识别业务错误里的限流/繁忙类错误。
// 这些错误稍后重试可能成功，其余业务错误（鉴权/参数）重试没有意义。
func isRateLimitBusinessError(message string) bool {
	lower := strings.ToLower(message)
	for _, kw := range []string{"频率", "频繁", "限流", "rate limit", "too many", "busy", "稍后"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// IsRetryableError 判断错误是否可重试。这是全系统唯一的判断实现：
// evaluator 首次发送与 retry_worker 重试都调用它，避免两套规则给出相反结论。
//
// 判定优先级：类型化的 NotificationError > HTTP 状态码 > 文案兜底。
func IsRetryableError(err error) bool {
	if err == nil {
		return false
	}
	if notifErr, ok := err.(*NotificationError); ok {
		return notifErr.Retryable
	}
	errStr := strings.ToLower(err.Error())

	// 4xx（429 除外）是调用方配置问题，重试不会变好；5xx 与 429 可重试。
	// 用状态码判断而不是文案匹配，避免 "invalid" 之类的关键词被网络错误误命中。
	//
	// 两套渠道写的文案不同：HTTP 渠道是「状态码: 400」，WebHook 是「状态码 400」。
	// 此前只匹配带冒号的写法，WebHook 的 401/403/404 会被当成可重试错误一路重试，
	// 既拖长失败确认时间，也让「坏配置」迟迟不进终态、告警发不出来。
	if code, ok := extractStatusCode(errStr); ok {
		if code == http.StatusTooManyRequests {
			return true
		}
		if code >= 400 && code < 500 {
			return false
		}
		return code >= 500
	}

	// 不可重试的错误模式（配置/解析类问题，重试没有意义）：
	// 缺少必填项、地址格式非法、配置解析失败都属于「重试也不会变好」。
	nonRetryablePatterns := []string{
		"解析",
		"配置失败",
		"不支持",
		"invalid",
		"不能为空",
	}
	for _, pattern := range nonRetryablePatterns {
		if strings.Contains(errStr, strings.ToLower(pattern)) {
			return false
		}
	}

	return true
}

// extractStatusCode 从错误文案里抽出 HTTP 状态码。
// 兼容「状态码: 400」「状态码 400」「code 400」等写法：中文两字后面可带冒号，
// 数字与后续内容之间可能有冒号/逗号/空格。
func extractStatusCode(errStr string) (int, bool) {
	idx := strings.Index(errStr, "状态码")
	if idx < 0 {
		idx = strings.Index(errStr, "status code")
	}
	if idx < 0 {
		return 0, false
	}
	rest := errStr[idx:]
	// 从「状态码」之后找第一段连续数字。
	start := -1
	for i := 0; i < len(rest); i++ {
		if rest[i] >= '0' && rest[i] <= '9' {
			start = i
			break
		}
	}
	if start < 0 {
		return 0, false
	}
	end := start
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	status, convErr := strconv.Atoi(rest[start:end])
	if convErr != nil {
		return 0, false
	}
	return status, true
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
	case models.NotificationTypeBark:
		return s.sendBarkNotification(notification, title, content)
	case models.NotificationTypePushPlus:
		return s.sendPushPlusNotification(notification, title, content)
	case models.NotificationTypePushDeer:
		return s.sendPushDeerNotification(notification, title, content)
	case models.NotificationTypeNtfy:
		return s.sendNtfyNotification(notification, title, content)
	case models.NotificationTypePushover:
		return s.sendPushoverNotification(notification, title, content)
	case models.NotificationTypeGotify:
		return s.sendGotifyNotification(notification, title, content)
	case models.NotificationTypeWxPusher:
		return s.sendWxPusherNotification(notification, title, content)
	case models.NotificationTypeWorkWechatApp:
		return s.sendWorkWechatAppNotification(notification, title, content)
	case models.NotificationTypeGoogleChat:
		return s.sendGoogleChatNotification(notification, title, content)
	case models.NotificationTypeMSTeams:
		return s.sendMSTeamsNotification(notification, title, content)
	case models.NotificationTypeMattermost:
		return s.sendMattermostNotification(notification, title, content)
	case models.NotificationTypeRocketChat:
		return s.sendRocketChatNotification(notification, title, content)
	case models.NotificationTypePushbullet:
		return s.sendPushbulletNotification(notification, title, content)
	case models.NotificationTypeSimplepush:
		return s.sendSimplepushNotification(notification, title, content)
	case models.NotificationTypeZulip:
		return s.sendZulipNotification(notification, title, content)
	case models.NotificationTypeMatrix:
		return s.sendMatrixNotification(notification, title, content)
	case models.NotificationTypeMastodon:
		return s.sendMastodonNotification(notification, title, content)
	case models.NotificationTypeTwilioSMS:
		return s.sendTwilioSMSNotification(notification, title, content)
	case models.NotificationTypeQmsg:
		return s.sendQmsgNotification(notification, title, content)
	case models.NotificationTypePushMe:
		return s.sendPushMeNotification(notification, title, content)
	case models.NotificationTypeWebex:
		return s.sendWebexNotification(notification, title, content)
	case models.NotificationTypePagerDuty:
		return s.sendPagerDutyNotification(notification, title, content)
	case models.NotificationTypeOpsGenie:
		return s.sendOpsGenieNotification(notification, title, content)
	case models.NotificationTypeSlackBot:
		return s.sendSlackBotNotification(notification, title, content)
	case models.NotificationTypePushsafer:
		return s.sendPushsaferNotification(notification, title, content)
	case models.NotificationTypeFeishuApp:
		return s.sendFeishuAppNotification(notification, title, content)
	case models.NotificationTypeDingTalkApp:
		return s.sendDingTalkAppNotification(notification, title, content)
	case models.NotificationTypeDiscordBot:
		return s.sendDiscordBotNotification(notification, title, content)
	case models.NotificationTypeBrowserPush:
		// 浏览器推送由前端在本地弹 Notification，服务端没有可执行的发送动作。
		// 这里不能返回 nil：真送达类调用会把它记成 success，测试接口也会提示
		// 「发送成功」，但用户其实什么都收不到。返回带机器码的错误，让调用方用
		// IsLocalExecOnlyError 改走本地测试/本地动作，而不是把它当失败。
		return NewNonRetryableError(LocalExecOnlyCode,
			"浏览器推送由前端本地执行，请在浏览器里点击测试按钮", nil)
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

	return s.sendHTTPRequestChecked(config.WebhookURL, message, workWechatBusinessError)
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

	return s.sendHTTPRequestChecked(webhookURL, message, dingTalkBusinessError)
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

	return s.sendHTTPRequestChecked(config.WebhookURL, message, feishuBusinessError)
}

// Server 酱有两套端点，按 SendKey 前缀选择：
//   - 旧版（SCT 开头）: https://sctapi.ftqq.com/{key}.send
//   - Server酱³（sctp 开头）: https://push.ft07.com/send/{key}.send
//
// 两者都只接受同一个消息结构（title + desp）。此前只硬编码旧端点，
// 新版 SendKey 会一直被发到错误的域名。
//
// 作为包级变量而非常量：测试可以把它指向 httptest.Server，
// 从而验证真实请求体与业务错误判定，不影响生产行为。
var (
	serverChanLegacyAPIBaseURL = "https://sctapi.ftqq.com"
	serverChan3APIBaseURL      = "https://push.ft07.com/send"
)

// serverChanSendURL 根据 SendKey 前缀选择端点。
// 大小写不敏感：用户可能从控制台复制出不同大小写。
func serverChanSendURL(sendKey string) string {
	sendKey = strings.TrimSpace(sendKey)
	if strings.HasPrefix(strings.ToLower(sendKey), "sctp") {
		return fmt.Sprintf("%s/%s.send", strings.TrimRight(serverChan3APIBaseURL, "/"), sendKey)
	}
	return fmt.Sprintf("%s/%s.send", strings.TrimRight(serverChanLegacyAPIBaseURL, "/"), sendKey)
}

// serverChanTitle 规整 title：Server 酱要求 title 必填且不能含换行，
// 超长会被截断显示。这里压成单行并截到 32 个字符。
func serverChanTitle(title string) string {
	title = strings.TrimSpace(strings.Join(strings.FieldsFunc(title, func(r rune) bool {
		return r == '\n' || r == '\r'
	}), " "))
	if title == "" {
		title = "捷音坊通知"
	}
	runes := []rune(title)
	if len(runes) > 32 {
		title = string(runes[:32])
	}
	return title
}

// sendServerChanNotification 发送Server酱通知
// 文档: https://sct.ftqq.com/sendkey
func (s *NotificationService) sendServerChanNotification(notification *models.ProductNotification, title, content string) error {
	var config models.ServerChanConfig
	if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
		return fmt.Errorf("解析Server酱配置失败: %v", err)
	}
	if strings.TrimSpace(config.SendKey) == "" {
		return NewNonRetryableError("INVALID_CONFIG", "Server酱SendKey不能为空", nil)
	}

	// 文档: https://sct.ftqq.com/sendkey（旧版）/ https://doc.sc3.ft07.com（Server酱³）
	webhookURL := serverChanSendURL(config.SendKey)

	// 使用JSON格式发送，desp 支持 Markdown；title 必填且不能含换行。
	message := map[string]interface{}{
		"title": serverChanTitle(title),
		"desp":  content,
	}

	// Server 酱在 SendKey 错误时返回 HTTP 200 + {"code":40001}，
	// 必须检查响应体，否则错误配置会被记成「已送达微信」。
	return s.sendHTTPRequestChecked(webhookURL, message, serverChanBusinessError)
}

// businessErrorChecker 解析「HTTP 2xx 但业务失败」的响应体。
// 返回空串表示成功；否则返回错误描述。
//
// 企微 / 钉钉 / 飞书 参数错误（webhook 配错、机器人被删）时依然回 HTTP 200，
// 把错误码放在响应体里；只查状态码会把这些失败记成发送成功，既不会重试也不会
// 在通知记录/健康状态里露出任何异常。Server 酱旧端点错误时回 400（状态码能拦住），
// 但 Server酱³ 新端点回 200 + code，因此同样走检查器。
type businessErrorChecker func(body []byte) string

var serverChanBusinessError businessErrorChecker = func(body []byte) string {
	// 成功: {"code":0,...}；Key 错误: {"code":40001,"message":"[AUTH]错误的Key"}。
	var res struct {
		Code    *int   `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.Code == nil {
		return "" // 非 JSON 或没有 code 字段：交给状态码判断
	}
	if *res.Code == 0 {
		return ""
	}
	msg := strings.TrimSpace(res.Message)
	if msg == "" {
		msg = fmt.Sprintf("code=%d", *res.Code)
	}
	return fmt.Sprintf("Server酱返回业务错误 code=%d: %s", *res.Code, msg)
}

var workWechatBusinessError businessErrorChecker = func(body []byte) string {
	// 成功: {"errcode":0,"errmsg":"ok"}。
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

var dingTalkBusinessError businessErrorChecker = func(body []byte) string {
	// 成功: {"errcode":0,"errmsg":"ok"}。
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
	return fmt.Sprintf("钉钉返回业务错误 errcode=%d: %s", *res.ErrCode, res.ErrMsg)
}

var feishuBusinessError businessErrorChecker = func(body []byte) string {
	// 成功: {"code":0,"msg":"success"}；失败: {"code":19001,"msg":"..."}。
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
	return fmt.Sprintf("飞书返回业务错误 code=%d: %s", *res.Code, res.Msg)
}

// sendHTTPRequest 发送HTTP请求（不校验业务错误码，用于只认状态码的渠道）。
func (s *NotificationService) sendHTTPRequest(webhookURL string, message interface{}) error {
	return s.sendHTTPRequestWithHeaders(webhookURL, message, nil)
}

// sendHTTPRequestChecked 发送请求，成功状态码后再跑一次业务错误检查。
func (s *NotificationService) sendHTTPRequestChecked(webhookURL string, message interface{}, check businessErrorChecker) error {
	return s.sendHTTPRequestWithHeadersChecked(webhookURL, message, nil, check)
}

// sendHTTPRequestWithHeaders 发送带自定义头部的HTTP请求
func (s *NotificationService) sendHTTPRequestWithHeaders(webhookURL string, message interface{}, headers map[string]string) error {
	return s.sendHTTPRequestWithHeadersChecked(webhookURL, message, headers, nil)
}

// sendHTTPRequestWithHeadersChecked 是全部 HTTP 通知渠道的最终发送实现。
// 状态码 2xx 之后，若给了 check，还要确认响应体里没有业务错误。
func (s *NotificationService) sendHTTPRequestWithHeadersChecked(webhookURL string, message interface{}, headers map[string]string, check businessErrorChecker) error {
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

	// 接受全部 2xx：个别渠道成功时返回非标准状态码（如 Pushsafer 的 250）。
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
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

	// 状态码 200 不代表送达：企微/钉钉/飞书/Server 酱/推送类渠道把业务错误码
	// 放在响应体里。SendKey/Token 填错时它们仍然回 200，若不检查就会被记为成功。
	if check != nil {
		if businessErr := check(body); businessErr != "" {
			// 限流类业务码（如 PushPlus code=900 频率限制）稍后重试能成功；
			// 参数/鉴权类错误重试不会变好，按不可重试处理，让记录直接显示原因。
			return NewNotificationError("BUSINESS_ERROR", businessErr, isRateLimitBusinessError(businessErr))
		}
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
	case models.NotificationTypeBark:
		return "Bark"
	case models.NotificationTypePushPlus:
		return "PushPlus"
	case models.NotificationTypePushDeer:
		return "PushDeer"
	case models.NotificationTypeNtfy:
		return "ntfy"
	case models.NotificationTypePushover:
		return "Pushover"
	case models.NotificationTypeGotify:
		return "Gotify"
	case models.NotificationTypeWxPusher:
		return "WxPusher"
	case models.NotificationTypeWorkWechatApp:
		return "企业微信应用消息"
	case models.NotificationTypeGoogleChat:
		return "Google Chat"
	case models.NotificationTypeMSTeams:
		return "Microsoft Teams"
	case models.NotificationTypeMattermost:
		return "Mattermost"
	case models.NotificationTypeRocketChat:
		return "Rocket.Chat"
	case models.NotificationTypePushbullet:
		return "Pushbullet"
	case models.NotificationTypeSimplepush:
		return "Simplepush"
	case models.NotificationTypeZulip:
		return "Zulip"
	case models.NotificationTypeMatrix:
		return "Matrix"
	case models.NotificationTypeMastodon:
		return "Mastodon"
	case models.NotificationTypeTwilioSMS:
		return "Twilio 短信"
	case models.NotificationTypeQmsg:
		return "Qmsg酱（QQ）"
	case models.NotificationTypePushMe:
		return "PushMe"
	case models.NotificationTypeWebex:
		return "Webex"
	case models.NotificationTypePagerDuty:
		return "PagerDuty"
	case models.NotificationTypeOpsGenie:
		return "Opsgenie"
	case models.NotificationTypeSlackBot:
		return "Slack Bot"
	case models.NotificationTypePushsafer:
		return "Pushsafer"
	case models.NotificationTypeFeishuApp:
		return "飞书应用消息"
	case models.NotificationTypeDingTalkApp:
		return "钉钉应用消息"
	case models.NotificationTypeDiscordBot:
		return "Discord Bot"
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
	//
	// 默认内容必须走 json.Marshal：正文是多行文本（勿扰补发会在前面加摘要句）、
	// 也可能含引号，用 fmt.Sprintf 拼出来的请求体是非法 JSON，接收方直接 400，
	// 用户看到的就是「渠道坏了」。
	if config.BodyTemplate == "" {
		body, err := json.Marshal(map[string]string{"title": title, "content": content})
		if err != nil {
			return fmt.Errorf("构造 WebHook 请求体失败: %v", err)
		}
		config.BodyTemplate = string(body)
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
