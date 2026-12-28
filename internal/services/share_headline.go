package services

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// ShareHeadline 生成分享页的一句话结论文案（服务端版）。
//
// 为什么服务端也要这句话：分享链接会被贴到微信、Slack、X 里，那些地方抓的是
// HTML 的 og:description，而不是先跑一遍 React 再截图。前端按 summary.code 本地化
// 是给「打开页面的人」看的；这里给「只看到一个链接的人」看。两处口径必须同一套，
// 否则同一个产品在链接预览里说「在涨」、点进去说「持平」。
//
// 返回 (中文, 英文)：分享页只有一个 HTML 页，不做 Accept-Language 协商，
// 两句都写进 meta（og:description 用中文为主，twitter:description 补英文），
// 保证中文语境里看到的是人话，英文语境里也不至于是拼音。
func ShareHeadline(snap *ShareSnapshot) (zh string, en string) {
	if snap == nil {
		return "捷音坊 · 增长大屏", "GoodNewsRing · growth dashboard"
	}
	metrics := len(snap.Metrics)
	p := snap.Summary.Params
	toInt := func(key string) int {
		if p == nil {
			return 0
		}
		switch v := p[key].(type) {
		case int:
			return v
		case int64:
			return int(v)
		case float64:
			return int(v)
		}
		return 0
	}

	switch snap.Summary.Code {
	case ShareSummaryAllUp:
		return fmt.Sprintf("相比上周同期，%d 个指标全部在涨", metrics),
			fmt.Sprintf("All %d metric(s) are up versus the same time last week", metrics)
	case ShareSummaryAllDown:
		return fmt.Sprintf("相比上周同期，%d 个指标全部在降", metrics),
			fmt.Sprintf("All %d metric(s) are down versus the same time last week", metrics)
	case ShareSummaryMixed:
		up, down := toInt("up"), toInt("down")
		if up == 0 && down == 0 {
			return fmt.Sprintf("相比上周同期，%d 个指标基本持平", metrics),
				fmt.Sprintf("%d metric(s) are roughly flat versus last week", metrics)
		}
		return fmt.Sprintf("相比上周同期，%d 个指标里 %d 个在涨、%d 个在降", metrics, up, down),
			fmt.Sprintf("%d of %d metric(s) are up and %d are down versus last week", up, metrics, down)
	case ShareSummaryNoBaseline:
		return "上周同期还没有数据，暂时说不出「在变好」——过一周再看就有结论了",
			"No data this time last week yet — check back in a week for a trend"
	}

	// 没有结论码时别硬编结论：退回「现在是多少」这一个可观事实。
	if metrics > 0 {
		first := snap.Metrics[0]
		return fmt.Sprintf("%s 现在是 %s", first.Name, FormatShareNumber(first.Value, first.Unit)),
			fmt.Sprintf("%s is now %s", first.Name, FormatShareNumber(first.Value, first.Unit))
	}
	return "捷音坊 · 增长大屏", "GoodNewsRing · growth dashboard"
}

// FormatShareNumber 把数值 + 单位拼成给人看的一小段，例如「2,048」「12.5%」。
// 整数复用 FormatMilestoneNumber 的千分位口径（与通知/日报同一种写法）；
// 小数不能走它——它对小数会四舍五入成整数，把 12.5% 变成「13」。
func FormatShareNumber(value float64, unit string) string {
	formatted := models.FormatMilestoneNumber(value)
	if math.Abs(value-math.Round(value)) > 1e-9 {
		formatted = strconv.FormatFloat(value, 'f', 2, 64)
		formatted = strings.TrimRight(strings.TrimRight(formatted, "0"), ".")
	}
	if unit != "" {
		return formatted + unit
	}
	return formatted
}
