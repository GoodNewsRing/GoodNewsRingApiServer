package services

// 动量预测的验收测试：速度在变快时判 accelerating、变慢判 decelerating、
// 两条互补的曲线判 steady、最近半窗完全不涨判 flat、样本不足时必须 no_data
// 而不编「加速 N%」、ETA 只在正速度时出现，且目标日能判是否按期达成。

import (
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// momentumSetup 建库 + 产品 + 指标（可带目标值与目标日）。
func momentumSetup(t *testing.T, targetValue float64, targetDate *time.Time) (*gorm.DB, uint, uint) {
	t.Helper()
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := models.User{Username: "momentum-owner", Email: "momentum@local", ApiToken: "tok-momentum"}
	db.Create(&owner)
	product := models.Product{Name: "动量产品", OwnerID: owner.ID}
	db.Create(&product)
	metric := models.Metric{
		ProductID: product.ID, Name: "成单量", Unit: "单", Type: "custom",
		Enabled: true, TargetValue: targetValue, TargetDate: targetDate,
	}
	db.Create(&metric)
	return db, product.ID, metric.ID
}

// createMomentumDay 在 daysAgo 天前（本地时间 12:00）写一条上报。daysAgo 从 1 起算，
// 1 = 昨天：动量窗口是「今天零点往前 14 个完整自然日」，今天不完整、不参与统计，
// 用 0 会写进今天而被窗口排除（这是服务刻意为之，不是漏算）。
func createMomentumDay(t *testing.T, db *gorm.DB, metricID, productID uint, value float64, daysAgo int) {
	t.Helper()
	now := time.Now().In(time.Local)
	day := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.Local).AddDate(0, 0, -daysAgo)
	if err := db.Create(&models.MetricReport{
		MetricID: metricID, ProductID: productID, UserID: 1,
		Value: value, Change: 0, CreatedAt: day,
	}).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}
}

// createMomentumLine 写一条连续曲线：从 daysAgo=days 那天开始，每天加 perDay，
// 一直写到昨天（daysAgo=1）。共 days 个样本。
func createMomentumLine(t *testing.T, db *gorm.DB, metricID, productID uint, start float64, perDay float64, days int) {
	t.Helper()
	value := start
	for i := days; i >= 1; i-- {
		createMomentumDay(t, db, metricID, productID, value, i)
		value += perDay
	}
}

func TestMomentumNoProducts(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	got := NewMomentumServiceWithDB(db).BuildMomentum(nil, time.Now())
	if got.Code != MomentumNoData {
		t.Fatalf("code = %q, want %q", got.Code, MomentumNoData)
	}
	if got.Metrics == nil {
		t.Fatal("metrics 不能是 nil：前端按 length 渲染")
	}
}

// momentumCurve 写一段逐日曲线：从 daysAgo=from 那天起每天加 perDay，写到 daysAgo=to（含）。
// from 必须大于 to（from 更早），保证每天只写一条、不互相覆盖。
func momentumCurve(t *testing.T, db *gorm.DB, metricID, productID uint, from, to int, start, perDay float64) {
	t.Helper()
	if from < to {
		t.Fatalf("momentumCurve 要求 from >= to（from=%d to=%d）", from, to)
	}
	value := start
	for i := from; i >= to; i-- {
		createMomentumDay(t, db, metricID, productID, value, i)
		value += perDay
	}
}

// 加速：前半段每天 +10、后半段每天 +30 → speed>prevSpeed，change=+200%。
func TestMomentumAccelerating(t *testing.T) {
	db, productID, metricID := momentumSetup(t, 0, nil)
	// 上半窗（14 天前 → 8 天前）每天 +10：100 → 160
	momentumCurve(t, db, metricID, productID, 14, 8, 100, 10)
	// 下半窗（7 天前 → 昨天）每天 +30：190 → 370
	momentumCurve(t, db, metricID, productID, 7, 1, 190, 30)

	got := NewMomentumServiceWithDB(db).BuildMomentum([]uint{productID}, time.Now())
	if got.Code != MomentumHasData {
		t.Fatalf("code = %q, want has_data（样本 14 天）", got.Code)
	}
	if len(got.Metrics) != 1 {
		t.Fatalf("metrics len = %d, want 1", len(got.Metrics))
	}
	m := got.Metrics[0]
	if m.Code != MomentumAccelerating {
		t.Fatalf("code = %q, want accelerating（prev=%v speed=%v sample=%d）", m.Code, m.PrevSpeed, m.Speed, m.SampleDays)
	}
	if m.Speed <= m.PrevSpeed {
		t.Fatalf("speed(%v) 应大于 prev(%v)", m.Speed, m.PrevSpeed)
	}
	if m.SpeedChange == nil || *m.SpeedChange < 1.0 {
		t.Fatalf("speed_change = %v, want >=1.0", m.SpeedChange)
	}
	// 下一档：370 → 400（默认整百）
	if m.NextMilestone != 400 {
		t.Fatalf("next_milestone = %v, want 400", m.NextMilestone)
	}
	// 速度为 +30/天，离 400 差 30 → 1 天
	if m.MilestoneEtaDays == nil || *m.MilestoneEtaDays != 1 {
		t.Fatalf("milestone_eta_days = %v, want 1", m.MilestoneEtaDays)
	}
}

// 失速：前半每天 +30、后半每天 +10 → decelerating。
func TestMomentumDecelerating(t *testing.T) {
	db, productID, metricID := momentumSetup(t, 0, nil)
	// 上半窗（14 天前 → 8 天前）每天 +30：100 → 280
	momentumCurve(t, db, metricID, productID, 14, 8, 100, 30)
	// 下半窗（7 天前 → 昨天）每天 +10：310 → 370
	momentumCurve(t, db, metricID, productID, 7, 1, 310, 10)

	got := NewMomentumServiceWithDB(db).BuildMomentum([]uint{productID}, time.Now())
	if len(got.Metrics) != 1 {
		t.Fatalf("metrics len = %d, want 1（skipped=%d）", len(got.Metrics), len(got.Skipped))
	}
	m := got.Metrics[0]
	if m.Code != MomentumDecelerating {
		t.Fatalf("code = %q, want decelerating（prev=%v speed=%v）", m.Code, m.PrevSpeed, m.Speed)
	}
	if m.Speed >= m.PrevSpeed {
		t.Fatalf("speed(%v) 应小于 prev(%v)", m.Speed, m.PrevSpeed)
	}
}

// 平稳：前后两半都每天 +20 → steady，speed_change 在容忍带内。
func TestMomentumSteady(t *testing.T) {
	db, productID, metricID := momentumSetup(t, 0, nil)
	createMomentumLine(t, db, metricID, productID, 100, 20, 14)

	got := NewMomentumServiceWithDB(db).BuildMomentum([]uint{productID}, time.Now())
	if len(got.Metrics) != 1 {
		t.Fatalf("metrics len = %d, want 1", len(got.Metrics))
	}
	m := got.Metrics[0]
	if m.Code != MomentumSteady {
		t.Fatalf("code = %q, want steady（prev=%v speed=%v change=%v）", m.Code, m.PrevSpeed, m.Speed, m.SpeedChange)
	}
	if m.SpeedChange == nil || *m.SpeedChange > momentumSteadyBand || *m.SpeedChange < -momentumSteadyBand {
		t.Fatalf("speed_change = %v, want 在 ±%.2f 内", m.SpeedChange, momentumSteadyBand)
	}
}

// 最近半窗完全不涨 → flat，且不给 ETA（速度 0 不能预测达成日）。
func TestMomentumFlatNoEta(t *testing.T) {
	db, productID, metricID := momentumSetup(t, 5000, nil)
	// 前 7 天在涨，后 7 天原地不动（同一天多次刷新同一值）。
	for i := 14; i >= 8; i-- {
		createMomentumDay(t, db, metricID, productID, 100+float64(14-i)*50, i)
	}
	for i := 7; i >= 1; i-- {
		createMomentumDay(t, db, metricID, productID, 400, i)
	}

	got := NewMomentumServiceWithDB(db).BuildMomentum([]uint{productID}, time.Now())
	if len(got.Metrics) != 1 {
		t.Fatalf("metrics len = %d, want 1", len(got.Metrics))
	}
	m := got.Metrics[0]
	if m.Code != MomentumFlat {
		t.Fatalf("code = %q, want flat（speed=%v prev=%v）", m.Code, m.Speed, m.PrevSpeed)
	}
	if m.Speed > 0 {
		t.Fatalf("flat 时 speed 不该为正：%v", m.Speed)
	}
	if m.EtaDays != nil {
		t.Fatalf("速度为 0 时不能预测 ETA：%v", m.EtaDays)
	}
	if m.Remaining == nil || *m.Remaining != 4600 {
		t.Fatalf("remaining = %v, want 4600（目标明确时仍要给差值）", m.Remaining)
	}
}

// 样本不足：只有 5 天数据 → 不进主列表、也不编结论。
func TestMomentumInsufficientSample(t *testing.T) {
	db, productID, metricID := momentumSetup(t, 0, nil)
	createMomentumLine(t, db, metricID, productID, 100, 50, 5)

	got := NewMomentumServiceWithDB(db).BuildMomentum([]uint{productID}, time.Now())
	if got.Code != MomentumNoData {
		t.Fatalf("code = %q, want no_data", got.Code)
	}
	if len(got.Metrics) != 0 {
		t.Fatalf("样本不足不该进主列表：%+v", got.Metrics)
	}
	if len(got.Skipped) != 1 || got.Skipped[0].SampleDays != 5 {
		t.Fatalf("skipped = %+v, want 1 条 sample_days=5", got.Skipped)
	}
	if got.Skipped[0].Current != 300 {
		t.Fatalf("skipped current = %v, want 300（仍要带上当前值）", got.Skipped[0].Current)
	}
}

// 目标 ETA 与是否按期：每天 +10、当前 100、目标 200 → 10 天；目标日 5 天后 → 赶不上。
func TestMomentumTargetEtaAndOnTrack(t *testing.T) {
	deadline := time.Now().In(time.Local).AddDate(0, 0, 5)
	db, productID, metricID := momentumSetup(t, 200, &deadline)
	createMomentumLine(t, db, metricID, productID, 0, 10, 11) // 0 → 100

	got := NewMomentumServiceWithDB(db).BuildMomentum([]uint{productID}, time.Now())
	if len(got.Metrics) != 1 {
		t.Fatalf("metrics len = %d, want 1（skipped=%d）", len(got.Metrics), len(got.Skipped))
	}
	m := got.Metrics[0]
	if m.Current != 100 {
		t.Fatalf("current = %v, want 100", m.Current)
	}
	if m.EtaDays == nil || *m.EtaDays != 10 {
		t.Fatalf("eta_days = %v, want 10", m.EtaDays)
	}
	if m.OnTrack == nil || *m.OnTrack {
		t.Fatalf("on_track = %v, want false（10 天 > 5 天期限）", m.OnTrack)
	}
}

// 已达成目标：不再给 ETA，也不再有 Remaining。
func TestMomentumTargetAlreadyReached(t *testing.T) {
	db, productID, metricID := momentumSetup(t, 50, nil)
	createMomentumLine(t, db, metricID, productID, 100, 5, 11)

	got := NewMomentumServiceWithDB(db).BuildMomentum([]uint{productID}, time.Now())
	if len(got.Metrics) != 1 {
		t.Fatalf("metrics len = %d, want 1", len(got.Metrics))
	}
	m := got.Metrics[0]
	if m.EtaDays != nil {
		t.Fatalf("已达成目标不该给 ETA：%v", m.EtaDays)
	}
	if m.Remaining != nil {
		t.Fatalf("已达成目标不该有 remaining：%v", *m.Remaining)
	}
	if !m.TargetReached {
		t.Fatalf("target_reached = false，want true（最新值 150 >= 目标 50）")
	}
	if m.TargetReachedAt == nil {
		t.Fatalf("达成后必须带达成时刻")
	}
	if m.TargetReachedValue == nil || *m.TargetReachedValue != 100 {
		t.Fatalf("target_reached_value = %v, want 100（首条达标上报的值）", m.TargetReachedValue)
	}
	if m.OnTrack != nil {
		t.Fatalf("达成后不该再给 on_track：%v", *m.OnTrack)
	}
}

// 达成后动量句说完成态，不再说「还差多少 / 几天后到」。
func TestMomentumSentenceTargetReached(t *testing.T) {
	at := time.Date(2026, 12, 20, 9, 0, 0, 0, time.Local)
	atStr := at.In(time.Local).Format(time.RFC3339)
	sentence := MomentumSentence(MomentumMetric{
		Code: MomentumSteady, MetricName: "成单量", ProductName: "动量产品", Unit: "单",
		Current: 150, Speed: 5, TargetValue: 100,
		TargetReached: true, TargetReachedAt: &atStr,
	})
	if strings.Contains(sentence, "天后达成目标") || strings.Contains(sentence, "还差") {
		t.Fatalf("达成后不该再说还差/几天后达成：%q", sentence)
	}
	if !strings.Contains(sentence, "已达成目标 100") {
		t.Fatalf("达成态必须说「已达成目标 100」：%q", sentence)
	}
	if !strings.Contains(sentence, "2026 年 12 月 20 日") {
		t.Fatalf("达成态要带达成日：%q", sentence)
	}
	if !strings.Contains(sentence, "当前 150单") {
		t.Fatalf("达成态要带当前值：%q", sentence)
	}
}

// 里程碑步长来自提醒配置：配了 1000 的提醒，下一档按 1000 算而不是整百。
func TestMomentumMilestoneStepFromAlert(t *testing.T) {
	db, productID, metricID := momentumSetup(t, 0, nil)
	createMomentumLine(t, db, metricID, productID, 100, 10, 11) // 100 → 200

	db.Create(&models.MetricAlert{
		MetricID: metricID, Name: "破千播报", AlertType: "audio", Enabled: true,
		TriggerCondition: `{"type":"milestone","milestone":1000}`,
	})

	got := NewMomentumServiceWithDB(db).BuildMomentum([]uint{productID}, time.Now())
	if len(got.Metrics) != 1 {
		t.Fatalf("metrics len = %d, want 1", len(got.Metrics))
	}
	if got.Metrics[0].NextMilestone != 1000 {
		t.Fatalf("next_milestone = %v, want 1000（步长来自里程碑提醒）", got.Metrics[0].NextMilestone)
	}
}
