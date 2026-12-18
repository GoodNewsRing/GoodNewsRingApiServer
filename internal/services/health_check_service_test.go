package services

import (
	"strings"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// TestHealthCheckFlagsZeroCooldownAndNoAlerts 体检必须抓出两类最典型的「配了不会响」：
// 无静默期的高频提醒、以及完全没有提醒的启用指标。
func TestHealthCheckFlagsZeroCooldownAndNoAlerts(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "health-owner")
	product := models.Product{Name: "体检产品", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)

	// 有提醒但无静默期。
	stars := models.Metric{ProductID: product.ID, Name: "Stars", Type: "github_star", Enabled: true}
	svc1MustCreate(t, db, &stars)
	if err := NewMetricAlertService().CreateAlert(&models.MetricAlert{
		MetricID: stars.ID, Name: "每涨就响", AlertType: "audio", Enabled: true,
		AudioFile: "builtin:gong", AudioType: string(models.AudioKindBuiltin),
		TriggerCondition: `{"type":"any"}`, CooldownMinutes: 0,
	}); err != nil {
		t.Fatalf("create alert: %v", err)
	}

	// 完全没有提醒的指标。
	orders := models.Metric{ProductID: product.ID, Name: "订单", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &orders)

	report, err := NewHealthCheckService().CheckProduct(product.ID, owner.ID)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	codes := map[string]bool{}
	for _, i := range report.Issues {
		codes[i.Code] = true
	}
	if !codes[HealthZeroCooldown] {
		t.Fatalf("missing zero-cooldown issue: %+v", report.Issues)
	}
	if !codes[HealthNoAlerts] {
		t.Fatalf("missing no-alerts issue: %+v", report.Issues)
	}
	if !codes[HealthNoNotifications] {
		t.Fatalf("missing no-notifications issue: %+v", report.Issues)
	}
	if report.Score >= 100 {
		t.Fatalf("score should drop below 100, got %d", report.Score)
	}
	for _, i := range report.Issues {
		if i.FixPath == "" {
			t.Fatalf("issue must carry a fix path: %+v", i)
		}
	}
}

// TestHealthCheckFlagsRepoWithoutMetric 绑了仓库却没 GitHub 指标 = 什么都没同步。
func TestHealthCheckFlagsRepoWithoutMetric(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "health-repo")
	product := models.Product{Name: "仓库产品", OwnerID: owner.ID, GithubRepo: "https://github.com/o/r"}
	svc1MustCreate(t, db, &product)

	report, err := NewHealthCheckService().CheckProduct(product.ID, owner.ID)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	found := false
	for _, i := range report.Issues {
		if i.Code == HealthRepoWithoutMetric {
			found = true
			if !strings.Contains(i.Message, "GitHub") {
				t.Fatalf("message should explain the repo mismatch: %q", i.Message)
			}
		}
	}
	if !found {
		t.Fatalf("repo-without-metric issue missing: %+v", report.Issues)
	}
}

// TestHealthCheckCleanProductScoresHigh 配齐且测过的产品不该被误报。
func TestHealthCheckCleanProductScoresHigh(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "health-clean")
	product := models.Product{Name: "干净产品", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "订单", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)
	svc1MustCreate(t, db, &models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: owner.ID, Value: 10})
	if err := NewMetricAlertService().CreateAlert(&models.MetricAlert{
		MetricID: metric.ID, Name: "增长提醒", AlertType: "audio", Enabled: true,
		AudioFile: "builtin:gong", AudioType: string(models.AudioKindBuiltin),
		TriggerCondition: `{"type":"any"}`, CooldownMinutes: 30,
	}); err != nil {
		t.Fatalf("create alert: %v", err)
	}
	if err := NewProductNotificationService().CreateNotification(&models.ProductNotification{
		ProductID: product.ID, Name: "微信", Type: models.NotificationTypeServerChan,
		Enabled: true, TriggerType: models.TriggerTypeAnyChange, Config: `{"send_key":"SCT-x"}`,
	}, owner.ID); err != nil {
		t.Fatalf("create notification: %v", err)
	}

	report, err := NewHealthCheckService().CheckProduct(product.ID, owner.ID)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	// custom 指标 + 有静默期 + 有数据 + 已配通知：只允许「渠道从未测试」这一类 info。
	for _, i := range report.Issues {
		if i.Code == HealthZeroCooldown || i.Code == HealthNoAlerts || i.Code == HealthNoNotifications || i.Code == HealthStaleMetric {
			t.Fatalf("clean product must not be flagged: %+v", i)
		}
	}
}
