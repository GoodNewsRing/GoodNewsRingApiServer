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

func TestQmsgSendAndKeyFailure(t *testing.T) {
	orig := qmsgAPIBaseURL
	defer func() { qmsgAPIBaseURL = orig }()

	var got map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		got = map[string]string{"msg": r.PostForm.Get("msg"), "qq": r.PostForm.Get("qq")}
		if strings.Contains(r.URL.Path, "bad") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"success":false,"message":"key不存在","code":500}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"code":0}`))
	}))
	defer srv.Close()
	qmsgAPIBaseURL = srv.URL

	s := NewNotificationService()
	cfg := testConfigFor(t, models.QmsgConfig{Key: "good", QQ: "123"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeQmsg, Config: cfg}, "Stars +1", "涨了"); err != nil {
		t.Fatalf("success: %v", err)
	}
	if !strings.Contains(got["msg"], "涨了") || got["qq"] != "123" {
		t.Fatalf("payload: %+v", got)
	}

	err := s.SendNotification(&models.ProductNotification{
		Type: models.NotificationTypeQmsg, Config: testConfigFor(t, models.QmsgConfig{Key: "bad"}),
	}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "key不存在") {
		t.Fatalf("qmsg key error expected, got %v", err)
	}
}

func TestPushMeSendAndKeyFailure(t *testing.T) {
	var got map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		if got["push_key"] == "bad" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("请检查push_key是否正确!"))
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"message":"ok"}`))
	}))
	defer srv.Close()

	orig := pushMeAPIURL
	defer func() { pushMeAPIURL = orig }()
	pushMeAPIURL = srv.URL

	s := NewNotificationService()
	cfg := testConfigFor(t, models.PushMeConfig{PushKey: "good"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypePushMe, Config: cfg}, "t", "c"); err != nil {
		t.Fatalf("success: %v", err)
	}
	err := s.SendNotification(&models.ProductNotification{
		Type: models.NotificationTypePushMe, Config: testConfigFor(t, models.PushMeConfig{PushKey: "bad"}),
	}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "push_key") {
		t.Fatalf("pushme key error expected, got %v", err)
	}
}

func TestWebexSendAndTokenFailure(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if gotAuth == "Bearer bad" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"valid access token required","errors":[{"description":"valid access token required"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"m1"}`))
	}))
	defer srv.Close()

	orig := webexAPIBaseURL
	defer func() { webexAPIBaseURL = orig }()
	webexAPIBaseURL = srv.URL

	s := NewNotificationService()
	cfg := testConfigFor(t, models.WebexConfig{AccessToken: "good", RoomID: "r1"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeWebex, Config: cfg}, "t", "c"); err != nil {
		t.Fatalf("success: %v", err)
	}
	err := s.SendNotification(&models.ProductNotification{
		Type: models.NotificationTypeWebex, Config: testConfigFor(t, models.WebexConfig{AccessToken: "bad", RoomID: "r1"}),
	}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("webex 401 expected, got %v", err)
	}
}

func TestPagerDutySendAndKeyFailure(t *testing.T) {
	var got map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		if got["routing_key"] == "bad" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("Invalid routing key"))
			return
		}
		_, _ = w.Write([]byte(`{"status":"success","dedup_key":"x"}`))
	}))
	defer srv.Close()

	orig := pagerDutyAPIURL
	defer func() { pagerDutyAPIURL = orig }()
	pagerDutyAPIURL = srv.URL

	s := NewNotificationService()
	cfg := testConfigFor(t, models.PagerDutyConfig{RoutingKey: "good"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypePagerDuty, Config: cfg}, "t", "c"); err != nil {
		t.Fatalf("success: %v", err)
	}
	if got["event_action"] != "trigger" {
		t.Fatalf("payload: %+v", got)
	}
	err := s.SendNotification(&models.ProductNotification{
		Type: models.NotificationTypePagerDuty, Config: testConfigFor(t, models.PagerDutyConfig{RoutingKey: "bad"}),
	}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "Invalid routing key") {
		t.Fatalf("pagerduty key error expected, got %v", err)
	}
}

func TestOpsGenieSendAndAuthFailure(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if gotAuth == "GenieKey bad" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"result":"error","message":"invalid apikey"}`))
			return
		}
		_, _ = w.Write([]byte(`{"result":"success","took":1}`))
	}))
	defer srv.Close()

	origUS, origEU := opsGenieUSAPIBaseURL, opsGenieEUAPIBaseURL
	defer func() { opsGenieUSAPIBaseURL, opsGenieEUAPIBaseURL = origUS, origEU }()
	opsGenieUSAPIBaseURL = srv.URL
	opsGenieEUAPIBaseURL = srv.URL

	s := NewNotificationService()
	cfg := testConfigFor(t, models.OpsGenieConfig{APIKey: "good"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeOpsGenie, Config: cfg}, "t", "c"); err != nil {
		t.Fatalf("success: %v", err)
	}
	if gotAuth != "GenieKey good" {
		t.Fatalf("auth: %q", gotAuth)
	}
	err := s.SendNotification(&models.ProductNotification{
		Type: models.NotificationTypeOpsGenie, Config: testConfigFor(t, models.OpsGenieConfig{APIKey: "bad"}),
	}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "invalid apikey") {
		t.Fatalf("opsgenie auth error expected, got %v", err)
	}
}

func TestSlackBotSendAndAuthFailure(t *testing.T) {
	var got map[string]interface{}
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		if gotAuth == "Bearer bad" {
			_, _ = w.Write([]byte(`{"ok":false,"error":"invalid_auth"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"channel":"C1"}`))
	}))
	defer srv.Close()

	orig := slackBotAPIURL
	defer func() { slackBotAPIURL = orig }()
	slackBotAPIURL = srv.URL

	s := NewNotificationService()
	cfg := testConfigFor(t, models.SlackBotConfig{BotToken: "good", Channel: "C1"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeSlackBot, Config: cfg}, "t", "c"); err != nil {
		t.Fatalf("success: %v", err)
	}
	if got["channel"] != "C1" {
		t.Fatalf("payload: %+v", got)
	}
	err := s.SendNotification(&models.ProductNotification{
		Type: models.NotificationTypeSlackBot, Config: testConfigFor(t, models.SlackBotConfig{BotToken: "bad", Channel: "C1"}),
	}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "invalid_auth") {
		t.Fatalf("slack bot auth error expected, got %v", err)
	}
}

func TestFourthBatchBusinessErrorChecks(t *testing.T) {
	if m := qmsgBusinessError([]byte(`{"success":true}`)); m != "" {
		t.Fatalf("qmsg success should pass: %s", m)
	}
	if m := pushMeBusinessError([]byte("请检查push_key是否正确!")); m == "" {
		t.Fatal("pushme text error should be detected")
	}
	if m := pushMeBusinessError([]byte(`{"code":0}`)); m != "" {
		t.Fatalf("pushme json should pass: %s", m)
	}
	if m := pagerDutyBusinessError([]byte("Invalid routing key")); m == "" {
		t.Fatal("pagerduty text error should be detected")
	}
	if m := opsGenieBusinessError([]byte(`{"result":"success"}`)); m != "" {
		t.Fatalf("opsgenie success should pass: %s", m)
	}
	if m := slackBotBusinessError([]byte(`{"ok":true}`)); m != "" {
		t.Fatalf("slack ok should pass: %s", m)
	}
}
