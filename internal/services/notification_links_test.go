package services

import (
	"strings"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 通知内容必须把人带到现场：模板支持 ${dashboard_url}/${product_url}，
// 渲染后不再残留变量；未配置前端地址时不留「大屏: 」残句。
func TestTemplateVariablesIncludeLinks(t *testing.T) {
	r := NewTemplateRenderer()

	// ValidateTemplate 要接受新变量，否则用户在界面上配好模板会被写入口拒绝。
	if err := r.ValidateTemplate("看大屏：${dashboard_url}"); err != nil {
		t.Fatalf("dashboard_url should be a supported variable: %v", err)
	}
	if err := r.ValidateTemplate("产品页：${product_url}"); err != nil {
		t.Fatalf("product_url should be a supported variable: %v", err)
	}

	vars := r.CreateVariables("Demo", "Stars", 100, 150, "个")
	vars.DashboardURL = "https://x.test/products/7/dashboard"
	vars.ProductURL = "https://x.test/products/7"

	out, err := r.RenderTemplate("${metric_name} +${change_value} → ${dashboard_url}", vars)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if !strings.Contains(out, "https://x.test/products/7/dashboard") {
		t.Fatalf("dashboard url not rendered: %q", out)
	}
	if strings.Contains(out, "${") {
		t.Fatalf("leftover variable: %q", out)
	}
}

// 默认内容模板带大屏链接行。
func TestDefaultContentTemplateHasDashboardLink(t *testing.T) {
	if !strings.Contains(NewTemplateRenderer().GetDefaultContentTemplate(), "${dashboard_url}") {
		t.Fatal("default content template should include ${dashboard_url}")
	}
}

// 缺前端地址时，dropEmptyLinkLines 清掉空的链接行，其它行原样保留。
func TestDropEmptyLinkLines(t *testing.T) {
	content := "**产品**: Demo\n**大屏**: \n**链接**: -\n**指标**: Stars"
	out := dropEmptyLinkLines(content)
	want := "**产品**: Demo\n**指标**: Stars"
	if out != want {
		t.Fatalf("want %q, got %q", want, out)
	}

	// 有值的链接行不能被误删。
	kept := "**大屏**: https://x/products/1/dashboard"
	if got := dropEmptyLinkLines(kept); got != kept {
		t.Fatalf("non-empty link line should be kept, got %q", got)
	}

	// 用户模板里其它「冒号后为空」的行不应被删（不是链接类标题）。
	other := "备注:\n指标: Stars"
	if got := dropEmptyLinkLines(other); got != other {
		t.Fatalf("unrelated empty line should be kept, got %q", got)
	}
}

// 求值器渲染真实通知时带上产品大屏链接（前端基址由 FRONTEND_URL 提供）。
func TestRenderNotificationContentIncludesDashboardURL(t *testing.T) {
	t.Setenv("FRONTEND_URL", "https://gnr.test")

	e := NewNotificationEvaluatorWithDB(svc2SetupDB(t))
	product := models.Product{ID: 42, Name: "Demo"}
	metric := models.Metric{ID: 9, Name: "Stars", Unit: "个"}
	n := models.ProductNotification{}

	title, content := e.renderNotificationContent(n, product, metric, 100, 150)
	if title == "" || content == "" {
		t.Fatal("title/content should not be empty")
	}
	if !strings.Contains(content, "https://gnr.test/products/42/dashboard") {
		t.Fatalf("content should carry dashboard url, got %q", content)
	}
}

// WebHook 渠道的 4xx 错误文案是「状态码 400」（不带冒号），必须与 HTTP 渠道的
// 「状态码: 400」判成同一结论：4xx 不可重试、5xx/429 可重试。
func TestIsRetryableErrorHandlesWebhookStatusCodes(t *testing.T) {
	cases := []struct {
		err  string
		want bool
	}{
		{"WebHook 返回错误状态码 400: bad", false},
		{"WebHook 返回错误状态码 401: unauthorized", false},
		{"WebHook 返回错误状态码 429: slow down", true},
		{"WebHook 返回错误状态码 500: boom", true},
		{"通知发送失败，状态码: 404, 响应: x", false},
		{"通知发送失败，状态码: 429, 响应: x", true},
		{"通知发送失败，状态码: 502, 响应: x", true},
	}
	for _, c := range cases {
		if got := IsRetryableError(errFromString(c.err)); got != c.want {
			t.Errorf("%q: want %v, got %v", c.err, c.want, got)
		}
	}
}
