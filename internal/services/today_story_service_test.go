package services

// 今日战报的验收测试：一句话的 code 是否正确、高光是否只在真正破纪录/达标时出现、
// 多刷新同一数值不重复报喜、无数据时降级成 quiet 而不是报错。

import (
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// storySetup 建库 + 一个产品 + 一个目标值 2000 的指标。
func storySetup(t *testing.T) (*gorm.DB, uint, uint) {
	t.Helper()
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := models.User{Username: "story-owner", Email: "story@local", ApiToken: "tok-story"}
	db.Create(&owner)
	product := models.Product{Name: "战报产品", OwnerID: owner.ID}
	db.Create(&product)
	metric := models.Metric{ProductID: product.ID, Name: "成单量", Unit: "单", Type: "custom", Enabled: true, TargetValue: 2000}
	db.Create(&metric)
	return db, product.ID, metric.ID
}

func createStoryReport(t *testing.T, db *gorm.DB, metricID, productID uint, value float64, at time.Time) {
	t.Helper()
	if err := db.Create(&models.MetricReport{
		MetricID: metricID, ProductID: productID, UserID: 1,
		Value: value, Change: 0, CreatedAt: at,
	}).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}
}

// 无产品时必须返回 no_products，而不是去查库、也不报错。
func TestTodayStoryNoProducts(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	svc := NewTodayStoryServiceWithDB(db)
	story := svc.BuildTodayStory(nil, time.Now())
	if story.Code != StoryNoProducts {
		t.Fatalf("code = %q, want %q", story.Code, StoryNoProducts)
	}
	if len(story.Lines) != 0 || len(story.Highlights) != 0 {
		t.Fatalf("no_products 不该带内容: %+v", story)
	}
	if story.Lines == nil {
		t.Fatal("lines 不能是 nil：前端会按 length 渲染")
	}
}

// 有产品但今天没有任何上报 → quiet，不是报错。
func TestTodayStoryQuietWhenNoReportsToday(t *testing.T) {
	db, productID, metricID := storySetup(t)
	// 昨天的数据：今天依然什么都没发生。
	createStoryReport(t, db, metricID, productID, 500, time.Now().AddDate(0, 0, -1))

	story := NewTodayStoryServiceWithDB(db).BuildTodayStory([]uint{productID}, time.Now())
	if story.Code != StoryQuiet {
		t.Fatalf("code = %q, want quiet", story.Code)
	}
	if story.Params["updates"] != 0 {
		t.Fatalf("updates = %v, want 0", story.Params["updates"])
	}
}

// 今天有数据推进但没跨档、没达标 → updates_only，并带产品活跃数。
func TestTodayStoryUpdatesOnly(t *testing.T) {
	db, productID, metricID := storySetup(t)
	// 历史高点 1500（低于目标 2000）；今天报 1550：涨了，但没有跨过 1600 这一档。
	createStoryReport(t, db, metricID, productID, 1500, time.Now().AddDate(0, 0, -1))
	createStoryReport(t, db, metricID, productID, 1550, time.Now())

	story := NewTodayStoryServiceWithDB(db).BuildTodayStory([]uint{productID}, time.Now())
	if story.Code != StoryUpdatesOnly {
		t.Fatalf("code = %q, want updates_only; highlights=%+v", story.Code, story.Highlights)
	}
	if story.Params["updates"] != 1 {
		t.Fatalf("updates = %v, want 1", story.Params["updates"])
	}
	if story.Params["active_products"] != 1 {
		t.Fatalf("active_products = %v, want 1", story.Params["active_products"])
	}
}

// 跨过历史整数档 → highlights，带里程碑数值。
func TestTodayStoryHighlightsNewRecord(t *testing.T) {
	db, productID, metricID := storySetup(t)
	createStoryReport(t, db, metricID, productID, 1500, time.Now().AddDate(0, 0, -1))
	createStoryReport(t, db, metricID, productID, 1600, time.Now())

	story := NewTodayStoryServiceWithDB(db).BuildTodayStory([]uint{productID}, time.Now())
	if story.Code != StoryHighlights {
		t.Fatalf("code = %q, want highlights; highlights=%+v", story.Code, story.Highlights)
	}
	if len(story.Highlights) != 1 {
		t.Fatalf("highlights = %d, want 1: %+v", len(story.Highlights), story.Highlights)
	}
	h := story.Highlights[0]
	if h.Code != HighlightNewRecord {
		t.Fatalf("highlight code = %q, want new_record", h.Code)
	}
	// 1600 落在整百档位上；档位口径复用 models.MilestoneValue（默认整百）。
	if h.Milestone != 1600 {
		t.Fatalf("milestone = %v, want 1600", h.Milestone)
	}
	if h.From == 0 || h.From != 1500 {
		t.Fatalf("from = %v, want 1500", h.From)
	}
	if h.To != 1600 {
		t.Fatalf("to = %v, want 1600", h.To)
	}
	if h.ProductName != "战报产品" || h.MetricName != "成单量" {
		t.Fatalf("unexpected names: %+v", h)
	}
}

// 目标是最好的一类高光：首次达到目标时点名。
func TestTodayStoryHighlightsTargetReached(t *testing.T) {
	db, productID, metricID := storySetup(t)
	// 时间基准固定到当天中午，避免凌晨跑测试时「昨天」落到两天前。
	nowLocal := time.Now()
	base := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 12, 0, 0, 0, nowLocal.Location())
	createStoryReport(t, db, metricID, productID, 1900, base.AddDate(0, 0, -1))
	createStoryReport(t, db, metricID, productID, 2100, base)

	story := NewTodayStoryServiceWithDB(db).BuildTodayStory([]uint{productID}, base)
	if story.Code != StoryHighlights {
		t.Fatalf("code = %q, want highlights: %+v", story.Code, story.Highlights)
	}
	h := story.Highlights[0]
	if h.Code != HighlightTargetReached {
		t.Fatalf("highlight code = %q, want target_reached", h.Code)
	}
	if h.Milestone != 2000 {
		t.Fatalf("milestone = %v, want 2000（目标值）", h.Milestone)
	}
	// 达成时刻与达成值必须来自「第一条越过目标的那条上报」，而不是今天最大值或今天任意一条。
	if h.At != base.In(time.Local).Format(time.RFC3339) {
		t.Fatalf("at = %q, want %q（首条达标上报时刻）", h.At, base.In(time.Local).Format(time.RFC3339))
	}
	if h.To != 2100 {
		t.Fatalf("to = %v, want 2100（跨越那一刻实际到的值）", h.To)
	}
}

// 今天报了但没跨过目标：高光还是 new_record/纯更新，不能提前说「达成目标」。
func TestTodayStoryDoesNotClaimTargetBeforeReaching(t *testing.T) {
	db, productID, metricID := storySetup(t)
	nowLocal := time.Now()
	base := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 12, 0, 0, 0, nowLocal.Location())
	createStoryReport(t, db, metricID, productID, 1000, base.AddDate(0, 0, -1))
	createStoryReport(t, db, metricID, productID, 1500, base)

	story := NewTodayStoryServiceWithDB(db).BuildTodayStory([]uint{productID}, base)
	for _, h := range story.Highlights {
		if h.Code == HighlightTargetReached {
			t.Fatalf("1500 < 目标 2000，不该说达成目标：%+v", h)
		}
	}
}

// 同一天反复刷新同一数值：不重复报喜（今天最大值没有超过"今天之前的历史最大值"之外的推进）。
//
// 基准时间固定在这一天的中午，而不是 time.Now()：否则凌晨 0~2 点跑测试时，
// 「2 小时前」的那条刷新会落到昨天边界之外，被当成历史数据，用例即失败。
func TestTodayStoryHighlightsOnlyOncePerDay(t *testing.T) {
	db, productID, metricID := storySetup(t)
	nowLocal := time.Now()
	base := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 12, 0, 0, 0, nowLocal.Location())

	createStoryReport(t, db, metricID, productID, 1500, base.AddDate(0, 0, -1))
	createStoryReport(t, db, metricID, productID, 2600, base.Add(-2*time.Hour))
	createStoryReport(t, db, metricID, productID, 2600, base)

	story := NewTodayStoryServiceWithDB(db).BuildTodayStory([]uint{productID}, base)
	if len(story.Highlights) != 1 {
		t.Fatalf("highlights = %d, want 1（重复刷新同一数值不该重复报喜）: %+v",
			len(story.Highlights), story.Highlights)
	}
}

// 刚上线、第一次就有数据 → first_value，不冒充「创新高」。
func TestTodayStoryFirstValueIsNotARecord(t *testing.T) {
	db, productID, metricID := storySetup(t)
	createStoryReport(t, db, metricID, productID, 800, time.Now())

	story := NewTodayStoryServiceWithDB(db).BuildTodayStory([]uint{productID}, time.Now())
	if story.Code != StoryHighlights || len(story.Highlights) != 1 {
		t.Fatalf("want one first_value highlight, got %q %+v", story.Code, story.Highlights)
	}
	if story.Highlights[0].Code != HighlightFirstValue {
		t.Fatalf("code = %q, want first_value", story.Highlights[0].Code)
	}
}

// 事件行要带产品名与是否真的发出通知，供卡片展开时区分「响了」与「发到人手上」。
func TestTodayStoryLinesCarryNotificationState(t *testing.T) {
	db, productID, metricID := storySetup(t)
	createStoryReport(t, db, metricID, productID, 100, time.Now())

	ev := models.ScreenEvent{
		ProductID: productID, MetricID: metricID,
		EventType: models.EventTypeMetricIncrease, Title: "成单量",
		OldValue: 90, NewValue: 100, Change: 10,
		TriggerDetail: `{"status":"fired","action_count":2}`,
		CreatedAt:     time.Now(),
	}
	if err := db.Create(&ev).Error; err != nil {
		t.Fatalf("create event: %v", err)
	}

	story := NewTodayStoryServiceWithDB(db).BuildTodayStory([]uint{productID}, time.Now())
	if len(story.Lines) != 1 {
		t.Fatalf("lines = %d, want 1: %+v", len(story.Lines), story.Lines)
	}
	line := story.Lines[0]
	if line.ProductName != "战报产品" {
		t.Fatalf("product name = %q", line.ProductName)
	}
	if line.Params["notified"] != true {
		t.Fatalf("notified = %v, want true (status=fired 且 action_count=2)", line.Params["notified"])
	}
	if line.Params["metric"] != "成单量" {
		t.Fatalf("metric = %v", line.Params["metric"])
	}
}

// 通知没发出去的事件（命中但动作为空 / 静默抑制）不能标成已通知。
func TestTodayStoryLinesNotNotifiedWhenSuppressed(t *testing.T) {
	db, productID, metricID := storySetup(t)
	createStoryReport(t, db, metricID, productID, 100, time.Now())

	ev := models.ScreenEvent{
		ProductID: productID, MetricID: metricID,
		EventType: models.EventTypeMetricIncrease, Title: "成单量",
		OldValue: 90, NewValue: 100, Change: 10,
		TriggerDetail: `{"status":"cooldown","action_count":0}`,
		CreatedAt:     time.Now(),
	}
	if err := db.Create(&ev).Error; err != nil {
		t.Fatalf("create event: %v", err)
	}

	story := NewTodayStoryServiceWithDB(db).BuildTodayStory([]uint{productID}, time.Now())
	if len(story.Lines) != 1 {
		t.Fatalf("lines = %d, want 1", len(story.Lines))
	}
	if story.Lines[0].Params["notified"] != false {
		t.Fatalf("notified = %v, want false (cooldown 没有下发动作)", story.Lines[0].Params["notified"])
	}
}
