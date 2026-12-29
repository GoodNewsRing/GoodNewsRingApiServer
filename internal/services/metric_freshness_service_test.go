package services

// 指标数据时效的验收测试：从未上报、刚刚上报、刚好卡在阈值两侧、
// 未来时间（时钟偏差）、汇总时的「最老一条」都要给出确定答案。

import (
	"testing"
	"time"
)

func TestComputeFreshnessNeverReported(t *testing.T) {
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	f := ComputeFreshness(nil, now)
	if !f.Stale || !f.NeverReported {
		t.Fatalf("never reported must be stale+never, got %+v", f)
	}
	if f.Level != FreshnessLevelNever {
		t.Fatalf("level = %q, want never", f.Level)
	}
	if f.LastReportAt != nil || f.AgeHours != nil {
		t.Fatalf("never reported must not carry time, got %+v", f)
	}
}

func TestComputeFreshnessZeroTimeIsNever(t *testing.T) {
	now := time.Now()
	var zero time.Time
	f := ComputeFreshness(&zero, now)
	if !f.NeverReported {
		t.Fatalf("zero time must be never reported, got %+v", f)
	}
}

func TestComputeFreshnessFresh(t *testing.T) {
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	at := now.Add(-3*time.Hour - 12*time.Minute)
	f := ComputeFreshness(&at, now)
	if f.Stale || f.NeverReported {
		t.Fatalf("3h old must be fresh, got %+v", f)
	}
	if f.Level != FreshnessLevelFresh {
		t.Fatalf("level = %q, want fresh", f.Level)
	}
	if f.AgeHours == nil || *f.AgeHours != 3.2 {
		t.Fatalf("age hours = %v, want 3.2", f.AgeHours)
	}
}

func TestComputeFreshnessThresholdEdges(t *testing.T) {
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)

	// 差一分钟到 24 小时：还没过期，不该提前判陈旧。
	justUnder := now.Add(-MetricStaleThreshold + time.Minute)
	if f := ComputeFreshness(&justUnder, now); f.Stale {
		t.Fatalf("just under threshold must be fresh, got %+v", f)
	}

	// 刚好 24 小时：按 >= 判陈旧，边界归属「不能当现值」这一侧。
	exactly := now.Add(-MetricStaleThreshold)
	f := ComputeFreshness(&exactly, now)
	if !f.Stale || f.Level != FreshnessLevelStale {
		t.Fatalf("exactly at threshold must be stale, got %+v", f)
	}
	if f.AgeHours == nil || *f.AgeHours != 24 {
		t.Fatalf("age hours = %v, want 24", f.AgeHours)
	}
}

func TestComputeFreshnessFutureTime(t *testing.T) {
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	future := now.Add(2 * time.Hour)
	f := ComputeFreshness(&future, now)
	if f.Stale {
		t.Fatalf("future timestamp must not be stale, got %+v", f)
	}
	if f.AgeHours == nil || *f.AgeHours != 0 {
		t.Fatalf("future timestamp age must clamp to 0, got %v", f.AgeHours)
	}
}

func TestSummarizeFreshness(t *testing.T) {
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	fresh := now.Add(-1 * time.Hour)
	threeDays := now.Add(-72 * time.Hour)
	fiveDays := now.Add(-120 * time.Hour)

	items := []MetricFreshness{
		ComputeFreshness(&fresh, now),
		ComputeFreshness(&threeDays, now),
		ComputeFreshness(&fiveDays, now),
		ComputeFreshness(nil, now),
	}
	s := SummarizeFreshness(items)
	if s.Total != 4 || s.StaleCount != 3 || s.NeverCount != 1 {
		t.Fatalf("summary counts wrong: %+v", s)
	}
	if s.OldestAge == nil || *s.OldestAge != 120 {
		t.Fatalf("oldest age = %v, want 120", s.OldestAge)
	}
	if s.Worst == nil || s.Worst.AgeHours == nil || *s.Worst.AgeHours != 120 {
		t.Fatalf("worst item wrong: %+v", s.Worst)
	}
}

func TestSummarizeFreshnessAllFresh(t *testing.T) {
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	recent := now.Add(-10 * time.Minute)
	s := SummarizeFreshness([]MetricFreshness{ComputeFreshness(&recent, now)})
	if s.StaleCount != 0 || s.Worst != nil {
		t.Fatalf("all fresh must have no worst, got %+v", s)
	}
}
