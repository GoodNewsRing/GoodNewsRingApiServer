package handlers

import (
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/antchfx/htmlquery"
	"github.com/gin-gonic/gin"
)

type ScraperHandler struct{}

func NewScraperHandler() *ScraperHandler {
	return &ScraperHandler{}
}

type ScraperDebugRequest struct {
	URL            string `json:"url" binding:"required"`
	SelectorType   string `json:"selector_type" binding:"required,oneof=xpath css"`
	Selector       string `json:"selector" binding:"required"`
	TextProcessing string `json:"text_processing"`
	RegexPattern   string `json:"regex_pattern"`
}

type ScraperDebugResponse struct {
	Success         bool   `json:"success"`
	ExtractedValue  string `json:"extracted_value,omitempty"`
	MatchedHTML     string `json:"matched_html,omitempty"`
	StatusCode      int    `json:"status_code,omitempty"`
	ResponseTimeMs  int64  `json:"response_time_ms,omitempty"`
	Error           string `json:"error,omitempty"`
	SecurityWarning string `json:"security_warning,omitempty"`
}

// DebugScraper 测试 HTML 采集配置
func (h *ScraperHandler) DebugScraper(c *gin.Context) {
	var req ScraperDebugRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的请求参数: " + err.Error()})
		return
	}

	// 安全验证
	if err := validateScraperURL(req.URL); err != nil {
		c.JSON(http.StatusBadRequest, ScraperDebugResponse{
			Success: false,
			Error:   err.Error(),
		})
		return
	}

	// 记录开始时间
	startTime := time.Now()

	// 创建 HTTP 客户端
	client := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			// 限制重定向次数
			if len(via) >= 5 {
				return http.ErrUseLastResponse
			}
			// 验证重定向目标
			if err := validateScraperURL(req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}

	// 创建请求
	httpReq, err := http.NewRequest("GET", req.URL, nil)
	if err != nil {
		c.JSON(http.StatusOK, ScraperDebugResponse{
			Success: false,
			Error:   "创建请求失败: " + err.Error(),
		})
		return
	}

	// 设置 User-Agent
	httpReq.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
	httpReq.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	httpReq.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")

	// 发送请求
	resp, err := client.Do(httpReq)
	if err != nil {
		c.JSON(http.StatusOK, ScraperDebugResponse{
			Success:        false,
			Error:          "请求失败: " + err.Error(),
			ResponseTimeMs: time.Since(startTime).Milliseconds(),
		})
		return
	}
	defer resp.Body.Close()

	responseTime := time.Since(startTime).Milliseconds()

	// 读取响应体
	body, err := io.ReadAll(io.LimitReader(resp.Body, 10*1024*1024)) // 限制 10MB
	if err != nil {
		c.JSON(http.StatusOK, ScraperDebugResponse{
			Success:        false,
			Error:          "读取响应失败: " + err.Error(),
			StatusCode:     resp.StatusCode,
			ResponseTimeMs: responseTime,
		})
		return
	}

	// 提取数据
	var extractedValue, matchedHTML string
	var extractErr error

	if req.SelectorType == "xpath" {
		extractedValue, matchedHTML, extractErr = extractByXPath(string(body), req.Selector)
	} else {
		extractedValue, matchedHTML, extractErr = extractByCSS(string(body), req.Selector)
	}

	if extractErr != nil {
		c.JSON(http.StatusOK, ScraperDebugResponse{
			Success:        false,
			Error:          extractErr.Error(),
			StatusCode:     resp.StatusCode,
			ResponseTimeMs: responseTime,
		})
		return
	}

	// 处理提取的文本
	extractedValue = processText(extractedValue, req.TextProcessing, req.RegexPattern)

	c.JSON(http.StatusOK, ScraperDebugResponse{
		Success:        true,
		ExtractedValue: extractedValue,
		MatchedHTML:    matchedHTML,
		StatusCode:     resp.StatusCode,
		ResponseTimeMs: responseTime,
	})
}

// extractByXPath 使用 XPath 提取数据
func extractByXPath(html, xpath string) (string, string, error) {
	doc, err := htmlquery.Parse(strings.NewReader(html))
	if err != nil {
		return "", "", err
	}

	node := htmlquery.FindOne(doc, xpath)
	if node == nil {
		return "", "", &SelectorNotFoundError{Selector: xpath}
	}

	text := htmlquery.InnerText(node)
	matchedHTML := htmlquery.OutputHTML(node, true)

	return strings.TrimSpace(text), matchedHTML, nil
}

// extractByCSS 使用 CSS 选择器提取数据
func extractByCSS(html, selector string) (string, string, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return "", "", err
	}

	selection := doc.Find(selector).First()
	if selection.Length() == 0 {
		return "", "", &SelectorNotFoundError{Selector: selector}
	}

	text := selection.Text()
	matchedHTML, _ := selection.Html()

	return strings.TrimSpace(text), matchedHTML, nil
}

// processText 处理提取的文本
func processText(text, processing, regexPattern string) string {
	switch processing {
	case "trim":
		return strings.TrimSpace(text)
	case "number":
		// 提取数字（支持千分位和小数）
		re := regexp.MustCompile(`[\d,]+\.?\d*`)
		match := re.FindString(text)
		// 移除千分位逗号
		return strings.ReplaceAll(match, ",", "")
	case "regex":
		if regexPattern != "" {
			re, err := regexp.Compile(regexPattern)
			if err == nil {
				matches := re.FindStringSubmatch(text)
				if len(matches) > 1 {
					return matches[1]
				} else if len(matches) > 0 {
					return matches[0]
				}
			}
		}
		return text
	default:
		return text
	}
}

// SelectorNotFoundError 选择器未找到错误
type SelectorNotFoundError struct {
	Selector string
}

func (e *SelectorNotFoundError) Error() string {
	return "选择器未匹配到任何元素: " + e.Selector
}

// validateScraperURL 验证 URL 安全性
func validateScraperURL(urlStr string) error {
	parsedURL, err := url.Parse(urlStr)
	if err != nil {
		return &URLValidationError{Message: "无效的 URL 格式"}
	}

	// 检查协议
	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return &URLValidationError{Message: "仅支持 HTTP/HTTPS 协议"}
	}

	// 检查主机名
	host := parsedURL.Hostname()
	if host == "" {
		return &URLValidationError{Message: "URL 缺少主机名"}
	}

	// 检查是否为私有 IP
	if isPrivateHost(host) {
		return &URLValidationError{Message: "不允许访问内网地址或私有 IP"}
	}

	// 检查端口
	port := parsedURL.Port()
	if port != "" && !isAllowedPort(port) {
		return &URLValidationError{Message: "不允许使用该端口，仅允许 80, 443, 8080, 8443"}
	}

	return nil
}

// isPrivateHost 检查是否为私有主机
func isPrivateHost(host string) bool {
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

// isAllowedPort 检查端口是否允许
func isAllowedPort(port string) bool {
	allowedPorts := map[string]bool{
		"80":   true,
		"443":  true,
		"8080": true,
		"8443": true,
	}
	return allowedPorts[port]
}

// URLValidationError URL 验证错误
type URLValidationError struct {
	Message string
}

func (e *URLValidationError) Error() string {
	return e.Message
}
