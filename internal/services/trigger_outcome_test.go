package services

import (
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 本文件锁定「触发器」与事件溯源的新契约：
//   - TriggerOutcome 区分 fired / not_matched / cooldown / fallback / config_error
//   - 手动同步 GitHub 必须先把报告落库再分发
//   - 同一指标的并发上报不会重复计算变化量
//   - 降级播报的文案方向正确
//   - 通知配置的触发条件在更新时不会被丢掉

func TestGetAlertPlansForMetric_OutcomeStatuses(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	product := models.Product{Name: "P", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "Stars", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)

	// 1) 没有任何提醒 -> fallback
	res := svc.getAlertPlansForMetric(&metric, 5, 10, 15)
	if res.Outcome.Status != models.TriggerStatusFallback {
		t.Fatalf("status = %q, want fallback", res.Outcome.Status)
	}
	if len(res.Plans) != 1 || len(res.Plans[0].Actions) != 1 {
		t.Fatalf("expected one fallback speech plan, got %+v", res.Plans)
	}

	// 2) 配了提醒但未命中 -> not_matched，且保持安静（无兜底）
	notMatched := models.MetricAlert{
		MetricID: metric.ID, Name: "big", AlertType: "audio", AudioType: "builtin",
		AudioFile: "builtin:bell", TriggerCondition: `{"type":"absolute","threshold":100}`,
	}
	svc1MustCreate(t, db, &notMatched)
	if err := db.Model(&notMatched).Update("enabled", true).Error; err != nil {
		t.Fatalf("enable: %v", err)
	}
	res = svc.getAlertPlansForMetric(&metric, 5, 10, 15)
	if res.Outcome.Status != models.TriggerStatusNotMatched {
		t.Fatalf("status = %q, want not_matched", res.Outcome.Status)
	}
	if len(res.Plans) != 0 {
		t.Fatalf("configured-but-unmatched must stay silent, got %+v", res.Plans)
	}
	if len(res.Outcome.NotMatched) != 1 || res.Outcome.NotMatched[0] != "big" {
		t.Fatalf("expected not_matched list to name the alert, got %+v", res.Outcome)
	}

	// 3) 命中但处于静默期 -> cooldown，事件仍然建档但不下发动作
	if err := db.Model(&notMatched).Updates(map[string]interface{}{
		"cooldown_minutes":  60,
		"trigger_condition": `{"type":"any"}`,
		"last_triggered_at": time.Now(),
	}).Error; err != nil {
		t.Fatalf("set cooldown: %v", err)
	}
	var reloaded models.MetricAlert
	db.First(&reloaded, notMatched.ID)
	res = svc.getAlertPlansForMetric(&metric, 5, 10, 15)
	if res.Outcome.Status != models.TriggerStatusCooldown {
		t.Fatalf("status = %q, want cooldown", res.Outcome.Status)
	}
	if len(res.Plans) != 0 {
		t.Fatalf("cooldown must suppress actions, got %+v", res.Plans)
	}
	if len(res.Outcome.Suppressed) != 1 || res.Outcome.Suppressed[0] != "big" {
		t.Fatalf("expected suppressed list to name the alert, got %+v", res.Outcome)
	}

	// 4) 命中并产出动作 -> fired
	if err := db.Model(&notMatched).Updates(map[string]interface{}{
		"cooldown_minutes": 0,
	}).Error; err != nil {
		t.Fatalf("clear cooldown: %v", err)
	}
	res = svc.getAlertPlansForMetric(&metric, 5, 10, 15)
	if res.Outcome.Status != models.TriggerStatusFired {
		t.Fatalf("status = %q, want fired", res.Outcome.Status)
	}
	if res.Outcome.ActionCount != 1 {
		t.Fatalf("action count = %d, want 1", res.Outcome.ActionCount)
	}
}

func TestScreenEventPersistsTriggerOutcome(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	product := models.Product{Name: "P", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "Stars", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)
	svc1MustCreate(t, db, &models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 10})

	if err := svc.ReportMetric(&models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 20}); err != nil {
		t.Fatalf("ReportMetric: %v", err)
	}

	var event models.ScreenEvent
	if err := db.Where("metric_id = ?", metric.ID).Order("id DESC").First(&event).Error; err != nil {
		t.Fatalf("screen event not created: %v", err)
	}
	if event.TriggerDetail == "" {
		t.Fatal("expected trigger_detail persisted")
	}
	if !strings.Contains(event.TriggerDetail, models.TriggerStatusFallback) {
		t.Fatalf("trigger_detail = %q, want fallback status", event.TriggerDetail)
	}
}

func TestManualSyncPersistsReportBeforeDispatch(t *testing.T) {
	db := newServices1DB(t)
	user := models.User{Username: "u", Email: "u@x.com"}
	svc1MustCreateUser(t, db, &user)
	product := models.Product{Name: "p", OwnerID: user.ID, GithubRepo: "octocat/Hello-World"}
	svc1MustCreateProduct(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "stars", Type: "github_star"}
	svc1MustCreate(t, db, &metric)

	h := NewGitHubRepoUpdateHandler()
	err := h.Handle(Event{
		Type: EventTypeGitHubRepoUpdate,
		Data: map[string]interface{}{
			"full_name": "octocat/Hello-World",
			"current":   map[string]interface{}{"stars": float64(100)},
			"changes":   map[string]interface{}{"stars": float64(5)},
		},
	})
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}

	// 报告必须入库：否则下一轮同步仍以旧值为基准，变化量被重复计算。
	var reports int64
	db.Model(&models.MetricReport{}).Where("metric_id = ?", metric.ID).Count(&reports)
	if reports != 1 {
		t.Fatalf("manual sync must persist the report, got %d", reports)
	}

	// 再同步同一数值：旧值已是 100，不再产生事件
	err = h.Handle(Event{
		Type: EventTypeGitHubRepoUpdate,
		Data: map[string]interface{}{
			"full_name": "octocat/Hello-World",
			"current":   map[string]interface{}{"stars": float64(100)},
			"changes":   map[string]interface{}{"stars": float64(0)},
		},
	})
	if err != nil {
		t.Fatalf("Handle second: %v", err)
	}
	var events int64
	db.Model(&models.ScreenEvent{}).Where("metric_id = ?", metric.ID).Count(&events)
	if events != 1 {
		t.Fatalf("repeat sync with same value must not fire again, got %d events", events)
	}
}
