package services

// 异常放大解释：给「今天涨了 5」补一句「平时一次只涨 1，这次是 5 倍」。
//
// 为什么需要它：事件解释已经回答了「为什么响 / 为什么没响」，
// 但没回答「这次变化算大还是算小」。同样一句「成单量 +5」，在平时 +1 的指标上
// 是一次异常放量（可能是一次投放/一场活动），在平时 +50 的指标上是微不足道的噪声。
// 没有基线，用户看到的只是一个孤立数字，既不会因此警觉，也不会因此高兴。
//
// 设计取舍（全部为了「不编结论」）：
//   - 基线用**历史每次变化量**的中位数，而不是平均值：平均值会被一次暴增拉高，
//     下一次再暴增时就显得「正常」了。
//   - 只看正向变化（>0）作为基线：下降那次不算「平时涨多少」的样本。
//    - 用中位数绝对偏差（MAD）而不是标准差做尺度：标准差对异常值极敏感，
//     一次极端值就能把「异常」判定门槛抬到永不触发。
//   - 样本门槛：至少 8 次有效正向变化才给结论，否则 insufficient_history。
//     2 次变化算出的「5 倍」没有任何意义。
//   - 措辞一律「可能是」：基线只能说明「这次不寻常」，不能说明原因。
//     把「可能是投放引流」写成确定事实，是拿统计结论冒充因果。
//   - 只读、不落库：结论随事件与历史实时派生（与事件解释同一条原则）。

import (
	"math"
	"sort"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 异常结论的代码（前端按它渲染中英文句子）。
const (
	// AnomalySpike 本次变化明显大于历史典型变化。
	AnomalySpike = "spike"
	// AnomalyDropOfExpected 本次变化明显小于历史典型变化（有涨，但涨得异常少）。
	AnomalyDropOfExpected = "lower_than_expected"
	// AnomalyTypical 本次变化在历史典型范围内。
	AnomalyTypical = "typical"
	// AnomalyInsufficientHistory 历史样本不足，不下结论。
	AnomalyInsufficientHistory = "insufficient_history"
	// AnomalyNotApplicable 这次没有正向增长（下降/刷新），异常放大不适用。
	AnomalyNotApplicable = "not_applicable"

	// anomalyHistoryDays 基线回看窗口：30 天足够覆盖一次活动周期，
	// 又不会把「三年前的高增长期」算进「平时」。
	anomalyHistoryDays = 30
	// anomalyMinSamples 是给出结论所需的最少历史正向变化次数。
	anomalyMinSamples = 8
	// anomalySpikeRatio 本次变化 ≥ 历史典型变化的 3 倍才算「异常放大」。
	anomalySpikeRatio = 3.0
	// anomalyLowRatio 本次变化 ≤ 历史典型变化的 1/3 才算「低于预期」。
	anomalyLowRatio = 1.0 / 3.0
	// anomalyRobustSigma 是用 MAD 估标准差的换算系数（正态分布下 MAD≈0.6745σ）。
	anomalyRobustSigma = 0.6745
)

// Anomaly 一条事件的变化量相对历史基线的结论。
//
// 不写自然语言句子（项目有 i18n 硬编码约束）：只给代码与数值，
// 中文/英文/AI 三处共用一份事实。
type Anomaly struct {
	Code string `json:"code"`
	// Change 是本次变化量（与事件 Change 一致，便于前端原样展示）。
	Change float64 `json:"change"`
	// Baseline 是历史典型变化（中位数）。样本不足时仍会给，但 Code 是 insufficient_history。
	Baseline float64 `json:"baseline"`
	// Ratio 是本次变化 / 历史典型变化。历史典型为 0 时无意义，保持 nil。
	Ratio *float64 `json:"ratio,omitempty"`
	// ZScore 是用稳健尺度衡量的偏离程度（(change-baseline)/σ），Baseline=0 时也为 nil。
	ZScore *float64 `json:"zscore,omitempty"`
	// SampleSize 是被用作基线的历史正向变化次数。
	SampleSize int `json:"sample_size"`
	// WindowDays 基线回看的自然日数（前端可显示「近 30 天」）。
	WindowDays int `json:"window_days"`
	// Direction 与事件方向一致：up / down。仅供前端挑选措辞，不构成结论。
	Direction string `json:"direction"`
}

// AnomalyService 计算事件的异常放大结论。
type AnomalyService struct {
	db *gorm.DB
}

func NewAnomalyService() *AnomalyService {
	return NewAnomalyServiceWithDB(database.DB)
}

func NewAnomalyServiceWithDB(db *gorm.DB) *AnomalyService {
	return &AnomalyService{db: db}
}

func (s *AnomalyService) dbOrGlobal() *gorm.DB {
	if s.db != nil {
		return s.db
	}
	return database.DB
}

// BuildAnomaly 为一条事件生成异常结论。
//
// 返回 nil 表示「这条事件不该有异常解释」（没有指标、查询失败等），
// 前端据此隐藏该行——不显示一句话胜于显示一句错的话。
func (s *AnomalyService) BuildAnomaly(event *models.ScreenEvent) *Anomaly {
	if event == nil || event.MetricID == 0 {
		return nil
	}
	out := &Anomaly{
		Change:     event.Change,
		WindowDays: anomalyHistoryDays,
		Direction:  "up",
	}
	if event.Change < 0 {
		out.Direction = "down"
	}

	// 下降/零变化不适用「异常放大」：下降有它自己的语义（掉量告警），
	// 把「掉得比平时多」也说成「异常放大」是偷换概念。
	if event.Change <= 0 {
		out.Code = AnomalyNotApplicable
		return out
	}

	db := s.dbOrGlobal()
	if db == nil {
		return nil
	}
	since := event.CreatedAt.In(time.Local).AddDate(0, 0, -anomalyHistoryDays)
	// 条件用 clause.Gt 而不是写死在 Where 字符串里。原因是两边列名不一致：
	// 旧库（含演示库 schema.sql:287）的 MetricReport 列叫 `change`，而 MetricReport.Change
	// 现在带 gorm column 标签 change_value（来自更早一次重命名）；把 `change > 0` 直接
	// 写进 Where，sqlite 能过，MySQL 会把 `change` 解析成 CHANGE 关键字 → 1064 语法错误。
	// 交给 clause 之后由 ORM 按当前模型生成带引号的列名，两种数据库都不会错位。
	var reports []models.MetricReport
	if err := db.
		Where("metric_id = ? AND created_at >= ? AND created_at < ?", event.MetricID, since, event.CreatedAt).
		Where(clause.Gt{Column: clause.Column{Name: "change"}, Value: 0}).
		Order("created_at ASC, id ASC").
		Limit(2000).
		Find(&reports).Error; err != nil {
		return nil
	}

	changes := make([]float64, 0, len(reports))
	for i := range reports {
		// 同一次变化被重复落库（重试、补报）会把基线整体抬高一次，
		// 排掉与本次完全相同的变化没有意义；这里只排除 0 与非数值。
		if reports[i].Change > 0 && !math.IsNaN(reports[i].Change) && !math.IsInf(reports[i].Change, 0) {
			changes = append(changes, reports[i].Change)
		}
	}
	median := medianOf(changes)
	out.Baseline = median
	out.SampleSize = len(changes)

	if len(changes) < anomalyMinSamples {
		out.Code = AnomalyInsufficientHistory
		return out
	}
	if median <= 0 {
		// 中位数为 0 只可能来自「一半以上变化小到 0」，此时倍率无意义。
		out.Code = AnomalyInsufficientHistory
		return out
	}
	ratio := event.Change / median
	out.Ratio = &ratio
	sigma := robustSigmaOf(changes, median)
	if sigma > 0 {
		z := (event.Change - median) / sigma
		out.ZScore = &z
	}

	switch {
	case ratio >= anomalySpikeRatio:
		out.Code = AnomalySpike
	case ratio <= anomalyLowRatio:
		out.Code = AnomalyDropOfExpected
	default:
		out.Code = AnomalyTypical
	}
	return out
}

// medianOf 返回中位数（空集合返回 0）。不修改入参。
func medianOf(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	cp := make([]float64, len(values))
	copy(cp, values)
	sort.Float64s(cp)
	mid := len(cp) / 2
	if len(cp)%2 == 1 {
		return cp[mid]
	}
	return (cp[mid-1] + cp[mid]) / 2
}

// robustSigmaOf 用中位数绝对偏差（MAD）估一个不受异常值影响的尺度。
//
// 为什么不用标准差：一次「涨了 100 倍」的极端值会让标准差翻几倍，
// 之后真正的异常就再也过不了 z 阈值——异常检测被自己历史上的一次异常「打瞎」。
func robustSigmaOf(values []float64, median float64) float64 {
	if len(values) == 0 {
		return 0
	}
	dev := make([]float64, len(values))
	for i, v := range values {
		dev[i] = math.Abs(v - median)
	}
	return medianOf(dev) / anomalyRobustSigma
}
