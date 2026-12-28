package services

import (
	"fmt"
	"net/url"
	"strings"
)

// 分享页的服务端 HTML：给「只看到一个链接的人」看的那一版。
//
// 为什么要有这一层：产品的前端是纯 SPA，`/share/:id` 在任何抓取器眼里都是一个空
// `<div id="root">`——微信/Slack/X 抓不到标题、描述和配图，分享出去只是一条无人点击
// 的链接。这里渲染的是一张「看得懂、点得进去」的卡片：标题是产品名，描述是快照那句
// 结论（与前端同一套口径，见 ShareHeadline），配图是 badge SVG，底部有署名与回流入口。
//
// 几条硬约束（资金类项目红线 + 分享页本身的性质）：
//   - 零外部请求：没有 CDN、没有外链字体、没有脚本。被墙或内网环境下也要能打开。
//   - 所有外部输入转义：产品名/描述来自用户，直接拼进 HTML 就是 XSS。
//   - 只读、无凭据：页面内容全部来自 ShareSnapshot，不读 token、不带成员信息。

// SharePageData 是渲染分享页 HTML 所需的全部数据。
type SharePageData struct {
	// ProductID 是 0 时表示产品不存在，渲染 fallback 页（仍然是 HTML，仍然有 og）。
	ProductID   uint
	ProductName string
	Snapshot    *ShareSnapshot
	// CanonicalURL 是分享页自己的地址（可空：没配基址时省掉 canonical 与 og:url）。
	CanonicalURL string
	// ImageURL 是 badge SVG 的绝对地址（可空：没有基址时用纯色底，不发外链）。
	ImageURL string
	// EntryURL 是「自己也做一块」的落点（/quickstart），可空。
	EntryURL string
	// FrontendURL 是「打开完整分享页」的落点，可空。
	FrontendURL string
}

// sharePageHTML 渲染整页。返回的字符串可以直接写给客户端。
func sharePageHTML(d SharePageData) string {
	zh, en := ShareHeadline(d.Snapshot)

	var title, description string
	if d.ProductID == 0 {
		title = "这个分享页不存在"
		description = "链接可能已失效，或产品已被删除。"
	} else {
		title = d.ProductName
		description = zh
	}
	ogTitle := title + " · 捷音坊"
	if d.ProductID == 0 {
		ogTitle = title
	}

	b := &strings.Builder{}
	b.WriteString("<!doctype html>\n<html lang=\"zh-CN\">\n<head>\n")
	b.WriteString("<meta charset=\"utf-8\">\n")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	fmt.Fprintf(b, "<title>%s</title>\n", esc(ogTitle))
	fmt.Fprintf(b, "<meta name=\"description\" content=\"%s\">\n", esc(description))

	// Open Graph：微信/Slack/Telegram 走这一套
	fmt.Fprintf(b, "<meta property=\"og:type\" content=\"website\">\n")
	fmt.Fprintf(b, "<meta property=\"og:site_name\" content=\"捷音坊\">\n")
	fmt.Fprintf(b, "<meta property=\"og:title\" content=\"%s\">\n", esc(ogTitle))
	fmt.Fprintf(b, "<meta property=\"og:description\" content=\"%s\">\n", esc(description))
	if d.CanonicalURL != "" {
		fmt.Fprintf(b, "<meta property=\"og:url\" content=\"%s\">\n", esc(d.CanonicalURL))
		fmt.Fprintf(b, "<link rel=\"canonical\" href=\"%s\">\n", esc(d.CanonicalURL))
	}
	if d.ImageURL != "" {
		fmt.Fprintf(b, "<meta property=\"og:image\" content=\"%s\">\n", esc(d.ImageURL))
		fmt.Fprintf(b, "<meta property=\"og:image:type\" content=\"image/svg+xml\">\n")
	}

	// Twitter / X：卡片类型必须显式声明，否则不渲染预览图
	fmt.Fprintf(b, "<meta name=\"twitter:card\" content=\"%s\">\n", pickCard(d.ImageURL != ""))
	fmt.Fprintf(b, "<meta name=\"twitter:title\" content=\"%s\">\n", esc(ogTitle))
	fmt.Fprintf(b, "<meta name=\"twitter:description\" content=\"%s\">\n", esc(en))
	if d.ImageURL != "" {
		fmt.Fprintf(b, "<meta name=\"twitter:image\" content=\"%s\">\n", esc(d.ImageURL))
	}

	b.WriteString(`<style>
:root { color-scheme: light dark; --bg:#f7f8fa; --fg:#1f2430; --muted:#6b7280; --line:#e5e7eb; --card:#ffffff; --accent:#2f7d32; }
@media (prefers-color-scheme: dark) {
  :root { --bg:#12151c; --fg:#e8eaed; --muted:#9aa4b2; --line:#2a2f3a; --card:#1a1f27; }
}
* { box-sizing: border-box; }
body { margin:0; padding:32px 16px 48px; background:var(--bg); color:var(--fg);
  font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Helvetica,Arial,sans-serif; line-height:1.6; }
main { max-width:720px; margin:0 auto; }
h1 { font-size:26px; margin:0 0 8px; }
.lede { color:var(--muted); margin:0 0 20px; }
.grid { display:grid; gap:12px; grid-template-columns:repeat(auto-fill,minmax(200px,1fr)); }
.card { background:var(--card); border:1px solid var(--line); border-radius:10px; padding:16px; }
.card h2 { font-size:14px; font-weight:600; margin:0 0 6px; }
.value { font-size:24px; font-weight:700; }
.delta { color:var(--muted); font-size:13px; }
footer { max-width:720px; margin:28px auto 0; padding-top:16px; border-top:1px solid var(--line);
  color:var(--muted); font-size:13px; display:flex; gap:12px; flex-wrap:wrap; align-items:center; }
footer a { color:var(--accent); font-weight:600; text-decoration:none; }
img.badge { height:24px; vertical-align:middle; }
</style>
</head>
<body>
<main>
`)
	if d.ProductID == 0 {
		b.WriteString("<h1>这个分享页不存在</h1>\n<p class=\"lede\">链接可能已失效，或产品已被删除。</p>\n")
	} else {
		fmt.Fprintf(b, "<h1>%s</h1>\n", esc(d.ProductName))
		fmt.Fprintf(b, "<p class=\"lede\">%s</p>\n", esc(zh))
		if d.Snapshot != nil && len(d.Snapshot.Metrics) > 0 {
			b.WriteString("<div class=\"grid\">\n")
			for _, m := range d.Snapshot.Metrics {
				b.WriteString("<div class=\"card\"><h2>" + esc(m.Name) + "</h2><div class=\"value\">" +
					esc(FormatShareNumber(m.Value, m.Unit)) + "</div>")
				if m.WeekCompare != nil && m.WeekCompare.HasBaseline && m.WeekCompare.Percent != nil {
					b.WriteString("<div class=\"delta\">上周同期 " +
						esc(FormatShareNumber(*m.WeekCompare.Percent, "&#37;")) + "</div>")
				}
				b.WriteString("</div>\n")
			}
			b.WriteString("</div>\n")
		}
	}

	b.WriteString("</main>\n<footer>\n")
	if d.ProductID != 0 {
		b.WriteString("<span>这个分享页由 捷音坊 生成</span>\n")
	}
	if d.ImageURL != "" {
		fmt.Fprintf(b, "<span><img class=\"badge\" src=\"%s\" alt=\"%s\"></span>\n",
			esc(d.ImageURL), esc(d.ProductName))
	}
	if d.FrontendURL != "" && d.ProductID != 0 {
		fmt.Fprintf(b, "<a href=\"%s\">打开完整分享页</a>\n", esc(d.FrontendURL))
	}
	if d.EntryURL != "" {
		fmt.Fprintf(b, "<a href=\"%s\">免费做一块自己的增长大屏</a>\n", esc(d.EntryURL))
	}
	b.WriteString("</footer>\n</body>\n</html>\n")
	return b.String()
}

func pickCard(hasImage bool) string {
	if hasImage {
		return "summary_large_image"
	}
	return "summary"
}

// esc 转义 HTML 文本与属性值。产品名/描述/指标名都是用户输入。
func esc(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&#39;",
	)
	return r.Replace(s)
}

// absoluteURL 把可能相对的地址补成绝对地址；空串返回空串（宁可不发，也不发错的）。
func absoluteURL(base, path string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return ""
	}
	return base + path
}

// shareFrontendURL 返回前端完整分享页地址（无前端基址时为空串）。
func shareFrontendURL(productID uint) string {
	return ShareURL(frontendBaseURL(), productID)
}

// shareEntryURL 返回「自己也做一块」的落点（无前端基址时为空串）。
func shareEntryURL() string {
	base := frontendBaseURL()
	if base == "" {
		return ""
	}
	return base + "/quickstart"
}

// shareBadgeAbsURL 返回 badge SVG 的绝对地址：优先 PUBLIC_BASE_URL（与 badgeAPIBase 同一口径），
// 回退前端基址。分享卡片上的配图必须是绝对地址，相对路径在别人的时间线里解析不了。
func shareBadgeAbsURL(productID uint) string {
	base := badgeAPIBase()
	if base == "" {
		base = frontendBaseURL()
	}
	if base == "" {
		return ""
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme == "" {
		return ""
	}
	return absoluteURL(base, fmt.Sprintf("/api/products/%d/share/badge.svg", productID))
}

// RenderSharePage 是对外唯一入口：handler 不应自己拼 HTML。
func RenderSharePage(d SharePageData) string {
	return sharePageHTML(d)
}

// SharePageCanonicalURL / SharePageBadgeURL / SharePageEntryURL / SharePageFrontendURL
// 是分享页在各处引用自身地址时用的四个helper（都可返回空串，调用方据此省略标签）。
func SharePageCanonicalURL(productID uint) string { return shareFrontendURL(productID) }
func SharePageBadgeURL(productID uint) string     { return shareBadgeAbsURL(productID) }
func SharePageEntryURL() string                   { return shareEntryURL() }
func SharePageFrontendURL(productID uint) string  { return shareFrontendURL(productID) }
