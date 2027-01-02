package services

// 今日战报：把「今天发生了什么」叙述成一句话。
//
// 为什么需要它：首页现在给的是数字——今日事件 12 条、未读 3 条、指标趋势若干条。
// 数字回答「多少」，回答不了「然后呢」。用户打开首页真正想知道的是：
// 「今天我的产品有没有值得高兴的事、要不要现在处理什么」。
//
// 设计取舍：
//   - 返回结构化 Code + Params，不在后端拼中文（项目有 i18n 硬编码约束，
//     同一份数据要能被英文界面和 AI 助手直接复用）。
//   - 「值得高兴的事」由规则判定，不靠模型：只有两件事配得上高光——
//     ①数值创下历史新高并跨过整数档（1,000 / 10,000 这种），
//     ②首次达到设好的目标值。这两条都能在库里精确判定，且天然是「好消息」。
//   - 一句话里的统计（N 个产品、M 次变化）用今天的上报条数而不是事件条数：
//     事件只在上报变化 != 0 时产生，用户当天多次刷新同一数值时事件为 0，
//     用事件数讲「今天很安静」会与「我的数据在动」矛盾。
//   - 任何查询失败都降级成 quiet/空态，绝不把首页拖进错误态（战报是增强项）。

import (
	"encoding/json"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// 战报的一句话类型（前端与 AI 按它渲染）。
const (
	// StoryNoProducts 还没有任何产品，引导去接入。
	StoryNoProducts = "no_products"
	// StoryQuiet 有产品但今天没有任何数据上报。
	StoryQuiet = "quiet"
	// StoryUpdatesOnly 今天有数据变化，但没有值得点名的好事。
	StoryUpdatesOnly = "updates_only"
	// StoryHighlights 今天有创纪录 / 达成目标的时刻。
	StoryHighlights = "highlights"
)

// 高光的类型。
const (
	// HighlightNewRecord 数值创下历史新高，并跨过了整数档位。
	HighlightNewRecord = "new_record"
	// HighlightTargetReached 首次达到指标设定的目标值。
	HighlightTargetReached = "target_reached"
	// HighlightFirstValue 指标第一次有数据（没有历史可比，只能说明「开始了」）。
	HighlightFirstValue = "first_value"
)

// TodayHighlight 今日高光。Milestone 是跨过的整数档位（new_record 时有意义）。
type TodayHighlight struct {
	Code        string  `json:"code"`
	ProductID   uint    `json:"product_id"`
	ProductName string  `json:"product_name"`
	MetricID    uint    `json:"metric_id,omitempty"`
	MetricName  string  `json:"metric_name"`
	Unit        string  `json:"unit"`
	From        float64 `json:"from"`
	To          float64 `json:"to"`
	Milestone   float64 `json:"milestone,omitempty"`
	At          string  `json:"at,omitempty"`
}

// TodayStoryLine 今日事件行：一句话 + 所属产品。
type TodayStoryLine struct {
	Code        string                 `json:"code"`
	Params      map[string]interface{} `json:"params,omitempty"`
	ProductID   uint                   `json:"product_id"`
	ProductName string                 `json:"product_name"`
	At          string                 `json:"at,omitempty"`
}

// TodayStory 是首页「今日战报」卡片的数据契约。
type TodayStory struct {
	Code   string                 `json:"code"`
	Params map[string]interface{} `json:"params,omitempty"`
	// Lines 今天的代表性事件（最多 5 条），供卡片展开查看。
	Lines []TodayStoryLine `json:"lines"`
	// Highlights 值得点名的好事（最多 5 条）。
	Highlights  []TodayHighlight `json:"highlights"`
	GeneratedAt string           `json:"generated_at"`
}

// TodayStoryService 生成今日战报。
type TodayStoryService struct {
	db *gorm.DB
	// targetAch 提供目标达成的「首次时刻」，避免战报与动量卡各算一遍。
	targetAch *TargetAchievementService
}

func NewTodayStoryService() *TodayStoryService {
	return NewTodayStoryServiceWithDB(database.DB)
}

func NewTodayStoryServiceWithDB(db *gorm.DB) *TodayStoryService {
	return &TodayStoryService{db: db, targetAch: NewTargetAchievementServiceWithDB(db)}
}

const (
	// storyLineLimit 战报卡片的展开行上限：一句话是主体，行只是佐证。
	storyLineLimit = 5
	// storyHighlightLimit 高光上限：超过 5 条就不叫「高光」了。
	storyHighlightLimit = 5
)

// reportRow 是今天的一条上报。
type reportRow struct {
	MetricID  uint
	ProductID uint
	Value     float64
	Change    float64
	CreatedAt time.Time
}

// BuildTodayStory 为给定产品集合生成今日战报。
// productIDs 为空（新用户还没产品）时返回 no_products，不查库。
func (s *TodayStoryService) BuildTodayStory(productIDs []uint, now time.Time) *TodayStory {
	story := &TodayStory{
		Code:        StoryNoProducts,
		Lines:       []TodayStoryLine{},
		Highlights:  []TodayHighlight{},
		GeneratedAt: now.Format(time.RFC3339),
	}
	if len(productIDs) == 0 {
		return story
	}

	story.Code = StoryQuiet
	db := s.dbOrGlobal()
	if db == nil {
		return story
	}

	// 产品名与目标值：一次查完，避免逐指标各查一次。
	var products []models.Product
	if err := db.Preload("Metrics").Where("id IN ?", productIDs).Find(&products).Error; err != nil {
		return story
	}
	productName := make(map[uint]string, len(products))
	metricInfo := make(map[uint]models.Metric)
	for _, p := range products {
		productName[p.ID] = p.Name
		for _, m := range p.Metrics {
			metricInfo[m.ID] = m
		}
	}

	nowLocal := now.In(time.Local)
	todayStart := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, nowLocal.Location())

	var today []reportRow
	if err := db.Model(&models.MetricReport{}).
		Select("metric_id", "product_id", "value", "`change`", "created_at").
		Where("product_id IN ? AND created_at >= ?", productIDs, todayStart).
		Order("created_at ASC, id ASC").
		Find(&today).Error; err != nil {
		return story
	}

	productTouched := make(map[uint]bool, len(products))
	for _, r := range today {
		productTouched[r.ProductID] = true
	}

	story.Params = map[string]interface{}{
		"products":        len(products),
		"active_products": len(productTouched),
		"updates":         len(today),
		"highlights":      0,
	}
	if len(today) > 0 {
		story.Code = StoryUpdatesOnly
	}

	story.Highlights = s.highlights(today, todayStart, productName, metricInfo)
	if len(story.Highlights) > 0 {
		story.Code = StoryHighlights
		story.Params["highlights"] = len(story.Highlights)
	}

	story.Lines = s.eventLines(productIDs, todayStart, productName)
	return story
}

// highlights 判断今天有哪些指标创了新高 / 首次达标。
//
// 逐指标比较「今天之前的历史最大值」与「今天的最大值」：
// 只有今天确实越过了旧高点才算高光，多刷新几次同一数值不会重复报喜。
func (s *TodayStoryService) highlights(
	today []reportRow,
	todayStart time.Time,
	productName map[uint]string,
	metricInfo map[uint]models.Metric,
) []TodayHighlight {
	db := s.dbOrGlobal()
	if db == nil {
		return []TodayHighlight{}
	}

	// 每个指标今天的最新一条与今天的最大值。
	latest := make(map[uint]reportRow, len(today))
	todayMax := make(map[uint]float64, len(today))
	for _, r := range today {
		latest[r.MetricID] = r // today 已按时间升序，最后写入的就是最新
		if v, ok := todayMax[r.MetricID]; !ok || r.Value > v {
			todayMax[r.MetricID] = r.Value
		}
	}

	out := make([]TodayHighlight, 0, storyHighlightLimit)
	for metricID, last := range latest {
		metric, ok := metricInfo[metricID]
		if !ok {
			continue // 指标可能已删除/禁用，战报不该提起它
		}
		product := productName[metric.ProductID]
		maxToday := todayMax[metricID]

		// 历史最大值 (今天之前)。COALESCE 让「前无数据」和「历史值都是 0」都返回 0，
		// 再配合 hasPriorReports 区分两者的语义。
		var prior struct {
			PriorMax float64 `gorm:"column:prior_max"`
		}
		var priorCount int64
		db.Model(&models.MetricReport{}).
			Select("COALESCE(MAX(value), 0) AS prior_max").
			Where("metric_id = ? AND created_at < ?", metricID, todayStart).
			Scan(&prior)
		db.Model(&models.MetricReport{}).
			Where("metric_id = ? AND created_at < ?", metricID, todayStart).
			Count(&priorCount)
		hasPrior := priorCount > 0

		base := TodayHighlight{
			ProductID:   metric.ProductID,
			ProductName: product,
			MetricID:    metric.ID,
			MetricName:  metric.Name,
			Unit:        metric.Unit,
			From:        prior.PriorMax,
			To:          maxToday,
			At:          last.CreatedAt.Format(time.RFC3339),
		}

		switch {
		case !hasPrior:
			// 第一次有数据：不提「创新高」，只说明它开始了。
			if maxToday > 0 {
				base.Code = HighlightFirstValue
				out = append(out, base)
			}
		case metric.TargetValue > 0 && prior.PriorMax < metric.TargetValue && maxToday >= metric.TargetValue:
			// 首次达标用「第一条越过目标的那条上报」当作事实来源，与动量卡/建议层
			// 走同一个 TargetAchievementService，三处说的达成时刻必须一致。
			base.Code = HighlightTargetReached
			base.Milestone = metric.TargetValue
			if ach := s.targetAch.Of(&metric); ach.ReachedAt != nil {
				base.At = ach.ReachedAt.In(time.Local).Format(time.RFC3339)
				if ach.ReachedValue != nil {
					base.To = *ach.ReachedValue
				}
			}
			out = append(out, base)
		case maxToday > prior.PriorMax:
			// 档位口径与提醒播报 / 日报摘要一致（models.MilestoneValue，默认整百）：
			// 同一件事在三处说法相同，用户不会被两套「跨过多少」搞糊涂。
			if milestone, crossed := models.MilestoneValue(prior.PriorMax, maxToday, 0); crossed {
				base.Code = HighlightNewRecord
				base.Milestone = milestone
				out = append(out, base)
			}
		}

		if len(out) >= storyHighlightLimit {
			break
		}
	}

	// 按发生时间倒序：最新的事应该排在最上面。
	sortHighlightsByAt(out)
	return out
}

// eventLines 取今天的事件作为战报的佐证行（最新在前，最多 storyLineLimit 条）。
func (s *TodayStoryService) eventLines(productIDs []uint, todayStart time.Time, productName map[uint]string) []TodayStoryLine {
	db := s.dbOrGlobal()
	if db == nil {
		return []TodayStoryLine{}
	}

	var events []models.ScreenEvent
	if err := db.Preload("Metric").
		Where("product_id IN ? AND created_at >= ?", productIDs, todayStart).
		Order("created_at DESC, id DESC").Limit(50).
		Find(&events).Error; err != nil {
		return []TodayStoryLine{}
	}

	out := make([]TodayStoryLine, 0, storyLineLimit)
	for _, e := range events {
		if len(out) >= storyLineLimit {
			break
		}
		metricName := e.Metric.Name
		if metricName == "" {
			metricName = e.Title
		}
		line := TodayStoryLine{
			Code: "event",
			Params: map[string]interface{}{
				"metric":   metricName,
				"event":    e.EventType,
				"old":      e.OldValue,
				"new":      e.NewValue,
				"change":   e.Change,
				"notified": eventNotified(e),
			},
			ProductID:   e.ProductID,
			ProductName: productName[e.ProductID],
			At:          e.CreatedAt.Format(time.RFC3339),
		}
		out = append(out, line)
	}
	return out
}

// eventNotified 判断这条事件当时有没有真正把通知发出去。
// 「响了但没发到人手上」（全部渠道失败 / 命中但动作为空）对用户是另一回事，
// 战报行里要能区分，所以看 TriggerDetail 的 status。
func eventNotified(e models.ScreenEvent) bool {
	if e.TriggerDetail == "" {
		return false
	}
	var outcome models.TriggerOutcome
	if err := json.Unmarshal([]byte(e.TriggerDetail), &outcome); err != nil {
		return false
	}
	return outcome.Status == models.TriggerStatusFired && outcome.ActionCount > 0
}

// sortHighlightsByAt 按时间倒序（RFC3339 字符串可直接比较）。
func sortHighlightsByAt(items []TodayHighlight) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && items[j].At > items[j-1].At; j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

// dbOrGlobal 与 ShareService 的一处实现共用语义：显式注入优先，其次全局。
func (s *TodayStoryService) dbOrGlobal() *gorm.DB {
	if s.db != nil {
		return s.db
	}
	return database.DB
}
