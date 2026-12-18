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

// 实测结论：企微/钉钉/飞书在参数错误时回 HTTP 200 + 业务错误码；Server酱旧版回 400
// （状态码能拦住），Server酱³ 回 200 + code。若只查状态码，200 的错误会被记成
// 「发送成功」，用户永远收不到推送也毫无提示。这些用例锁定 2xx + 业务失败必须报错。

func TestServerChanSendSuccessAndAuthFailure(t *testing.T) {
	// 指向临时服务，真实走一次 sendServerChanNotification。
	orig := serverChanLegacyAPIBaseURL
	defer func() { serverChanLegacyAPIBaseURL = orig }()

	var got map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		w.WriteHeader(http.StatusOK)
		if strings.Contains(r.URL.Path, "badkey") {
			_, _ = w.Write([]byte(`{"code":40001,"message":"[AUTH]错误的Key","scode":461}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"message":"","data":{"pushid":"x","readkey":"y","error":"SUCCESS","errno":0}}`))
	}))
	defer srv.Close()
	serverChanLegacyAPIBaseURL = srv.URL

	s := NewNotificationService()
	cfg, _ := json.Marshal(models.ServerChanConfig{SendKey: "SCTgoooodkey"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeServerChan, Config: string(cfg)}, "Star +1", "**捷音坊** 星标涨了"); err != nil {
		t.Fatalf("success body should pass, got %v", err)
	}
	if got["title"] != "Star +1" {
		t.Fatalf("request must carry title, got %+v", got)
	}
	if !strings.Contains(got["desp"].(string), "星标") {
		t.Fatalf("request must carry desp, got %+v", got)
	}

	cfgBad, _ := json.Marshal(models.ServerChanConfig{SendKey: "SCTbadkey01"})
	err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeServerChan, Config: string(cfgBad)}, "t", "c")
	if err == nil {
		t.Fatal("code=40001 must be reported as failure")
	}
	if !strings.Contains(err.Error(), "40001") || !strings.Contains(err.Error(), "错误的Key") {
		t.Fatalf("unexpected error: %v", err)
	}
	if IsRetryableError(err) {
		t.Fatal("invalid send key should not be retried")
	}
}

func TestServerChanEmptyKeyRejectedBeforeSending(t *testing.T) {
	cfg, _ := json.Marshal(models.ServerChanConfig{})
	s := NewNotificationService()
	err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeServerChan, Config: string(cfg)}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "SendKey") {
		t.Fatalf("empty send key should fail locally, got %v", err)
	}
}

func TestWorkWechatSendReportsBusinessError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"errcode":93000,"errmsg":"invalid webhook url"}`))
	}))
	defer srv.Close()

	cfg, _ := json.Marshal(models.WorkWechatConfig{WebhookURL: srv.URL})
	s := NewNotificationService()
	err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeWorkWechat, Config: string(cfg)}, "标题", "内容")
	if err == nil {
		t.Fatal("business error must not be reported as success")
	}
	if !strings.Contains(err.Error(), "93000") {
		t.Fatalf("unexpected error: %v", err)
	}
	if IsRetryableError(err) {
		t.Fatal("invalid config should not be retried")
	}
}

func TestDingTalkAndFeishuBusinessError(t *testing.T) {
	if msg := dingTalkBusinessError([]byte(`{"errcode":300005,"errmsg":"token is not exist"}`)); msg == "" {
		t.Fatal("errcode=300005 should be an error")
	}
	if msg := dingTalkBusinessError([]byte(`{"errcode":0,"errmsg":"ok"}`)); msg != "" {
		t.Fatalf("ok should not error: %s", msg)
	}
	if msg := feishuBusinessError([]byte(`{"code":19001,"data":{},"msg":"param invalid"}`)); msg == "" {
		t.Fatal("code=19001 should be an error")
	}
	if msg := feishuBusinessError([]byte(`{"code":0,"msg":"success"}`)); msg != "" {
		t.Fatalf("ok should not error: %s", msg)
	}
	// 旧版飞书回复用 StatusCode 字段，没有 code 时不应误判成失败。
	if msg := feishuBusinessError([]byte(`{"StatusCode":0}`)); msg != "" {
		t.Fatalf("legacy shape should not error: %s", msg)
	}
	// 网关返回 HTML 时交回状态码判断。
	if msg := workWechatBusinessError([]byte(`<html>oops</html>`)); msg != "" {
		t.Fatalf("non-JSON should not be a business error: %s", msg)
	}
}

func TestFeishuSendReportsBusinessError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":19001,"msg":"param invalid"}`))
	}))
	defer srv.Close()

	cfg, _ := json.Marshal(models.FeishuConfig{WebhookURL: srv.URL})
	s := NewNotificationService()
	err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeFeishu, Config: string(cfg)}, "t", "c")
	if err == nil || !strings.Contains(err.Error(), "19001") {
		t.Fatalf("feishu business error expected, got %v", err)
	}
}

// SendKey 前缀决定端点：sctp 开头走 Server酱³，其余走旧版。
func TestServerChanSendURLRouting(t *testing.T) {
	cases := []struct {
		key  string
		want string
	}{
		{"SCT123abc", "https://sctapi.ftqq.com/SCT123abc.send"},
		{"sctp9988xyz", "https://push.ft07.com/send/sctp9988xyz.send"},
		{"SCTP9988xyz", "https://push.ft07.com/send/SCTP9988xyz.send"},
		{"  sctp9988xyz  ", "https://push.ft07.com/send/sctp9988xyz.send"},
	}
	for _, tc := range cases {
		if got := serverChanSendURL(tc.key); got != tc.want {
			t.Fatalf("key %q: got %q want %q", tc.key, got, tc.want)
		}
	}
}

// title 必须单行且不超过 32 个字符。
func TestServerChanTitleSanitized(t *testing.T) {
	if got := serverChanTitle("第一行\n第二行"); got != "第一行 第二行" {
		t.Fatalf("newline not stripped: %q", got)
	}
	long := strings.Repeat("星", 50)
	if got := serverChanTitle(long); len([]rune(got)) != 32 {
		t.Fatalf("want 32 runes, got %d", len([]rune(got)))
	}
	if got := serverChanTitle("   "); got == "" {
		t.Fatal("empty title should fall back")
	}
}

// 真实发一次 Server酱³ 端点：验证域名选择正确（不会把 sctp Key 发到旧端点）。
func TestServerChan3EndpointUsedForSctpKey(t *testing.T) {
	origLegacy, orig3 := serverChanLegacyAPIBaseURL, serverChan3APIBaseURL
	defer func() { serverChanLegacyAPIBaseURL, serverChan3APIBaseURL = origLegacy, orig3 }()

	legacyHits, sctp3Hits := 0, 0
	legacySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		legacyHits++
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	defer legacySrv.Close()
	srv3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sctp3Hits++
		_, _ = w.Write([]byte(`{"code":0,"message":"ok","data":{}}`))
	}))
	defer srv3.Close()
	serverChanLegacyAPIBaseURL = legacySrv.URL
	serverChan3APIBaseURL = srv3.URL + "/send"

	s := NewNotificationService()
	cfg3, _ := json.Marshal(models.ServerChanConfig{SendKey: "sctp123abc"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeServerChan, Config: string(cfg3)}, "t", "c"); err != nil {
		t.Fatalf("serverchan3 send: %v", err)
	}
	if legacyHits != 0 || sctp3Hits != 1 {
		t.Fatalf("sctp key must hit serverchan3 only: legacy=%d sctp3=%d", legacyHits, sctp3Hits)
	}

	cfgOld, _ := json.Marshal(models.ServerChanConfig{SendKey: "SCT123abc"})
	if err := s.SendNotification(&models.ProductNotification{Type: models.NotificationTypeServerChan, Config: string(cfgOld)}, "t", "c"); err != nil {
		t.Fatalf("legacy send: %v", err)
	}
	if legacyHits != 1 || sctp3Hits != 1 {
		t.Fatalf("legacy key must hit legacy endpoint: legacy=%d sctp3=%d", legacyHits, sctp3Hits)
	}
}
