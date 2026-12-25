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
