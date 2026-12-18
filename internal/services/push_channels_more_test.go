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

func TestZulipSendAndAuthFailure(t *testing.T) {
	var got map[string]string
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, _ := r.BasicAuth()
		gotAuth = u + ":" + p
		_ = r.ParseForm()
		got = map[string]string{"to": r.PostForm.Get("to"), "topic": r.PostForm.Get("topic")}
		if u == "bad" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"result":"error","msg":"Not logged in","code":"UNAUTHORIZED"}`))
			return
		}
		_, _ = w.Write([]byte(`{"result":"success","msg":"","id":1}`))
	}))
	defer srv.Close()

	s := NewNotificationService()
	cfg := testConfigFor(t, models.ZulipConfig{Server: srv.URL, Email: "bot@x.com", APIKey: "good", Stream: "general"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeZulip, Config: cfg}, "Stars +1", "涨了"); err != nil {
		t.Fatalf("success: %v", err)
	}
	if gotAuth != "bot@x.com:good" || got["to"] != "general" {
		t.Fatalf("auth/form: %q / %+v", gotAuth, got)
	}

	err := s.SendNotification(&models.ProductNotification{
		Type: models.NotificationTypeZulip, Config: testConfigFor(t, models.ZulipConfig{Server: srv.URL, Email: "bad", APIKey: "bad", Stream: "g"}),
	}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "Not logged in") {
		t.Fatalf("zulip auth error expected, got %v", err)
	}
}

func TestMatrixSendAndNetworkError(t *testing.T) {
	var gotPath, gotToken, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotToken = r.URL.Query().Get("access_token")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		_, _ = w.Write([]byte(`{"event_id":"$x"}`))
	}))
	defer srv.Close()

	s := NewNotificationService()
	cfg := testConfigFor(t, models.MatrixConfig{Homeserver: srv.URL, AccessToken: "tok", RoomID: "!r:matrix.org"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeMatrix, Config: cfg}, "t", "c"); err != nil {
		t.Fatalf("success: %v", err)
	}
	if !strings.Contains(gotPath, "/_matrix/client/v3/rooms/") || gotToken != "tok" {
		t.Fatalf("path/token: %q / %q", gotPath, gotToken)
	}
	var payload map[string]interface{}
	_ = json.Unmarshal([]byte(gotBody), &payload)
	if payload["msgtype"] != "m.text" || !strings.Contains(payload["body"].(string), "c") {
		t.Fatalf("payload: %s", gotBody)
	}
}

func TestMastodonSendAndTokenFailure(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if gotAuth == "Bearer bad" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"The access token is invalid"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"1","content":"x"}`))
	}))
	defer srv.Close()

	s := NewNotificationService()
	cfg := testConfigFor(t, models.MastodonConfig{Instance: srv.URL, AccessToken: "good", Visibility: "unlisted"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeMastodon, Config: cfg}, "t", "c"); err != nil {
		t.Fatalf("success: %v", err)
	}
	if gotAuth != "Bearer good" {
		t.Fatalf("auth: %q", gotAuth)
	}

	err := s.SendNotification(&models.ProductNotification{
		Type: models.NotificationTypeMastodon, Config: testConfigFor(t, models.MastodonConfig{Instance: srv.URL, AccessToken: "bad"}),
	}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("mastodon 401 expected, got %v", err)
	}
}

func TestTwilioSMSAndAuthFailure(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		bodies = append(bodies, r.PostForm.Get("To"))
		if strings.Contains(r.URL.Path, "ACbad") {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":20003,"message":"Authentication Error - invalid username","status":401}`))
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"sid":"SM123","code":201,"message":"created"}`))
	}))
	defer srv.Close()

	orig := twilioAPIBaseURL
	defer func() { twilioAPIBaseURL = orig }()
	twilioAPIBaseURL = srv.URL

	s := NewNotificationService()
	cfg := testConfigFor(t, models.TwilioSMSConfig{AccountSID: "ACgood", AuthToken: "t", From: "+1", To: []string{"+2", "+3"}})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeTwilioSMS, Config: cfg}, "t", "c"); err != nil {
		t.Fatalf("success: %v", err)
	}
	if len(bodies) != 2 {
		t.Fatalf("should send to both recipients, got %v", bodies)
	}

	err := s.SendNotification(&models.ProductNotification{
		Type: models.NotificationTypeTwilioSMS, Config: testConfigFor(t, models.TwilioSMSConfig{AccountSID: "ACbad", AuthToken: "t", From: "+1", To: []string{"+2"}}),
	}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "20003") {
		t.Fatalf("twilio auth error expected, got %v", err)
	}
}
