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

func TestPushbulletSendAndTokenFailure(t *testing.T) {
	var got map[string]interface{}
	var gotToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken = r.Header.Get("Access-Token")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		if gotToken == "bad" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"invalid_access_token","message":"Access token is missing or invalid."},"error_code":"invalid_access_token"}`))
			return
		}
		_, _ = w.Write([]byte(`{"iden":"x","active":true}`))
	}))
	defer srv.Close()

	orig := pushbulletAPIURL
	defer func() { pushbulletAPIURL = orig }()
	pushbulletAPIURL = srv.URL

	s := NewNotificationService()
	cfg := testConfigFor(t, models.PushbulletConfig{AccessToken: "o.good"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypePushbullet, Config: cfg}, "Stars +1", "涨了"); err != nil {
		t.Fatalf("success: %v", err)
	}
	if got["type"] != "note" || got["title"] != "Stars +1" || !strings.Contains(got["body"].(string), "涨了") {
		t.Fatalf("payload: %+v", got)
	}
	if gotToken != "o.good" {
		t.Fatalf("access token header: %q", gotToken)
	}

	err := s.SendNotification(&models.ProductNotification{
		Type: models.NotificationTypePushbullet, Config: testConfigFor(t, models.PushbulletConfig{AccessToken: "bad"}),
	}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "invalid_access_token") {
		t.Fatalf("pushbullet auth error expected, got %v", err)
	}
}

func TestSimplepushSendAndKeyFailure(t *testing.T) {
	var got map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		if got["key"] == "bad" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("Request failed"))
			return
		}
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()

	orig := simplepushAPIURL
	defer func() { simplepushAPIURL = orig }()
	simplepushAPIURL = srv.URL

	s := NewNotificationService()
	cfg := testConfigFor(t, models.SimplepushConfig{Key: "good", Event: "stars"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeSimplepush, Config: cfg}, "t", "c"); err != nil {
		t.Fatalf("success: %v", err)
	}
	if got["key"] != "good" || got["event"] != "stars" || got["title"] != "t" {
		t.Fatalf("payload: %+v", got)
	}

	err := s.SendNotification(&models.ProductNotification{
		Type: models.NotificationTypeSimplepush, Config: testConfigFor(t, models.SimplepushConfig{Key: "bad"}),
	}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("simplepush 400 expected, got %v", err)
	}
}

func TestPushbulletAndSimplepushEmptyKeyRejected(t *testing.T) {
	s := NewNotificationService()
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypePushbullet, Config: `{}`}, "t", "c"); err == nil {
		t.Fatal("pushbullet empty token should fail")
	}
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeSimplepush, Config: `{}`}, "t", "c"); err == nil {
		t.Fatal("simplepush empty key should fail")
	}
}
