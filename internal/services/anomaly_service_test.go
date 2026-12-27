package services

// 异常放大解释的验收测试：
//   - 变化量远大于历史典型 → spike，倍率与样本量正确；
//   - 有涨但远低于历史典型 → lower_than_expected；
//   - 在历史典型范围内 → typical；
//   - 历史样本不足 → insufficient_history，不编倍率；
//   - 下降/零变化 → not_applicable（下降有它自己的语义）；
//   - 事件视图（列表 / 收件箱 / 详情）都带上 anomaly。

import (
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// anomalySetup 建库 + 产品 + 指标，返回 db / productID / metricID。
func anomalySetup(t *testing.T) (*gorm.DB, uint, uint) {
	t.Helper()
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := models.User{Username: "anomaly-owner", Email: "anomaly@local", ApiToken: "tok-anomaly"}
	db.Create(&owner)
	product := models.Product{Name: "异常产品", OwnerID: owner.ID}
	db.Create(&product)
	metric := models.Metric{ProductID: product.ID, Name: "成单量", Unit: "单", Type: "custom", Enabled: true}
	db.Create(&metric)
	return db, product.ID, metric.ID
}

// seedHistory 写入 n 次历史变化（每次变化量都是 change），都在本次事件之前。
func seedHistory(t *testing.T, db *gorm.DB, metricID, productID uint, n int, change float64, at time.Time) {
	t.Helper()
	for i := 0; i < n; i++ {
		if err := db.Create(&models.MetricReport{
			MetricID: metricID, ProductID: productID, UserID: 1,
			Value:     100 + float64(i+1)*change,
			Change:    change,
			CreatedAt: at.Add(-time.Duration(i+1) * time.Hour),
		}).Error; err != nil {
			t.Fatalf("seed history: %v", err)
		}
	}
}

func anomalyEvent(metricID, productID uint, change float64, at time.Time) *models.ScreenEvent {
	return &models.ScreenEvent{
		ProductID: productID, MetricID: metricID,
		EventType: models.EventTypeMetricIncrease,
		OldValue:  100, NewValue: 100 + change, Change: change,
		TriggerDetail: `{"status":"fired","fired":["成单提醒"],"action_count":1}`,
		CreatedAt:     at,
	}
}

// 平时每次 +1，这次 +5 → spike，倍率 5，样本 8。
func TestAnomalySpike(t *testing.T) {
	db, productID, metricID := anomalySetup(t)
	now := time.Now()
	seedHistory(t, db, metricID, productID, 8, 1, now)

	event := anomalyEvent(metricID, productID, 5, now)
	got := NewAnomalyServiceWithDB(db).BuildAnomaly(event)
	if got == nil {
		t.Fatal("期望有异常结论")
	}
	if got.Code != AnomalySpike {
		t.Fatalf("code = %q, want %q（typical=%v ratio=%v）", got.Code, AnomalySpike, got.Baseline, got.Ratio)
	}
	if got.Ratio == nil || *got.Ratio != 5 {
		t.Fatalf("ratio = %v, want 5", got.Ratio)
	}
	if got.SampleSize != 8 {
		t.Fatalf("sample_size = %d, want 8", got.SampleSize)
	}
	if got.Direction != "up" {
		t.Fatalf("direction = %q, want up", got.Direction)
	}
}

// 平时每次 +6，这次 +1 → lower_than_expected（有涨，但远低于平时）。
func TestAnomalyLowerThanExpected(t *testing.T) {
	db, productID, metricID := anomalySetup(t)
	now := time.Now()
	seedHistory(t, db, metricID, productID, 10, 6, now)

	got := NewAnomalyServiceWithDB(db).BuildAnomaly(anomalyEvent(metricID, productID, 1, now))
	if got == nil {
		t.Fatal("期望有异常结论")
	}
	if got.Code != AnomalyDropOfExpected {
		t.Fatalf("code = %q, want %q（typical=%v ratio=%v）", got.Code, AnomalyDropOfExpected, got.Baseline, got.Ratio)
	}
}

// 平时每次 +10，这次 +12 → typical（在范围内，不制造焦虑）。
func TestAnomalyTypical(t *testing.T) {
	db, productID, metricID := anomalySetup(t)
	now := time.Now()
	seedHistory(t, db, metricID, productID, 10, 10, now)

	got := NewAnomalyServiceWithDB(db).BuildAnomaly(anomalyEvent(metricID, productID, 12, now))
	if got == nil {
		t.Fatal("期望有异常结论")
	}
	if got.Code != AnomalyTypical {
		t.Fatalf("code = %q, want %q", got.Code, AnomalyTypical)
	}
}

// 只有 3 次历史变化（<8）→ insufficient_history，且不给倍率。
func TestAnomalyInsufficientHistory(t *testing.T) {
	db, productID, metricID := anomalySetup(t)
	now := time.Now()
	seedHistory(t, db, metricID, productID, 3, 1, now)

	got := NewAnomalyServiceWithDB(db).BuildAnomaly(anomalyEvent(metricID, productID, 5, now))
	if got == nil {
		t.Fatal("期望有异常结论（样本不足也要说清是样本不足）")
	}
	if got.Code != AnomalyInsufficientHistory {
		t.Fatalf("code = %q, want %q", got.Code, AnomalyInsufficientHistory)
	}
	if got.Ratio != nil {
		t.Fatalf("样本不足不该给倍率：%v", *got.Ratio)
	}
	if got.SampleSize != 3 {
		t.Fatalf("sample_size = %d, want 3", got.SampleSize)
	}
	if got.Baseline != 1 {
		t.Fatalf("baseline = %v, want 1（典型变化仍要给）", got.Baseline)
	}
}

// 基准为 0：历史里从没有过正向变化（只有下降），「平时涨多少」无从谈起。
// 此时 Baseline 必须是 0、Ratio 必须是 nil —— 除以 0 算出来的倍数会把任何一次小涨
// 说成「无限倍异常」，那是最坏的一种编造。
func TestAnomalyZeroBaseline(t *testing.T) {
	db, productID, metricID := anomalySetup(t)
	now := time.Now()
	for i := 0; i < 12; i++ {
		if err := db.Create(&models.MetricReport{
			MetricID: metricID, ProductID: productID, UserID: 1,
			Value: 100, Change: -2,
			CreatedAt: now.Add(-time.Duration(i+1) * time.Hour),
		}).Error; err != nil {
			t.Fatalf("seed negative history: %v", err)
		}
	}

	got := NewAnomalyServiceWithDB(db).BuildAnomaly(anomalyEvent(metricID, productID, 5, now))
	if got == nil {
		t.Fatal("期望有结论（基准为 0 也要说清没基准）")
	}
	if got.Code != AnomalyInsufficientHistory {
		t.Fatalf("code = %q, want %q（基准为 0 不能下结论）", got.Code, AnomalyInsufficientHistory)
	}
	if got.Baseline != 0 {
		t.Fatalf("baseline = %v, want 0", got.Baseline)
	}
	if got.Ratio != nil {
		t.Fatalf("baseline 为 0 时不该有倍率：%v", *got.Ratio)
	}
}

// 下降/零变化 → not_applicable：掉量有它自己的语义，不叫「异常放大」。
func TestAnomalyNotApplicableForDecrease(t *testing.T) {
	db, productID, metricID := anomalySetup(t)
	now := time.Now()
	seedHistory(t, db, metricID, productID, 10, 5, now)

	for _, change := range []float64{-5, 0} {
		got := NewAnomalyServiceWithDB(db).BuildAnomaly(anomalyEvent(metricID, productID, change, now))
		if got == nil {
			t.Fatalf("change=%v：期望有结论", change)
		}
		if got.Code != AnomalyNotApplicable {
			t.Fatalf("change=%v code = %q, want %q", change, got.Code, AnomalyNotApplicable)
		}
	}
	if got := NewAnomalyServiceWithDB(db).BuildAnomaly(anomalyEvent(metricID, productID, -5, now)); got.Direction != "down" {
		t.Fatalf("direction = %q, want down", got.Direction)
	}
}

// 窗口外的历史不算样本（避免「三年前的高增长期」被当成「平时」）。
func TestAnomalyIgnoresOutOfWindowHistory(t *testing.T) {
	db, productID, metricID := anomalySetup(t)
	now := time.Now()
	seedHistory(t, db, metricID, productID, 10, 1, now.AddDate(0, 0, -40))

	got := NewAnomalyServiceWithDB(db).BuildAnomaly(anomalyEvent(metricID, productID, 5, now))
	if got == nil {
		t.Fatal("期望有结论")
	}
	if got.Code != AnomalyInsufficientHistory || got.SampleSize != 0 {
		t.Fatalf("窗口外历史不该算样本：code=%q sample=%d", got.Code, got.SampleSize)
	}
}

// 事件视图必须带上 anomaly：列表、收件箱两处都要，且与单条解释同一份结论。
func TestAnomalyAttachedToEventViews(t *testing.T) {
	db, productID, metricID := anomalySetup(t)
	now := time.Now()
	seedHistory(t, db, metricID, productID, 8, 1, now)
	event := anomalyEvent(metricID, productID, 5, now)
	if err := db.Create(event).Error; err != nil {
		t.Fatalf("create event: %v", err)
	}

	explainer := NewEventExplainerWithDB(db)
	view := explainer.ViewOf(event)
	if view.Anomaly == nil || view.Anomaly.Code != AnomalySpike {
		t.Fatalf("EventView anomaly = %+v, want spike", view.Anomaly)
	}

	inbox := explainer.BuildInboxViews([]CrossProductUnreadEvent{{
		ScreenEvent: *event,
		ProductName: "异常产品",
	}})
	if len(inbox) != 1 || inbox[0].Anomaly == nil || inbox[0].Anomaly.Code != AnomalySpike {
		t.Fatalf("InboxEventView anomaly = %+v, want spike", inbox[0].Anomaly)
	}

	views := explainer.BuildEventViews([]models.ScreenEvent{*event})
	if len(views) != 1 || views[0].Anomaly == nil || views[0].Anomaly.Code != AnomalySpike {
		t.Fatalf("EventView 批量 anomaly = %+v, want spike", views[0].Anomaly)
	}

	// 没有任何历史时视图仍要有结论（样本不足），不能静默成 nil ——
	// 否则用户会以为「这次没什么特别」，而实际是「历史太少看不出」。
	db2, p2, m2 := anomalySetup(t)
	explainer2 := NewEventExplainerWithDB(db2)
	ev2 := anomalyEvent(m2, p2, 5, now)
	if view2 := explainer2.ViewOf(ev2); view2.Anomaly == nil || view2.Anomaly.Code != AnomalyInsufficientHistory {
		t.Fatalf("无历史时 anomaly = %+v, want insufficient_history", view2.Anomaly)
	}
}
