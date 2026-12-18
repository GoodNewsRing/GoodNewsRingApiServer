package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/gin-gonic/gin"
)

func corsTestServer(corsOrigin string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	config.AppConfig = &config.Config{CorsOrigin: corsOrigin}
	r := gin.New()
	r.Use(CORSMiddleware())
	r.GET("/ping", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
	return r
}

func doCORSRequest(r *gin.Engine, origin string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	req.Host = "192.168.1.83:58306"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestCORSMiddleware_SingleOrigin(t *testing.T) {
	r := corsTestServer("http://192.168.1.83:58307")
	w := doCORSRequest(r, "http://192.168.1.83:58307")
	if w.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200", w.Code)
	}
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "http://192.168.1.83:58307" {
		t.Errorf("Access-Control-Allow-Origin = %q", got)
	}
}

// 逗号分隔的多个来源必须逐个放行：前端本地用 localhost 打开、
// 局域网用 192.168 打开时都指向同一个后端，只放行一个会让另一个 403。
func TestCORSMiddleware_MultipleOrigins(t *testing.T) {
	r := corsTestServer("http://192.168.1.83:58307, http://localhost:58307,http://127.0.0.1:58307")
	for _, origin := range []string{
		"http://192.168.1.83:58307",
		"http://localhost:58307",
		"http://127.0.0.1:58307",
	} {
		w := doCORSRequest(r, origin)
		if w.Code != http.StatusOK {
			t.Fatalf("origin %s 状态码 = %d，期望 200", origin, w.Code)
		}
		if got := w.Header().Get("Access-Control-Allow-Origin"); got != origin {
			t.Errorf("origin %s 的 Access-Control-Allow-Origin = %q", origin, got)
		}
	}
}

func TestCORSMiddleware_RejectsUnknownOrigin(t *testing.T) {
	r := corsTestServer("http://192.168.1.83:58307")
	w := doCORSRequest(r, "http://evil.example")
	if w.Code != http.StatusForbidden {
		t.Errorf("未知来源状态码 = %d，期望 403", w.Code)
	}
}

func TestCORSMiddleware_NoOriginPassesThrough(t *testing.T) {
	r := corsTestServer("http://allowed.example")
	w := doCORSRequest(r, "")
	if w.Code != http.StatusOK {
		t.Errorf("无 Origin 请求状态码 = %d，期望 200", w.Code)
	}
}
