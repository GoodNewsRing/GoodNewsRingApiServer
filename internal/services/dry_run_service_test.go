package services

import (
	"strings"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// newDryRunFixture 建一个带 GitHub 指标与「任意增长」提醒的产品。
func newDryRunFixture(t *testing.T, suffix string) (uint, uint) {
	t.Helper()
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, suffix)

	product := models.Product{Name: "dry-" + suffix, OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)

	stars := models.Metric{ProductID: product.ID, Name: "Stars", Type: "github_star", Unit: "个", Enabled: true}
	svc1MustCreate(t, db, &stars)

	alert := models.MetricAlert{
		MetricID: stars.ID, Name: "增长敲锣", AlertType: "audio", Enabled: true,
		AudioFile: "builtin:gong", AudioType: string(models.AudioKindBuiltin),
		TriggerCondition: `{"type":"any"}`,
	}
	if err := NewMetricAlertService().CreateAlert(&alert); err != nil {
		t.Fatalf("create alert: %v", err)
	}
	return product.ID, stars.ID
}

// TestDryRunMatchesAnyGrowthAlert 试响必须复用正式求值：任意增长类提醒应命中并给出动作。
func TestDryRunMatchesAnyGrowthAlert(t *testing.T) {
	_, metricID := newDryRunFixture(t, "dry-hit")

	res, err := NewDryRunService().DryRun(DryRunRequest{MetricID: metricID})
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if res.Change <= 0 {
		t.Fatalf("default dry run should construct a growth, got change=%v", res.Change)
	}
	if len(res.Alerts) != 1 || !res.Alerts[0].Matched {
		t.Fatalf("alert should match: %+v", res.Alerts)
	}
	if len(res.Alerts[0].Actions) == 0 {
		t.Fatalf("matched alert must carry actions: %+v", res.Alerts[0])
	}
	if res.Alerts[0].Actions[0].Kind != models.ClientActionSound {
		t.Fatalf("audio alert should produce a sound action, got %+v", res.Alerts[0].Actions)
	}
}

// TestDryRunDoesNotWriteReportsOrTrigger 核心取舍：试响不能写上报记录，
// 也不能刷新静默期（否则用户试响一次，真实增长会被静默掉）。
func TestDryRunDoesNotWriteReportsOrTrigger(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "dry-side")
	product := models.Product{Name: "dry-side", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)
	stars := models.Metric{ProductID: product.ID, Name: "Stars", Type: "github_star", Enabled: true}
	svc1MustCreate(t, db, &stars)
	alert := models.MetricAlert{
		MetricID: stars.ID, Name: "增长敲锣", AlertType: "audio", Enabled: true,
		AudioFile: "builtin:gong", AudioType: string(models.AudioKindBuiltin),
		TriggerCondition: `{"type":"any"}`, CooldownMinutes: 30,
	}
	if err := NewMetricAlertService().CreateAlert(&alert); err != nil {
		t.Fatalf("create alert: %v", err)
	}
	// 先有一条真实上报作为基准，便于验证「试响不改基准」。
	svc1MustCreate(t, db, &models.MetricReport{
		MetricID: stars.ID, ProductID: product.ID, UserID: owner.ID, Value: 100,
	})

	if _, err := NewDryRunService().DryRun(DryRunRequest{MetricID: stars.ID}); err != nil {
		t.Fatalf("dry run: %v", err)
	}

	var reportCount int64
	db.Model(&models.MetricReport{}).Where("metric_id = ?", stars.ID).Count(&reportCount)
	if reportCount != 1 {
		t.Fatalf("dry run must not write reports, got %d", reportCount)
	}

	var reloaded models.MetricAlert
	db.First(&reloaded, alert.ID)
	if reloaded.LastTriggeredAt != nil {
		t.Fatalf("dry run must not mark the alert as triggered: %v", reloaded.LastTriggeredAt)
	}

	// 试响后立刻做一次真实上报：不能被「试响造成的静默期」挡住。
	if err := NewMetricService().ReportMetric(&models.MetricReport{
		MetricID: stars.ID, ProductID: product.ID, UserID: owner.ID, Value: 110,
	}); err != nil {
		t.Fatalf("report: %v", err)
	}
	db.First(&reloaded, alert.ID)
	if reloaded.LastTriggeredAt == nil {
		t.Fatal("a real growth after a dry run must still fire the alert")
	}
}

// TestDryRunNotificationRendersButDoesNotSend 通知默认只渲染：标题/内容可见，但不真发。
func TestDryRunNotificationRendersButDoesNotSend(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "dry-notify")
	product := models.Product{Name: "dry-notify", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "订单", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)

	notification := models.ProductNotification{
		ProductID: product.ID, Name: "星标微信", Type: models.NotificationTypeServerChan,
		Enabled: true, TriggerType: models.TriggerTypeAnyChange,
		Config: `{"send_key":"SCT-test"}`,
	}
	if err := NewProductNotificationService().CreateNotification(&notification, owner.ID); err != nil {
		t.Fatalf("create notification: %v", err)
	}

	res, err := NewDryRunService().DryRun(DryRunRequest{MetricID: metric.ID})
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if len(res.Notifications) != 1 {
		t.Fatalf("want 1 notification, got %+v", res.Notifications)
	}
	n := res.Notifications[0]
	if !n.Matched {
		t.Fatalf("any_change notification should match: %+v", n)
	}
	if n.Title == "" || n.Content == "" {
		t.Fatalf("dry run must render title/content: %+v", n)
	}
	if n.Sent {
		t.Fatal("dry run must not actually send unless explicitly asked")
	}
	// 不发送就不应产生通知记录。
	var records int64
	db.Model(&models.NotificationRecord{}).Where("notification_config_id = ?", notification.ID).Count(&records)
	if records != 0 {
		t.Fatalf("dry run must not create notification records, got %d", records)
	}
}

// TestDryRunReportsUnconfiguredProduct 没配提醒/通知时要明确告诉用户「不会响」。
func TestDryRunReportsUnconfiguredProduct(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "dry-empty")
	product := models.Product{Name: "dry-empty", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "裸指标", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)

	res, err := NewDryRunService().DryRun(DryRunRequest{MetricID: metric.ID})
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if len(res.Alerts) != 0 {
		t.Fatalf("no alerts expected, got %+v", res.Alerts)
	}
	joined := strings.Join(res.Warnings, "；")
	if !strings.Contains(joined, "没有配置任何提醒") || !strings.Contains(joined, "没有配置任何通知渠道") {
		t.Fatalf("warnings must explain silence, got %q", joined)
	}
}

// TestDryRunRejectsDisabledMetric 禁用指标不会产生任何动作，试响应直接拒绝而不是给出假结果。
func TestDryRunRejectsDisabledMetric(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "dry-off")
	product := models.Product{Name: "dry-off", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)
	// GORM 会把 false 当零值并应用 default:true，禁用必须在落库后显式更新。
	metric := models.Metric{ProductID: product.ID, Name: "停用", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)
	if err := db.Model(&models.Metric{}).Where("id = ?", metric.ID).Update("enabled", false).Error; err != nil {
		t.Fatalf("disable metric: %v", err)
	}

	if _, err := NewDryRunService().DryRun(DryRunRequest{MetricID: metric.ID}); err == nil {
		t.Fatal("disabled metric must be rejected")
	}
}
