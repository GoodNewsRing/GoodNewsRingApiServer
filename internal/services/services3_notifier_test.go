package services

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func svc3SampleData() NotificationData {
	return NotificationData{
		MetricName:    "stars",
		ProductName:   "ring",
		OldValue:      "100",
		NewValue:      "150",
		Change:        "+50",
		ChangePercent: "50%",
		Timestamp:     "2026-12-01 00:00:00",
		Unit:          "个",
	}
}

func TestReplaceTemplateVariables(t *testing.T) {
	data := svc3SampleData()
	cases := []struct {
		name     string
		template string
		want     string
	}{
		{"curr format", "{{metric_name}} on {{product_name}}: {{old_value}}->{{new_value}} ({{change}}, {{change_percent}}) {{timestamp}} {{unit}}", "stars on ring: 100->150 (+50, 50%) 2026-12-01 00:00:00 个"},
		{"legacy format", "${metric_name}/${product_name}/${old_value}/${new_value}/${change_value}/${change_percent}/${timestamp}/${unit}", "stars/ring/100/150/+50/50%/2026-12-01 00:00:00/个"},
		{"no placeholders", "plain text", "plain text"},
		{"empty", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := replaceTemplateVariables(tc.template, data); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSlackNotifierSend(t *testing.T) {
	cases := []struct {
		name       string
		webhookURL func(srv *httptest.Server) string
		status     int
		wantErr    string
		paysBody   bool
	}{
		{"success", func(s *httptest.Server) string { return s.URL }, http.StatusOK, "", true},
		{"non-2xx", func(s *httptest.Server) string { return s.URL }, http.StatusInternalServerError, "返回错误状态码 500", false},
		{"empty webhook", func(s *httptest.Server) string { return "" }, http.StatusOK, "Webhook URL 不能为空", false},
		{"network error", func(s *httptest.Server) string { return "http://127.0.0.1:1" }, http.StatusOK, "发送请求失败", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotBody atomic.Value
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				gotBody.Store(string(body))
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte("boom"))
			}))
			defer srv.Close()

			n := NewSlackNotifier()
			err := n.Send(SlackConfig{WebhookURL: tc.webhookURL(srv), MessageTemplate: "{{metric_name}} 变了"}, svc3SampleData())
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			body, _ := gotBody.Load().(string)
			if !tc.paysBody {
				return
			}
			if !strings.Contains(body, "stars") || !strings.Contains(body, `"text"`) {
				t.Fatalf("payload missing expected fields: %s", body)
			}
		})
	}
}

func TestSlackNotifierSendTestAndParse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	n := NewSlackNotifier()
	if err := n.SendTest(SlackConfig{WebhookURL: srv.URL}); err != nil {
		t.Fatalf("SendTest: %v", err)
	}

	cfg, err := ParseSlackConfig(`{"webhook_url":"https://hooks.slack.com/x","message_template":"hi {{product_name}}"}`)
	if err != nil {
		t.Fatalf("ParseSlackConfig: %v", err)
	}
	if cfg.WebhookURL == "" || cfg.MessageTemplate != "hi {{product_name}}" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if _, err := ParseSlackConfig("not-json"); err == nil {
		t.Fatalf("expected parse error")
	}
}

func TestSlackNotifierTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(80 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := NewSlackNotifier()
	c.client.Timeout = 10 * time.Millisecond
	err := c.Send(SlackConfig{WebhookURL: srv.URL}, svc3SampleData())
	if err == nil || !strings.Contains(err.Error(), "发送请求失败") {
		t.Fatalf("expected timeout error, got %v", err)
	}
}

func TestDiscordNotifierParse(t *testing.T) {
	cfg, err := ParseDiscordConfig(`{"webhook_url":"https://discord.com/api/webhooks/x","embed_title":"{{metric_name}}","embed_color":"#FF0000","message_template":"m"}`)
	if err != nil {
		t.Fatalf("ParseDiscordConfig: %v", err)
	}
	if cfg.EmbedColor != "#FF0000" || cfg.EmbedTitle != "{{metric_name}}" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if _, err := ParseDiscordConfig("{"); err == nil {
		t.Fatalf("expected parse error")
	}
}

func TestParseDiscordColor(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{
		{"", 5793266},
		{"#FF0000", 0xFF0000},
		{"00FF00", 0x00FF00},
		{"xyz", 5793266},
		{"#", 5793266},
	}
	for _, tc := range cases {
		if got := parseDiscordColor(tc.in); got != tc.want {
			t.Fatalf("parseDiscordColor(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestDiscordNotifierSend(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		urlFn   func(s *httptest.Server) string
		wantErr string
	}{
		{"204 success", http.StatusNoContent, func(s *httptest.Server) string { return s.URL }, ""},
		{"200 success", http.StatusOK, func(s *httptest.Server) string { return s.URL }, ""},
		{"400 error", http.StatusBadRequest, func(s *httptest.Server) string { return s.URL }, "返回错误状态码 400"},
		{"empty webhook", http.StatusOK, func(s *httptest.Server) string { return "" }, "Webhook URL 不能为空"},
		{"network error", http.StatusOK, func(s *httptest.Server) string { return "http://127.0.0.1:1" }, "发送请求失败"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var body atomic.Value
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				body.Store(string(b))
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()

			n := NewDiscordNotifier()
			err := n.Send(DiscordConfig{WebhookURL: tc.urlFn(srv), EmbedTitle: "{{metric_name}}", MessageTemplate: "x"}, svc3SampleData())
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected: %v", err)
			}
			var payload map[string]interface{}
			if err := json.Unmarshal([]byte(body.Load().(string)), &payload); err != nil {
				t.Fatalf("payload not json: %v", err)
			}
			if _, ok := payload["embeds"]; !ok {
				t.Fatalf("missing embeds: %v", payload)
			}
		})
	}
}

func TestDiscordNotifierSendTest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	if err := NewDiscordNotifier().SendTest(DiscordConfig{WebhookURL: srv.URL}); err != nil {
		t.Fatalf("SendTest: %v", err)
	}
}

func TestTelegramNotifierSend(t *testing.T) {
	cases := []struct {
		name     string
		cfg      TelegramConfig
		status   int
		respBody string
		wantErr  string
	}{
		{"missing token", TelegramConfig{ChatID: "1"}, http.StatusOK, "", "Bot Token 不能为空"},
		{"missing chat", TelegramConfig{BotToken: "t"}, http.StatusOK, "", "Chat ID 不能为空"},
		{"success", TelegramConfig{BotToken: "t", ChatID: "1", MessageTemplate: "{{metric_name}}"}, http.StatusOK, `{"ok":true}`, ""},
		{"ok false", TelegramConfig{BotToken: "t", ChatID: "1"}, http.StatusOK, `{"ok":false,"description":"bad chat"}`, "Telegram API 错误: bad chat"},
		{"http 401", TelegramConfig{BotToken: "t", ChatID: "1"}, http.StatusUnauthorized, `{"ok":false}`, "Telegram API 返回错误"},
		{"invalid json ok", TelegramConfig{BotToken: "t", ChatID: "1"}, http.StatusOK, `not-json`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath atomic.Value
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath.Store(r.URL.Path)
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.respBody))
			}))
			defer srv.Close()
			withFakeTelegramAPI(t, srv.URL)

			err := NewTelegramNotifier().Send(tc.cfg, svc3SampleData())
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected: %v", err)
			}
			if p, _ := gotPath.Load().(string); !strings.HasSuffix(p, "/sendMessage") {
				t.Fatalf("unexpected path %q", p)
			}
		})
	}
}

func TestTelegramNotifierTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(80 * time.Millisecond)
	}))
	defer srv.Close()
	withFakeTelegramAPI(t, srv.URL)
	n := NewTelegramNotifier()
	n.client.Timeout = 10 * time.Millisecond
	err := n.Send(TelegramConfig{BotToken: "t", ChatID: "1"}, svc3SampleData())
	if err == nil || !strings.Contains(err.Error(), "发送请求失败") {
		t.Fatalf("expected timeout, got %v", err)
	}
}

func TestTelegramNotifierNetworkError(t *testing.T) {
	withFakeTelegramAPI(t, "http://127.0.0.1:1")
	err := NewTelegramNotifier().Send(TelegramConfig{BotToken: "t", ChatID: "1"}, svc3SampleData())
	if err == nil || !strings.Contains(err.Error(), "发送请求失败") {
		t.Fatalf("expected network error, got %v", err)
	}
}

func TestTelegramNotifierSendTestAndParse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	withFakeTelegramAPI(t, srv.URL)

	if err := NewTelegramNotifier().SendTest(TelegramConfig{BotToken: "t", ChatID: "1"}); err != nil {
		t.Fatalf("SendTest: %v", err)
	}

	cfg, err := ParseTelegramConfig(`{"bot_token":"x","chat_id":"y","message_template":"hello"}`)
	if err != nil {
		t.Fatalf("ParseTelegramConfig: %v", err)
	}
	if cfg.BotToken != "x" || cfg.ChatID != "y" {
		t.Fatalf("unexpected: %+v", cfg)
	}
	if _, err := ParseTelegramConfig("[]"); err == nil {
		t.Fatalf("expected parse error")
	}
}

func TestWebHookNotifierSend(t *testing.T) {
	cases := []struct {
		name      string
		cfg       func(s *httptest.Server) WebHookConfig
		status    int
		wantErr   string
		checkBody bool
	}{
		{"post default", func(s *httptest.Server) WebHookConfig {
			return WebHookConfig{URL: s.URL, Headers: map[string]string{"X-Token": "{{metric_name}}"}}
		}, http.StatusOK, "", true},
		{"get method skips body", func(s *httptest.Server) WebHookConfig {
			return WebHookConfig{URL: s.URL, Method: "GET", Headers: map[string]string{"X-Token": "{{metric_name}}"}}
		}, http.StatusOK, "", false},
		{"lowercase get sent as-is", func(s *httptest.Server) WebHookConfig {
			return WebHookConfig{URL: s.URL, Method: "get", Headers: map[string]string{"X-Token": "{{metric_name}}"}}
		}, http.StatusOK, "", false},
		{"500 error", func(s *httptest.Server) WebHookConfig { return WebHookConfig{URL: s.URL} }, http.StatusInternalServerError, "返回错误状态码 500", false},
		{"invalid url", func(s *httptest.Server) WebHookConfig { return WebHookConfig{URL: "://bad"} }, http.StatusOK, "创建请求失败", false},
		{"network error", func(s *httptest.Server) WebHookConfig {
			return WebHookConfig{URL: "http://127.0.0.1:1"}
		}, http.StatusOK, "发送请求失败", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var method, header, body atomic.Value
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				method.Store(r.Method)
				header.Store(r.Header.Get("X-Token"))
				body.Store(string(b))
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()

			cfg := tc.cfg(srv)
			cfg.BodyTemplate = `{"m":"{{metric_name}}"}`
			err := NewWebHookNotifier().Send(cfg, svc3SampleData())
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected: %v", err)
			}
			if h, _ := header.Load().(string); h != "stars" {
				t.Fatalf("header template not replaced: %q", h)
			}
			if b, _ := body.Load().(string); tc.checkBody && !strings.Contains(b, "stars") {
				t.Fatalf("body template not replaced: %q", b)
			}
			if m, _ := method.Load().(string); m == "" {
				t.Fatalf("no method observed")
			}
		})
	}
}

func TestResolveWebHookMethod(t *testing.T) {
	cases := map[string]string{"": "POST", "POST": "POST", "PUT": "PUT", "get": "get", "DELETE": "DELETE"}
	for in, want := range cases {
		if got := ResolveWebHookMethod(in); got != want {
			t.Fatalf("ResolveWebHookMethod(%q)=%q want %q", in, got, want)
		}
	}
}

func TestWebHookSendTestAndParse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	if err := NewWebHookNotifier().SendTest(WebHookConfig{URL: srv.URL}); err != nil {
		t.Fatalf("SendTest: %v", err)
	}
	cfg, err := ParseWebHookConfig(`{"url":"http://x","method":"POST","headers":{"a":"b"},"body_template":"hi"}`)
	if err != nil {
		t.Fatalf("ParseWebHookConfig: %v", err)
	}
	if cfg.URL != "http://x" || cfg.Headers["a"] != "b" {
		t.Fatalf("unexpected: %+v", cfg)
	}
	if _, err := ParseWebHookConfig("1"); err == nil {
		t.Fatalf("expected error")
	}
}

func TestWebHookTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(80 * time.Millisecond)
	}))
	defer srv.Close()

	n := NewWebHookNotifier()
	n.client.Timeout = 10 * time.Millisecond
	err := n.Send(WebHookConfig{URL: srv.URL, BodyTemplate: "x"}, svc3SampleData())
	if err == nil || !strings.Contains(err.Error(), "发送请求失败") {
		t.Fatalf("expected timeout, got %v", err)
	}
}

func TestEmailNotifierSend(t *testing.T) {
	t.Setenv("SMTP_USER", "")
	t.Setenv("SMTP_PASSWORD", "")
	n := NewEmailNotifier()
	if err := n.Send(EmailConfig{Recipients: []string{"a@b.c"}}, svc3SampleData()); err == nil ||
		!strings.Contains(err.Error(), "SMTP 配置不完整") {
		t.Fatalf("want SMTP config error, got %v", err)
	}

	// 配置完整但收件人为空
	withCreds := &EmailNotifier{smtpHost: "127.0.0.1", smtpPort: "1", smtpUser: "u", smtpPassword: "p", fromAddress: "f@x"}
	if err := withCreds.Send(EmailConfig{}, svc3SampleData()); err == nil ||
		!strings.Contains(err.Error(), "收件人列表为空") {
		t.Fatalf("want recipients error, got %v", err)
	}

	// 配置完整、收件人非空 → SMTP 连接失败（端口 1 不可达）
	err := withCreds.Send(EmailConfig{Recipients: []string{"a@b.c"}, SubjectTemplate: "{{metric_name}}", BodyTemplate: "x"}, svc3SampleData())
	if err == nil || !strings.Contains(err.Error(), "发送邮件失败") {
		t.Fatalf("want send failure, got %v", err)
	}
}

func TestEmailNotifierSendTest(t *testing.T) {
	n := &EmailNotifier{smtpHost: "127.0.0.1", smtpPort: "1", smtpUser: "u", smtpPassword: "p", fromAddress: "f@x"}
	if err := n.SendTest(EmailConfig{}); err == nil || !strings.Contains(err.Error(), "收件人列表为空") {
		t.Fatalf("want recipients error, got %v", err)
	}
}

func TestBuildEmailMessage(t *testing.T) {
	to := []string{"a@x.com", "b@y.com"}
	msg := buildEmailMessage("from@x.com", to, "subject", "body")
	for _, want := range []string{
		"From: from@x.com\r\n",
		"To: a@x.com, b@y.com\r\n",
		"Subject: subject\r\n",
		"MIME-Version: 1.0\r\n",
		"Content-Type: text/plain; charset=UTF-8\r\n",
		"\r\nbody",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("message missing %q: %q", want, msg)
		}
	}
}

func TestGetEnvOrDefault(t *testing.T) {
	t.Setenv("SVC3_ENV_HELPER", "")
	if got := getEnvOrDefault("SVC3_ENV_HELPER", "fallback"); got != "fallback" {
		t.Fatalf("fallback branch got %q", got)
	}
	t.Setenv("SVC3_ENV_HELPER", "explicit")
	if got := getEnvOrDefault("SVC3_ENV_HELPER", "fallback"); got != "explicit" {
		t.Fatalf("explicit branch got %q", got)
	}
}

func TestEmailNotifierEnvReading(t *testing.T) {
	t.Setenv("SMTP_HOST", "mail.local")
	t.Setenv("SMTP_PORT", "2525")
	t.Setenv("SMTP_USER", "user@x")
	n := NewEmailNotifier()
	if n.smtpHost != "mail.local" || n.smtpPort != "2525" || n.smtpUser != "user@x" {
		t.Fatalf("unexpected notifier: %+v", n)
	}
}

func TestParseEmailConfig(t *testing.T) {
	cfg, err := ParseEmailConfig(`{"recipients":["a@b.c"],"subject_template":"s","body_template":"b"}`)
	if err != nil {
		t.Fatalf("ParseEmailConfig: %v", err)
	}
	if len(cfg.Recipients) != 1 || cfg.SubjectTemplate != "s" {
		t.Fatalf("unexpected: %+v", cfg)
	}
	if _, err := ParseEmailConfig("nope"); err == nil {
		t.Fatalf("expected error")
	}
}

func TestNotifierConstructors(t *testing.T) {
	if n := NewSlackNotifier(); n == nil || n.client == nil {
		t.Fatalf("bad slack constructor")
	}
	if n := NewDiscordNotifier(); n == nil || n.client == nil {
		t.Fatalf("bad discord constructor")
	}
	if n := NewTelegramNotifier(); n == nil || n.client == nil {
		t.Fatalf("bad telegram constructor")
	}
	if n := NewWebHookNotifier(); n == nil || n.client == nil {
		t.Fatalf("bad webhook constructor")
	}
}
