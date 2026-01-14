package middleware

import (
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// SecurityConfig 安全配置
type SecurityConfig struct {
	// 允许的端口
	AllowedPorts []string
	// 是否强制 HTTPS
	RequireHTTPS bool
	// 速率限制（每分钟请求数）
	RateLimit int
	// 是否记录安全日志
	EnableLogging bool
}

// DefaultSecurityConfig 默认安全配置
var DefaultSecurityConfig = SecurityConfig{
	AllowedPorts:  []string{"80", "443", "8080", "8443"},
	RequireHTTPS:  false,
	RateLimit:     60,
	EnableLogging: true,
}

// 速率限制器
type rateLimiter struct {
	mu       sync.Mutex
	requests map[string][]time.Time
	limit    int
	window   time.Duration
}

var limiter = &rateLimiter{
	requests: make(map[string][]time.Time),
	limit:    60,
	window:   time.Minute,
}

func (r *rateLimiter) Allow(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	now := time.Now()
	windowStart := now.Add(-r.window)

	// 清理过期的请求记录
	if times, exists := r.requests[key]; exists {
		var valid []time.Time
		for _, t := range times {
			if t.After(windowStart) {
				valid = append(valid, t)
			}
		}
		r.requests[key] = valid
	}

	// 检查是否超过限制
	if len(r.requests[key]) >= r.limit {
		return false
	}

	// 记录新请求
	r.requests[key] = append(r.requests[key], now)
	return true
}

// SecurityMiddleware 安全验证中间件
func SecurityMiddleware(config SecurityConfig) gin.HandlerFunc {
	return func(c *gin.Context) {
		// 速率限制
		clientIP := c.ClientIP()
		if !limiter.Allow(clientIP) {
			if config.EnableLogging {
				log.Printf("[SECURITY] Rate limit exceeded for IP: %s", clientIP)
			}
			c.JSON(http.StatusTooManyRequests, gin.H{
				"error": "请求过于频繁，请稍后再试",
			})
			c.Abort()
			return
		}

		c.Next()
	}
}

// URLSecurityMiddleware URL 安全验证中间件
func URLSecurityMiddleware(config SecurityConfig) gin.HandlerFunc {
	return func(c *gin.Context) {
		// 从请求体中获取 URL（如果有）
		var body struct {
			URL string `json:"url"`
		}

		// 尝试绑定 JSON，但不消耗请求体
		if err := c.ShouldBindJSON(&body); err == nil && body.URL != "" {
			if err := ValidateURL(body.URL, config); err != nil {
				if config.EnableLogging {
					log.Printf("[SECURITY] URL validation failed: %s - %s", body.URL, err.Error())
				}
				c.JSON(http.StatusBadRequest, gin.H{
					"error": err.Error(),
				})
				c.Abort()
				return
			}
		}

		c.Next()
	}
}

// ValidateURL 验证 URL 安全性
func ValidateURL(urlStr string, config SecurityConfig) error {
	parsedURL, err := url.Parse(urlStr)
	if err != nil {
		return &SecurityError{Message: "无效的 URL 格式"}
	}

	// 检查协议
	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return &SecurityError{Message: "仅支持 HTTP/HTTPS 协议"}
	}

	if config.RequireHTTPS && parsedURL.Scheme != "https" {
		return &SecurityError{Message: "必须使用 HTTPS 协议"}
	}

	// 检查主机名
	host := parsedURL.Hostname()
	if host == "" {
		return &SecurityError{Message: "URL 缺少主机名"}
	}

	// 检查是否为私有 IP
	if IsPrivateHost(host) {
		return &SecurityError{Message: "不允许访问内网地址或私有 IP"}
	}

	// 检查端口
	port := parsedURL.Port()
	if port != "" && !isPortAllowed(port, config.AllowedPorts) {
		return &SecurityError{Message: "不允许使用该端口"}
	}

	return nil
}

// IsPrivateHost 检查是否为私有主机
func IsPrivateHost(host string) bool {
	// 检查 localhost
	if strings.EqualFold(host, "localhost") {
		return true
	}

	// 解析 IP
	ip := net.ParseIP(host)
	if ip == nil {
		// 可能是域名，尝试解析
		ips, err := net.LookupIP(host)
		if err != nil || len(ips) == 0 {
			return false
		}
		ip = ips[0]
	}

	// 检查私有 IP 范围
	privateRanges := []string{
		"127.0.0.0/8",    // localhost
		"10.0.0.0/8",     // 私有网络
		"172.16.0.0/12",  // 私有网络
		"192.168.0.0/16", // 私有网络
		"169.254.0.0/16", // 链路本地
		"::1/128",        // IPv6 localhost
		"fc00::/7",       // IPv6 唯一本地
		"fe80::/10",      // IPv6 链路本地
	}

	for _, cidr := range privateRanges {
		_, network, err := net.ParseCIDR(cidr)
		if err != nil {
			continue
		}
		if network.Contains(ip) {
			return true
		}
	}

	return false
}

func isPortAllowed(port string, allowedPorts []string) bool {
	for _, p := range allowedPorts {
		if port == p {
			return true
		}
	}
	return false
}

// SecurityError 安全错误
type SecurityError struct {
	Message string
}

func (e *SecurityError) Error() string {
	return e.Message
}

// ValidateURLRequest URL 验证请求
type ValidateURLRequest struct {
	URL string `json:"url" binding:"required"`
}

// ValidateURLResponse URL 验证响应
type ValidateURLResponse struct {
	Valid    bool     `json:"valid"`
	Error    string   `json:"error,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

// ValidateURLHandler URL 验证处理器
func ValidateURLHandler(c *gin.Context) {
	var req ValidateURLRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的请求参数"})
		return
	}

	config := DefaultSecurityConfig
	warnings := []string{}

	// 检查是否使用 HTTP
	parsedURL, err := url.Parse(req.URL)
	if err == nil && parsedURL.Scheme == "http" {
		warnings = append(warnings, "建议使用 HTTPS 协议以确保数据传输安全")
	}

	// 检查常见的内网域名
	if parsedURL != nil {
		internalDomains := []string{"internal", "intranet", "local", "corp", "private"}
		hostnameLower := strings.ToLower(parsedURL.Hostname())
		for _, d := range internalDomains {
			if strings.Contains(hostnameLower, d) {
				warnings = append(warnings, "域名可能指向内网地址，请确认")
				break
			}
		}
	}

	if err := ValidateURL(req.URL, config); err != nil {
		c.JSON(http.StatusOK, ValidateURLResponse{
			Valid:    false,
			Error:    err.Error(),
			Warnings: warnings,
		})
		return
	}

	c.JSON(http.StatusOK, ValidateURLResponse{
		Valid:    true,
		Warnings: warnings,
	})
}
