package services

import "time"

// SampleNotificationData is the fixed preview payload every channel SendTest
// used to construct inline.
func SampleNotificationData(now time.Time) NotificationData {
	return NotificationData{
		MetricName:    "测试指标",
		ProductName:   "测试产品",
		OldValue:      "100",
		NewValue:      "150",
		Change:        "+50",
		ChangePercent: "50%",
		Timestamp:     now.Format("2006-01-02 15:04:05"),
	}
}
