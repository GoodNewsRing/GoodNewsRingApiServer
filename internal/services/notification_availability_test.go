package services

import (
	"fmt"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 手动测试结果落库后，统计接口必须能看到「最近一次测试结果」，
// 并据此给出可用性判定——这是回答「渠道是否真的可用」的核心。
func TestRecordManualTestAndStats(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	product := &models.Product{Name: "p", OwnerID: 1}
	db.Create(product)
	n := &models.ProductNotification{ProductID: product.ID, Name: "ch", Type: models.NotificationTypeWebHook, Enabled: true, Config: `{"url":"http://x"}`}
	db.Create(n)

	svc := NewNotificationRecordServiceWithDB(db)

	// 还没测试、也没真实记录 → unknown
	stats, err := svc.GetConfigStats(n.ID)
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if stats.Availability != models.AvailabilityUnknown {
		t.Fatalf("want unknown, got %s", stats.Availability)
	}

	// 测试失败 → broken，并带上错误原因
	if err := svc.RecordManualTest(n.ID, errFromString("invalid webhook")); err != nil {
		t.Fatalf("record: %v", err)
	}
	stats, _ = svc.GetConfigStats(n.ID)
	if stats.Availability != models.AvailabilityBroken {
		t.Fatalf("want broken, got %s", stats.Availability)
	}
	if stats.LastManualSuccess == nil || *stats.LastManualSuccess {
		t.Fatal("manual success flag should be false")
	}
	if stats.LastError == "" {
		t.Fatal("last error should be recorded")
	}

	// 再测试成功 → verified
	if err := svc.RecordManualTest(n.ID, nil); err != nil {
		t.Fatalf("record: %v", err)
	}
	stats, _ = svc.GetConfigStats(n.ID)
	if stats.Availability != models.AvailabilityVerified {
		t.Fatalf("want verified, got %s", stats.Availability)
	}
	if stats.LastManualSuccess == nil || !*stats.LastManualSuccess {
		t.Fatal("manual success flag should be true")
	}
}

// 真实发送失败后测试成功：仍以最晚一次（测试成功）为准 → verified。
func TestManualTestAfterRealFailure(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	product := &models.Product{Name: "p", OwnerID: 1}
	db.Create(product)
	n := &models.ProductNotification{ProductID: product.ID, Name: "ch", Type: models.NotificationTypeWebHook, Enabled: true, Config: `{"url":"http://x"}`}
	db.Create(n)

	// 一条真实失败记录
	db.Create(&models.NotificationRecord{
		NotificationConfigID: n.ID, Status: models.NotificationStatusFailed, ErrorMessage: "boom",
	})
	svc := NewNotificationRecordServiceWithDB(db)
	err := svc.RecordManualTest(n.ID, nil)
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	stats, _ := svc.GetConfigStats(n.ID)
	if stats.Availability != models.AvailabilityVerified {
		t.Fatalf("want verified, got %s", stats.Availability)
	}
}

func errFromString(s string) error { return fmt.Errorf("%s", s) }
