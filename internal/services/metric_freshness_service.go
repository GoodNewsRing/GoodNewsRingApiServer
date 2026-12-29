package services

import "time"

// MetricStaleThreshold 是「这个数字还能不能当现值看」的分界线。
//
// 24 小时是三个界面（大屏/首页/分享页）与体检共同的判定口径：超过一天没有新数据，
// 屏上的数字就不再是现在的。体检曾经用的是 7 天，理由是「日报这类按天上报的指标
// 会被天天判成陈旧」——但演示库里真实发生过的是反过来的情况：指标已经断了两天，
// 大屏仍在用旧值冒充现值，而体检一声不响。按天上报的指标在「昨天没上报」时本来
// 就该被提一句（见 staleReasonSilentGap），7 天档只覆盖了「彻底废掉」，漏掉了
// 「还不响但已经开始漏数」这一段。
const MetricStaleThreshold = 24 * time.Hour

// MetricFreshness 是某个指标最后一条上报相对于「现在」的时效描述。
//
// 只描述事实（最后一次是什么时候、距今多久、是否超过阈值），不做文案：
// 句子由前端按 level/last_report_at 本地化，后端不产中文。
type MetricFreshness struct {
	// LastReportAt 是最后一次上报的时间；从未上报时为空。
	LastReportAt *time.Time `json:"last_report_at"`
	// AgeHours 是距最后一次上报的小时数（保留一位小数）；从未上报时为空，
	// 而不是 0——0 小时前会被读成「刚刚上报过」。
	AgeHours *float64 `json:"age_hours"`
	// Stale 表示已超过 MetricStaleThreshold。从未上报也算 stale：
	// 一个从没出现过数字的指标，屏上显示的任何值都不是现状。
	Stale bool `json:"stale"`
	// NeverReported 区分「从没上报过」与「上报过但断了」：
	// 前者要引导去接入，后者要引导去查数据源，修复路径完全不同。
	NeverReported bool `json:"never_reported"`
	// Level 是给前端选样式的机器码：fresh / stale / never。
	Level string `json:"level"`
}

const (
	FreshnessLevelFresh = "fresh"
	FreshnessLevelStale = "stale"
	FreshnessLevelNever = "never"
)

// ComputeFreshness 根据最后一次上报时间算出时效描述。
//
// now 作为参数而不是内部取 time.Now()：测试要能固定「现在」，且同一响应里
// 每个指标都该用同一个 now，否则一次请求里会出现两个基准时刻。
func ComputeFreshness(lastReportAt *time.Time, now time.Time) MetricFreshness {
	if lastReportAt == nil || lastReportAt.IsZero() {
		return MetricFreshness{
			Stale:         true,
			NeverReported: true,
			Level:         FreshnessLevelNever,
		}
	}
	at := *lastReportAt
	age := now.Sub(at)
	hours := float64(age) / float64(time.Hour)
	// 上报时间晚于 now（时钟偏差或测试写入未来时间）时按 0 处理，
	// 不要产出「-2 小时前」这种读不懂的数字。
	if hours < 0 {
		hours = 0
	}
	hours = roundTo(hours, 1)

	stale := age >= MetricStaleThreshold
	level := FreshnessLevelFresh
	// Stale 是给「只看布尔」的调用方（前端角标、分享页）用的体量很小的契约：
	// 它必须与 level 同义，level=stale 时一定 stale，不能出现「level 说陈旧、
	// stale 说新鲜」两份互相矛盾的答复。
	if stale {
		level = FreshnessLevelStale
	}
	return MetricFreshness{
		LastReportAt: &at,
		AgeHours:     &hours,
		Stale:        level == FreshnessLevelStale,
		Level:        level,
	}
}

// roundTo 保留 digits 位小数。
func roundTo(v float64, digits int) float64 {
	p := 1.0
	for i := 0; i < digits; i++ {
		p *= 10
	}
	return float64(int64(v*p+0.5)) / p
}

// WorstFreshness 汇总一组指标：只要有一个陈旧，整块区域就该提示；
// 返回陈旧数量与最老的那条，让提示能说「8 个指标里 6 个已经 5 天没更新」。
type FreshnessSummary struct {
	Total      int              `json:"total"`
	StaleCount int              `json:"stale_count"`
	NeverCount int              `json:"never_count"`
	OldestAge  *float64         `json:"oldest_age_hours"`
	Worst      *MetricFreshness `json:"worst"`
}

// 断流原因：同一个「没有新数据」在三种情况下要告诉用户三件事。
//
// 为什么必须区分：修法完全不同——
//   - never_reported：仪表从来没接上，要去配接入（Push 地址 / 拉取地址）；
//   - pull_failing：配了自动拉取，但平台上一次成功拉取已经过了几个周期，
//     或者配的是 Push 却从没收到过——问题在数据源那一侧（凭证、接口、网站）；
//   - silent_gap：曾经有数，最近静默了——可能只是服务没人用，也可能上报断了，
//     要说「看看数据源」而不是「去配接入」，否则用户会以为配置丢了。
//
// 一句话把三种原因说成同一句「断了」= 用户按提示修一次仍然没数，然后不再相信提示。
const (
	StaleReasonNeverReported = "never_reported"
	StaleReasonPullFailing   = "pull_failing"
	StaleReasonSilentGap     = "silent_gap"
)

// pullIntervalFallback 是拉取间隔读不出来时的假定值（与 HttpPullService 默认一致）。
const pullIntervalFallback = 5 * time.Minute

// MetricSourceHealth 是对「这个指标的数据源头是否还活着」的事实描述。
//
// 它只描述事实、不做 IO：health_check 负责从库里取事实（最后一次上报、
// 最后一次成功拉取、自动拉取配置），这里只做判定，因此可以穷举测试。
type MetricSourceHealth struct {
	Now              time.Time     // 判定基准时刻（与库里时间同一时钟）
	AutoPulled       bool          // 指标配置了自动拉取（mode=pull）
	PullInterval     time.Duration // 配置的自动拉取间隔；0 表示按默认 5 分钟
	LastPullAt       *time.Time    // 最后一次「成功」拉取（拉取失败不写这个时间）
	PushWithoutInput bool          // 配的是 Push 模式，但系统从未收到过上报
}

// JudgeStaleReason 给出体检里 stale_metric 的原因。
//
// never_reported 与 pull_failing 的边界：前者是「从来没接上」（用户还没配接入），
// 后者是「接了但源头一直没送来数据」（配置了自动拉取却从没成功过、或配了 Push
// 却从没收到过上报）。这两类对用户的下一步动作不同：一个去配地址，一个去查
// 凭证/接口/网站。混成一句「可能是拉取或上报断了」，第一次没修好用户就不再信它。
func JudgeStaleReason(f MetricFreshness, src MetricSourceHealth) string {
	now := src.Now
	if now.IsZero() {
		now = time.Now()
	}
	if f.NeverReported {
		if src.AutoPulled || src.PushWithoutInput {
			return StaleReasonPullFailing
		}
		return StaleReasonNeverReported
	}
	if !src.AutoPulled {
		// 只有「有数据但最近没有」这一种，才可能是服务本身没有变化。
		return StaleReasonSilentGap
	}
	// 配了自动拉取却没成功过：不是没有变化，是每次都没拉到。
	if src.LastPullAt == nil {
		return StaleReasonPullFailing
	}
	interval := src.PullInterval
	if interval <= 0 {
		interval = pullIntervalFallback
	}
	// 超过两个周期没有一次成功拉取，就不再是「刚好这一轮还没跑」，而是连续失败。
	// 用 LastPullAt 而不是上报时间：上报时间只能说明「有没有数」，拉取时间才说明
	// 「拉取任务本身是否还在工作」。
	if now.Sub(*src.LastPullAt) > 2*interval {
		return StaleReasonPullFailing
	}
	return StaleReasonSilentGap
}

// SummarizeFreshness 汇总一组时效描述（顺序无关）。
func SummarizeFreshness(items []MetricFreshness) FreshnessSummary {
	out := FreshnessSummary{Total: len(items)}
	for i := range items {
		it := items[i]
		if it.NeverReported {
			out.NeverCount++
		}
		if !it.Stale {
			continue
		}
		out.StaleCount++
		if out.OldestAge == nil || (it.AgeHours != nil && *it.AgeHours > *out.OldestAge) {
			if it.AgeHours != nil {
				age := *it.AgeHours
				out.OldestAge = &age
			}
			cp := it
			out.Worst = &cp
		}
	}
	return out
}
