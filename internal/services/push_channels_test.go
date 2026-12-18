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

func TestBarkSendSuccessAndAuthFailure(t *testing.T) {
	orig := barkAPIBaseURL
	defer func() { barkAPIBaseURL = orig }()

	var got map[string]interface{}
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		w.WriteHeader(http.StatusOK)
		if strings.Contains(r.URL.Path, "badkey") {
			_, _ = w.Write([]byte(`{"code":400,"message":"failed to get device token"}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":200,"message":"success"}`))
	}))
	defer srv.Close()
	barkAPIBaseURL = srv.URL

	s := NewNotificationService()
	cfg := testConfigFor(t, models.BarkConfig{DeviceKey: "goodkey", Group: "gnr"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeBark, Config: cfg}, "Stars +1", "**捷音坊** 涨了"); err != nil {
		t.Fatalf("success: %v", err)
	}
	if path != "/goodkey" {
		t.Fatalf("device key should be in path, got %q", path)
	}
	if got["title"] != "Stars +1" || !strings.Contains(got["body"].(string), "捷音坊") {
		t.Fatalf("payload: %+v", got)
	}
	if got["group"] != "gnr" {
		t.Fatalf("group not sent: %+v", got)
	}

	bad := testConfigFor(t, models.BarkConfig{DeviceKey: "badkey"})
	err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeBark, Config: bad}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("bark business error expected, got %v", err)
	}
	if IsRetryableError(err) {
		t.Fatal("bad device key should not be retried")
	}
}

func TestBarkEmptyKeyRejected(t *testing.T) {
	s := NewNotificationService()
	err := s.SendNotification(&models.ProductNotification{
		Type: models.NotificationTypeBark, Config: `{}`,
	}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "Device Key") {
		t.Fatalf("empty key should fail locally, got %v", err)
	}
}

func TestPushPlusSendSuccessAndTokenFailure(t *testing.T) {
	orig := pushPlusAPIBaseURL
	defer func() { pushPlusAPIBaseURL = orig }()

	var got map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		w.WriteHeader(http.StatusOK)
		if strings.Contains(got["token"].(string), "bad") {
			_, _ = w.Write([]byte(`{"code":903,"data":"无效的用户token","msg":"用户令牌不正确"}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":200,"msg":""}`))
	}))
	defer srv.Close()
	pushPlusAPIBaseURL = srv.URL

	s := NewNotificationService()
	cfg := testConfigFor(t, models.PushPlusConfig{Token: "goodtoken"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypePushPlus, Config: cfg}, "Stars +1", "内容"); err != nil {
		t.Fatalf("success: %v", err)
	}
	if got["token"] != "goodtoken" || got["template"] != "markdown" {
		t.Fatalf("payload: %+v", got)
	}

	err := s.SendNotification(&models.ProductNotification{
		Type: models.NotificationTypePushPlus, Config: testConfigFor(t, models.PushPlusConfig{Token: "bad"}),
	}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "903") {
		t.Fatalf("pushplus business error expected, got %v", err)
	}
}

func TestPushDeerSendSuccessAndKeyFailure(t *testing.T) {
	orig := pushDeerAPIBaseURL
	defer func() { pushDeerAPIBaseURL = orig }()

	var got map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		w.WriteHeader(http.StatusOK)
		if strings.Contains(got["pushkey"].(string), "bad") {
			_, _ = w.Write([]byte(`{"code":80501,"error":"错误的Key"}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"content":{"result":"SUCCESS","desc":""}}`))
	}))
	defer srv.Close()
	pushDeerAPIBaseURL = srv.URL

	s := NewNotificationService()
	cfg := testConfigFor(t, models.PushDeerConfig{PushKey: "goodkey"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypePushDeer, Config: cfg}, "Stars +1", "内容"); err != nil {
		t.Fatalf("success: %v", err)
	}
	if got["pushkey"] != "goodkey" || got["type"] != "markdown" {
		t.Fatalf("payload: %+v", got)
	}

	err := s.SendNotification(&models.ProductNotification{
		Type: models.NotificationTypePushDeer, Config: testConfigFor(t, models.PushDeerConfig{PushKey: "bad"}),
	}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "80501") {
		t.Fatalf("pushdeer business error expected, got %v", err)
	}
}

// 三个渠道也必须能在「配置时测试」里真实发送。
func TestSendTestNotificationPushChannels(t *testing.T) {
	origBark, origPP, origPD := barkAPIBaseURL, pushPlusAPIBaseURL, pushDeerAPIBaseURL
	defer func() {
		barkAPIBaseURL, pushPlusAPIBaseURL, pushDeerAPIBaseURL = origBark, origPP, origPD
	}()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/goodkey"):
			_, _ = w.Write([]byte(`{"code":200}`))
		case strings.Contains(r.URL.Path, "/send"):
			_, _ = w.Write([]byte(`{"code":200}`))
		default:
			_, _ = w.Write([]byte(`{"code":0,"content":{"result":"SUCCESS"}}`))
		}
	}))
	defer srv.Close()
	barkAPIBaseURL, pushPlusAPIBaseURL, pushDeerAPIBaseURL = srv.URL, srv.URL, srv.URL

	s := NewNotificationService()
	cases := []struct {
		typ models.NotificationType
		cfg string
	}{
		{models.NotificationTypeBark, testConfigFor(t, models.BarkConfig{DeviceKey: "goodkey"})},
		{models.NotificationTypePushPlus, testConfigFor(t, models.PushPlusConfig{Token: "t"})},
		{models.NotificationTypePushDeer, testConfigFor(t, models.PushDeerConfig{PushKey: "k"})},
	}
	for _, tc := range cases {
		t.Run(string(tc.typ), func(t *testing.T) {
			if err := s.SendTestNotification(&models.ProductNotification{Type: tc.typ, Config: tc.cfg}); err != nil {
				t.Fatalf("test send %s: %v", tc.typ, err)
			}
		})
	}
}

// 限流类业务码应可重试，鉴权类不可重试。
func TestBusinessErrorRetryClassification(t *testing.T) {
	if !isRateLimitBusinessError("PushPlus 返回业务错误 code=900: 请求过于频繁，请稍后再试") {
		t.Fatal("rate limit wording should be retryable")
	}
	if isRateLimitBusinessError("PushPlus 返回业务错误 code=903: 用户令牌不正确") {
		t.Fatal("auth error should not be retryable")
	}

	err := NewNotificationError("BUSINESS_ERROR", "PushPlus 返回业务错误 code=900: 请求过于频繁", isRateLimitBusinessError("请求过于频繁"))
	if !IsRetryableError(err) {
		t.Fatal("rate-limited business error should be retryable")
	}
	authErr := NewNotificationError("BUSINESS_ERROR", "用户令牌不正确", false)
	if IsRetryableError(authErr) {
		t.Fatal("auth business error should not be retryable")
	}
}
