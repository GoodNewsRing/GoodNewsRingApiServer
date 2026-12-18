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

func TestPushsaferSendAndKeyFailure(t *testing.T) {
	var got map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		got = map[string]string{"k": r.PostForm.Get("k"), "t": r.PostForm.Get("t"), "m": r.PostForm.Get("m")}
		if got["k"] == "bad" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"status":0,"error":"empty message and or private key"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":1}`))
	}))
	defer srv.Close()

	orig := pushsaferAPIURL
	defer func() { pushsaferAPIURL = orig }()
	pushsaferAPIURL = srv.URL

	s := NewNotificationService()
	cfg := testConfigFor(t, models.PushsaferConfig{PrivateKey: "good"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypePushsafer, Config: cfg}, "Stars +1", "涨了"); err != nil {
		t.Fatalf("success: %v", err)
	}
	if got["k"] != "good" || !strings.Contains(got["m"], "涨了") {
		t.Fatalf("payload: %+v", got)
	}
	err := s.SendNotification(&models.ProductNotification{
		Type: models.NotificationTypePushsafer, Config: testConfigFor(t, models.PushsaferConfig{PrivateKey: "bad"}),
	}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "private key") {
		t.Fatalf("pushsafer key error expected, got %v", err)
	}
}

func TestFeishuAppTokenAndSendFailure(t *testing.T) {
	origTok, origMsg := feishuTenantTokenURL, feishuMessageURL
	defer func() { feishuTenantTokenURL, feishuMessageURL = origTok, origMsg }()

	var msgPayload map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if strings.Contains(r.URL.Path, "token") {
			_, _ = w.Write([]byte(`{"code":10003,"msg":"invalid param","tenant_access_token":""}`))
			return
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &msgPayload)
		_, _ = w.Write([]byte(`{"code":0,"msg":"ok"}`))
	}))
	defer srv.Close()
	feishuTenantTokenURL = srv.URL + "/token"
	feishuMessageURL = srv.URL + "/messages"

	s := NewNotificationService()
	cfg := testConfigFor(t, models.FeishuAppConfig{AppID: "invalid", AppSecret: "x", ReceiveID: "ou_x"})
	err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeFeishuApp, Config: cfg}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "10003") {
		t.Fatalf("feishu gettoken failure expected, got %v", err)
	}
}

func TestFeishuAppSendSuccess(t *testing.T) {
	origTok, origMsg := feishuTenantTokenURL, feishuMessageURL
	defer func() { feishuTenantTokenURL, feishuMessageURL = origTok, origMsg }()

	var msgPayload map[string]interface{}
	var msgAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if strings.Contains(r.URL.Path, "token") {
			_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"tok"}`))
			return
		}
		msgAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &msgPayload)
		_, _ = w.Write([]byte(`{"code":0,"msg":"ok"}`))
	}))
	defer srv.Close()
	feishuTenantTokenURL = srv.URL + "/token"
	feishuMessageURL = srv.URL + "/messages"

	s := NewNotificationService()
	cfg := testConfigFor(t, models.FeishuAppConfig{AppID: "ok", AppSecret: "s", ReceiveID: "ou_x", IDType: "open_id"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeFeishuApp, Config: cfg}, "t", "c"); err != nil {
		t.Fatalf("success: %v", err)
	}
	if msgAuth != "Bearer tok" || msgPayload["msg_type"] != "text" {
		t.Fatalf("auth/payload: %q / %+v", msgAuth, msgPayload)
	}
}

func TestDingTalkAppTokenAndSendFailure(t *testing.T) {
	origTok, origSend := dingTalkAccessTokenURL, dingTalkRobotSendURL
	defer func() { dingTalkAccessTokenURL, dingTalkRobotSendURL = origTok, origSend }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "accessToken") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":"invalidClientIdOrSecret","message":"无效的clientId或者clientSecret"}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":"","message":"ok"}`))
	}))
	defer srv.Close()
	dingTalkAccessTokenURL = srv.URL + "/accessToken"
	dingTalkRobotSendURL = srv.URL + "/send"

	s := NewNotificationService()
	cfg := testConfigFor(t, models.DingTalkAppConfig{AppKey: "bad", AppSecret: "x", AgentID: 1, UserIDs: []string{"u1"}})
	err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeDingTalkApp, Config: cfg}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "invalidClientIdOrSecret") {
		t.Fatalf("dingtalk token failure expected, got %v", err)
	}
}

func TestDingTalkAppSendSuccess(t *testing.T) {
	origTok, origSend := dingTalkAccessTokenURL, dingTalkRobotSendURL
	defer func() { dingTalkAccessTokenURL, dingTalkRobotSendURL = origTok, origSend }()

	var sent map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "accessToken") {
			_, _ = w.Write([]byte(`{"accessToken":"tok","expireIn":7200}`))
			return
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &sent)
		_, _ = w.Write([]byte(`{"code":"","message":"ok"}`))
	}))
	defer srv.Close()
	dingTalkAccessTokenURL = srv.URL + "/accessToken"
	dingTalkRobotSendURL = srv.URL + "/send"

	s := NewNotificationService()
	cfg := testConfigFor(t, models.DingTalkAppConfig{AppKey: "ok", AppSecret: "s", AgentID: 1, UserIDs: []string{"u1", "u2"}})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeDingTalkApp, Config: cfg}, "t", "c"); err != nil {
		t.Fatalf("success: %v", err)
	}
	if sent["robotCode"] != "ok" || sent["msgKey"] != "sampleText" {
		t.Fatalf("payload: %+v", sent)
	}
	_ = sent
}

func TestDiscordBotSendAndAuthFailure(t *testing.T) {
	var gotAuth string
	var got map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		if gotAuth == "Bot bad" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"401: Unauthorized","code":0}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"m1"}`))
	}))
	defer srv.Close()

	orig := discordBotAPIBase
	defer func() { discordBotAPIBase = orig }()
	discordBotAPIBase = srv.URL

	s := NewNotificationService()
	cfg := testConfigFor(t, models.DiscordBotConfig{BotToken: "good", ChannelID: "C1"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeDiscordBot, Config: cfg}, "t", "c"); err != nil {
		t.Fatalf("success: %v", err)
	}
	if gotAuth != "Bot good" || got["embeds"] == nil {
		t.Fatalf("auth/payload: %q / %+v", gotAuth, got)
	}
	err := s.SendNotification(&models.ProductNotification{
		Type: models.NotificationTypeDiscordBot, Config: testConfigFor(t, models.DiscordBotConfig{BotToken: "bad", ChannelID: "C1"}),
	}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("discord bot 401 expected, got %v", err)
	}
}
