package services

import (
	"strings"
	"testing"
)

func shHeadlineSnapshot(code string, params map[string]interface{}, metrics ...ShareMetric) *ShareSnapshot {
	return &ShareSnapshot{
		Product: ShareProduct{ID: 7, Name: "星标仓库"},
		Metrics: metrics,
		Summary: ShareSummary{Code: code, Params: params},
	}
}

func TestShareHeadlineFollowsSummaryCode(t *testing.T) {
	zh, en := ShareHeadline(shHeadlineSnapshot(ShareSummaryAllUp, map[string]interface{}{"metrics": 3},
		ShareMetric{Name: "a"}, ShareMetric{Name: "b"}, ShareMetric{Name: "c"}))
	if !strings.Contains(zh, "3 个指标全部在涨") {
		t.Fatalf("all_up 中文口径不对：%q", zh)
	}
	if !strings.Contains(en, "All 3 metric(s) are up") {
		t.Fatalf("all_up 英文口径不对：%q", en)
	}

	zh, _ = ShareHeadline(shHeadlineSnapshot(ShareSummaryMixed, map[string]interface{}{"up": 2, "down": 1},
		ShareMetric{Name: "a"}, ShareMetric{Name: "b"}, ShareMetric{Name: "c"}))
	if !strings.Contains(zh, "3 个指标里 2 个在涨、1 个在降") {
		t.Fatalf("mixed 口径不对：%q", zh)
	}

	zh, _ = ShareHeadline(shHeadlineSnapshot(ShareSummaryNoBaseline, nil,
		ShareMetric{Name: "a"}))
	if !strings.Contains(zh, "过一周再看") {
		t.Fatalf("no_baseline 不该编结论：%q", zh)
	}
}

// 没有结论码时退回「现在是多少」，而不是留空或写「暂无可展示内容」。
func TestShareHeadlineFallsBackToCurrentValue(t *testing.T) {
	zh, en := ShareHeadline(shHeadlineSnapshot("", nil,
		ShareMetric{Name: "星标", Value: 2048, Unit: "个"}))
	if !strings.Contains(zh, "星标 现在是 2,048个") {
		t.Fatalf("fallback 口径不对：%q", zh)
	}
	if !strings.Contains(en, "is now 2,048个") {
		t.Fatalf("fallback 英文缺少数值：%q", en)
	}

	// 完全空快照也不能返回空串（og:description 为空会让抓取器整段丢掉）。
	zh, en = ShareHeadline(shHeadlineSnapshot("", nil))
	if zh == "" || en == "" {
		t.Fatalf("空快照也要有兜底文案，得到 zh=%q en=%q", zh, en)
	}
	if zh, en = ShareHeadline(nil); zh == "" || en == "" {
		t.Fatalf("nil 快照也要有兜底文案")
	}
}

func TestFormatShareNumber(t *testing.T) {
	if got := FormatShareNumber(2048, "个"); got != "2,048个" {
		t.Fatalf("整数要带千分位，得到 %q", got)
	}
	if got := FormatShareNumber(12.5, "%"); got != "12.5%" {
		t.Fatalf("小数不能被四舍五入成整数，得到 %q", got)
	}
	if got := FormatShareNumber(0.333, ""); got != "0.33" {
		t.Fatalf("小数最多两位，得到 %q", got)
	}
}

// HTML 里的用户输入必须转义：产品名里带 < 或 " 就是 XSS。
func TestRenderSharePageEscapesUserInput(t *testing.T) {
	html := RenderSharePage(SharePageData{
		ProductID:   1,
		ProductName: `<script>alert("x")</script>`,
		Snapshot: shHeadlineSnapshot(ShareSummaryAllUp, map[string]interface{}{"metrics": 1},
			ShareMetric{Name: `"><img src=x onerror=1>`, Value: 1, Unit: "个"}),
		CanonicalURL: "https://gnr.example.com/share/1",
		ImageURL:     "https://gnr.example.com/api/products/1/share/badge.svg",
		EntryURL:     "https://gnr.example.com/quickstart",
	})

	for _, bad := range []string{"<script>alert", "<img src=x onerror"} {
		if strings.Contains(html, bad) {
			t.Fatalf("用户输入未转义，出现 %q", bad)
		}
	}
	if !strings.Contains(html, "&lt;script&gt;") {
		t.Fatalf("应转义成实体，实际：%s", html)
	}
}

// 无基址（没配 FRONTEND_URL / PUBLIC_BASE_URL）时不能拼出 http://localhost 这种点不开的地址。
func TestRenderSharePageOmitsLinksWithoutBase(t *testing.T) {
	t.Setenv("FRONTEND_URL", "")
	t.Setenv("PUBLIC_BASE_URL", "")
	html := RenderSharePage(SharePageData{
		ProductID:   1,
		ProductName: "星标仓库",
		Snapshot:    shHeadlineSnapshot(ShareSummaryAllUp, map[string]interface{}{"metrics": 1}, ShareMetric{Name: "a"}),
	})

	for _, bad := range []string{"localhost", "http://127.0.0.1", "http://0.0.0.0"} {
		if strings.Contains(html, bad) {
			t.Fatalf("未配置基址时不应编造地址，出现 %q", bad)
		}
	}
	if strings.Contains(html, `property="og:image"`) {
		t.Fatalf("没有绝对地址时不发 og:image（抓取器会当成坏图）")
	}
	if !strings.Contains(html, "捷音坊") {
		t.Fatalf("兜底页也要有署名")
	}
}
