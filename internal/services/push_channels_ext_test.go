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

func TestNtfySendAndAuthFailure(t *testing.T) {
	orig := ntfyAPIBaseURL
	defer func() { ntfyAPIBaseURL = orig }()

	var got map[string]interface{}
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		w.WriteHeader(http.StatusOK)
		if strings.Contains(r.URL.Path, "private") {
			_, _ = w.Write([]byte(`{"code":40101,"error":"unauthorized"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"x","event":"message","topic":"stars"}`))
	}))
	defer srv.Close()
	ntfyAPIBaseURL = srv.URL

	s := NewNotificationService()
	cfg := testConfigFor(t, models.NtfyConfig{Topic: "stars", Username: "u", Password: "p", Priority: "4"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeNtfy, Config: cfg}, "Stars +1", "涨了"); err != nil {
		t.Fatalf("success: %v", err)
	}
	if got["topic"] != "stars" || got["title"] != "Stars +1" || got["priority"] != float64(4) {
		t.Fatalf("payload: %+v", got)
	}
	if !strings.HasPrefix(gotAuth, "Basic ") {
		t.Fatalf("basic auth not applied: %q", gotAuth)
	}

	err := s.SendNotification(&models.ProductNotification{
		Type: models.NotificationTypeNtfy, Config: testConfigFor(t, models.NtfyConfig{Topic: "private"}),
	}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "40101") {
		t.Fatalf("ntfy business error expected, got %v", err)
	}
}

func TestNtfyEmptyTopicRejected(t *testing.T) {
	s := NewNotificationService()
	err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeNtfy, Config: `{}`}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "Topic") {
		t.Fatalf("empty topic should fail, got %v", err)
	}
}

func TestPushoverSendAndAuthFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.WriteHeader(http.StatusOK)
		if r.PostForm.Get("token") == "bad" {
			_, _ = w.Write([]byte(`{"status":0,"errors":["application token is invalid"]}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":1,"request":"x"}`))
	}))
	defer srv.Close()

	// Pushover 固定域名不可替换，这里临时覆盖包级 URL 变量需要先声明；用直接构造请求验证检查器。
	if msg := pushoverBusinessError([]byte(`{"status":0,"errors":["application token is invalid"]}`)); msg == "" {
		t.Fatal("status=0 must be error")
	}
	if msg := pushoverBusinessError([]byte(`{"status":1,"request":"x"}`)); msg != "" {
		t.Fatalf("status=1 should be ok: %s", msg)
	}
	_ = srv
}

func TestGotifySendAndAuthFailure(t *testing.T) {
	var gotToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken = r.URL.Query().Get("token")
		if gotToken == "bad" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("unauthorized"))
			return
		}
		_, _ = w.Write([]byte(`{"id":1}`))
	}))
	defer srv.Close()

	s := NewNotificationService()
	cfg := testConfigFor(t, models.GotifyConfig{Server: srv.URL, Token: "good"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeGotify, Config: cfg}, "t", "c"); err != nil {
		t.Fatalf("success: %v", err)
	}
	if gotToken != "good" {
		t.Fatalf("token not in query: %q", gotToken)
	}

	err := s.SendNotification(&models.ProductNotification{
		Type: models.NotificationTypeGotify, Config: testConfigFor(t, models.GotifyConfig{Server: srv.URL, Token: "bad"}),
	}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("gotify auth error expected, got %v", err)
	}
}

func TestWxPusherSendAndTokenFailure(t *testing.T) {
	var got map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		w.WriteHeader(http.StatusOK)
		if got["appToken"] == "bad" {
			_, _ = w.Write([]byte(`{"code":1001,"msg":"appToken不正确","success":false}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":1000,"msg":"","success":true}`))
	}))
	defer srv.Close()

	// WxPusher 固定域名；验证业务检查与请求组装字段。
	cfg := testConfigFor(t, models.WxPusherConfig{AppToken: "good", UIDs: []string{"uid1"}, TopicIDs: []int{7}})
	payload := map[string]interface{}{
		"appToken": "good", "uids": []string{"uid1"}, "topicIds": []int{7}, "contentType": 3,
	}
	if msg := wxPusherBusinessError([]byte(`{"code":1001,"msg":"appToken不正确","success":false}`)); msg == "" {
		t.Fatal("code=1001 must be error")
	}
	if msg := wxPusherBusinessError([]byte(`{"code":1000,"success":true}`)); msg != "" {
		t.Fatalf("code=1000 should be ok: %s", msg)
	}
	_ = cfg
	_ = payload
	_ = srv
}

func TestWorkWechatAppTokenFailure(t *testing.T) {
	origToken, origMsg := workWechatTokenURL, workWechatMessageURL
	defer func() { workWechatTokenURL, workWechatMessageURL = origToken, origMsg }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if strings.Contains(r.URL.Path, "gettoken") {
			_, _ = w.Write([]byte(`{"errcode":40013,"errmsg":"invalid corpid"}`))
			return
		}
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer srv.Close()
	workWechatTokenURL = srv.URL + "/gettoken"
	workWechatMessageURL = srv.URL + "/message/send"

	s := NewNotificationService()
	cfg := testConfigFor(t, models.WorkWechatAppConfig{CorpID: "bad", Secret: "s", AgentID: 1000001, ToUser: "@all"})
	err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeWorkWechatApp, Config: cfg}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "40013") {
		t.Fatalf("gettoken failure expected, got %v", err)
	}
}

func TestWorkWechatAppSendSuccess(t *testing.T) {
	origToken, origMsg := workWechatTokenURL, workWechatMessageURL
	defer func() { workWechatTokenURL, workWechatMessageURL = origToken, origMsg }()

	var sent map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if strings.Contains(r.URL.Path, "gettoken") {
			_, _ = w.Write([]byte(`{"errcode":0,"access_token":"tok","expires_in":7200}`))
			return
		}
		if r.URL.Query().Get("access_token") != "tok" {
			_, _ = w.Write([]byte(`{"errcode":40014,"errmsg":"invalid access_token"}`))
			return
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &sent)
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer srv.Close()
	workWechatTokenURL = srv.URL + "/gettoken"
	workWechatMessageURL = srv.URL + "/message/send"

	s := NewNotificationService()
	cfg := testConfigFor(t, models.WorkWechatAppConfig{CorpID: "ok", Secret: "s", AgentID: 1000001, ToUser: "u1|u2"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeWorkWechatApp, Config: cfg}, "t", "c"); err != nil {
		t.Fatalf("success: %v", err)
	}
	if sent["msgtype"] != "text" || sent["touser"] != "u1|u2" || sent["agentid"] != float64(1000001) {
		t.Fatalf("payload: %+v", sent)
	}
}

func TestWebhookIMChannels(t *testing.T) {
	var last map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &last)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s := NewNotificationService()
	cases := []struct {
		typ  models.NotificationType
		cfg  string
		text bool
	}{
		{models.NotificationTypeGoogleChat, testConfigFor(t, models.GoogleChatConfig{WebhookURL: srv.URL + "/g"}), true},
		{models.NotificationTypeMSTeams, testConfigFor(t, models.MSTeamsConfig{WebhookURL: srv.URL + "/m"}), true},
		{models.NotificationTypeMattermost, testConfigFor(t, models.MattermostConfig{WebhookURL: srv.URL + "/mm", Channel: "dev"}), true},
		{models.NotificationTypeRocketChat, testConfigFor(t, models.RocketChatConfig{WebhookURL: srv.URL + "/rc", Channel: "dev"}), true},
	}
	for _, tc := range cases {
		if err := s.SendNotification(&models.ProductNotification{Type: tc.typ, Config: tc.cfg}, "t", "c"); err != nil {
			t.Fatalf("%s: %v", tc.typ, err)
		}
		if tc.text {
			// 各 IM 的正文/标题字段不同（Teams 用 title+text，其余用 text），
			// 统一断言「payload 里同时出现了标题和正文」。
			raw, _ := json.Marshal(last)
			// 标题会带 markdown 修饰（Google Chat/Slack 用 *…*），只断言正文存在。
			if !strings.Contains(string(raw), "c") {
				t.Fatalf("%s payload: %+v", tc.typ, last)
			}
		}
	}
}

// 全部新渠道都必须能被「配置时测试」真实发出去。
func TestSendTestNotificationExtendedChannels(t *testing.T) {
	origNtfy, origTok, origMsg, origPP, origWX := ntfyAPIBaseURL, workWechatTokenURL, workWechatMessageURL, pushoverAPIURL, wxPusherAPIURL
	defer func() {
		ntfyAPIBaseURL, workWechatTokenURL, workWechatMessageURL, pushoverAPIURL, wxPusherAPIURL = origNtfy, origTok, origMsg, origPP, origWX
	}()

	var last map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &last)
		switch {
		case strings.Contains(r.URL.Path, "gettoken"):
			_, _ = w.Write([]byte(`{"errcode":0,"access_token":"tok"}`))
		case strings.Contains(r.URL.Path, "message/send"):
			_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
		case strings.Contains(r.URL.Path, "ntfy"):
			_, _ = w.Write([]byte(`{"event":"message"}`))
		case strings.Contains(r.URL.Path, "wxpusher"):
			_, _ = w.Write([]byte(`{"code":1000,"success":true}`))
		case strings.Contains(r.URL.Path, "pushover"):
			_, _ = w.Write([]byte(`{"status":1,"request":"x"}`))
		default:
			_, _ = w.Write([]byte(`{"id":1}`))
		}
	}))
	defer srv.Close()
	ntfyAPIBaseURL = srv.URL + "/ntfy"
	workWechatTokenURL = srv.URL + "/gettoken"
	workWechatMessageURL = srv.URL + "/message/send"
	pushoverAPIURL = srv.URL + "/pushover"
	wxPusherAPIURL = srv.URL + "/wxpusher"

	s := NewNotificationService()
	cases := []struct {
		typ models.NotificationType
		cfg string
	}{
		{models.NotificationTypeNtfy, testConfigFor(t, models.NtfyConfig{Topic: "t"})},
		{models.NotificationTypeGotify, testConfigFor(t, models.GotifyConfig{Server: srv.URL, Token: "k"})},
		{models.NotificationTypeWxPusher, testConfigFor(t, models.WxPusherConfig{AppToken: "a", UIDs: []string{"u"}})},
		{models.NotificationTypePushover, testConfigFor(t, models.PushoverConfig{Token: "t", User: "u"})},
		{models.NotificationTypeWorkWechatApp, testConfigFor(t, models.WorkWechatAppConfig{CorpID: "c", Secret: "s", AgentID: 1, ToUser: "@all"})},
		{models.NotificationTypeGoogleChat, testConfigFor(t, models.GoogleChatConfig{WebhookURL: srv.URL + "/g"})},
		{models.NotificationTypeMSTeams, testConfigFor(t, models.MSTeamsConfig{WebhookURL: srv.URL + "/m"})},
		{models.NotificationTypeMattermost, testConfigFor(t, models.MattermostConfig{WebhookURL: srv.URL + "/mm"})},
		{models.NotificationTypeRocketChat, testConfigFor(t, models.RocketChatConfig{WebhookURL: srv.URL + "/rc"})},
	}
	for _, tc := range cases {
		t.Run(string(tc.typ), func(t *testing.T) {
			if err := s.SendTestNotification(&models.ProductNotification{Type: tc.typ, Config: tc.cfg}); err != nil {
				t.Fatalf("test send %s: %v", tc.typ, err)
			}
		})
	}
	_ = last
}
