package services

// 上周同日对比：给「今天怎么样」找一个参照系。
//
// 为什么需要它：今日战报回答「今天发生了什么」，但单看今天的数字无法判断好坏——
// 「今天 3,100 单」是好是坏取决于上周同日是多少。没有参照系，用户就没有理由
// 每天回来看一眼（留存锚点的本质是「有变化可看」）。
//
// 设计取舍：
//   - 对比基准取「上周同一天结束时的值」：即 created_at < 今天往前 7 天的次日零点。
//     用「这一天的收盘值」而不是「7×24 小时前那一刻」，避免「今天上午对上上周
//     半夜」这种错位比较，也符合人脑「上周三 vs 本周三」的直觉。
//   - 没有基准时返回 no_baseline 并明确告诉前端「上周同日还没有数据」，
//     绝不显示 0%——0% 会被读成「一点没涨」，那是假结论。
//   - 基准值为 0 时百分比无意义（除零），只给绝对差值，percent 保持 nil。
//   - 只读、不落库、不涉密钥；任何查询失败降级成空态，不把首页拖进错误态。

import (
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// 对比结果的取值状态。
const (
	// WeekCompareHasData 至少有一个指标能给出对比结论。
	WeekCompareHasData = "has_data"
	// WeekCompareNoData 所有指标都没有任何上报。
	WeekCompareNoData = "no_data"
)

// 单个指标的对比状态。
const (
	// WeekMetricCompared 有基准、有当前值，percent 可用（基准为 0 时 percent 为 nil）。
	WeekMetricCompared = "compared"
	// WeekMetricNoBaseline 有当前值，但上周同日之前没有任何数据。
	WeekMetricNoBaseline = "no_baseline"
	// WeekMetricNoData 这个指标一次都没上报过。
	WeekMetricNoData = "no_data"
)

// WeekCompareMetric 单个指标的「当前 vs 上周同日」。
type WeekCompareMetric struct {
	Code        string `json:"code"`
	MetricID    uint   `json:"metric_id"`
	MetricName  string `json:"metric_name"`
	Unit        string `json:"unit"`
	ProductID   uint   `json:"product_id"`
	ProductName string `json:"product_name"`

	Current   float64 `json:"current"`
	CurrentAt *string `json:"current_at,omitempty"`
	// LastWeek 是上周同日结束时的值；没有基准时为 nil（不是 0）。
	LastWeek   *float64 `json:"last_week,omitempty"`
	LastWeekAt *string  `json:"last_week_at,omitempty"`
	// Change 是绝对值差，永远存在（有基准时）。
	Change *float64 `json:"change,omitempty"`
	// Percent 是相对上周的百分比；基准为 0 时无意义，保持 nil。
	Percent *float64 `json:"percent,omitempty"`
}

// WeekCompare 是首页「与上周同日对比」卡片的数据契约。
type WeekCompare struct {
	Code string `json:"code"`
	// ComparedCount 能给出对比结论的指标数（前端用来决定卡片标题措辞）。
	ComparedCount int                 `json:"compared_count"`
	Metrics       []WeekCompareMetric `json:"metrics"`
	GeneratedAt   string              `json:"generated_at"`
}

// WeeklyCompareService 生成上周同日对比。
type WeeklyCompareService struct {
	db *gorm.DB
}

func NewWeeklyCompareService() *WeeklyCompareService {
	return NewWeeklyCompareServiceWithDB(database.DB)
}

func NewWeeklyCompareServiceWithDB(db *gorm.DB) *WeeklyCompareService {
	return &WeeklyCompareService{db: db}
}

// weekCompareMetricLimit 卡片上最多展示的指标数：更多就变成一张表，没人看。
const weekCompareMetricLimit = 8

// BuildWeekCompare 为给定产品集合生成上周同日对比。
// productIDs 为空时返回 no_data，不查库。
func (s *WeeklyCompareService) BuildWeekCompare(productIDs []uint, now time.Time) *WeekCompare {
	out := &WeekCompare{
		Code:        WeekCompareNoData,
		Metrics:     []WeekCompareMetric{},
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
	// 上周同日的「收盘」边界：今天往前 7 天的次日零点 = 今天往前 6 天的零点。
	// 例如今天 12-26，上周同日是 12-19，边界是 12-20 00:00。
	baselineEnd := todayStart.AddDate(0, 0, -6)

	items := make([]WeekCompareMetric, 0, weekCompareMetricLimit)
	compared := 0

	for _, p := range products {
		for _, m := range p.Metrics {
			item := WeekCompareMetric{
				Code: WeekMetricNoData, MetricID: m.ID, MetricName: m.Name,
				Unit: m.Unit, ProductID: p.ID, ProductName: p.Name,
			}

			var latest models.MetricReport
			if err := db.Where("metric_id = ?", m.ID).
				Order("created_at DESC, id DESC").First(&latest).Error; err == nil {
				item.Current = latest.Value
				at := latest.CreatedAt.Format(time.RFC3339)
				item.CurrentAt = &at

				// 基准：上周同日结束前（严格早于 baselineEnd）的最后一条。
				var base models.MetricReport
				if err := db.Where("metric_id = ? AND created_at < ?", m.ID, baselineEnd).
					Order("created_at DESC, id DESC").First(&base).Error; err == nil && base.ID != latest.ID {
					item.Code = WeekMetricCompared
					bv := base.Value
					item.LastWeek = &bv
					bat := base.CreatedAt.Format(time.RFC3339)
					item.LastWeekAt = &bat
					delta := latest.Value - base.Value
					item.Change = &delta
					if base.Value > 0 {
						pct := delta / base.Value * 100
						item.Percent = &pct
					}
					compared++
				} else {
					// 有当前值但找不到更早的基准：不能说「涨了 0%」。
					item.Code = WeekMetricNoBaseline
				}
			}

			items = append(items, item)
		}
	}

	if compared > 0 {
		out.Code = WeekCompareHasData
	}
	out.ComparedCount = compared
	if len(items) > weekCompareMetricLimit {
		items = items[:weekCompareMetricLimit]
	}
	sortWeekCompare(items)
	out.Metrics = items
	return out
}

// sortWeekCompare 让「能比出结论的」排在前面，方便用户第一眼看到有信息量的那行。
func sortWeekCompare(items []WeekCompareMetric) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0; j-- {
			left, right := items[j-1], items[j]
			// compared 排最前；同组按指标 ID 稳定排序。
			leftRank := weekCompareRank(left.Code)
			rightRank := weekCompareRank(right.Code)
			if rightRank < leftRank || (rightRank == leftRank && right.MetricID < left.MetricID) {
				items[j-1], items[j] = right, left
				continue
			}
			break
		}
	}
}

func weekCompareRank(code string) int {
	switch code {
	case WeekMetricCompared:
		return 0
	case WeekMetricNoBaseline:
		return 1
	default:
		return 2
	}
}

func (s *WeeklyCompareService) dbOrGlobal() *gorm.DB {
	if s.db != nil {
		return s.db
	}
	return database.DB
}
