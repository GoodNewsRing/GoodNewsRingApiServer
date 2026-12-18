package middleware

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// ---- rateLimiter ----

// TestRateLimiterAllow 覆盖限速器的允许与拒绝逻辑
func TestRateLimiterAllow(t *testing.T) {
	r := &rateLimiter{
		requests: make(map[string][]time.Time),
		limit:    3,
		window:   time.Minute,
	}

	// 前三次允许
	for i := 0; i < 3; i++ {
		if !r.Allow("ip-1") {
			t.Errorf("第 %d 次请求应被允许", i+1)
		}
	}
	// 第四次拒绝
	if r.Allow("ip-1") {
		t.Errorf("超过限制的请求应被拒绝")
	}
	// 不同 key 互不影响
	if !r.Allow("ip-2") {
		t.Errorf("不同 key 不应共享计数")
	}

	// 过期记录被清理后重新允许
	r.requests["ip-1"] = []time.Time{time.Now().Add(-2 * time.Minute)}
	if !r.Allow("ip-1") {
		t.Errorf("过期记录清理后应重新允许")
	}
	if len(r.requests["ip-1"]) != 1 {
		t.Errorf("过期记录应被清理，剩余 %d 条", len(r.requests["ip-1"]))
	}
}

// TestRateLimiterConcurrency 校验并发安全
func TestRateLimiterConcurrency(t *testing.T) {
	r := &rateLimiter{
		requests: make(map[string][]time.Time),
		limit:    100,
		window:   time.Minute,
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r.Allow("concurrent") {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if allowed != 100 {
		t.Errorf("并发请求应全部允许，得到 %d", allowed)
	}
}

// TestRateLimiterLimitReached 校验拒绝计数路径
func TestRateLimiterLimitReached(t *testing.T) {
	r := &rateLimiter{
		requests: make(map[string][]time.Time),
		limit:    1,
		window:   time.Minute,
	}
	if !r.Allow("k") {
		t.Fatalf("首次请求应允许")
	}
	if r.Allow("k") {
		t.Errorf("第二次请求应拒绝")
	}
}

// ---- SecurityMiddleware ----

// TestSecurityMiddleware 校验速率限制中间件
func TestSecurityMiddleware(t *testing.T) {
	// 使用独立的限速器以避免污染全局状态
	orig := limiter
	defer func() { limiter = orig }()
	limiter = &rateLimiter{
		requests: make(map[string][]time.Time),
		limit:    2,
		window:   time.Minute,
	}

	router := gin.New()
	router.Use(SecurityMiddleware(SecurityConfig{RateLimit: 2, EnableLogging: true}))
	router.GET("/ping", func(c *gin.Context) { c.String(http.StatusOK, "pong") })

	t.Run("允许的请求", func(t *testing.T) {
		for i := 0; i < 2; i++ {
			req := httptest.NewRequest("GET", "/ping", nil)
			req.RemoteAddr = "192.0.2.1:1234"
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Errorf("前两次请求应返回 200，得到 %d", w.Code)
			}
		}
	})

	t.Run("超限请求", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/ping", nil)
		req.RemoteAddr = "192.0.2.1:1234"
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusTooManyRequests {
			t.Errorf("超限请求应返回 429，得到 %d", w.Code)
		}
		if !strings.Contains(w.Body.String(), "请求过于频繁") {
			t.Errorf("响应应包含限流提示，得到 %s", w.Body.String())
		}
	})

	t.Run("关闭日志", func(t *testing.T) {
		routerNoLog := gin.New()
		routerNoLog.Use(SecurityMiddleware(SecurityConfig{EnableLogging: false}))
		routerNoLog.GET("/ping", func(c *gin.Context) { c.String(http.StatusOK, "pong") })
		req := httptest.NewRequest("GET", "/ping", nil)
		req.RemoteAddr = "192.0.2.2:1234"
		w := httptest.NewRecorder()
		routerNoLog.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Errorf("新 IP 首次请求应允许，得到 %d", w.Code)
		}
	})
}

// ---- URLSecurityMiddleware ----

// TestURLSecurityMiddleware 校验请求体 URL 验证
func TestURLSecurityMiddleware(t *testing.T) {
	router := gin.New()
	router.Use(URLSecurityMiddleware(DefaultSecurityConfig))
	router.POST("/check", func(c *gin.Context) { c.String(http.StatusOK, "ok") })

	cases := []struct {
		name         string
		body         string
		contentType  string
		expectStatus int
	}{
		{"合法 URL", `{"url":"https://example.com"}`, "application/json", http.StatusOK},
		{"私有地址 URL", `{"url":"http://127.0.0.1"}`, "application/json", http.StatusBadRequest},
		{"非 HTTP 协议", `{"url":"ftp://example.com"}`, "application/json", http.StatusBadRequest},
		{"无 url 字段", `{"other":"value"}`, "application/json", http.StatusOK},
		{"非法 JSON", `{not-json`, "application/json", http.StatusOK},
		{"空 body", ``, "application/json", http.StatusOK},
		{"非 JSON 内容类型", `url=https://example.com`, "application/x-www-form-urlencoded", http.StatusOK},
	}

	oldConfig := DefaultSecurityConfig
	DefaultSecurityConfig.EnableLogging = true
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/check", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", tc.contentType)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != tc.expectStatus {
				t.Errorf("状态码 = %d, 期望 %d, body=%s", w.Code, tc.expectStatus, w.Body.String())
			}
		})
	}
	DefaultSecurityConfig = oldConfig
}

// ---- ValidateURL ----

// TestValidateURL 覆盖 URL 校验的各类错误分支
func TestValidateURL(t *testing.T) {
	cfg := SecurityConfig{
		AllowedPorts: []string{"80", "443", "8080"},
		RequireHTTPS: false,
	}

	cases := []struct {
		name        string
		url         string
		cfg         SecurityConfig
		expectError bool
		errContains string
	}{
		{"合法 https", "https://example.com/path", cfg, false, ""},
		{"合法 http", "http://example.com/path", cfg, false, ""},
		{"合法带端口 8080", "http://example.com:8080/path", cfg, false, ""},
		{"非法格式", "://bad-url", cfg, true, "无效的 URL 格式"},
		{"非法转义", "http://%zz", cfg, true, "无效的 URL 格式"},
		{"不支持协议 ftp", "ftp://example.com/file", cfg, true, "仅支持 HTTP/HTTPS 协议"},
		{"缺少主机名", "http://", cfg, true, ""},
		{"私有 IP 127.0.0.1", "http://127.0.0.1", cfg, true, "内网"},
		{"私有 IP 10.x", "http://10.0.0.1", cfg, true, "内网"},
		{"私有 IP 172.16.x", "http://172.16.0.1", cfg, true, "内网"},
		{"私有 IP 192.168.x", "http://192.168.1.1", cfg, true, "内网"},
		{"链路本地 169.254.x", "http://169.254.1.1", cfg, true, "内网"},
		{"IPv6 localhost", "http://[::1]", cfg, true, "内网"},
		{"localhost", "http://localhost", cfg, true, "内网"},
		{"不允许端口", "http://example.com:22", cfg, true, "端口"},
		{"允许端口 443", "https://example.com:443", cfg, false, ""},
		{"要求 HTTPS 但使用 HTTP", "http://example.com", SecurityConfig{RequireHTTPS: true, AllowedPorts: cfg.AllowedPorts}, true, "HTTPS"},
		{"要求 HTTPS 且使用 HTTPS", "https://example.com", SecurityConfig{RequireHTTPS: true, AllowedPorts: cfg.AllowedPorts}, false, ""},
		{"无端口限制配置时空端口放行", "http://example.com", SecurityConfig{}, false, ""},
		{"未解析域名", "https://internal.invalidtld/path", cfg, false, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateURL(tc.url, tc.cfg)
			if tc.expectError && err == nil {
				t.Errorf("应返回错误")
			}
			if !tc.expectError && err != nil {
				t.Errorf("不应返回错误，得到 %v", err)
			}
			if tc.errContains != "" && err != nil && !strings.Contains(err.Error(), tc.errContains) {
				t.Errorf("错误信息应包含 %q，得到 %q", tc.errContains, err.Error())
			}
		})
	}
}

// TestValidateURLCannotResolve 校验无法解析的域名不会被视为内网
func TestValidateURLCannotResolve(t *testing.T) {
	err := ValidateURL("http://nonexistent-domain-xyz.invalid", SecurityConfig{})
	if err != nil {
		t.Errorf("无法解析的域名不应被拒绝（IsPrivateHost 返回 false），得到 %v", err)
	}
}

// ---- IsPrivateHost ----

// TestIsPrivateHost 覆盖私有地址判定
func TestIsPrivateHost(t *testing.T) {
	cases := []struct {
		host     string
		expected bool
	}{
		{"localhost", true},
		{"LOCALHOST", true},
		{"127.0.0.1", true},
		{"10.1.2.3", true},
		{"172.16.0.1", true},
		{"172.31.255.255", true},
		{"172.32.0.1", false},
		{"192.168.0.1", true},
		{"169.254.1.1", true},
		{"::1", true},
		{"fc00::1", true},
		{"fe80::1", true},
		{"8.8.8.8", false},
		{"1.1.1.1", false},
		{"not-an-ip.invalid", false},
		{"::ffff:8.8.8.8", false},
	}

	for _, tc := range cases {
		t.Run(tc.host, func(t *testing.T) {
			if got := IsPrivateHost(tc.host); got != tc.expected {
				t.Errorf("IsPrivateHost(%q) = %v, 期望 %v", tc.host, got, tc.expected)
			}
		})
	}
}

// TestIsPortAllowed 覆盖端口允许判定
func TestIsPortAllowed(t *testing.T) {
	cases := []struct {
		name     string
		port     string
		allowed  []string
		expected bool
	}{
		{"命中", "443", []string{"80", "443"}, true},
		{"未命中", "22", []string{"80", "443"}, false},
		{"空列表", "443", nil, false},
		{"空列表但端口为空", "", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isPortAllowed(tc.port, tc.allowed); got != tc.expected {
				t.Errorf("isPortAllowed(%q, %v) = %v, 期望 %v", tc.port, tc.allowed, got, tc.expected)
			}
		})
	}
}

// TestSecurityError 校验错误类型
func TestSecurityError(t *testing.T) {
	err := &SecurityError{Message: "测试错误"}
	if err.Error() != "测试错误" {
		t.Errorf("Error() = %q, 期望 测试错误", err.Error())
	}
	var target *SecurityError
	if !errors.As(err, &target) {
		t.Errorf("应可通过 errors.As 识别")
	}
}

// ---- ValidateURLHandler ----

// TestValidateURLHandler 覆盖 URL 验证 HTTP 处理器的所有分支
func TestValidateURLHandler(t *testing.T) {
	router := gin.New()
	router.POST("/validate", ValidateURLHandler)

	cases := []struct {
		name         string
		body         string
		expectStatus int
		expectValid  bool
		hasWarnings  bool
	}{
		{"合法 URL", `{"url":"https://example.com"}`, http.StatusOK, true, false},
		{"HTTP 提示 HTTPS", `{"url":"http://example.com"}`, http.StatusOK, true, true},
		{"内网域名提示", `{"url":"https://corp.example.com"}`, http.StatusOK, true, true},
		{"无警告", `{"url":"https://example.com/path"}`, http.StatusOK, true, false},
		{"缺少 url", `{}`, http.StatusBadRequest, false, false},
		{"非法 JSON", `{not-json`, http.StatusBadRequest, false, false},
		{"非法 URL", `{"url":"ftp://example.com"}`, http.StatusOK, false, false},
		{"私有地址", `{"url":"http://127.0.0.1"}`, http.StatusOK, false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/validate", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			if w.Code != tc.expectStatus {
				t.Errorf("状态码 = %d, 期望 %d, body=%s", w.Code, tc.expectStatus, w.Body.String())
			}
			if tc.expectStatus != http.StatusOK {
				return
			}
			body := w.Body.String()
			if tc.expectValid && !strings.Contains(body, `"valid":true`) {
				t.Errorf("应判定为有效，得到 %s", body)
			}
			if !tc.expectValid && !strings.Contains(body, `"valid":false`) {
				t.Errorf("应判定为无效，得到 %s", body)
			}
			if tc.hasWarnings && !strings.Contains(body, `"warnings"`) {
				t.Errorf("应包含警告信息，得到 %s", body)
			}
		})
	}
}

// TestValidateURLHandlerWarnings 校验各类警告文本
func TestValidateURLHandlerWarnings(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/validate", strings.NewReader(`{"url":"http://intranet.example.com"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	ValidateURLHandler(c)

	body := w.Body.String()
	if !strings.Contains(body, "HTTPS") {
		t.Errorf("HTTP URL 应给出 HTTPS 建议，得到 %s", body)
	}
	if !strings.Contains(body, "内网") {
		t.Errorf("内网域名应给出内网警告，得到 %s", body)
	}
}

// TestValidateURLTable 组合校验通用配置的边界 URL
func TestValidateURLTable(t *testing.T) {
	// 使用编码后的查询参数作为 URL 测试，确保不会因解析出错
	cfg := DefaultSecurityConfig
	testURLs := []string{
		"https://example.com:8443",
		"https://sub.example.com/a?b=c#d",
	}
	for _, u := range testURLs {
		if err := ValidateURL(u, cfg); err != nil {
			t.Errorf("URL %q 应合法，得到 %v", u, err)
		}
	}
}
