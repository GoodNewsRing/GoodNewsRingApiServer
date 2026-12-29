package services

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// shareSetup 建库并放一个带指标的产品。
func shareSetup(t *testing.T) (*gorm.DB, uint, uint) {
	t.Helper()
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := models.User{Username: "owner", Email: "owner@share.local", ApiToken: "tok-owner-share"}
	db.Create(&owner)
	product := models.Product{Name: "分享产品", OwnerID: owner.ID, Description: "对外展示", GithubRepo: "github.com/x/y", WebhookToken: "secret-webhook-token"}
	db.Create(&product)
	metric := models.Metric{ProductID: product.ID, Name: "成单量", Unit: "单", Type: "custom", Enabled: true, TargetValue: 2000}
	db.Create(&metric)
	return db, product.ID, metric.ID
}

// 分享快照必须能免登录取到，且绝不携带任何密钥/成员/通知配置。
func TestShareSnapshotHasNoSecrets(t *testing.T) {
	db, productID, metricID := shareSetup(t)
	db.Create(&models.ProductMember{ProductID: productID, UserID: 999})
	db.Create(&models.ProductNotification{ProductID: productID, Name: "私密渠道", Type: models.NotificationTypeWebHook, Enabled: true, Config: `{"url":"http://secret"}`})
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 1200})

	svc := NewShareServiceWithDB(db)
	snap, err := svc.BuildSnapshot(productID)
	if err != nil {
		t.Fatalf("build snapshot: %v", err)
	}

	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	body := string(raw)
	for _, forbidden := range []string{"secret-webhook-token", "private", "私密渠道", "WebhookToken", "webhook_token", "email", "api_token", "owner_id"} {
		if strings.Contains(strings.ToLower(body), strings.ToLower(forbidden)) {
			t.Fatalf("share snapshot leaked %q: %s", forbidden, body)
		}
	}

	if snap.Product.Name != "分享产品" || snap.Product.ID != productID {
		t.Fatalf("unexpected product in snapshot: %+v", snap.Product)
	}
	if len(snap.Metrics) != 1 || snap.Metrics[0].Value != 1200 {
		t.Fatalf("unexpected metrics: %+v", snap.Metrics)
	}
	if snap.GeneratedAt == "" {
		t.Fatal("snapshot should carry generated_at")
	}
}

// 7 天变化百分比按「7 天窗口最早一条的基线」计算，且无历史时为 nil 而不是 0。
func TestShareSnapshotComputesSevenDayChange(t *testing.T) {
	db, productID, metricID := shareSetup(t)

	sixDaysAgo := time.Now().AddDate(0, 0, -6)
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 800, Change: 0, CreatedAt: sixDaysAgo})
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 1000, Change: 200})

	svc := NewShareServiceWithDB(db)
	snap, err := svc.BuildSnapshot(productID)
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	m := snap.Metrics[0]
	if m.Value != 1000 {
		t.Fatalf("value should be the latest report, got %v", m.Value)
	}
	if m.ChangePercent7d == nil {
		t.Fatal("expected a 7-day percentage when history exists")
	}
	if got := *m.ChangePercent7d; got < 24.9 || got > 25.1 {
		t.Fatalf("want ~25%% growth from 800 to 1000, got %v", got)
	}
	if m.ProgressPercent != 50 {
		t.Fatalf("1000/2000 should be 50%%, got %v", m.ProgressPercent)
	}
	if m.Remaining != 1000 {
		t.Fatalf("remaining should be 1000, got %v", m.Remaining)
	}
}

func TestShareSnapshotNoHistoryLeavesPercentNil(t *testing.T) {
	db, productID, metricID := shareSetup(t)
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 10})

	svc := NewShareServiceWithDB(db)
	snap, err := svc.BuildSnapshot(productID)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if snap.Metrics[0].ChangePercent7d != nil {
		t.Fatal("with a single data point there is no 7-day baseline; percentage must be nil, not 0")
	}
}

// 今日里程碑来自事件：TriggerDetail 里 Milestone>0 的才算；最多 3 条。
func TestShareSnapshotCollectsTodayMilestones(t *testing.T) {
	db, productID, metricID := shareSetup(t)

	metric := models.Metric{}
	db.First(&metric, metricID)

	outcomeJSON, _ := json.Marshal(models.TriggerOutcome{Status: models.TriggerStatusFired, Fired: []string{"突破提醒"}, Milestone: 2000})
	db.Create(&models.ScreenEvent{
		ProductID: productID, MetricID: metricID, EventType: "custom",
		Title: "突破 2,000！", OldValue: 1999, NewValue: 2000, Change: 1,
		TriggerDetail: string(outcomeJSON),
	})
	// 非里程碑事件不应出现在分享页。
	db.Create(&models.ScreenEvent{
		ProductID: productID, MetricID: metricID, EventType: "custom",
		Title: "普通增长", OldValue: 100, NewValue: 101, Change: 1,
	})
	// 昨天的事件不算今天。
	db.Create(&models.ScreenEvent{
		ProductID: productID, MetricID: metricID, EventType: "custom",
		Title: "昨天的里程碑", OldValue: 998, NewValue: 1000, Change: 2,
		TriggerDetail: `{"fired":true,"milestone":1000}`,
		CreatedAt:     time.Now().AddDate(0, 0, -1),
	})

	svc := NewShareServiceWithDB(db)
	snap, err := svc.BuildSnapshot(productID)
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	if len(snap.TodayMilestones) != 1 {
		t.Fatalf("want exactly today's 1 milestone, got %d: %+v", len(snap.TodayMilestones), snap.TodayMilestones)
	}
	if snap.TodayMilestones[0].Value != 2000 {
		t.Fatalf("milestone value should be 2000, got %v", snap.TodayMilestones[0].Value)
	}
	if snap.TodayMilestones[0].MetricName == "" {
		t.Fatal("milestone should carry the metric name")
	}
}

func TestShareSnapshotProductNotFound(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewShareServiceWithDB(db)
	if _, err := svc.BuildSnapshot(424242); err == nil {
		t.Fatal("expected not-found error for a missing product")
	} else if err != gorm.ErrRecordNotFound {
		t.Fatalf("expected gorm.ErrRecordNotFound, got %v", err)
	}
}

// 分享地址必须是稳定可拼的，不能把空 base 拼成 "//share/1"。
func TestShareURL(t *testing.T) {
	if got := ShareURL("", 7); got != "/share/7" {
		t.Fatalf("empty base should yield a relative path, got %q", got)
	}
	if got := ShareURL("https://gnr.example.com", 7); got != "https://gnr.example.com/share/7" {
		t.Fatalf("unexpected share url: %q", got)
	}
}

// 分享页的时间维度：近 30 天按天聚合的走势点。
//   - 有历史：一天一个点、升序、当天取最后一条上报值（与卡片大数字同口径）；
//   - 无历史：空数组而不是 nil（前端按 length 判断画不画线）。
func TestSharePointsAscendingPerDayLastValue(t *testing.T) {
	db, productID, metricID := shareSetup(t)
	now := time.Now()

	// 用本地零点切日，避免「now-3d-6h」跨到前一天（凌晨跑测试时会错位）。
	nowLocal := now.In(time.Local)
	todayStart := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, nowLocal.Location())
	dayOf := func(n int) time.Time { return todayStart.AddDate(0, 0, -n) }

	// 三天前同一天报两次：凌晨 700、白天 820 —— 该天应取 820。
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 700, CreatedAt: dayOf(3)})
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 820, CreatedAt: dayOf(3).Add(9 * time.Hour)})
	// 两天前：900；今天：1,000。
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 900, CreatedAt: dayOf(2)})
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 1000, Change: 100, CreatedAt: now})

	snap, err := NewShareServiceWithDB(db).BuildSnapshot(productID)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	m := snap.Metrics[0]
	if m.Points == nil {
		t.Fatal("points 不能是 nil：前端按 length 判断是否画线")
	}
	if len(m.Points) != 3 {
		t.Fatalf("points len = %d, want 3 天：%+v", len(m.Points), m.Points)
	}
	want := []float64{820, 900, 1000}
	for i, p := range m.Points {
		if p.Value != want[i] {
			t.Fatalf("points[%d].value = %v, want %v（当天取最后一条、按日期升序）", i, p.Value, want[i])
		}
		if p.Date == "" {
			t.Fatalf("points[%d] 缺 date", i)
		}
	}
	// 日期必须是升序的 yyyy-mm-dd。
	for i := 1; i < len(m.Points); i++ {
		if m.Points[i-1].Date >= m.Points[i].Date {
			t.Fatalf("points 日期未升序：%s 之后是 %s", m.Points[i-1].Date, m.Points[i].Date)
		}
	}
	// 曲线右端必须等于卡片上的大数字，否则分享页自相矛盾。
	last := m.Points[len(m.Points)-1].Value
	if last != m.Value {
		t.Fatalf("曲线最后一点 %v 与卡片主值 %v 不一致", last, m.Value)
	}
}

func TestSharePointsExcludeOlderThanWindow(t *testing.T) {
	db, productID, metricID := shareSetup(t)
	now := time.Now()
	// 40 天前：窗口之外。
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 100, CreatedAt: now.AddDate(0, 0, -40)})
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 500, CreatedAt: now.AddDate(0, 0, -29)})
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 600, CreatedAt: now})

	snap, err := NewShareServiceWithDB(db).BuildSnapshot(productID)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	points := snap.Metrics[0].Points
	if len(points) != 2 {
		t.Fatalf("30 天窗口应只有 2 个点，实际 %d：%+v", len(points), points)
	}
	if points[0].Value != 500 || points[1].Value != 600 {
		t.Fatalf("unexpected points: %+v", points)
	}
}

func TestSharePointsEmptyWhenNoReports(t *testing.T) {
	db, productID, _ := shareSetup(t)
	// shareSetup 的指标从没上报过。

	snap, err := NewShareServiceWithDB(db).BuildSnapshot(productID)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	m := snap.Metrics[0]
	if m.Points == nil {
		t.Fatal("没有历史时必须返回空数组而不是 nil")
	}
	if len(m.Points) != 0 {
		t.Fatalf("没有历史时不该有走势点：%+v", m.Points)
	}
}

// ---------- 和上周同日比（T2） ----------

// shareLocalDayStart 返回今天本地零点的 dayOffset 天前那一刻（测试构造上报时间用）。
// 不能直接 now.AddDate(0,0,-n)：凌晨跑测试时会落进前一天，「上周同日」就对不上了。
func shareLocalDayStart(dayOffset int) time.Time {
	now := time.Now()
	nowLocal := now.In(time.Local)
	todayStart := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, nowLocal.Location())
	return todayStart.AddDate(0, 0, -dayOffset)
}

// 有基准：上周同日收盘值 → 当前值给出百分比，汇总落在 all_up。
func TestShareWeekCompareWithBaseline(t *testing.T) {
	db, productID, metricID := shareSetup(t)
	// 上周同日（-7 天）当天报两次：早上 500、傍晚 800 —— 应取当天收盘值 800。
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 500, CreatedAt: shareLocalDayStart(7).Add(9 * time.Hour)})
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 800, CreatedAt: shareLocalDayStart(7).Add(20 * time.Hour)})
	// 上周同日前一天的值不能影响「同日」口径。
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 100, CreatedAt: shareLocalDayStart(8).Add(12 * time.Hour)})
	// 当前最新值 1000。
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 1000, Change: 200})

	snap, err := NewShareServiceWithDB(db).BuildSnapshot(productID)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	wc := snap.Metrics[0].WeekCompare
	if wc == nil {
		t.Fatal("week_compare 不能是 nil：前端要区分「没基准」与「涨跌」")
	}
	if !wc.HasBaseline {
		t.Fatalf("上周同日有数据时必须 HasBaseline=true：%+v", wc)
	}
	if wc.LastWeek != 800 {
		t.Fatalf("last_week 应取上周同日收盘值 800，实际 %v", wc.LastWeek)
	}
	if wc.Current != 1000 {
		t.Fatalf("current = %v, want 1000", wc.Current)
	}
	if wc.Percent == nil {
		t.Fatal("有基准且非 0 时必须给出 percent")
	}
	if got := *wc.Percent; got < 24.9 || got > 25.1 {
		t.Fatalf("800 → 1000 应为 +25%%，实际 %v", got)
	}
	if snap.Summary.Code != ShareSummaryAllUp {
		t.Fatalf("summary.code = %q, want %q：%+v", snap.Summary.Code, ShareSummaryAllUp, snap.Summary)
	}
	if snap.Summary.Params["up"] != 1 {
		t.Fatalf("summary.params.up = %v, want 1", snap.Summary.Params["up"])
	}
}

// 无基准：上周同日没有上报 → has_baseline=false、percent=nil，绝不写 0%。
func TestShareWeekCompareNoBaseline(t *testing.T) {
	db, productID, metricID := shareSetup(t)
	// 只有本周的数据，上周同日为空。
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 1200, Change: 100})

	snap, err := NewShareServiceWithDB(db).BuildSnapshot(productID)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	wc := snap.Metrics[0].WeekCompare
	if wc == nil {
		t.Fatal("week_compare 不能是 nil（前端据 has_baseline 决定文案）")
	}
	if wc.HasBaseline {
		t.Fatalf("上周同日无数据时 HasBaseline 必须 false：%+v", wc)
	}
	if wc.Percent != nil {
		t.Fatalf("无基准时 percent 必须 nil（不能写 0%%），实际 %v", *wc.Percent)
	}
	if wc.Current != 1200 {
		t.Fatalf("current = %v, want 1200（当前值仍要给，卡片主数字不依赖基准）", wc.Current)
	}
	if snap.Summary.Code != ShareSummaryNoBaseline {
		t.Fatalf("summary.code = %q, want %q", snap.Summary.Code, ShareSummaryNoBaseline)
	}
}

// 上周同日为 0：有基准但除不了 → has_baseline=true、percent=nil（不是 +Inf 也不是 0）。
func TestShareWeekCompareZeroBaseline(t *testing.T) {
	db, productID, metricID := shareSetup(t)
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 0, CreatedAt: shareLocalDayStart(7).Add(10 * time.Hour)})
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 30, Change: 30})

	snap, err := NewShareServiceWithDB(db).BuildSnapshot(productID)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	wc := snap.Metrics[0].WeekCompare
	if wc == nil || !wc.HasBaseline {
		t.Fatalf("上周同日有上报（值 0）时仍算有基准：%+v", wc)
	}
	if wc.LastWeek != 0 {
		t.Fatalf("last_week = %v, want 0", wc.LastWeek)
	}
	if wc.Percent != nil {
		t.Fatalf("基准为 0 时 percent 必须 nil（除不了，不能编一个 0%% 或 +Inf），实际 %v", *wc.Percent)
	}
	// 这种指标不能投票：汇总只能落到 no_baseline，而不是 all_up。
	if snap.Summary.Code != ShareSummaryNoBaseline {
		t.Fatalf("summary.code = %q, want %q：基准不可用的指标不能参与「在变好」的结论",
			snap.Summary.Code, ShareSummaryNoBaseline)
	}
}

// 有升有降：summary 必须是 mixed，并带上 up/down 计数。
func TestShareSummaryMixed(t *testing.T) {
	db, productID, metricID := shareSetup(t)
	second := models.Metric{ProductID: productID, Name: "退款率", Unit: "%", Type: "custom", Enabled: true}
	if err := db.Create(&second).Error; err != nil {
		t.Fatalf("create second metric: %v", err)
	}

	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 800, CreatedAt: shareLocalDayStart(7).Add(10 * time.Hour)})
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 1000, Change: 200})
	db.Create(&models.MetricReport{MetricID: second.ID, ProductID: productID, UserID: 1, Value: 40, CreatedAt: shareLocalDayStart(7).Add(10 * time.Hour)})
	db.Create(&models.MetricReport{MetricID: second.ID, ProductID: productID, UserID: 1, Value: 32, Change: -8})

	snap, err := NewShareServiceWithDB(db).BuildSnapshot(productID)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if snap.Summary.Code != ShareSummaryMixed {
		t.Fatalf("summary.code = %q, want %q：%+v", snap.Summary.Code, ShareSummaryMixed, snap.Summary)
	}
	if snap.Summary.Params["up"] != 1 || snap.Summary.Params["down"] != 1 {
		t.Fatalf("summary.params 应含 up=1/down=1：%+v", snap.Summary.Params)
	}
	if snap.Summary.Params["metrics"] != 2 {
		t.Fatalf("summary.params.metrics = %v, want 2", snap.Summary.Params["metrics"])
	}
}

// 分享页要对外人诚实：卡片必须带数据时效。三天前的数字在公开页上
// 不标「3 天前」，读的人会当成今天的现状；从没上报过的指标要标 never。
func TestShareSnapshotCarriesFreshness(t *testing.T) {
	db, productID, metricID := shareSetup(t)

	// 成单量：三天前上报过一次。
	old := time.Now().Add(-72 * time.Hour)
	if err := db.Create(&models.MetricReport{
		MetricID: metricID, ProductID: productID, UserID: 1, Value: 1200, CreatedAt: old,
	}).Error; err != nil {
		t.Fatalf("create old report: %v", err)
	}
	// 另一个指标：从未上报。
	empty := models.Metric{ProductID: productID, Name: "空指标", Unit: "个", Type: "custom", Enabled: true}
	if err := db.Create(&empty).Error; err != nil {
		t.Fatalf("create empty metric: %v", err)
	}

	svc := NewShareServiceWithDB(db)
	snap, err := svc.BuildSnapshot(productID)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if len(snap.Metrics) != 2 {
		t.Fatalf("expected 2 cards, got %d", len(snap.Metrics))
	}

	var withData, never *ShareMetric
	for i := range snap.Metrics {
		if snap.Metrics[i].Name == "成单量" {
			withData = &snap.Metrics[i]
		} else {
			never = &snap.Metrics[i]
		}
	}
	if withData == nil || never == nil {
		t.Fatalf("missing cards: %+v", snap.Metrics)
	}
	if withData.Freshness == nil || !withData.Freshness.Stale || withData.Freshness.Level != FreshnessLevelStale {
		t.Fatalf("3 天前的卡片必须 stale，got %+v", withData.Freshness)
	}
	if withData.Freshness.AgeHours == nil || *withData.Freshness.AgeHours < 71 {
		t.Fatalf("age hours wrong: %+v", withData.Freshness)
	}
	if never.Freshness == nil || never.Freshness.Level != FreshnessLevelNever || !never.Freshness.NeverReported {
		t.Fatalf("从未上报必须 never，got %+v", never.Freshness)
	}
}
