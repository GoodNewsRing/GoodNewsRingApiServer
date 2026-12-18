package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// TestAIRateLimiterAllowsUpToLimit AI 接口按窗口放行固定次数，超出后拒绝并给 Retry-After。
func TestAIRateLimiterAllowsUpToLimit(t *testing.T) {
	l := NewAIRateLimiter(AIRateLimit{Limit: 2, Window: time.Minute})
	if ok, _ := l.allow("user:1"); !ok {
		t.Fatal("first request should pass")
	}
	if ok, _ := l.allow("user:1"); !ok {
		t.Fatal("second request should pass")
	}
	ok, wait := l.allow("user:1")
	if ok {
		t.Fatal("third request should be rejected")
	}
	if wait <= 0 || wait > 60 {
		t.Fatalf("retry-after should be within window, got %d", wait)
	}
	// 不同用户互不影响：限流必须按 user 而不是「全站共享」。
	if ok, _ := l.allow("user:2"); !ok {
		t.Fatal("another user must not be affected")
	}
}

// TestAIQuotaMiddlewareKeysByUser 中间件优先按 user_id 计数，拿不到才退回 IP；
// 超限返回 429 + Retry-After，且不继续执行 handler。
func TestAIQuotaMiddlewareKeysByUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	l := NewAIRateLimiter(AIRateLimit{Limit: 1, Window: time.Minute})
	router := gin.New()
	called := 0
	router.POST("/ai/plan",
		func(c *gin.Context) { c.Set("user_id", uint(7)) },
		AIQuotaMiddleware(l),
		func(c *gin.Context) { called++; c.Status(http.StatusOK) })

	do := func(ip string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/ai/plan", nil)
		req.RemoteAddr = ip + ":1234"
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	first := do("10.0.0.1")
	if first.Code != http.StatusOK {
		t.Fatalf("first request = %d", first.Code)
	}
	// 同一 user 换一个 IP 仍然被拒：按 user 计数，不能靠换 IP 绕过。
	second := do("10.0.0.2")
	if second.Code != http.StatusTooManyRequests {
		t.Fatalf("second request = %d, want 429", second.Code)
	}
	if os := second.Header().Get("Retry-After"); os == "" {
		t.Fatal("missing Retry-After header")
	}
	if called != 1 {
		t.Fatalf("handler should run once, got %d", called)
	}
}
