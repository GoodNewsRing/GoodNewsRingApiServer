package services

import (
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// TestBuildDigestSummarizesYesterday 摘要必须是「涨了多少」，而不是「上报了几条」。
func TestBuildDigestSummarizesYesterday(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "digest-owner")
	product := models.Product{Name: "摘要产品", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)
	stars := models.Metric{ProductID: product.ID, Name: "Stars", Type: "github_star", Unit: "个", Enabled: true}
	svc1MustCreate(t, db, &stars)

	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.Local)
	yesterday := now.AddDate(0, 0, -1)
	dayStart := time.Date(yesterday.Year(), yesterday.Month(), yesterday.Day(), 0, 0, 0, 0, time.Local)

	// 前天：100；昨天：130。摘要应写「↑ 30 个」。
	svc1MustCreate(t, db, &models.MetricReport{
		MetricID: stars.ID, ProductID: product.ID, UserID: owner.ID,
		Value: 100, CreatedAt: dayStart.AddDate(0, 0, -1),
	})
	svc1MustCreate(t, db, &models.MetricReport{
		MetricID: stars.ID, ProductID: product.ID, UserID: owner.ID,
		Value: 130, CreatedAt: dayStart.Add(10 * time.Hour),
	})

	res, err := NewDigestService().BuildDigest(product.ID, now)
	if err != nil {
		t.Fatalf("build digest: %v", err)
	}
	if res.GrownMetrics != 1 {
		t.Fatalf("grown = %d, want 1", res.GrownMetrics)
	}
	if !strings.Contains(res.Content, "↑") || !strings.Contains(res.Content, "30") {
		t.Fatalf("digest must report the delta, got:\n%s", res.Content)
	}
	if !strings.Contains(res.Content, "Stars") {
		t.Fatalf("metric name missing:\n%s", res.Content)
	}
}

// TestDigestDueProductsMatchesConfiguredTime 到点判定按 HH:MM 精确匹配，
// 只对 digest_enabled 且 enabled 的渠道生效。
func TestDigestDueProductsMatchesConfiguredTime(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "digest-due")
	product := models.Product{Name: "到点产品", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)

	n := models.ProductNotification{
		ProductID: product.ID, Name: "微信摘要", Type: models.NotificationTypeServerChan,
		Enabled: true, TriggerType: models.TriggerTypeAnyChange,
		Config: `{"send_key":"SCT-x"}`, DigestEnabled: true, DigestTime: "09:00",
	}
	if err := db.Create(&n).Error; err != nil {
		t.Fatalf("create notification: %v", err)
	}

	svc := NewDigestService()
	now := time.Date(2026, 12, 19, 9, 0, 30, 0, time.Local)
	dues, err := svc.DigestDueProducts(now)
	if err != nil {
		t.Fatalf("due: %v", err)
	}
	if len(dues) != 1 || dues[0] != product.ID {
		t.Fatalf("dues = %v, want [%d]", dues, product.ID)
	}

	// 不同分钟不应命中。
	dues, _ = svc.DigestDueProducts(now.Add(2 * time.Minute))
	if len(dues) != 0 {
		t.Fatalf("wrong minute must not match, got %v", dues)
	}

	// 关掉摘要开关后不再命中。
	db.Model(&models.ProductNotification{}).Where("id = ?", n.ID).Update("digest_enabled", false)
	dues, _ = svc.DigestDueProducts(now)
	if len(dues) != 0 {
		t.Fatalf("disabled digest must not match, got %v", dues)
	}
}

// TestDigestNumbersHaveThousandsSeparator 摘要里最忌讳裸浮点与一长串数字。
func TestDigestNumbersHaveThousandsSeparator(t *testing.T) {
	if got := formatDigestNumber(1234567); got != "1,234,567" {
		t.Fatalf("thousands = %q", got)
	}
	if got := formatDigestNumber(12.5); got != "12.50" {
		t.Fatalf("decimal = %q", got)
	}
	if got := formatDigestNumber(0); got != "0" {
		t.Fatalf("zero = %q", got)
	}
}

// 昨天跨过整百/整千档位时，摘要里要单独高亮「🎉 突破 N」，
// 且与提醒播报用同一个 MilestoneValue 口径。
func TestBuildDigestHighlightsMilestone(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "digest-milestone")
	product := models.Product{Name: "里程碑产品", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)
	stars := models.Metric{ProductID: product.ID, Name: "Stars", Type: "github_star", Unit: "个", Enabled: true}
	svc1MustCreate(t, db, &stars)

	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.Local)
	yesterday := now.AddDate(0, 0, -1)
	dayStart := time.Date(yesterday.Year(), yesterday.Month(), yesterday.Day(), 0, 0, 0, 0, time.Local)
	svc1MustCreate(t, db, &models.MetricReport{MetricID: stars.ID, ProductID: product.ID, UserID: owner.ID,
		Value: 1990, CreatedAt: dayStart.AddDate(0, 0, -1)})
	svc1MustCreate(t, db, &models.MetricReport{MetricID: stars.ID, ProductID: product.ID, UserID: owner.ID,
		Value: 2010, CreatedAt: dayStart.Add(10 * time.Hour)})

	res, err := NewDigestService().BuildDigest(product.ID, now)
	if err != nil {
		t.Fatalf("build digest: %v", err)
	}
	if res.MilestonesCrossed != 1 {
		t.Fatalf("milestones_crossed = %d, want 1", res.MilestonesCrossed)
	}
	if !strings.Contains(res.Content, "🎉") || !strings.Contains(res.Content, "2,000") {
		t.Fatalf("digest should highlight crossing 2,000, got:\n%s", res.Content)
	}

	// 不跨档位时不高亮：用一个独立产品，昨天从 2010 涨到 2050（无新档位）。
	product2 := models.Product{Name: "无里程碑", OwnerID: owner.ID, WebhookToken: "tok-digest-2"}
	svc1MustCreate(t, db, &product2)
	m2 := models.Metric{ProductID: product2.ID, Name: "Views", Type: "custom", Unit: "次", Enabled: true}
	svc1MustCreate(t, db, &m2)
	svc1MustCreate(t, db, &models.MetricReport{MetricID: m2.ID, ProductID: product2.ID, UserID: owner.ID,
		Value: 2010, CreatedAt: dayStart.AddDate(0, 0, -1)})
	svc1MustCreate(t, db, &models.MetricReport{MetricID: m2.ID, ProductID: product2.ID, UserID: owner.ID,
		Value: 2050, CreatedAt: dayStart.Add(10 * time.Hour)})
	res2, _ := NewDigestService().BuildDigest(product2.ID, now)
	if res2.MilestonesCrossed != 0 || strings.Contains(res2.Content, "🎉") {
		t.Fatalf("crossing no milestone must not highlight, got:\n%s", res2.Content)
	}
}
