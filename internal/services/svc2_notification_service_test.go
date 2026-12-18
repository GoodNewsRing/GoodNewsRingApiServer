package services

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

func svc2NotificationJSON(v interface{}) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestNotificationErrorHelpers(t *testing.T) {
	retryable := NewRetryableError("NETWORK_ERROR", "网络错误", errors.New("boom"))
	if retryable.Error() != "网络错误" {
		t.Fatalf("Error() = %q", retryable.Error())
	}
	if !retryable.Retryable || retryable.Code != "NETWORK_ERROR" || retryable.Original == nil {
		t.Fatalf("retryable = %+v", retryable)
	}

	nonRetryable := NewNonRetryableError("INVALID_URL", "无效 URL", nil)
	if nonRetryable.Retryable || nonRetryable.Code != "INVALID_URL" || nonRetryable.Original != nil {
		t.Fatalf("nonRetryable = %+v", nonRetryable)
	}
}

func TestIsRetryableError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "typed retryable", err: NewRetryableError("X", "x", nil), want: true},
		{name: "typed non retryable", err: NewNonRetryableError("X", "x", nil), want: false},
		{name: "plain parse error", err: errors.New("解析配置失败"), want: false},
		{name: "plain config failure", err: errors.New("配置失败"), want: false},
		{name: "plain invalid", err: errors.New("invalid argument"), want: false},
		{name: "plain unsupported", err: errors.New("不支持的类型"), want: false},
		{name: "plain case insensitive", err: errors.New("INVALID payload"), want: false},
		{name: "plain network", err: errors.New("connection reset"), want: true},
		{name: "plain server", err: errors.New("500 server error"), want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsRetryableError(tc.err); got != tc.want {
				t.Fatalf("IsRetryableError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestSendNotification_UnsupportedAndBrowserPush(t *testing.T) {
	s := NewNotificationService()

	if err := s.SendNotification(&models.ProductNotification{Type: "unknown"}, "t", "c"); err == nil ||
		!strings.Contains(err.Error(), "不支持的通知类型") {
		t.Fatalf("expected unsupported type error, got %v", err)
	}

	// 浏览器推送只能在前端本地弹窗；服务端必须如实报错，不能返回 nil 让上层记成成功。
	err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeBrowserPush}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "前端本地") {
		t.Fatalf("browser push must fail server-side, got %v", err)
	}
	if IsRetryableError(err) {
		t.Fatalf("browser push local-only error should not be retried")
	}
}

func TestSendNotification_BadConfigs(t *testing.T) {
	s := NewNotificationService()
	types := []models.NotificationType{
		models.NotificationTypeWorkWechat,
		models.NotificationTypeDingTalk,
		models.NotificationTypeFeishu,
		models.NotificationTypeServerChan,
		models.NotificationTypeWebHook,
		models.NotificationTypeEmail,
		models.NotificationTypeTelegram,
		models.NotificationTypeSlack,
		models.NotificationTypeDiscord,
	}
	for _, typ := range types {
		t.Run(string(typ), func(t *testing.T) {
			err := s.SendNotification(&models.ProductNotification{Type: typ, Config: "{not-json"}, "t", "c")
			if err == nil {
				t.Fatalf("expected parse error for %s", typ)
			}
			if !strings.Contains(err.Error(), "解析") {
				t.Fatalf("expected parse error wording, got %v", err)
			}
		})
	}
}

func TestSendWorkWechatNotification(t *testing.T) {
	var gotBody map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &gotBody)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s := NewNotificationService()
	cfg := svc2NotificationJSON(models.WorkWechatConfig{WebhookURL: srv.URL})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeWorkWechat, Config: cfg}, "标题", "内容"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if gotBody["msgtype"] != "markdown" {
		t.Fatalf("unexpected payload: %+v", gotBody)
	}
	mk, _ := gotBody["markdown"].(map[string]interface{})
	if mk == nil || !strings.Contains(mk["content"].(string), "标题") {
		t.Fatalf("unexpected markdown payload: %+v", gotBody)
	}
}

func TestSendDingTalkNotification_WithSecret(t *testing.T) {
	var gotURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotURL = r.URL.String()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s := NewNotificationService()
	cfg := svc2NotificationJSON(models.DingTalkConfig{WebhookURL: srv.URL + "?a=1", Secret: "SECtest"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeDingTalk, Config: cfg}, "标题", "内容"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(gotURL, "&timestamp=") || !strings.Contains(gotURL, "&sign=") {
		t.Fatalf("expected signed URL, got %q", gotURL)
	}
}

func TestSendDingTalkNotification_WithoutSecret(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s := NewNotificationService()
	cfg := svc2NotificationJSON(models.DingTalkConfig{WebhookURL: srv.URL})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeDingTalk, Config: cfg}, "t", "c"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSendFeishuNotification_Signed(t *testing.T) {
	var got map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s := NewNotificationService()
	cfg := svc2NotificationJSON(models.FeishuConfig{WebhookURL: srv.URL, Secret: "s3cr3t"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeFeishu, Config: cfg}, "标题", "内容"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := got["sign"]; !ok {
		t.Fatalf("expected sign field, got %+v", got)
	}
	if _, ok := got["timestamp"]; !ok {
		t.Fatalf("expected timestamp field, got %+v", got)
	}
}

func TestSendServerChanNotification_ParseOnly(t *testing.T) {
	s := NewNotificationService()
	err := s.SendNotification(&models.ProductNotification{
		Type:   models.NotificationTypeServerChan,
		Config: svc2NotificationJSON("not a config"),
	}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "解析Server酱配置失败") {
		t.Fatalf("expected serverchan parse error, got %v", err)
	}
}

func TestSendHTTPRequestWithHeaders(t *testing.T) {
	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get("X-Custom")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s := NewNotificationService()
	if err := s.sendHTTPRequestWithHeaders(srv.URL, map[string]string{"k": "v"}, map[string]string{"X-Custom": "yes"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotHeader != "yes" {
		t.Fatalf("custom header not forwarded, got %q", gotHeader)
	}
}

func TestSendHTTPRequest_ErrorBranches(t *testing.T) {
	cases := []struct {
		name      string
		url       string
		status    int
		wantRetry bool
		wantCode  string
	}{
		{name: "empty url", url: "", status: 0, wantRetry: false, wantCode: "INVALID_URL"},
		{name: "invalid scheme", url: "://missing-scheme", status: 0, wantRetry: false, wantCode: "INVALID_URL"},
		{name: "server 500 retryable", status: 500, wantRetry: true, wantCode: "SERVER_ERROR"},
		{name: "server 429 retryable", status: 429, wantRetry: true, wantCode: "SERVER_ERROR"},
		{name: "client 400 non retryable", status: 400, wantRetry: false, wantCode: "CLIENT_ERROR"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			url := tc.url
			if tc.status != 0 {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte("body"))
				}))
				defer srv.Close()
				url = srv.URL
			}

			s := NewNotificationService()
			err := s.sendHTTPRequest(url, map[string]string{"x": "y"})
			if err == nil {
				t.Fatal("expected error")
			}
			var ne *NotificationError
			if !errors.As(err, &ne) {
				t.Fatalf("expected NotificationError, got %T", err)
			}
			if ne.Code != tc.wantCode {
				t.Fatalf("code = %s, want %s", ne.Code, tc.wantCode)
			}
			if ne.Retryable != tc.wantRetry {
				t.Fatalf("retryable = %v, want %v", ne.Retryable, tc.wantRetry)
			}
		})
	}
}

func TestSendHTTPRequest_NetworkError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close() // 立即关闭，连接必然失败

	s := NewNotificationService()
	err := s.sendHTTPRequest(url, map[string]string{"x": "y"})
	if err == nil {
		t.Fatal("expected network error")
	}
	var ne *NotificationError
	if !errors.As(err, &ne) || ne.Code != "NETWORK_ERROR" || !ne.Retryable {
		t.Fatalf("expected retryable NETWORK_ERROR, got %#v", err)
	}
}

func TestSendHTTPRequest_SerializeError(t *testing.T) {
	s := NewNotificationService()
	// channel 无法 JSON 序列化
	err := s.sendHTTPRequest("http://example.com", make(chan int))
	if err == nil {
		t.Fatal("expected serialize error")
	}
	var ne *NotificationError
	if !errors.As(err, &ne) || ne.Code != "SERIALIZE_ERROR" {
		t.Fatalf("expected SERIALIZE_ERROR, got %#v", err)
	}
}

func TestSendWebHookNotification(t *testing.T) {
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s := NewNotificationService()

	// 默认模板（BodyTemplate 为空）
	cfg := svc2NotificationJSON(WebHookConfig{URL: srv.URL})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeWebHook, Config: cfg}, "标题", "内容"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(gotBody, "标题") {
		t.Fatalf("expected default body to contain title, got %q", gotBody)
	}

	// 自定义模板
	cfg = svc2NotificationJSON(WebHookConfig{URL: srv.URL, BodyTemplate: `{"t":"{{metric_name}}"}`})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeWebHook, Config: cfg}, "标题", "内容"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(gotBody, "标题") {
		t.Fatalf("expected template body to contain title, got %q", gotBody)
	}

	// 服务端返回 500
	srvErr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srvErr.Close()
	cfg = svc2NotificationJSON(WebHookConfig{URL: srvErr.URL})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeWebHook, Config: cfg}, "t", "c"); err == nil {
		t.Fatal("expected webhook error for 500")
	}
}

func TestSendEmailNotification_ErrorNoSMTP(t *testing.T) {
	t.Setenv("SMTP_USER", "")
	t.Setenv("SMTP_PASSWORD", "")

	s := NewNotificationService()
	cfg := svc2NotificationJSON(EmailConfig{Recipients: []string{"a@b.c"}})
	err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeEmail, Config: cfg}, "标题", "内容")
	if err == nil || !strings.Contains(err.Error(), "SMTP") {
		t.Fatalf("expected SMTP config error, got %v", err)
	}

	// 同时覆盖 SubjectTemplate/BodyTemplate 缺省分支（仍然返回 SMTP 错误）
	cfg = svc2NotificationJSON(EmailConfig{Recipients: []string{"a@b.c"}, SubjectTemplate: "S", BodyTemplate: "B"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeEmail, Config: cfg}, "标题", "内容"); err == nil {
		t.Fatal("expected error")
	}
}

func TestSendTelegramNotification_ValidationErrors(t *testing.T) {
	s := NewNotificationService()

	// 没有 bot token -> 直接失败，不发起网络请求
	cfg := svc2NotificationJSON(TelegramConfig{ChatID: "123"})
	err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeTelegram, Config: cfg}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "Bot Token") {
		t.Fatalf("expected bot token error, got %v", err)
	}

	// 有 token 没有 chat id -> 直接失败，不发起网络请求
	cfg = svc2NotificationJSON(TelegramConfig{BotToken: "token"})
	err = s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeTelegram, Config: cfg}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "Chat ID") {
		t.Fatalf("expected chat id error, got %v", err)
	}
}

func TestSendSlackNotification(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s := NewNotificationService()
	// 默认模板
	cfg := svc2NotificationJSON(SlackConfig{WebhookURL: srv.URL})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeSlack, Config: cfg}, "标题", "内容"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// 自定义模板
	cfg = svc2NotificationJSON(SlackConfig{WebhookURL: srv.URL, MessageTemplate: "*{{metric_name}}*"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeSlack, Config: cfg}, "标题", "内容"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// 空 URL -> 错误
	cfg = svc2NotificationJSON(SlackConfig{})
	err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeSlack, Config: cfg}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "Webhook URL") {
		t.Fatalf("expected webhook url error, got %v", err)
	}
}

func TestSendDiscordNotification(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	s := NewNotificationService()

	// 默认 embed title / message template
	cfg := svc2NotificationJSON(DiscordConfig{WebhookURL: srv.URL})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeDiscord, Config: cfg}, "标题", "内容"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// 显式 embed title / 模板
	cfg = svc2NotificationJSON(DiscordConfig{WebhookURL: srv.URL, EmbedTitle: "自定义", MessageTemplate: "{{metric_name}}"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeDiscord, Config: cfg}, "标题", "内容"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// 空 URL
	cfg = svc2NotificationJSON(DiscordConfig{})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeDiscord, Config: cfg}, "t", "c"); err == nil {
		t.Fatal("expected webhook url error")
	}
}

func TestSendTestNotification(t *testing.T) {
	// 覆盖率导向的旧用例：浏览器推送不再是服务端 no-op（前端本地执行），
	// 这里改用「不支持的类型」覆盖错误分支，正常渠道见
	// notification_test_config_test.go 的全渠道用例。
	s := NewNotificationService()

	if err := s.SendTestNotification(&models.ProductNotification{Type: "bogus"}); err == nil {
		t.Fatal("expected unsupported error for test notification")
	}

	// 浏览器推送必须明确报「只能本地」，避免被记成发送成功。
	err := s.SendTestNotification(&models.ProductNotification{Name: "我的配置", Type: models.NotificationTypeBrowserPush})
	if err == nil || !strings.Contains(err.Error(), "前端本地") {
		t.Fatalf("browser push should be local-only, got %v", err)
	}
}

func TestGetNotificationTypeName(t *testing.T) {
	s := NewNotificationService()
	cases := []struct {
		typ  models.NotificationType
		want string
	}{
		{models.NotificationTypeWorkWechat, "企业微信"},
		{models.NotificationTypeDingTalk, "钉钉群"},
		{models.NotificationTypeFeishu, "飞书群"},
		{models.NotificationTypeServerChan, "Server酱"},
		{models.NotificationTypeWebHook, "WebHook"},
		{models.NotificationTypeEmail, "邮件"},
		{models.NotificationTypeTelegram, "Telegram"},
		{models.NotificationTypeSlack, "Slack"},
		{models.NotificationTypeDiscord, "Discord"},
		{models.NotificationTypeBrowserPush, "浏览器推送"},
		{"custom", "custom"},
	}
	for _, tc := range cases {
		if got := s.getNotificationTypeName(tc.typ); got != tc.want {
			t.Fatalf("getNotificationTypeName(%s) = %q, want %q", tc.typ, got, tc.want)
		}
	}
}

func TestSendMetricChangeNotification(t *testing.T) {
	s := NewNotificationService()

	// 用一个永远成功的假 WebHook 覆盖增加/减少两个分支。
	// 之前用 browser_push 当「无副作用」渠道，但它现在会明确报错（只能本地执行）。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	cfg, _ := json.Marshal(WebHookConfig{URL: srv.URL})
	n := &models.ProductNotification{Type: models.NotificationTypeWebHook, Config: string(cfg)}
	if err := s.SendMetricChangeNotification(n, "产品", "指标", 100, 150, "个"); err != nil {
		t.Fatalf("increase: unexpected error: %v", err)
	}
	if err := s.SendMetricChangeNotification(n, "产品", "指标", 150, 100, "个"); err != nil {
		t.Fatalf("decrease: unexpected error: %v", err)
	}
}
