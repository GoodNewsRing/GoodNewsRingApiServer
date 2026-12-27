package services

// 月度趋势：给「这个月比上个月怎么样」一个按月对齐的参照系。
//
// 为什么需要它：首页已有战报（今天发生了什么）、周对比（比上周同日好还是差）、
// 动量（这个速度在加速还是失速）——全部是日/周尺度。但老板和客户真正关心的
// 是「这个月是不是比上个月强」，日线看不到这个结论，月度卡片才给得到。
//
// 口径（与周对比完全一致，只是尺度换成月）：
//   - 「本月」= 本月 1 日零点 → 当前时刻的**最新值**；
//   - 「上月同期」= 上月 1 日零点 → 上月对应日/时（用 AddDate(0,-1,0) 对齐）的最后一条。
//     不能拿「整个上月」和「本月半个月」比，那是关公战秦琼。
//
// 不编结论的规则：
//   - 上月同期没有任何上报 → direction=no_baseline，percent 必须是 nil（绝不写 0%）；
//   - 上月同期收盘值 <= 0 → 除不了，同样 no_baseline + percent=nil；
//   - 没有能下结论的指标 → 整体 code=no_data，前端据此不渲染整张卡。
//
// 只读、不落库、不涉密钥；任何查询失败降级成 no_data，不把首页拖进错误态。

import (
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// 月度趋势的整体状态。
const (
	// MonthTrendHasData 至少有一个指标能给出「比上月」的结论。
	MonthTrendHasData = "has_data"
	// MonthTrendNoData 一个能下结论的指标都没有（无产品、无上报或全部无基准）。
	MonthTrendNoData = "no_data"
)

// 单个指标的月度方向。
const (
	MonthTrendUp         = "up"
	MonthTrendDown       = "down"
	MonthTrendFlat       = "flat"
	MonthTrendNoBaseline = "no_baseline"
)

// monthTrendMetricLimit 卡片上最多展示的指标数：更多就变成一张表，没人看。
const monthTrendMetricLimit = 6

// MonthTrendMetric 单个指标的「本月 vs 上月同期」。
type MonthTrendMetric struct {
	// Code 是机器码（up/down/flat/no_baseline），句子本地化在前端。
	Code       string `json:"code"`
	MetricID   uint   `json:"metric_id"`
	MetricName string `json:"metric_name"`
	Unit       string `json:"unit"`
	ProductID  uint   `json:"product_id"`
	// ProductName 让同名指标分属不同产品时也能一眼区分。
	ProductName string `json:"product_name"`
	// Current 本月截至现在的值；LastMonth 上月同期的值。
	Current   float64 `json:"current"`
	LastMonth float64 `json:"last_month"`
	// Change 是绝对差值（current - last_month）。
	Change float64 `json:"change"`
	// Percent 是相对上月同期的百分比；无基准/基准为 0 时为 nil。
	Percent *float64 `json:"percent"`
	// Direction 是给前端选箭头颜色与文案的稳定枚举。
	Direction string `json:"direction"`
}

// MonthTrend 是 GET /api/workbench/overview 里 month_trend 字段的数据契约。
type MonthTrend struct {
	Code string `json:"code"`
	// ComparedCount 能给出结论的指标数（前端用它决定标题措辞）。
	ComparedCount int                `json:"compared_count"`
	Metrics       []MonthTrendMetric `json:"metrics"`
	GeneratedAt   string             `json:"generated_at"`
}

// MonthTrendService 生成月度趋势。
type MonthTrendService struct {
	db *gorm.DB
}

func NewMonthTrendService() *MonthTrendService {
	return NewMonthTrendServiceWithDB(database.DB)
}

func NewMonthTrendServiceWithDB(db *gorm.DB) *MonthTrendService {
	return &MonthTrendService{db: db}
}

// BuildMonthTrend 为给定产品集合生成「本月 vs 上月同期」。
// productIDs 为空时返回 no_data，不查库。
func (s *MonthTrendService) BuildMonthTrend(productIDs []uint, now time.Time) *MonthTrend {
	out := &MonthTrend{
		Code:        MonthTrendNoData,
		Metrics:     []MonthTrendMetric{},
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
	// 「上月同期」的收盘边界：与当前时刻按自然月对齐（AddDate(0,-1,0) 会自动处理
	// 月末不存在的那一天，例如 3-31 对齐到 2-28/29）。
	lastMonthSameMoment := nowLocal.AddDate(0, -1, 0)

	items := make([]MonthTrendMetric, 0, monthTrendMetricLimit)
	compared := 0

	for _, p := range products {
		for _, m := range p.Metrics {
			item := MonthTrendMetric{
				Code: MonthTrendNoBaseline, MetricID: m.ID, MetricName: m.Name,
				Unit: m.Unit, ProductID: p.ID, ProductName: p.Name,
				Direction: MonthTrendNoBaseline,
			}

			// 当前值：该指标最新一条上报。
			var latest models.MetricReport
			if err := db.Where("metric_id = ?", m.ID).
				Order("created_at DESC, id DESC").First(&latest).Error; err != nil {
				// 从未上报过：不放入卡片，省得列一排空指标。
				continue
			}
			item.Current = latest.Value

			// 上月同期基准：严格早于「上月同一时刻」的最后一条。
			var base models.MetricReport
			if err := db.Where("metric_id = ? AND created_at < ?", m.ID, lastMonthSameMoment).
				Order("created_at DESC, id DESC").First(&base).Error; err == nil && base.ID != latest.ID {
				item.LastMonth = base.Value
				item.Change = latest.Value - base.Value
				if base.Value > 0 {
					pct := item.Change / base.Value * 100
					item.Percent = &pct
					switch {
					case item.Change > 0:
						item.Direction = MonthTrendUp
					case item.Change < 0:
						item.Direction = MonthTrendDown
					default:
						item.Direction = MonthTrendFlat
					}
					item.Code = item.Direction
					compared++
				}
				// base.Value <= 0 时保持 no_baseline：除不了，不能编 0% 或 +Inf。
			}

			items = append(items, item)
		}
	}

	if compared > 0 {
		out.Code = MonthTrendHasData
	}
	out.ComparedCount = compared
	// 有结论的排前面：用户第一眼要看到有信息量的那几行。
	sortMonthTrend(items)
	if len(items) > monthTrendMetricLimit {
		items = items[:monthTrendMetricLimit]
	}
	out.Metrics = items
	return out
}

// sortMonthTrend 让能下结论的指标排在前，同组按指标 ID 稳定排序（插入排序，列表很短）。
func sortMonthTrend(items []MonthTrendMetric) {
	rank := func(code string) int {
		if code == MonthTrendNoBaseline {
			return 1
		}
		return 0
	}
	for i := 1; i < len(items); i++ {
		for j := i; j > 0; j-- {
			left, right := items[j-1], items[j]
			lr, rr := rank(left.Code), rank(right.Code)
			if rr < lr || (rr == lr && right.MetricID < left.MetricID) {
				items[j-1], items[j] = right, left
				continue
			}
			break
		}
	}
}

func (s *MonthTrendService) dbOrGlobal() *gorm.DB {
	if s.db != nil {
		return s.db
	}
	return database.DB
}
