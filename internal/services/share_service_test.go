package services

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// shareSetup 建库并放一个带指标的产品。
func shareSetup(t *testing.T) (*gorm.DB, uint, uint) {
	t.Helper()
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := models.User{Username: "owner", Email: "owner@share.local", ApiToken: "tok-owner-share"}
	db.Create(&owner)
	product := models.Product{Name: "分享产品", OwnerID: owner.ID, Description: "对外展示", GithubRepo: "github.com/x/y", WebhookToken: "secret-webhook-token"}
	db.Create(&product)
	metric := models.Metric{ProductID: product.ID, Name: "成单量", Unit: "单", Type: "custom", Enabled: true, TargetValue: 2000}
	db.Create(&metric)
	return db, product.ID, metric.ID
}

// 分享快照必须能免登录取到，且绝不携带任何密钥/成员/通知配置。
func TestShareSnapshotHasNoSecrets(t *testing.T) {
	db, productID, metricID := shareSetup(t)
	db.Create(&models.ProductMember{ProductID: productID, UserID: 999})
	db.Create(&models.ProductNotification{ProductID: productID, Name: "私密渠道", Type: models.NotificationTypeWebHook, Enabled: true, Config: `{"url":"http://secret"}`})
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 1200})

	svc := NewShareServiceWithDB(db)
	snap, err := svc.BuildSnapshot(productID)
	if err != nil {
		t.Fatalf("build snapshot: %v", err)
	}

	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	body := string(raw)
	for _, forbidden := range []string{"secret-webhook-token", "private", "私密渠道", "WebhookToken", "webhook_token", "email", "api_token", "owner_id"} {
		if strings.Contains(strings.ToLower(body), strings.ToLower(forbidden)) {
			t.Fatalf("share snapshot leaked %q: %s", forbidden, body)
		}
	}

	if snap.Product.Name != "分享产品" || snap.Product.ID != productID {
		t.Fatalf("unexpected product in snapshot: %+v", snap.Product)
	}
	if len(snap.Metrics) != 1 || snap.Metrics[0].Value != 1200 {
		t.Fatalf("unexpected metrics: %+v", snap.Metrics)
	}
	if snap.GeneratedAt == "" {
		t.Fatal("snapshot should carry generated_at")
	}
}

// 7 天变化百分比按「7 天窗口最早一条的基线」计算，且无历史时为 nil 而不是 0。
func TestShareSnapshotComputesSevenDayChange(t *testing.T) {
	db, productID, metricID := shareSetup(t)

	sixDaysAgo := time.Now().AddDate(0, 0, -6)
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 800, Change: 0, CreatedAt: sixDaysAgo})
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 1000, Change: 200})

	svc := NewShareServiceWithDB(db)
	snap, err := svc.BuildSnapshot(productID)
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	m := snap.Metrics[0]
	if m.Value != 1000 {
		t.Fatalf("value should be the latest report, got %v", m.Value)
	}
	if m.ChangePercent7d == nil {
		t.Fatal("expected a 7-day percentage when history exists")
	}
	if got := *m.ChangePercent7d; got < 24.9 || got > 25.1 {
		t.Fatalf("want ~25%% growth from 800 to 1000, got %v", got)
	}
	if m.ProgressPercent != 50 {
		t.Fatalf("1000/2000 should be 50%%, got %v", m.ProgressPercent)
	}
	if m.Remaining != 1000 {
		t.Fatalf("remaining should be 1000, got %v", m.Remaining)
	}
}

func TestShareSnapshotNoHistoryLeavesPercentNil(t *testing.T) {
	db, productID, metricID := shareSetup(t)
	db.Create(&models.MetricReport{MetricID: metricID, ProductID: productID, UserID: 1, Value: 10})

	svc := NewShareServiceWithDB(db)
	snap, err := svc.BuildSnapshot(productID)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if snap.Metrics[0].ChangePercent7d != nil {
		t.Fatal("with a single data point there is no 7-day baseline; percentage must be nil, not 0")
	}
}

// 今日里程碑来自事件：TriggerDetail 里 Milestone>0 的才算；最多 3 条。
func TestShareSnapshotCollectsTodayMilestones(t *testing.T) {
	db, productID, metricID := shareSetup(t)

	metric := models.Metric{}
	db.First(&metric, metricID)

	outcomeJSON, _ := json.Marshal(models.TriggerOutcome{Status: models.TriggerStatusFired, Fired: []string{"突破提醒"}, Milestone: 2000})
	db.Create(&models.ScreenEvent{
		ProductID: productID, MetricID: metricID, EventType: "custom",
		Title: "突破 2,000！", OldValue: 1999, NewValue: 2000, Change: 1,
		TriggerDetail: string(outcomeJSON),
	})
	// 非里程碑事件不应出现在分享页。
	db.Create(&models.ScreenEvent{
		ProductID: productID, MetricID: metricID, EventType: "custom",
		Title: "普通增长", OldValue: 100, NewValue: 101, Change: 1,
	})
	// 昨天的事件不算今天。
	db.Create(&models.ScreenEvent{
		ProductID: productID, MetricID: metricID, EventType: "custom",
		Title: "昨天的里程碑", OldValue: 998, NewValue: 1000, Change: 2,
		TriggerDetail: `{"fired":true,"milestone":1000}`,
		CreatedAt:     time.Now().AddDate(0, 0, -1),
	})

	svc := NewShareServiceWithDB(db)
	snap, err := svc.BuildSnapshot(productID)
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	if len(snap.TodayMilestones) != 1 {
		t.Fatalf("want exactly today's 1 milestone, got %d: %+v", len(snap.TodayMilestones), snap.TodayMilestones)
	}
	if snap.TodayMilestones[0].Value != 2000 {
		t.Fatalf("milestone value should be 2000, got %v", snap.TodayMilestones[0].Value)
	}
	if snap.TodayMilestones[0].MetricName == "" {
		t.Fatal("milestone should carry the metric name")
	}
}

func TestShareSnapshotProductNotFound(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewShareServiceWithDB(db)
	if _, err := svc.BuildSnapshot(424242); err == nil {
		t.Fatal("expected not-found error for a missing product")
	} else if err != gorm.ErrRecordNotFound {
		t.Fatalf("expected gorm.ErrRecordNotFound, got %v", err)
	}
}

// 分享地址必须是稳定可拼的，不能把空 base 拼成 "//share/1"。
func TestShareURL(t *testing.T) {
	if got := ShareURL("", 7); got != "/share/7" {
		t.Fatalf("empty base should yield a relative path, got %q", got)
	}
	if got := ShareURL("https://gnr.example.com", 7); got != "https://gnr.example.com/share/7" {
		t.Fatalf("unexpected share url: %q", got)
	}
}
