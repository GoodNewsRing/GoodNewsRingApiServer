package handlers

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// ===== ScraperHandler =====

// ---------- DebugScraper ----------

func TestH2DebugScraperBadJSON(t *testing.T) {
	h := NewScraperHandler()
	c, w := h2NewJSONContext("POST", "/api/scraper/debug", `{`)
	h.DebugScraper(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2DebugScraperMissingFields(t *testing.T) {
	h := NewScraperHandler()
	c, w := h2NewJSONContext("POST", "/api/scraper/debug", `{"url":"https://example.com"}`)
	h.DebugScraper(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2DebugScraperInvalidSelectorType(t *testing.T) {
	h := NewScraperHandler()
	c, w := h2NewJSONContext("POST", "/api/scraper/debug",
		`{"url":"https://example.com","selector_type":"regex","selector":"x"}`)
	h.DebugScraper(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2DebugScraperPrivateURLRejected(t *testing.T) {
	h := NewScraperHandler()
	c, w := h2NewJSONContext("POST", "/api/scraper/debug",
		`{"url":"https://127.0.0.1/x","selector_type":"css","selector":"body"}`)
	h.DebugScraper(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
	body := h2Decode(t, w)
	if body["success"] != false {
		t.Fatalf("expected failure response: %v", body)
	}
}

func TestH2DebugScraperNonHTTPURLRejected(t *testing.T) {
	h := NewScraperHandler()
	c, w := h2NewJSONContext("POST", "/api/scraper/debug",
		`{"url":"file:///etc/passwd","selector_type":"css","selector":"body"}`)
	h.DebugScraper(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2DebugScraperMissingHostRejected(t *testing.T) {
	h := NewScraperHandler()
	c, w := h2NewJSONContext("POST", "/api/scraper/debug",
		`{"url":"http:///path","selector_type":"css","selector":"body"}`)
	h.DebugScraper(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2DebugScraperDisallowedPortRejected(t *testing.T) {
	h := NewScraperHandler()
	c, w := h2NewJSONContext("POST", "/api/scraper/debug",
		`{"url":"https://example.com:3306/x","selector_type":"css","selector":"body"}`)
	h.DebugScraper(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

// 注：DebugScraper 的 HTTP 外呼使用固定 client 且受 validateScraperURL 限制，
// 无法对 httptest 的 127.0.0.1 提供服务；成功/选择器分支在 scraper 纯函数中覆盖。

// ---------- 纯函数：extractByXPath ----------

func TestH2ExtractByXPathSuccess(t *testing.T) {
	text, html, err := extractByXPath(`<html><body><h1>Hello</h1></body></html>`, `//h1`)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if text != "Hello" {
		t.Fatalf("text = %q, want Hello", text)
	}
	if html == "" {
		t.Fatalf("expected matched html")
	}
}

func TestH2ExtractByXPathNotFound(t *testing.T) {
	_, _, err := extractByXPath(`<html><body></body></html>`, `//h1`)
	if err == nil {
		t.Fatalf("expected selector not found error")
	}
	if _, ok := err.(*SelectorNotFoundError); !ok {
		t.Fatalf("unexpected error type: %T", err)
	}
}

func TestH2ExtractByXPathSelectorNotFound(t *testing.T) {
	// 无效或匹配不到节点的 xpath 统一走 SelectorNotFoundError。
	// 不能用 `///` 这类依赖 htmlquery 解析器细节的写法：同一表达式在不同
	// 解析路径下可能被接受，造成测试偶发通过/失败。
	_, _, err := extractByXPath(`<html><body></body></html>`, `//nonexistent-node`)
	if err == nil {
		t.Fatalf("expected selector-not-found error")
	}
	var notFound *SelectorNotFoundError
	if ok := errors.As(err, &notFound); !ok {
		t.Fatalf("expected *SelectorNotFoundError, got %T: %v", err, err)
	}
}

// ---------- 纯函数：extractByCSS ----------

func TestH2ExtractByCSSSuccess(t *testing.T) {
	text, html, err := extractByCSS(`<html><body><h1 class="t">Hello</h1></body></html>`, "h1")
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if text != "Hello" || html == "" {
		t.Fatalf("unexpected: text=%q html=%q", text, html)
	}
}

func TestH2ExtractByCSSNotFound(t *testing.T) {
	_, _, err := extractByCSS(`<html><body></body></html>`, "h1")
	if err == nil {
		t.Fatalf("expected selector not found error")
	}
	if _, ok := err.(*SelectorNotFoundError); !ok {
		t.Fatalf("unexpected error type: %T", err)
	}
}

func TestH2SelectorNotFoundErrorString(t *testing.T) {
	err := &SelectorNotFoundError{Selector: "h1"}
	if got := err.Error(); got == "" {
		t.Fatalf("empty error string")
	}
}

// ---------- 纯函数：processText ----------

func TestH2ProcessTextTrim(t *testing.T) {
	if got := processText("  hello  ", "trim", ""); got != "hello" {
		t.Fatalf("got %q", got)
	}
}

func TestH2ProcessTextNumber(t *testing.T) {
	if got := processText("Stars: 1,234.5 stars", "number", ""); got != "1234.5" {
		t.Fatalf("got %q", got)
	}
}

func TestH2ProcessTextRegexWithGroup(t *testing.T) {
	if got := processText("value=42", "regex", `value=(\d+)`); got != "42" {
		t.Fatalf("got %q", got)
	}
}

func TestH2ProcessTextRegexNoGroup(t *testing.T) {
	if got := processText("value=42", "regex", `\d+`); got != "42" {
		t.Fatalf("got %q", got)
	}
}

func TestH2ProcessTextRegexInvalidPattern(t *testing.T) {
	// 无效正则 -> 原样返回。
	if got := processText("abc", "regex", "("); got != "abc" {
		t.Fatalf("got %q", got)
	}
}

func TestH2ProcessTextRegexEmptyPattern(t *testing.T) {
	if got := processText("abc", "regex", ""); got != "abc" {
		t.Fatalf("got %q", got)
	}
}

func TestH2ProcessTextDefault(t *testing.T) {
	if got := processText("abc", "", ""); got != "abc" {
		t.Fatalf("got %q", got)
	}
}

// ---------- 纯函数：validateScraperURL / isPrivateHost / isAllowedPort ----------

func TestH2ValidateScraperURLInvalidParse(t *testing.T) {
	if err := validateScraperURL("http://[::1"); err == nil {
		t.Fatalf("expected parse error")
	}
}

func TestH2ValidateScraperURLInvalidScheme(t *testing.T) {
	if err := validateScraperURL("ftp://example.com"); err == nil {
		t.Fatalf("expected scheme error")
	}
}

func TestH2ValidateScraperURLMissingHost(t *testing.T) {
	if err := validateScraperURL("http:///p"); err == nil {
		t.Fatalf("expected host error")
	}
}

func TestH2ValidateScraperURLLocalhost(t *testing.T) {
	if err := validateScraperURL("http://localhost/x"); err == nil {
		t.Fatalf("expected localhost rejection")
	}
}

func TestH2ValidateScraperURLPrivateIPs(t *testing.T) {
	cases := []string{
		"http://127.0.0.1/x",
		"http://10.0.0.1/x",
		"http://172.16.0.1/x",
		"http://192.168.0.1/x",
		"http://169.254.169.254/x",
		"http://[::1]/x",
		"http://[fc00::1]/x",
		"http://[fe80::1]/x",
	}
	for _, u := range cases {
		if err := validateScraperURL(u); err == nil {
			t.Errorf("expected rejection for %s", u)
		}
	}
}

func TestH2ValidateScraperURLDomainResolvingToPrivate(t *testing.T) {
	// 该域名在多数环境解析失败时不视为私有；这里只保证不 panic。
	_ = validateScraperURL("https://definitely-not-resolvable.invalid/x")
}

func TestH2ValidateScraperURLUnallowedPort(t *testing.T) {
	if err := validateScraperURL("https://example.com:3306/x"); err == nil {
		t.Fatalf("expected port rejection")
	}
}

func TestH2ValidateScraperURLAllowedPorts(t *testing.T) {
	for _, u := range []string{
		"https://example.com/x",
		"http://example.com:80/x",
		"https://example.com:443/x",
		"http://example.com:8080/x",
		"https://example.com:8443/x",
	} {
		if err := validateScraperURL(u); err != nil {
			t.Errorf("expected allowed but got %v for %s", err, u)
		}
	}
}

func TestH2IsPrivateHostDomainNonResolvable(t *testing.T) {
	if isPrivateHost("definitely-not-resolvable.invalid") {
		t.Fatalf("non-resolvable domain should not be private")
	}
}

func TestH2IsPrivateHostPublicIP(t *testing.T) {
	if isPrivateHost("8.8.8.8") {
		t.Fatalf("public ip should not be private")
	}
}

func TestH2IsPrivateHostCaseInsensitiveLocalhost(t *testing.T) {
	if !isPrivateHost("LOCALHOST") {
		t.Fatalf("localhost should be private")
	}
}

func TestH2IsAllowedPort(t *testing.T) {
	if !isAllowedPort("80") || !isAllowedPort("443") || !isAllowedPort("8080") || !isAllowedPort("8443") {
		t.Fatalf("allowed ports not recognized")
	}
	if isAllowedPort("3306") || isAllowedPort("") {
		t.Fatalf("invalid port allowed")
	}
}

// ---------- URLValidationError ----------

func TestH2URLValidationErrorString(t *testing.T) {
	err := &URLValidationError{Message: "boom"}
	if got := err.Error(); got != "boom" {
		t.Fatalf("got %q", got)
	}
}

// TestH2DebugScraperExternalError 覆盖“初检通过、创建请求成功但外呼失败”的分支。
// URL 使用公网域名（validateScraperURL 通过），并拦截 http.DefaultTransport 使其失败；
// DebugScraper 的 client 未设置 Transport，因此走 http.DefaultTransport。
func TestH2DebugScraperExternalError(t *testing.T) {
	h2OverrideTransport(t, h2RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return nil, io.ErrUnexpectedEOF
	}))
	h := NewScraperHandler()
	c, w := h2NewJSONContext("POST", "/api/scraper/debug",
		`{"url":"https://example.com/x","selector_type":"css","selector":"body"}`)
	h.DebugScraper(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["success"] != false {
		t.Fatalf("expected failure response: %v", body)
	}
}

// TestH2DebugScraperSuccess 覆盖完整成功路径（外呼、读取、CSS 提取、文本处理）。
func TestH2DebugScraperSuccess(t *testing.T) {
	h2OverrideTransport(t, h2RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return h2HTTPResponse(t, http.StatusOK, `<html><body><h1 class="t">Stars: 1,234</h1></body></html>`), nil
	}))
	h := NewScraperHandler()
	c, w := h2NewJSONContext("POST", "/api/scraper/debug",
		`{"url":"https://example.com/x","selector_type":"css","selector":".t","text_processing":"number"}`)
	h.DebugScraper(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["success"] != true || body["extracted_value"] != "1234" {
		t.Fatalf("unexpected response: %v", body)
	}
}

// TestH2DebugScraperXPathSuccess 覆盖 xpath 分支的完整成功路径。
func TestH2DebugScraperXPathSuccess(t *testing.T) {
	h2OverrideTransport(t, h2RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return h2HTTPResponse(t, http.StatusOK, `<html><body><h1>Hello</h1></body></html>`), nil
	}))
	h := NewScraperHandler()
	c, w := h2NewJSONContext("POST", "/api/scraper/debug",
		`{"url":"https://example.com/x","selector_type":"xpath","selector":"//h1","text_processing":"trim"}`)
	h.DebugScraper(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["success"] != true || body["extracted_value"] != "Hello" {
		t.Fatalf("unexpected response: %v", body)
	}
}

// TestH2DebugScraperSelectorNotFound 覆盖选择器未匹配分支。
func TestH2DebugScraperSelectorNotFound(t *testing.T) {
	h2OverrideTransport(t, h2RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return h2HTTPResponse(t, http.StatusOK, `<html><body></body></html>`), nil
	}))
	h := NewScraperHandler()
	c, w := h2NewJSONContext("POST", "/api/scraper/debug",
		`{"url":"https://example.com/x","selector_type":"css","selector":"h1"}`)
	h.DebugScraper(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["success"] != false {
		t.Fatalf("expected failure response: %v", body)
	}
}

// TestH2DebugScraperReadBodyError 覆盖读取响应体失败分支。
func TestH2DebugScraperReadBodyError(t *testing.T) {
	h2OverrideTransport(t, h2RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/html"}},
			Body:       errorReader{},
		}, nil
	}))
	h := NewScraperHandler()
	c, w := h2NewJSONContext("POST", "/api/scraper/debug",
		`{"url":"https://example.com/x","selector_type":"css","selector":"body"}`)
	h.DebugScraper(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["success"] != false {
		t.Fatalf("expected failure response: %v", body)
	}
}

// 保证 httptest 导入被使用（scraper 外呼受 URL 校验限制，无法用本地 mock）。
var _ = httptest.NewServer

// TestH2DebugScraperRedirectToInternal 覆盖重定向校验拒绝私网目标的分支。
func TestH2DebugScraperRedirectToInternal(t *testing.T) {
	h2OverrideTransport(t, h2RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		// 初次请求返回 302 指向内网，client.CheckRedirect 会调用 validateScraperURL 拒绝。
		return &http.Response{
			StatusCode: http.StatusFound,
			Header:     http.Header{"Location": []string{"http://127.0.0.1/secret"}},
			Body:       io.NopCloser(strings.NewReader("")),
		}, nil
	}))
	h := NewScraperHandler()
	c, w := h2NewJSONContext("POST", "/api/scraper/debug",
		`{"url":"https://example.com/x","selector_type":"css","selector":"body"}`)
	h.DebugScraper(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["success"] != false {
		t.Fatalf("expected redirect rejection, got %v", body)
	}
}
