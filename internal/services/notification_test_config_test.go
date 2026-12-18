package services

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 「配置时手动触发测试」必须在每个渠道上都真实走一次发送，且失败原因要能传回前端。
// 这些用例覆盖 SendTestNotification → SendNotification 的全部可达渠道。

// testConfigFor 生成渠道配置 JSON。
func testConfigFor(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	return string(b)
}

func TestSendTestNotificationAllChannels(t *testing.T) {
	// 一个「永远成功」的假渠道服务，覆盖需要 URL 的渠道。
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		switch {
		case strings.Contains(r.URL.Path, "dingtalk"):
			_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
		case strings.Contains(r.URL.Path, "feishu"):
			_, _ = w.Write([]byte(`{"code":0,"msg":"success"}`))
		case strings.Contains(r.URL.Path, "wechat"):
			_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	origLegacy, origTele := serverChanLegacyAPIBaseURL, telegramAPIBaseURL
	defer func() { serverChanLegacyAPIBaseURL, telegramAPIBaseURL = origLegacy, origTele }()
	serverChanLegacyAPIBaseURL = srv.URL + "/sct"
	telegramAPIBaseURL = srv.URL

	s := NewNotificationService()

	cases := []struct {
		name     string
		typ      models.NotificationType
		config   string
		wantErr  bool
		wantText string
	}{
		{"work_wechat", models.NotificationTypeWorkWechat, testConfigFor(t, models.WorkWechatConfig{WebhookURL: srv.URL + "/wechat"}), false, ""},
		{"dingtalk", models.NotificationTypeDingTalk, testConfigFor(t, models.DingTalkConfig{WebhookURL: srv.URL + "/dingtalk"}), false, ""},
		{"feishu", models.NotificationTypeFeishu, testConfigFor(t, models.FeishuConfig{WebhookURL: srv.URL + "/feishu"}), false, ""},
		{"serverchan", models.NotificationTypeServerChan, testConfigFor(t, models.ServerChanConfig{SendKey: "SCTtestkey123"}), false, ""},
		{"webhook", models.NotificationTypeWebHook, testConfigFor(t, WebHookConfig{URL: srv.URL + "/hook"}), false, ""},
		{"slack", models.NotificationTypeSlack, testConfigFor(t, SlackConfig{WebhookURL: srv.URL + "/slack"}), false, ""},
		{"discord", models.NotificationTypeDiscord, testConfigFor(t, DiscordConfig{WebhookURL: srv.URL + "/discord"}), false, ""},
		{"telegram", models.NotificationTypeTelegram, testConfigFor(t, TelegramConfig{BotToken: "123:abc", ChatID: "42"}), false, ""},
		{"email 缺 SMTP", models.NotificationTypeEmail, testConfigFor(t, EmailConfig{Recipients: []string{"a@b.com"}}), true, "SMTP"},
		{"browser_push 只能本地", models.NotificationTypeBrowserPush, `{}`, true, "前端本地"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := s.SendTestNotification(&models.ProductNotification{Type: tc.typ, Config: tc.config})
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), tc.wantText) {
					t.Fatalf("want error containing %q, got %v", tc.wantText, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}

	if hits == 0 {
		t.Fatal("no channel actually hit the fake server")
	}
}

// 每个渠道在配置为空/残缺时必须报错，而不是静默成功。
func TestSendTestNotificationEmptyConfigsFail(t *testing.T) {
	s := NewNotificationService()
	cases := []struct {
		typ models.NotificationType
		cfg string
	}{
		{models.NotificationTypeWorkWechat, `{}`},
		{models.NotificationTypeDingTalk, `{}`},
		{models.NotificationTypeFeishu, `{}`},
		{models.NotificationTypeServerChan, `{}`},
		{models.NotificationTypeWebHook, `{}`},
		{models.NotificationTypeTelegram, `{}`},
		{models.NotificationTypeSlack, `{}`},
		{models.NotificationTypeDiscord, `{}`},
	}
	for _, tc := range cases {
		t.Run(string(tc.typ), func(t *testing.T) {
			if err := s.SendTestNotification(&models.ProductNotification{Type: tc.typ, Config: tc.cfg}); err == nil {
				t.Fatalf("empty config for %s must fail", tc.typ)
			}
		})
	}
}

// 测试消息必须带上「这是测试」标识，避免用户误以为是真实告警。
func TestSendTestNotificationPayloadIsExplicitTest(t *testing.T) {
	var body map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer srv.Close()

	s := NewNotificationService()
	if err := s.SendTestNotification(&models.ProductNotification{
		Type:   models.NotificationTypeWorkWechat,
		Config: testConfigFor(t, models.WorkWechatConfig{WebhookURL: srv.URL}),
	}); err != nil {
		t.Fatalf("test send: %v", err)
	}
	content := ""
	if mk, ok := body["markdown"].(map[string]interface{}); ok {
		content, _ = mk["content"].(string)
	}
	if !strings.Contains(content, "测试") {
		t.Fatalf("test payload should be marked as test, got %q", content)
	}
}
