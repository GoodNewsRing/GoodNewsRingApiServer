package services

// 动量预测：给「今天涨了多少」补上「这个速度是在加速还是失速、照这样下去什么时候到目标」。
//
// 为什么需要它：战报回答「今天发生了什么」，周对比回答「比上周好还是差」，
// 但两者都是**回看**。用户真正的决策问题是：
//   1. 这个指标的动能还在不在（还在加速，还是已经失速）？
//   2. 按现在的速度，离目标还有多久？
// 没有这两句，用户只能看到一串当下的数字，无法判断要不要现在动手。
//
// 设计取舍（全部为了「不编结论」）：
//   - 只看**按天收盘值**：一天里多次上报是同一件事的多次刷新，用上报条数当样本
//     会让「一天刷 50 次」的指标看起来比「一天报一次」的指标活跃得多，那是假的。
//   - 前后半窗各 7 天，比较两段**日均增量**：用日均增量而不是总量，天数不同也能比。
//   - 样本门槛：14 天窗口内至少 8 天有数据才给结论，否则返回 no_data。
//     样本不足时给「加速 300%」这种数字，是拿噪声当信号。
//   - 没有目标值就不算 ETA；速度为 0 或负数就不预测「还有几天达成」——
//     负速度算出来的日期是「永远不会」，但编一个日期比不说更糟。
//   - 任何查询失败都降级成 no_data，绝不把首页拖进错误态（动量卡是增强项）。

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// 动量结果的整体状态。
const (
	// MomentumHasData 至少有一个指标能给出动量结论。
	MomentumHasData = "has_data"
	// MomentumNoData 所有指标样本都不足或从未上报。
	MomentumNoData = "no_data"
)

// 单个指标的动量状态。
//
// accelerating / steady / decelerating 描述**速度的变化方向**：
// 同一指标后 7 天的日均增量比前 7 天高，就是在加速；低就是在失速。
// flat 表示最近半个窗口整体没有增长（日均增量为 0 甚至为负），
// 单独列出来是因为「失速」暗示「曾经在涨」，而 flat 是「从来没在涨」。
const (
	MomentumAccelerating  = "accelerating"
	MomentumSteady        = "steady"
	MomentumDecelerating  = "decelerating"
	MomentumFlat          = "flat"
	MomentumMetricNoData  = "no_data"
	momentumWindowDays    = 14
	momentumMinSampleDays = 8
	// momentumSteadyBand 是「平稳」的容忍带：日均速度变化在 ±20% 以内都算没变。
	// 更小的带宽会让任何指标的波动都被说成「加速」或「失速」，用户很快就不信了。
	momentumSteadyBand = 0.2
	// momentumMetricLimit 动量卡最多展示的指标数：超过 8 行就变成一张表，没人看。
	momentumMetricLimit = 8
)

// MomentumMetric 是单个指标的动量结论。
type MomentumMetric struct {
	Code        string `json:"code"`
	MetricID    uint   `json:"metric_id"`
	MetricName  string `json:"metric_name"`
	Unit        string `json:"unit"`
	ProductID   uint   `json:"product_id"`
	ProductName string `json:"product_name"`

	Current float64 `json:"current"`
	// SampleDays 是 14 天窗口内真正有上报的天数，前端可据此解释结论的可信度。
	SampleDays int `json:"sample_days"`
	// Speed 是最近 7 天的日均增量（单位/天）。flat 时可能为 0 或负。
	Speed float64 `json:"speed"`
	// PrevSpeed 是前 7 天的日均增量，用于让用户看到「从多少变到多少」。
	PrevSpeed float64 `json:"prev_speed"`
	// SpeedChange 是速度变化比例（小数，0.35 表示快 35%）。前值为 0 时无意义，为 nil。
	SpeedChange *float64 `json:"speed_change,omitempty"`

	// TargetValue 目标值（0 表示未设）。
	TargetValue float64 `json:"target_value,omitempty"`
	// TargetReached 当前值是否已达到目标。达成后不再给「还差多少 / 几天后达成」——
	// 这两句挂在已达成的指标上会一直重复，把「做到了」说成「还没到」。
	TargetReached bool `json:"target_reached"`
	// TargetReachedAt / TargetReachedValue 是首次跨过目标的那一刻与那个值，
	// 派生自 MetricReport（第一条 >= 目标的记录），不新增表：
	// 「什么时候达成的」是用户最想回看的事实。
	TargetReachedAt    *string  `json:"target_reached_at,omitempty"`
	TargetReachedValue *float64 `json:"target_reached_value,omitempty"`
	// Remaining 离目标还差多少（已达成或未设目标时为 nil）。
	Remaining *float64 `json:"remaining,omitempty"`
	// EtaDays 按当前速度预计几天后达到目标；速度为 0/负、无目标、已达成时为 nil。
	EtaDays *int `json:"eta_days,omitempty"`
	// OnTrack 是否按当前速度能在目标日期前达成；无目标日期时为 nil。
	OnTrack *bool `json:"on_track,omitempty"`
	// NextMilestone 下一个整百/整千档位（与播报口径一致，复用 models.MilestoneValue 的步长语义）。
	NextMilestone float64 `json:"next_milestone,omitempty"`
	// MilestoneEtaDays 按当前速度预计几天后跨过下一档；速度不正向时为 nil。
	MilestoneEtaDays *int `json:"milestone_eta_days,omitempty"`
}

// Momentum 是首页「动量预测」卡片的数据契约。
type Momentum struct {
	Code string `json:"code"`
	// Metrics 只包含能给出结论的指标（含 flat），样本不足的不进主列表。
	Metrics     []MomentumMetric `json:"metrics"`
	Skipped     []MomentumMetric `json:"skipped,omitempty"`
	GeneratedAt string           `json:"generated_at"`
}

// MomentumService 计算动量结论。
type MomentumService struct {
	db *gorm.DB
	// targetAch 提供目标达成事实：达成与否是「现在」的状态，不能只从窗口内的收盘值推。
	targetAch *TargetAchievementService
}

func NewMomentumService() *MomentumService {
	return NewMomentumServiceWithDB(database.DB)
}

func NewMomentumServiceWithDB(db *gorm.DB) *MomentumService {
	return &MomentumService{db: db, targetAch: NewTargetAchievementServiceWithDB(db)}
}

func (s *MomentumService) dbOrGlobal() *gorm.DB {
	if s.db != nil {
		return s.db
	}
	return database.DB
}

// BuildMomentum 为给定产品集合计算动量。
// productIDs 为空（新用户还没产品）时返回 no_data，不查库。
func (s *MomentumService) BuildMomentum(productIDs []uint, now time.Time) *Momentum {
	out := &Momentum{
		Code:        MomentumNoData,
		Metrics:     []MomentumMetric{},
		GeneratedAt: now.Format(time.RFC3339),
	}
	if len(productIDs) == 0 {
		return out
	}
	db := s.dbOrGlobal()
	if db == nil {
		return out
	}

	var products []models.Product
	if err := db.Preload("Metrics").Where("id IN ?", productIDs).Find(&products).Error; err != nil {
		return out
	}

	nowLocal := now.In(time.Local)
	todayStart := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, nowLocal.Location())
	// 窗口：含昨天在内的 14 个完整自然日（今天是不完整的，不参与统计——
	// 上午 10 点取今天会系统性低估今天的量，昨天才是最后一个完整日）。
	windowEnd := todayStart
	windowStart := todayStart.AddDate(0, 0, -momentumWindowDays)

	items := make([]MomentumMetric, 0, momentumMetricLimit)
	skipped := make([]MomentumMetric, 0)
	hasData := 0
	steps := s.milestoneSteps(db, products)

	for _, p := range products {
		for _, m := range p.Metrics {
			item := s.buildMomentumMetric(db, m, p, windowStart, windowEnd, steps[m.ID])
			if item.Code == MomentumMetricNoData {
				skipped = append(skipped, item)
				continue
			}
			hasData++
			items = append(items, item)
		}
	}

	sortMomentum(items)
	if len(items) > momentumMetricLimit {
		// 被截断的指标仍然列出 ID，前端知道「还有更多」，但不占正文。
		skipped = append(skipped, items[momentumMetricLimit:]...)
		items = items[:momentumMetricLimit]
	}
	// skipped 只给 ID/名称，避免把整段结果撑大。样本不足的指标没有结论可展示。
	trimmed := make([]MomentumMetric, 0, len(skipped))
	for _, it := range skipped {
		trimmed = append(trimmed, MomentumMetric{
			Code: MomentumMetricNoData, MetricID: it.MetricID, MetricName: it.MetricName,
			Unit: it.Unit, ProductID: it.ProductID, ProductName: it.ProductName,
			Current: it.Current, SampleDays: it.SampleDays,
		})
	}
	out.Metrics = items
	out.Skipped = trimmed
	if hasData > 0 {
		out.Code = MomentumHasData
	}
	return out
}

// dayClose 是某一天的收盘值。
type dayClose struct {
	Day    time.Time
	Value  float64
	Change float64
}

// milestoneSteps 读取每个指标提醒里配置的里程碑步长（如 1000），供「下一档」预测使用。
//
// 指标表本身没有步长字段：档位是提醒的一个触发条件参数。这里只关心「这个指标被谁
// 按什么档位播报」，取最小值——同一条指标若既有整百也有整千提醒，卡片说「下一档」
// 用更密的那个，才与用户最早会听到的播报一致。
func (s *MomentumService) milestoneSteps(db *gorm.DB, products []models.Product) map[uint]float64 {
	ids := make([]uint, 0)
	for _, p := range products {
		for _, m := range p.Metrics {
			ids = append(ids, m.ID)
		}
	}
	steps := make(map[uint]float64)
	if len(ids) == 0 {
		return steps
	}
	var alerts []models.MetricAlert
	if err := db.Where("metric_id IN ? AND enabled = ?", ids, true).Find(&alerts).Error; err != nil {
		return steps
	}
	for _, a := range alerts {
		if strings.TrimSpace(a.TriggerCondition) == "" {
			continue
		}
		var cond models.TriggerCondition
		if err := json.Unmarshal([]byte(a.TriggerCondition), &cond); err != nil || cond.Type != "milestone" {
			continue
		}
		step := cond.Milestone
		if step <= 0 {
			step = 100
		}
		if cur, ok := steps[a.MetricID]; !ok || step < cur {
			steps[a.MetricID] = step
		}
	}
	return steps
}

// buildMomentumMetric 计算单个指标的动量。
// daySpanDays 是两个自然日之间的天数差（本位时区，按日历日计算）。
func daySpanDays(from, to time.Time) float64 {
	return math.Round(to.Sub(from).Hours()/24*1000) / 1000
}

func (s *MomentumService) buildMomentumMetric(db *gorm.DB, m models.Metric, p models.Product, windowStart, windowEnd time.Time, milestoneStep float64) MomentumMetric {
	item := MomentumMetric{
		Code: MomentumMetricNoData, MetricID: m.ID, MetricName: m.Name,
		Unit: m.Unit, ProductID: p.ID, ProductName: p.Name,
		TargetValue: m.TargetValue,
	}

	// 一次取回窗口内全部上报，按天聚合成收盘值。5000 行上限足够 14 天的高频指标，
	// 超出时只影响最后几天的精度，不影响「有没有数据」的判断。
	var reports []models.MetricReport
	if err := db.Where("metric_id = ? AND created_at >= ? AND created_at < ?", m.ID, windowStart, windowEnd).
		Order("created_at ASC, id ASC").
		Limit(5000).
		Find(&reports).Error; err != nil || len(reports) == 0 {
		return item
	}

	closes := aggregateDayCloses(reports, windowStart, windowEnd)
	item.SampleDays = len(closes)
	if len(closes) == 0 {
		return item
	}
	item.Current = closes[len(closes)-1].Value
	// 样本天数不足时不给结论，但仍带上 Current 让前端知道「这个指标有数、只是还看不出来」
	// ——沉默与「没数据」必须区分（与周对比的服务同一条规则）。
	if len(closes) < momentumMinSampleDays {
		item.SampleDays = len(closes)
		item.Code = MomentumMetricNoData
		item.NextMilestone = nextMilestoneOf(item.Current, milestoneStep)
		return item
	}

	// 分界点：取「离分界日最近的那条真实收盘」作为前后两半的交接点。
	//
	// 不能简单按「第 7 个样本」切：样本严格按自然日有序，但缺数据的日不会进来，
	// 所以用第 7 个样本当分界会把「样本少的一侧」算成整整 7 天。
	// 这里按**天距**判断交接点落在哪一半，天数用它自己的真实跨度——
	// 半窗名义长 7 天，实际跨度取首末两天之差，缺数据不会变成「那几天没涨」。
	half := momentumWindowDays / 2
	midDay := windowStart.AddDate(0, 0, half)
	split := 0
	for i, c := range closes {
		split = i
		if !c.Day.Before(midDay) {
			break
		}
	}
	// 分界点本身在后半：前半的末端取它前一个样本；只有一个样本时用它自己。
	first := closes[0]
	midPrev := closes[0]
	last := closes[len(closes)-1]
	if split > 0 {
		midPrev = closes[split-1]
	}
	mid := midPrev
	if split < len(closes) && !closes[split].Day.Before(midDay) {
		mid = closes[split]
	}

	prevSpan := daySpanDays(first.Day, mid.Day)
	if prevSpan <= 0 {
		prevSpan = float64(half)
	}
	nextSpan := daySpanDays(mid.Day, last.Day)
	if nextSpan <= 0 {
		nextSpan = float64(half)
	}
	prevSpeed := (mid.Value - first.Value) / prevSpan
	speed := (last.Value - mid.Value) / nextSpan
	item.PrevSpeed = prevSpeed
	item.Speed = speed
	item.SampleDays = len(closes)

	// 状态判定：先看「最近半个窗口有没有在涨」，再看「涨得快了还是慢了」。
	switch {
	case speed <= 0:
		// 最近 7 天整体零增长或负增长。若前段也在跌，就是持续下滑，仍标 flat——
		// flat 的语义是「没有正向动量」，不暗示「情况紧急」（下滑告警是另一条链路）。
		item.Code = MomentumFlat
	case prevSpeed <= 0:
		// 前段没涨、后段在涨 = 从静止转为增长，属于加速。
		item.Code = MomentumAccelerating
	default:
		change := speed/prevSpeed - 1
		item.SpeedChange = &change
		switch {
		case change >= momentumSteadyBand:
			item.Code = MomentumAccelerating
		case change <= -momentumSteadyBand:
			item.Code = MomentumDecelerating
		default:
			item.Code = MomentumSteady
		}
	}

	item.NextMilestone = nextMilestoneOf(item.Current, milestoneStep)
	// 目标达成是「现在的事实」，与速度无关：达成的指标不再给 remaining / eta / on_track，
	// 否则卡片会一边显示「已达成」一边催「还差 X」。
	// 判定走 TargetAchievementService，与指标详情接口、建议层、日报同一口径。
	if m.TargetValue > 0 {
		ach := s.targetAch.Of(&m)
		item.TargetReached = ach.Reached
		if ach.ReachedAt != nil {
			item.TargetReachedAt = formatRFC3339Ptr(*ach.ReachedAt)
			item.TargetReachedValue = ach.ReachedValue
		}
	}
	// 目标离得有多远与速度无关：速度 0 时也算得出来（「还差 4,600，最近没在动」），
	// 只是不给 ETA——不能预测一个根本不会到来的日子。
	if m.TargetValue > 0 && !item.TargetReached && item.Current < m.TargetValue {
		remaining := m.TargetValue - item.Current
		item.Remaining = &remaining
	}
	// ETA 只在速度为正向时给：负速度算出来的「还有几天达成」是永远不会达成，
	// 编出来比不填更糟。
	if speed > 0 {
		if item.Remaining != nil {
			days := int(math.Ceil(*item.Remaining / speed))
			item.EtaDays = &days
			if m.TargetDate != nil {
				deadline := m.TargetDate.In(time.Local)
				// 目标日是「截止当天结束」，所以用目标日次日零点比较。
				deadlineEnd := time.Date(deadline.Year(), deadline.Month(), deadline.Day(), 23, 59, 59, 0, deadline.Location()).Add(time.Second)
				slaDays := int(math.Floor(deadlineEnd.Sub(windowEnd).Hours() / 24))
				onTrack := days <= slaDays
				item.OnTrack = &onTrack
			}
		}
		if item.NextMilestone > 0 && item.Current < item.NextMilestone {
			gap := item.NextMilestone - item.Current
			days := int(math.Ceil(gap / speed))
			item.MilestoneEtaDays = &days
		}
	}
	return item
}

// aggregateDayCloses 把窗口内的上报按自然日聚合为收盘值（每天最后一条）。
//
// 只保留「有上报的日子」；缺数据的日由调用方在需要时用前一日结转——
// 这里不补，是为了让 SampleDays 反映真实的观测天数。
func aggregateDayCloses(reports []models.MetricReport, windowStart, windowEnd time.Time) []dayClose {
	if len(reports) == 0 {
		return nil
	}
	byDay := make(map[string]*dayClose, len(reports))
	for i := range reports {
		r := reports[i]
		at := r.CreatedAt.In(time.Local)
		if at.Before(windowStart) || !at.Before(windowEnd) {
			continue
		}
		key := at.Format("2006-01-02")
		day := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, at.Location())
		if c, ok := byDay[key]; ok {
			// 同一天里后一条覆盖前一条（按 created_at ASC 已排序，最后一条即收盘）。
			c.Value = r.Value
			c.Change = r.Change
			continue
		}
		byDay[key] = &dayClose{Day: day, Value: r.Value, Change: r.Change}
	}
	out := make([]dayClose, 0, len(byDay))
	for _, c := range byDay {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Day.Before(out[j].Day) })
	return out
}

// nextMilestoneOf 返回当前值之后的第一档里程碑（整百/整千/自定义步长）。
//
// 与播报口径一致：提醒里的 milestone 条件用 models.MilestoneValue 判定「跨过了哪一档」，
// 这里只需要反过来求「下一档在哪」，步长语义相同（step<=0 视为整百）。
func nextMilestoneOf(current, step float64) float64 {
	if current <= 0 {
		return 0
	}
	// 提醒里若配置了里程碑步长，沿用它的档位，避免卡片说「下一档 300」
	// 而提醒实际按 1000 播报；没配置时按默认整百。
	if step <= 0 {
		step = 100
	}
	return math.Floor(current/step+1) * step
}

// sortMomentum 让「加速」排最前，「平稳」次之，「失速/没动」靠后。
// 用户第一眼想看到的是「哪个在加速」，而不是最熟悉的那个指标。
func sortMomentum(items []MomentumMetric) {
	rank := func(code string) int {
		switch code {
		case MomentumAccelerating:
			return 0
		case MomentumSteady:
			return 1
		case MomentumDecelerating:
			return 2
		default:
			return 3
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if rank(items[i].Code) != rank(items[j].Code) {
			return rank(items[i].Code) < rank(items[j].Code)
		}
		return items[i].MetricID < items[j].MetricID
	})
}

// MomentumSentence 把一个指标的动量结论渲染成中文事实句。
//
// 与 AdviceSentence 同理：同一句事实要出现在 AI 上下文与每日摘要两处，
// 写两份必然慢慢跑偏（一边说「失速」一边说「持平」）。这里只做「事实陈述」，
// 不做「建议」——建议那句由 AdviceSentence 负责，两者职责分开。
//
// 硬约束：速度为 0/负、无目标时不预测「还有几天」；样本不足不在这里出现
// （BuildMomentum 根本不会把它放进 Metrics）。
func MomentumSentence(m MomentumMetric) string {
	name := "「" + m.MetricName + "」"
	if m.ProductName != "" {
		name = "「" + m.ProductName + "」的" + name
	}
	unit := m.Unit
	speed := formatDigestNumber(m.Speed)
	prev := formatDigestNumber(m.PrevSpeed)

	var head string
	switch m.Code {
	case MomentumAccelerating:
		head = fmt.Sprintf("%s日增从 %s 升到 %s%s/天，在加速", name, prev, speed, unit)
	case MomentumDecelerating:
		head = fmt.Sprintf("%s日增从 %s 降到 %s%s/天，在失速", name, prev, speed, unit)
	case MomentumSteady:
		head = fmt.Sprintf("%s日增稳定在 %s%s/天", name, speed, unit)
	case MomentumFlat:
		head = fmt.Sprintf("%s最近没有增长（日增 %s%s/天）", name, speed, unit)
	default:
		// 未知状态不编结论。
		return ""
	}

	switch {
	case m.TargetReached && m.TargetValue > 0:
		// 达成态说完成的事，不再说「还差多少/几天后到」：目标已经过去了。
		head += fmt.Sprintf("，已达成目标 %s", formatDigestNumber(m.TargetValue))
		if m.TargetReachedAt != nil && *m.TargetReachedAt != "" {
			if at, err := time.Parse(time.RFC3339, *m.TargetReachedAt); err == nil {
				head += fmt.Sprintf("（%s 达成）", at.In(time.Local).Format("2006 年 1 月 2 日"))
			}
		}
		if m.Current > m.TargetValue {
			head += fmt.Sprintf("，当前 %s%s", formatDigestNumber(m.Current), unit)
		}
	case m.TargetValue > 0 && m.EtaDays != nil:
		head += fmt.Sprintf("，照这个速度约 %d 天后达成目标 %s", *m.EtaDays, formatDigestNumber(m.TargetValue))
		if m.OnTrack != nil && !*m.OnTrack {
			head += "（赶不上目标日期）"
		}
	case m.NextMilestone > 0 && m.MilestoneEtaDays != nil:
		head += fmt.Sprintf("，约 %d 天后跨过下一档 %s", *m.MilestoneEtaDays, formatDigestNumber(m.NextMilestone))
	}
	return head
}
