package models

import (
	"testing"
	"time"
)

func ptrTime(t time.Time) *time.Time { return &t }
func ptrBool(b bool) *bool           { return &b }

func TestDetermineAvailability(t *testing.T) {
	now := time.Now()
	base := NotificationStats{}
	base.DetermineAvailability()
	if base.Availability != AvailabilityUnknown {
		t.Fatalf("no record should be unknown, got %s", base.Availability)
	}

	// 只有手动测试成功 → verified
	s := NotificationStats{LastManualAt: ptrTime(now), LastManualSuccess: ptrBool(true)}
	s.DetermineAvailability()
	if s.Availability != AvailabilityVerified {
		t.Fatalf("want verified, got %s", s.Availability)
	}

	// 手动测试失败、之后无成功 → broken
	s = NotificationStats{LastManualAt: ptrTime(now), LastManualSuccess: ptrBool(false)}
	s.DetermineAvailability()
	if s.Availability != AvailabilityBroken {
		t.Fatalf("want broken, got %s", s.Availability)
	}

	// 手动成功后又有更晚的真实失败 → degraded
	s = NotificationStats{
		LastManualAt:      ptrTime(now.Add(-10 * time.Minute)),
		LastManualSuccess: ptrBool(true),
		LastSuccessAt:     ptrTime(now.Add(-9 * time.Minute)),
		LastFailureAt:     ptrTime(now),
	}
	s.DetermineAvailability()
	if s.Availability != AvailabilityDegraded {
		t.Fatalf("want degraded, got %s", s.Availability)
	}

	// 手动失败但之后真实成功 → ok（最晚一次证据是成功）
	s = NotificationStats{
		LastManualAt:      ptrTime(now.Add(-10 * time.Minute)),
		LastManualSuccess: ptrBool(false),
		LastSuccessAt:     ptrTime(now),
	}
	s.DetermineAvailability()
	if s.Availability != AvailabilityOK {
		t.Fatalf("want ok, got %s", s.Availability)
	}

	// 只有真实成功 → ok；真实成功后又失败 → degraded
	s = NotificationStats{LastSuccessAt: ptrTime(now)}
	s.DetermineAvailability()
	if s.Availability != AvailabilityOK {
		t.Fatalf("want ok, got %s", s.Availability)
	}
	s = NotificationStats{LastSuccessAt: ptrTime(now.Add(-5 * time.Minute)), LastFailureAt: ptrTime(now)}
	s.DetermineAvailability()
	if s.Availability != AvailabilityDegraded {
		t.Fatalf("want degraded, got %s", s.Availability)
	}

	// 只有真实失败 → broken
	s = NotificationStats{LastFailureAt: ptrTime(now)}
	s.DetermineAvailability()
	if s.Availability != AvailabilityBroken {
		t.Fatalf("want broken, got %s", s.Availability)
	}
}
