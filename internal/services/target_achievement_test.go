package services

import (
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// createAchievementReport 在指定时刻写一条上报，用来构造「第一次跨过目标」的现场。
func createAchievementReport(t *testing.T, db *gorm.DB, metricID, productID uint, value float64, at time.Time) {
	t.Helper()
	if err := db.Create(&models.MetricReport{
		MetricID: metricID, ProductID: productID, UserID: 1,
		Value: value, Change: 0, CreatedAt: at,
	}).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}
}

// 没有目标值：不判定达成，也不带任何达成字段。
func TestTargetAchievementNoTarget(t *testing.T) {
	db, _, metricID := momentumSetup(t, 0, nil)
	var metric models.Metric
	if err := db.First(&metric, metricID).Error; err != nil {
		t.Fatalf("load metric: %v", err)
	}
	createAchievementReport(t, db, metricID, metric.ProductID, 999, time.Now())

	got := NewTargetAchievementServiceWithDB(db).Of(&metric)
	if got.Reached {
		t.Fatalf("未设目标不该判定达成：%+v", got)
	}
	if got.ReachedAt != nil || got.ReachedValue != nil {
		t.Fatalf("未设目标不该带达成信息：%+v", got)
	}
	if got.Target != 0 {
		t.Fatalf("target = %v, want 0", got.Target)
	}
}

// 有目标但没跨过：reached=false，也不给时刻。
func TestTargetAchievementNotYetReached(t *testing.T) {
	db, _, metricID := momentumSetup(t, 2000, nil)
	var metric models.Metric
	db.First(&metric, metricID)
	createAchievementReport(t, db, metricID, metric.ProductID, 1800, time.Now())

	got := NewTargetAchievementServiceWithDB(db).Of(&metric)
	if got.Reached {
		t.Fatalf("1800 < 目标 2000 不该判定达成：%+v", got)
	}
	if got.Target != 2000 {
		t.Fatalf("target = %v, want 2000", got.Target)
	}
}

// 跨过目标值：ReachedAt 是**第一次**达标那条上报的时刻，ReachedValue 是那条的值。
//
// 判定口径与提醒的 TriggerConditionTypeTarget 一致：存在一次「旧值 < 目标、新值 >= 目标」
// 的向上跨越，就等价于「最新值 >= 目标」（两者都靠这条首条达标上报定位）。
func TestTargetAchievementReachedKeepsFirstCrossing(t *testing.T) {
	db, _, metricID := momentumSetup(t, 2000, nil)
	var metric models.Metric
	db.First(&metric, metricID)

	base := time.Date(2027, 1, 1, 12, 0, 0, 0, time.Local)
	createAchievementReport(t, db, metricID, metric.ProductID, 1900, base.Add(-24*time.Hour))
	createAchievementReport(t, db, metricID, metric.ProductID, 2050, base) // 第一条达标
	createAchievementReport(t, db, metricID, metric.ProductID, 2600, base.Add(24*time.Hour))

	got := NewTargetAchievementServiceWithDB(db).Of(&metric)
	if !got.Reached {
		t.Fatalf("最新值 2600 >= 目标 2000 应判定达成：%+v", got)
	}
	if got.ReachedAt == nil || !got.ReachedAt.Equal(base) {
		t.Fatalf("reached_at = %v, want %v（第一条达标上报，而不是最后一次）", got.ReachedAt, base)
	}
	if got.ReachedValue == nil || *got.ReachedValue != 2050 {
		t.Fatalf("reached_value = %v, want 2050（跨越那一刻实际到的值）", got.ReachedValue)
	}
}

// 重复上报不重复判定：同一条达标上报重复落两次，达成时刻仍是那一个，不会往后挪。
func TestTargetAchievementDuplicateReportDoesNotMoveReachedAt(t *testing.T) {
	db, _, metricID := momentumSetup(t, 100, nil)
	var metric models.Metric
	db.First(&metric, metricID)

	base := time.Date(2026, 12, 20, 9, 0, 0, 0, time.Local)
	createAchievementReport(t, db, metricID, metric.ProductID, 120, base)
	createAchievementReport(t, db, metricID, metric.ProductID, 120, base) // 同值重复
	createAchievementReport(t, db, metricID, metric.ProductID, 150, base.Add(48*time.Hour))

	got := NewTargetAchievementServiceWithDB(db).Of(&metric)
	if !got.Reached {
		t.Fatalf("应判定达成：%+v", got)
	}
	if got.ReachedAt == nil || !got.ReachedAt.Equal(base) {
		t.Fatalf("reached_at = %v, want %v（重复上报不该改变达成时刻）", got.ReachedAt, base)
	}
}

// 达标后回落：最近一次上报低于目标值 → 现在并未达成，不对外说「已达成」。
//
// 这是刻意的：卡片/战报说的是「当下事实」，值掉回去了还挂「已达成」就是骗人。
func TestTargetAchievementFallsBackBelowTarget(t *testing.T) {
	db, _, metricID := momentumSetup(t, 100, nil)
	var metric models.Metric
	db.First(&metric, metricID)

	base := time.Date(2026, 12, 20, 9, 0, 0, 0, time.Local)
	createAchievementReport(t, db, metricID, metric.ProductID, 130, base)
	createAchievementReport(t, db, metricID, metric.ProductID, 90, base.Add(24*time.Hour))

	got := NewTargetAchievementServiceWithDB(db).Of(&metric)
	if got.Reached {
		t.Fatalf("最新值 90 < 目标 100 不该判定达成：%+v", got)
	}
}
