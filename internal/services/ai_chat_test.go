package services

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"encoding/json"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// newAIChatTestServer 起一条假的 OpenAI 兼容服务，并完成模型配置。
func newAIChatTestServer(t *testing.T, handler http.Handler) *AISettingService {
	t.Helper()
	newServices1DB(t)
	prevCfg := config.AppConfig
	config.AppConfig = &config.Config{JWTSecret: "chat-test-jwt-secret-xxxxxxxxxxxxxxxx"}
	prevBackoff := retryBackoffBase
	retryBackoffBase = 0 // 测试不等待
	t.Cleanup(func() {
		config.AppConfig = prevCfg
		retryBackoffBase = prevBackoff
	})

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	svc := NewAISettingService()
	if _, err := svc.UpdateSetting(AISettingUpdate{
		Enabled: true, BaseURL: srv.URL, Model: "test-model", APIKey: "sk-test", MaxTokens: 100,
	}, 1); err != nil {
		t.Fatalf("update setting: %v", err)
	}
	return svc
}

func chatBody(text string) string {
	// content 必须是合法 JSON 字符串：手工拼引号会把内层 JSON 的引号打碎，
	// 服务端（以及真实的 OpenAI）都会返回非法 JSON。
	payload := map[string]interface{}{
		"choices": []map[string]interface{}{{
			"message":       map[string]string{"content": text},
			"finish_reason": "stop",
		}},
		"usage": map[string]int{"prompt_tokens": 11, "completion_tokens": 7, "total_tokens": 18},
	}
	b, _ := json.Marshal(payload)
	return string(b)
}

// TestChatRetriesTransientThenSucceeds 5xx 是瞬时故障，必须重试并最终成功；
// 用量记录要体现 attempts>1，否则「供应商抖动」在统计里不可见。
func TestChatRetriesTransientThenSucceeds(t *testing.T) {
	var hits int32
	svc := newAIChatTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&hits, 1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"message":"overloaded"}}`))
			return
		}
		_, _ = w.Write([]byte(chatBody("ok")))
	}))

	text, err := svc.ChatWithMeta(ChatMeta{Kind: models.AIUsagePlan, UserID: 7}, []chatMessage{{Role: "user", Content: "hi"}})
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
	if text != "ok" {
		t.Fatalf("text = %q", text)
	}
	if atomic.LoadInt32(&hits) != 2 {
		t.Fatalf("hits = %d, want 2", hits)
	}
	var log models.AIUsageLog
	if err := databasesFirstUsage(&log); err != nil {
		t.Fatalf("usage row: %v", err)
	}
	if !log.OK || log.Attempts != 2 {
		t.Fatalf("usage = %+v, want ok with attempts=2", log)
	}
}

// TestChatDoesNotRetryAuthErrors 401 重试没有意义：必须一次失败并落库 failed。
// 同时校验错误文案不包含密钥。
func TestChatDoesNotRetryAuthErrors(t *testing.T) {
	var hits int32
	svc := newAIChatTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if strings.Contains(r.Header.Get("Authorization"), "sk-test") {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
			return
		}
	}))
	_, err := svc.ChatWithMeta(ChatMeta{Kind: models.AIUsagePlan, UserID: 7}, []chatMessage{{Role: "user", Content: "hi"}})
	if err == nil {
		t.Fatal("401 must fail")
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("hits = %d, want 1 (no retry on 401)", hits)
	}
	if strings.Contains(err.Error(), "sk-test") {
		t.Fatalf("error must not leak the key: %v", err)
	}
	var log models.AIUsageLog
	if err := databasesFirstUsage(&log); err != nil {
		t.Fatalf("usage row: %v", err)
	}
	if log.OK {
		t.Fatalf("usage should be failed: %+v", log)
	}
}

// TestChatJSONModeFallsBackWhenUnsupported 服务不支持 response_format 时（400），
// 去掉它再试一次，而不是把可选能力变成硬依赖。
func TestChatJSONModeFallsBackWhenUnsupported(t *testing.T) {
	var sawJSONMode int32
	svc := newAIChatTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := make([]byte, 4096)
		n, _ := r.Body.Read(raw)
		if strings.Contains(string(raw[:n]), "response_format") {
			atomic.StoreInt32(&sawJSONMode, 1)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"response_format not supported"}}`))
			return
		}
		_, _ = w.Write([]byte(chatBody(`{"reply":"ok","actions":[]}`)))
	}))

	text, err := svc.ChatWithMeta(ChatMeta{Kind: models.AIUsagePlan, JSONMode: true}, []chatMessage{{Role: "user", Content: "hi"}})
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
	if atomic.LoadInt32(&sawJSONMode) != 1 {
		t.Fatal("first attempt should carry response_format")
	}
	if !strings.Contains(text, "reply") {
		t.Fatalf("unexpected text: %q", text)
	}
}

// TestEstimateTokens 估算口径：中文按字、英文按 4 字符 ≈ 1 token，量级合理即可。
func TestEstimateTokens(t *testing.T) {
	if got := estimateTokens("你好世界"); got < 4 || got > 8 {
		t.Fatalf("chinese estimate = %d", got)
	}
	if got := estimateTokens("abcdefgh"); got < 2 || got > 4 {
		t.Fatalf("ascii estimate = %d", got)
	}
	if got := estimateTokens(""); got != 0 {
		t.Fatalf("empty = %d", got)
	}
}

// databasesFirstUsage 读取一条用量记录（测试辅助）。
func databasesFirstUsage(out *models.AIUsageLog) error {
	return database.DB.Order("id DESC").First(out).Error
}

// TestChatJSONModeFallsBackAfter400 用真实读体方式验证回退：第一次带 response_format
// 被 400 拒绝，第二次不带它并成功。
func TestChatJSONModeFallsBackAfter400(t *testing.T) {
	var sawJSONMode int32
	svc := newAIChatTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ResponseFormat *struct{ Type string } `json:"response_format"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.ResponseFormat != nil {
			atomic.StoreInt32(&sawJSONMode, 1)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"response_format not supported"}}`))
			return
		}
		_, _ = w.Write([]byte(chatBody(`{"reply":"ok","actions":[]}`)))
	}))

	text, err := svc.ChatWithMeta(ChatMeta{Kind: models.AIUsagePlan, JSONMode: true},
		[]chatMessage{{Role: "user", Content: "hi"}})
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
	if atomic.LoadInt32(&sawJSONMode) != 1 {
		t.Fatal("first attempt should carry response_format")
	}
	if !strings.Contains(text, "reply") {
		t.Fatalf("unexpected text: %q", text)
	}
}

// TestChatUsagePersistsServerReportedTokens 服务端回报 usage 时必须原样落库，
// 不能退化成字符估算——「今天花了多少 token」的准确性取决于这一条。
func TestChatUsagePersistsServerReportedTokens(t *testing.T) {
	svc := newAIChatTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(chatBody("hello")))
	}))
	if _, err := svc.ChatWithMeta(ChatMeta{Kind: models.AIUsagePlan, UserID: 9},
		[]chatMessage{{Role: "user", Content: "hi"}}); err != nil {
		t.Fatalf("chat: %v", err)
	}
	var log models.AIUsageLog
	if err := databasesFirstUsage(&log); err != nil {
		t.Fatalf("usage row: %v", err)
	}
	if log.PromptTokens != 11 || log.CompletionTokens != 7 || log.TotalTokens != 18 {
		t.Fatalf("usage = %+v, want server-reported 11/7/18", log)
	}
}
