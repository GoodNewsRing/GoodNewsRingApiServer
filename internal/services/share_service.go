package services

// 对外分享快照：给别人看「这个产品现在怎么样」，但不能看到任何账号与密钥。
//
// 为什么需要它：现有的大屏 /dashboard-metrics 是公开的，但它只回答「数值是多少」；
// 老板、投资人或客户想看的是「这几天在涨还是跌、离目标还差多少、今天有没有高光」
// ——这正是产品价值的对外表达。分享页必须免登录、只读、可撤销（删产品即失效），
// 且**绝不携带** webhook_token、成员邮箱、通知配置、API token 这类东西。
//
// 设计取舍：
//   - 白名单式构造结构体，绝不直接 json 序列化 models.Product——
//     models.Product 带 Owner/Members/WebhookToken，任何一个字段的疏忽都是泄露。
//   - 近 7 天变化用「7 天前最后一个报告值 → 最新值」，而不是把 7 天报告全推给前端：
//     分享页要的是一句话结论，不是数据透视。
//   - 今日里程碑复用事件表的 TriggerDetail（Milestone 字段已由触发器写入），
//     没有就留空，不编造。

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// SharePoint 是指标走势上的一个点：某一天的收盘值（当天最后一条上报）。
type SharePoint struct {
	// Date 是本地时区的 yyyy-mm-dd，前端直接当 x 轴标签用，不需要再做时区换算。
	Date  string  `json:"date"`
	Value float64 `json:"value"`
}

// ShareWeekCompare 是「和上周同日比」的结论。
//
// 为什么单独一个字段而不是复用 change_percent_7d：那个字段问的是「7 天前那个
// 最早的报告涨了多少」，是数据窗口口径；外人（老板/客户/投资人）问的是
// 「上周这个时候是多少、现在是多少」——相同的日子才有可比性，周一跟周三比没有意义。
//
// Percent 为 nil 的两种情况必须区分开：
//   - HasBaseline=false：上周同日根本没有上报，**没有基准**，说 0% 是编数据；
//   - HasBaseline=true 但 Percent=nil：上周同日的值是 0，除不了，同样不下结论。
type ShareWeekCompare struct {
	HasBaseline bool     `json:"has_baseline"`
	LastWeek    float64  `json:"last_week"`
	Current     float64  `json:"current"`
	Percent     *float64 `json:"percent"`
}

// ShareSummary 是分享页顶部那句话的机器码 + 参数，句子由前端按 code 本地化。
// 分享页要给「一眼看结论」，逐个指标读完才拼出结论是分享页最常见的失败方式。
type ShareSummary struct {
	Code   string                 `json:"code"`
	Params map[string]interface{} `json:"params,omitempty"`
}

// 分享页顶部结论的机器码。新增时保持一码一句话，前端按 code 查 i18n。
const (
	// ShareSummaryAllUp 全部有基准的指标都比上周同日更高。
	ShareSummaryAllUp = "all_up"
	// ShareSummaryAllDown 全部有基准的指标都比上周同日更低。
	ShareSummaryAllDown = "all_down"
	// ShareSummaryMixed 有升有降。
	ShareSummaryMixed = "mixed"
	// ShareSummaryNoBaseline 一个基准都没有：本周才接入，说不了「在变好」。
	ShareSummaryNoBaseline = "no_baseline"
)

// ShareMetric 分享页上的单个指标卡片。
type ShareMetric struct {
	Name   string  `json:"name"`
	Unit   string  `json:"unit"`
	Value  float64 `json:"value"`
	Change float64 `json:"change"`
	// ChangePercent7d 是相对 7 天前的百分比；无历史数据时为 nil（不是 0），
	// 让前端能区分「7 天没涨」与「没有 7 天前的数据」。
	ChangePercent7d *float64 `json:"change_percent_7d,omitempty"`
	// WeekCompare 是「和上周同日比」：外人一眼要看的是这个，而不是 7 天窗口口径。
	WeekCompare     *ShareWeekCompare `json:"week_compare,omitempty"`
	TargetValue     float64           `json:"target_value,omitempty"`
	ProgressPercent float64           `json:"progress_percent,omitempty"`
	Remaining       float64           `json:"remaining,omitempty"`
	UpdatedAt       *string           `json:"updated_at,omitempty"`
	// Freshness 说明这个数字是不是「现在的」：分享页是给外人看的，
	// 一张写着「3 天前」的卡片比一个没有日期的数字诚实得多。
	Freshness *MetricFreshness `json:"freshness,omitempty"`
	// Points 是近 30 天按天聚合的走势点（按日期升序，最多 30 个）。
	// 分享页的价值在于「在涨还是在跌」，一句话结论之外还得给出一条线。
	// 少于 2 个点时前端不画线——一个点连不成趋势，那是误导。
	Points []SharePoint `json:"points"`
}

// ShareMilestone 今日跨过的里程碑。
type ShareMilestone struct {
	MetricName string  `json:"metric_name"`
	Value      float64 `json:"value"`
	At         string  `json:"at"`
}

// ShareSnapshot 是分享页的完整数据契约。字段只增不减地演进，
// 任何新增字段都必须先问一句「公开给别人看有没有问题」。
type ShareSnapshot struct {
	Product ShareProduct  `json:"product"`
	Metrics []ShareMetric `json:"metrics"`
	// Summary 是整页顶部那句话的机器码：逐个看完所有卡片才得出结论，分享页就白做了。
	// 句子本地化在前端（与首页卡片同一套口径：后端只给 code + params）。
	Summary ShareSummary `json:"summary"`
	// TodayMilestones 今日被判定为里程碑的事件（最多 3 条，避免分享页变成流水账）。
	TodayMilestones []ShareMilestone `json:"today_milestones"`
	GeneratedAt     string           `json:"generated_at"`
}

// ShareProduct 只放公开可展示的产品信息。
type ShareProduct struct {
	ID          uint   `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	GithubRepo  string `json:"github_repo,omitempty"`
	HomepageURL string `json:"homepage_url,omitempty"`
}

// ShareService 生成对外分享快照。
type ShareService struct {
	db *gorm.DB
}

// NewShareService 用全局数据库创建。
func NewShareService() *ShareService {
	return NewShareServiceWithDB(database.DB)
}

// NewShareServiceWithDB 用指定数据库创建（测试用）。
func NewShareServiceWithDB(db *gorm.DB) *ShareService {
	return &ShareService{db: db}
}

// BuildSnapshot 生成产品分享快照。
// 产品不存在返回 gorm.ErrRecordNotFound，由 handler 映射成 404。
func (s *ShareService) BuildSnapshot(productID uint) (*ShareSnapshot, error) {
	db := s.dbOrGlobal()

	var product models.Product
	if err := db.Select("id", "name", "description", "github_repo", "homepage_url").
		First(&product, productID).Error; err != nil {
		return nil, err
	}

	snap := &ShareSnapshot{
		Product: ShareProduct{
			ID:          product.ID,
			Name:        product.Name,
			Description: product.Description,
			GithubRepo:  product.GithubRepo,
			HomepageURL: product.HomepageURL,
		},
		Metrics:         []ShareMetric{},
		TodayMilestones: []ShareMilestone{},
		GeneratedAt:     time.Now().Format(time.RFC3339),
	}

	var metrics []models.Metric
	if err := db.Where("product_id = ? AND enabled = ?", productID, true).
		Order("id ASC").Find(&metrics).Error; err != nil {
		return nil, err
	}

	sevenDaysAgo := time.Now().AddDate(0, 0, -7)
	now := time.Now()
	for _, m := range metrics {
		card := ShareMetric{Name: m.Name, Unit: m.Unit, TargetValue: m.TargetValue}

		var latest models.MetricReport
		if err := db.Where("metric_id = ?", m.ID).
			Order("created_at DESC, id DESC").First(&latest).Error; err == nil {
			card.Value = latest.Value
			card.Change = latest.Change
			ts := latest.CreatedAt.Format(time.RFC3339)
			card.UpdatedAt = &ts
			f := ComputeFreshness(&latest.CreatedAt, now)
			card.Freshness = &f
		} else {
			f := ComputeFreshness(nil, now)
			card.Freshness = &f
		}

		// 7 天前那一侧的基线：7 天窗口内最早的一条报告。
		// 至少要两条报告（基线 + 最新）才算得出 7 天变化；只有一条数据时
		// 「相对 7 天前」无从比较，宁可留空也不要显示一个假的 0%。
		var baseline models.MetricReport
		var windowCount int64
		db.Model(&models.MetricReport{}).
			Where("metric_id = ? AND created_at >= ?", m.ID, sevenDaysAgo).Count(&windowCount)
		if windowCount >= 2 {
			if err := db.Where("metric_id = ? AND created_at >= ?", m.ID, sevenDaysAgo).
				Order("created_at ASC, id ASC").First(&baseline).Error; err == nil {
				// 基线值是窗口第一条的「变化前值」，而不是它当前的值。
				base := baseline.Value - baseline.Change
				if base > 0 {
					pct := (card.Value - base) / base * 100
					card.ChangePercent7d = &pct
				}
			}
		}

		if m.TargetValue > 0 {
			card.ProgressPercent = targetProgress(card.Value, m.TargetValue)
			card.Remaining = m.TargetValue - card.Value
			if card.Remaining < 0 {
				card.Remaining = 0
			}
		}
		card.Points = s.dailyPoints(m.ID, 30)
		card.WeekCompare = s.weekCompare(m.ID, card.Value, time.Now())
		snap.Metrics = append(snap.Metrics, card)
	}

	snap.TodayMilestones = s.todayMilestones(productID)
	snap.Summary = buildShareSummary(snap.Metrics)
	return snap, nil
}

// weekCompare 计算「和上周同日比」。
//
// 口径：取上周同一天（今天往前 7 天）那一天的**收盘值**（当天最后一条上报），
// 与当前最新值比较。这里不用「7 天窗口最早一条」那种口径，因为周一和周三的绝对值
// 天然不同，只有同一星期几才可比。
//
// 上周同日没有上报（或那条值 <= 0 无法算百分比）时 HasBaseline=false / Percent=nil，
// 前端据此显示「上周同日还没有数据」——**绝不写 0%**，那会被读成「一点没变」。
func (s *ShareService) weekCompare(metricID uint, current float64, now time.Time) *ShareWeekCompare {
	db := s.dbOrGlobal()
	out := &ShareWeekCompare{Current: current}
	if db == nil {
		return out
	}

	nowLocal := now.In(time.Local)
	todayStart := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, nowLocal.Location())
	lastWeekStart := todayStart.AddDate(0, 0, -7)
	lastWeekEnd := lastWeekStart.AddDate(0, 0, 1)

	var lastWeekLast models.MetricReport
	if err := db.Select("id", "metric_id", "value", "created_at").
		Where("metric_id = ? AND created_at >= ? AND created_at < ?", metricID, lastWeekStart, lastWeekEnd).
		Order("created_at DESC, id DESC").First(&lastWeekLast).Error; err != nil {
		// 上周同日没有任何上报：没有基准。
		return out
	}

	out.HasBaseline = true
	out.LastWeek = lastWeekLast.Value
	if lastWeekLast.Value > 0 {
		pct := (current - lastWeekLast.Value) / lastWeekLast.Value * 100
		out.Percent = &pct
	}
	return out
}

// buildShareSummary 把各指标的周对比汇总成整页顶部的一句话。
//
// 汇总只看**有基准**的指标：没有基准的指标不能投「涨」也不能投「跌」，
// 让它进入 mixed 会把「一个基准都没有」误报成「有升有降」。
func buildShareSummary(metrics []ShareMetric) ShareSummary {
	up, down, withBaseline := 0, 0, 0
	for _, m := range metrics {
		wc := m.WeekCompare
		if wc == nil || !wc.HasBaseline || wc.Percent == nil {
			continue
		}
		withBaseline++
		switch {
		case *wc.Percent > 0:
			up++
		case *wc.Percent < 0:
			down++
		}
	}
	out := ShareSummary{Params: map[string]interface{}{}}
	if withBaseline == 0 {
		out.Code = ShareSummaryNoBaseline
		return out
	}
	out.Params["metrics"] = withBaseline
	out.Params["up"] = up
	out.Params["down"] = down
	switch {
	case down == 0 && up > 0:
		out.Code = ShareSummaryAllUp
	case up == 0 && down > 0:
		out.Code = ShareSummaryAllDown
	default:
		// 有升有降，或全部持平（up=down=0）：都归 mixed，前端用 up/down 数字区分，
		// 全部持平显示成「相比上周同期基本持平」，而不是硬凑一个「涨」。
		out.Code = ShareSummaryMixed
	}
	return out
}

// dailyPoints 取某指标近 days 天每天「收盘值」组成的走势点。
//
// 为什么按天聚合而不是把每条报告都推给前端：
//  1. 分享页要的是「这几天在涨还是跌」，一天一个点已经足够表达趋势；
//  2. 一天之内的多次上报画出来只是噪声，还会把别人的页脚顶到第二屏；
//  3. 点数可控（≤days），前端原生 SVG 画线不需要分页或抽稀。
//
// 每天取「当天最后一条上报的值」，与卡片主数字（最新一条）采用同一口径，
// 曲线右端因此一定与卡片上的大数字对得上——对不上是分享页最伤信任的 bug。
func (s *ShareService) dailyPoints(metricID uint, days int) []SharePoint {
	db := s.dbOrGlobal()
	if db == nil {
		return []SharePoint{}
	}

	now := time.Now()
	nowLocal := now.In(time.Local)
	todayStart := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, nowLocal.Location())
	windowStart := todayStart.AddDate(0, 0, -(days - 1))

	// 上限是防御性的：正常量的指标远到不了，异常刷数据的指标也不能拖垮分享页。
	const maxReportRows = 5000
	var reports []models.MetricReport
	if err := db.Select("id", "metric_id", "value", "created_at").
		Where("metric_id = ? AND created_at >= ?", metricID, windowStart).
		Order("created_at DESC, id DESC").Limit(maxReportRows).
		Find(&reports).Error; err != nil {
		return []SharePoint{}
	}

	dates := make([]string, 0, days)
	bydate := make(map[string]SharePoint, days)
	// 倒序遍历：每个日期第一次遇见的即当天最后一条（查询已按时间倒序）。
	for _, r := range reports {
		day := r.CreatedAt.In(time.Local)
		key := day.Format("2006-01-02")
		if _, ok := bydate[key]; ok {
			continue
		}
		bydate[key] = SharePoint{Date: key, Value: r.Value}
		dates = append(dates, key)
	}

	// 查询是倒序的，收集到的日期也是倒序；反转成时间升序。
	points := make([]SharePoint, 0, len(dates))
	for i := len(dates) - 1; i >= 0; i-- {
		points = append(points, bydate[dates[i]])
	}
	if len(points) > days {
		points = points[len(points)-days:]
	}
	return points
}

// todayMilestones 取今日事件里「被判定为里程碑」的那些。
// TriggerDetail 为空（历史数据或未命中的事件）时尽力而为：事件标题含「突破」
// 且 change 为正，也视为里程碑——这是里程碑提醒的成品文案格式。
func (s *ShareService) todayMilestones(productID uint) []ShareMilestone {
	db := s.dbOrGlobal()

	now := time.Now()
	// 按本地时区切「今天」，不能用 Truncate(24h)：那是以 UTC 零点为基准，
	// 在 UTC+8 会把今天 0-8 点的事件算成「昨天」。
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	var events []models.ScreenEvent
	if err := db.Preload("Metric").
		Where("product_id = ? AND created_at >= ?", productID, todayStart).
		Order("created_at DESC").Limit(200).
		Find(&events).Error; err != nil {
		return []ShareMilestone{}
	}

	out := []ShareMilestone{}
	for _, e := range events {
		if len(out) >= 3 {
			break
		}
		if !isMilestoneEvent(e) {
			continue
		}
		if e.NewValue <= 0 {
			continue
		}
		name := e.Metric.Name
		if name == "" {
			name = e.Title
		}
		out = append(out, ShareMilestone{
			MetricName: name,
			Value:      e.NewValue,
		})
		// 填时间放在 append 之后统一处理也行，这里直接写。
		out[len(out)-1].At = e.CreatedAt.Format(time.RFC3339)
	}
	return out
}

// isMilestoneEvent 判断一条事件是否是里程碑。
func isMilestoneEvent(e models.ScreenEvent) bool {
	if e.TriggerDetail != "" {
		var outcome models.TriggerOutcome
		if err := jsonUnmarshal([]byte(e.TriggerDetail), &outcome); err == nil && outcome.Milestone > 0 {
			return true
		}
	}
	// 兜底：里程碑提醒的标题形如「突破 1,000！」，文案由 FormatMilestoneNumber 生成。
	return e.NewValue > e.OldValue && len(e.Title) > 0 && containsMilestoneWord(e.Title)
}

// targetProgress 复刻 handler 层 calculateTargetProgress 的语义（0..100）。
func targetProgress(current, target float64) float64 {
	if target <= 0 {
		return 0
	}
	p := current / target * 100
	if p > 100 {
		return 100
	}
	if p < 0 {
		return 0
	}
	return p
}

// dbOrGlobal 兜底到全局库，避免把 nil 传下去。
func (s *ShareService) dbOrGlobal() *gorm.DB {
	if s.db != nil {
		return s.db
	}
	return database.DB
}

// jsonUnmarshal 是 encoding/json 的一层薄封装，便于在兜底路径里吞掉脏数据错误。
func jsonUnmarshal(data []byte, v interface{}) error {
	return json.Unmarshal(data, v)
}

// containsMilestoneWord 判断标题是否像里程碑文案（「突破 1,000！」）。
func containsMilestoneWord(title string) bool {
	return strings.Contains(title, "突破") || strings.Contains(title, "milestone")
}

// ShareURL 拼出可由浏览器直接打开的分享地址。
func ShareURL(baseURL string, productID uint) string {
	if baseURL == "" {
		return fmt.Sprintf("/share/%d", productID)
	}
	return fmt.Sprintf("%s/share/%d", baseURL, productID)
}
