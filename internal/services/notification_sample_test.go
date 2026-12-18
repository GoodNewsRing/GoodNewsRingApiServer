package services

import (
	"testing"
	"time"
)

func TestSampleNotificationData(t *testing.T) {
	now := time.Date(2026, 10, 6, 15, 4, 5, 0, time.FixedZone("CST", 8*3600))
	got := SampleNotificationData(now)

	if got.MetricName != "测试指标" ||
		got.ProductName != "测试产品" ||
		got.OldValue != "100" ||
		got.NewValue != "150" ||
		got.Change != "+50" ||
		got.ChangePercent != "50%" ||
		got.Unit != "" ||
		got.Timestamp != "2026-10-06 15:04:05" {
		t.Fatalf("sample = %+v", got)
	}
}

func TestSampleResolveWebHookMethod(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{in: "", want: "POST"},
		{in: "POST", want: "POST"},
		{in: "GET", want: "GET"},
		{in: "get", want: "get"},
		{in: "PUT", want: "PUT"},
	}
	for _, tc := range cases {
		if got := ResolveWebHookMethod(tc.in); got != tc.want {
			t.Errorf("ResolveWebHookMethod(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
