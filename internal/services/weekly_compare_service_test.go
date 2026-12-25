package services

// 上周同日对比的验收测试：有基准时能给出差值与百分比、没有基准时明确说
// no_baseline 而不是编一个 0%、基准为 0 时不除零、边界日必须严格早于上周同日。

import (
	"testing"
	"time"
)

// 没有产品时直接返回 no_data，且 metrics 必须是空数组不是 nil（前端按 length 渲染）。
func TestWeekCompareNoProducts(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	got := NewWeeklyCompareServiceWithDB(db).BuildWeekCompare(nil, time.Now())
	if got.Code != WeekCompareNoData {
		t.Fatalf("code = %q, want %q", got.Code, WeekCompareNoData)
	}
	if got.Metrics == nil {
		t.Fatal("metrics 不能是 nil")
	}
	if got.ComparedCount != 0 {
		t.Fatalf("compared_count = %d, want 0", got.ComparedCount)
	}
}

// 有基准：8 天前 100、今天 150 → compared，change=50，percent=50。
func TestWeekCompareWithBaseline(t *testing.T) {
	db, productID, metricID := storySetup(t)
	now := time.Now()

	createStoryReport(t, db, metricID, productID, 100, now.AddDate(0, 0, -8))
	createStoryReport(t, db, metricID, productID, 150, now)

	got := NewWeeklyCompareServiceWithDB(db).BuildWeekCompare([]uint{productID}, now)
	if got.Code != WeekCompareHasData {
		t.Fatalf("code = %q, want %q", got.Code, WeekCompareHasData)
	}
	if got.ComparedCount != 1 {
		t.Fatalf("compared_count = %d, want 1", got.ComparedCount)
	}
	if len(got.Metrics) != 1 {
		t.Fatalf("metrics len = %d, want 1", len(got.Metrics))
	}
	m := got.Metrics[0]
	if m.Code != WeekMetricCompared {
		t.Fatalf("metric code = %q, want %q", m.Code, WeekMetricCompared)
	}
	if m.Current != 150 {
		t.Fatalf("current = %v, want 150", m.Current)
	}
	if m.LastWeek == nil || *m.LastWeek != 100 {
		t.Fatalf("last_week = %v, want 100", m.LastWeek)
	}
	if m.Change == nil || *m.Change != 50 {
		t.Fatalf("change = %v, want 50", m.Change)
	}
	if m.Percent == nil || *m.Percent != 50 {
		t.Fatalf("percent = %v, want 50", m.Percent)
	}
}

// 只有一周以内的数据：有当前值但找不到基准 → no_baseline，last_week 必须是 nil。
func TestWeekCompareNoBaseline(t *testing.T) {
	db, productID, metricID := storySetup(t)
	now := time.Now()

	// 3 天前才有第一条：上周同日那一刻还没有任何数据。
	createStoryReport(t, db, metricID, productID, 80, now.AddDate(0, 0, -3))
	createStoryReport(t, db, metricID, productID, 120, now)

	got := NewWeeklyCompareServiceWithDB(db).BuildWeekCompare([]uint{productID}, now)
	m := got.Metrics[0]
	if m.Code != WeekMetricNoBaseline {
		t.Fatalf("metric code = %q, want %q", m.Code, WeekMetricNoBaseline)
	}
	if m.LastWeek != nil {
		t.Fatalf("no_baseline 时 last_week 必须是 nil，实际 %v", *m.LastWeek)
	}
	if m.Percent != nil {
		t.Fatalf("no_baseline 时 percent 必须是 nil，实际 %v", *m.Percent)
	}
	if m.Current != 120 {
		t.Fatalf("current = %v, want 120", m.Current)
	}
	if got.ComparedCount != 0 {
		t.Fatalf("compared_count = %d, want 0", got.ComparedCount)
	}
	if got.Code != WeekCompareNoData {
		t.Fatalf("一个都比不出来时 code = %q, want %q", got.Code, WeekCompareNoData)
	}
}

// 基准为 0：绝对差值照给，但百分比无意义，必须是 nil（不能是 +Inf 或 0）。
func TestWeekCompareZeroBaselineHasNoPercent(t *testing.T) {
	db, productID, metricID := storySetup(t)
	now := time.Now()

	createStoryReport(t, db, metricID, productID, 0, now.AddDate(0, 0, -9))
	createStoryReport(t, db, metricID, productID, 30, now)

	got := NewWeeklyCompareServiceWithDB(db).BuildWeekCompare([]uint{productID}, now)
	m := got.Metrics[0]
	if m.Code != WeekMetricCompared {
		t.Fatalf("metric code = %q, want %q", m.Code, WeekMetricCompared)
	}
	if m.Percent != nil {
		t.Fatalf("基准为 0 时 percent 必须是 nil，实际 %v", *m.Percent)
	}
	if m.Change == nil || *m.Change != 30 {
		t.Fatalf("change = %v, want 30", m.Change)
	}
}

// 边界：上周同日结束之后（今天往前 6 天零点及以后）的数据不算基准。
func TestWeekCompareBoundaryExcludesSixDaysAgo(t *testing.T) {
	db, productID, metricID := storySetup(t)
	now := time.Now()
	nowLocal := now.In(time.Local)
	todayStart := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, nowLocal.Location())
	baselineEnd := todayStart.AddDate(0, 0, -6)

	// 恰好落在边界上（今天往前 6 天 00:00）：不属于「上周同日收盘」。
	createStoryReport(t, db, metricID, productID, 200, baselineEnd)
	createStoryReport(t, db, metricID, productID, 260, now)

	got := NewWeeklyCompareServiceWithDB(db).BuildWeekCompare([]uint{productID}, now)
	m := got.Metrics[0]
	if m.Code != WeekMetricNoBaseline {
		t.Fatalf("边界上的上报不该当基准，code = %q, want %q", m.Code, WeekMetricNoBaseline)
	}
}

// 只有边界前 1 秒的数据：应当被采用为基准，证明边界是严格小于。
func TestWeekCompareBoundaryIncludesOneSecondEarlier(t *testing.T) {
	db, productID, metricID := storySetup(t)
	now := time.Now()
	nowLocal := now.In(time.Local)
	todayStart := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, nowLocal.Location())
	baselineEnd := todayStart.AddDate(0, 0, -6)

	createStoryReport(t, db, metricID, productID, 200, baselineEnd.Add(-time.Second))
	createStoryReport(t, db, metricID, productID, 260, now)

	got := NewWeeklyCompareServiceWithDB(db).BuildWeekCompare([]uint{productID}, now)
	m := got.Metrics[0]
	if m.Code != WeekMetricCompared {
		t.Fatalf("边界前一秒的数据应当当基准，code = %q, want %q", m.Code, WeekMetricCompared)
	}
	if m.LastWeek == nil || *m.LastWeek != 200 {
		t.Fatalf("last_week = %v, want 200", m.LastWeek)
	}
}

// 一次都没上报的指标：code=no_data，current=0 且不带时间戳。
func TestWeekCompareMetricNeverReported(t *testing.T) {
	db, productID, _ := storySetup(t)
	got := NewWeeklyCompareServiceWithDB(db).BuildWeekCompare([]uint{productID}, time.Now())
	if len(got.Metrics) != 1 {
		t.Fatalf("metrics len = %d, want 1", len(got.Metrics))
	}
	m := got.Metrics[0]
	if m.Code != WeekMetricNoData {
		t.Fatalf("metric code = %q, want %q", m.Code, WeekMetricNoData)
	}
	if m.CurrentAt != nil || m.LastWeekAt != nil {
		t.Fatalf("无数据不该带时间戳: current_at=%v last_week_at=%v", m.CurrentAt, m.LastWeekAt)
	}
}
