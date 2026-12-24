package services

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 本文件锁定「事件人话解释」的契约：
//   - 五种判定位（fired / cooldown / not_matched / fallback / config_error）都能给出结构化解释
//   - 解释是「按已有字段派生」的，不改事件本身、不写库
//   - 解释里带用户真正想知道的具体数值：命中哪条、静默到几点、差多少

func eventWithDetail(t *testing.T, detail string) *models.ScreenEvent {
	t.Helper()
	return &models.ScreenEvent{TriggerDetail: detail, OldValue: 10, NewValue: 15, Change: 5}
}

func TestEventExplainerFired(t *testing.T) {
	e := NewEventExplainerWithDB(newServices1DB(t))
	ev := eventWithDetail(t, `{"status":"fired","evaluated":2,"fired":["星标每涨100"],"action_count":3}`)

	got := e.Explain(ev)
	if got == nil {
		t.Fatal("expected explanation for fired event")
	}
	if got.Code != ExplanationFired {
		t.Fatalf("code = %q, want %q", got.Code, ExplanationFired)
	}
	if got.Params["alert_name"] != "星标每涨100" {
		t.Fatalf("alert_name = %v", got.Params["alert_name"])
	}
	if got.Params["action_count"] != 3 {
		t.Fatalf("action_count = %v", got.Params["action_count"])
	}
}

func TestEventExplainerMilestoneUpgradesFired(t *testing.T) {
	e := NewEventExplainerWithDB(newServices1DB(t))
	ev := eventWithDetail(t, `{"status":"fired","fired":["破千"],"action_count":1,"milestone":2000}`)

	got := e.Explain(ev)
	if got == nil || got.Code != ExplanationMilestone {
		t.Fatalf("expected milestone code, got %+v", got)
	}
	if got.Params["milestone"] != "2,000" {
		t.Fatalf("milestone = %v, want 2,000 (formatted)", got.Params["milestone"])
	}
}

func TestEventExplainerCooldownCarriesResumeTime(t *testing.T) {
	e := NewEventExplainerWithDB(newServices1DB(t))
	until := time.Now().Add(20 * time.Minute).Truncate(time.Minute)
	detail, _ := json.Marshal(map[string]interface{}{
		"status":           models.TriggerStatusCooldown,
		"suppressed":       []string{"星标提醒"},
		"suppressed_until": map[string]time.Time{"星标提醒": until},
	})
	ev := eventWithDetail(t, string(detail))

	got := e.Explain(ev)
	if got == nil || got.Code != ExplanationCooldown {
		t.Fatalf("expected cooldown, got %+v", got)
	}
	if got.Params["alert_name"] != "星标提醒" {
		t.Fatalf("alert_name = %v", got.Params["alert_name"])
	}
	if got.Params["resume_at"] != until.Format("15:04") {
		t.Fatalf("resume_at = %v, want %s", got.Params["resume_at"], until.Format("15:04"))
	}
}

func TestEventExplainerNotMatchedCarriesReasons(t *testing.T) {
	e := NewEventExplainerWithDB(newServices1DB(t))
	detail, _ := json.Marshal(map[string]interface{}{
		"status":              models.TriggerStatusNotMatched,
		"not_matched":         []string{"涨100才报"},
		"not_matched_reasons": map[string]models.TriggerReason{"涨100才报": {Code: models.ReasonCodeThresholdNotReached, Text: "变化量未达阈值"}},
	})
	ev := eventWithDetail(t, string(detail))

	got := e.Explain(ev)
	if got == nil || got.Code != ExplanationNotMatched {
		t.Fatalf("expected not_matched, got %+v", got)
	}
	reasons, ok := got.Params["not_matched_reasons"].(map[string]models.TriggerReason)
	if !ok || reasons["涨100才报"].Text != "变化量未达阈值" {
		t.Fatalf("reasons = %+v", got.Params["not_matched_reasons"])
	}

	items := e.ExplainDetail(ev)
	if len(items) != 1 || items[0].AlertName != "涨100才报" || items[0].ReasonCode != models.ReasonCodeThresholdNotReached {
		t.Fatalf("detail items = %+v", items)
	}
}

func TestEventExplainerFallbackAndConfigError(t *testing.T) {
	e := NewEventExplainerWithDB(newServices1DB(t))

	fb := e.Explain(eventWithDetail(t, `{"status":"fallback","action_count":1}`))
	if fb == nil || fb.Code != ExplanationNoAlerts {
		t.Fatalf("fallback = %+v", fb)
	}

	cfg := e.Explain(eventWithDetail(t, `{"status":"config_error"}`))
	if cfg == nil || cfg.Code != ExplanationConfigError {
		t.Fatalf("config_error = %+v", cfg)
	}
}

// 没有判定摘要的历史事件不猜测：返回 nil，前端隐藏解释行。
func TestEventExplainerEmptyDetailReturnsNil(t *testing.T) {
	e := NewEventExplainerWithDB(newServices1DB(t))
	if got := e.Explain(eventWithDetail(t, "")); got != nil {
		t.Fatalf("expected nil for empty detail, got %+v", got)
	}
	if got := e.Explain(eventWithDetail(t, "not-json")); got != nil {
		t.Fatalf("expected nil for bad json, got %+v", got)
	}
	if got := e.Explain(nil); got != nil {
		t.Fatalf("expected nil for nil event, got %+v", got)
	}
}

// 真实上报链路要能产出「没命中」的具体原因，而不是只有提醒名。
func TestOutcomeCarriesNotMatchedReason(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	product := models.Product{Name: "P", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "Stars", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)

	alert := models.MetricAlert{
		MetricID: metric.ID, Name: "涨100才报", AlertType: "audio", AudioType: "builtin",
		AudioFile: "builtin:bell", TriggerCondition: `{"type":"absolute","threshold":100}`,
	}
	svc1MustCreate(t, db, &alert)
	if err := db.Model(&alert).Update("enabled", true).Error; err != nil {
		t.Fatalf("enable: %v", err)
	}

	// 只涨 5，未达阈值 100。
	res := svc.getAlertPlansForMetric(&metric, 5, 10, 15)
	if res.Outcome.Status != models.TriggerStatusNotMatched {
		t.Fatalf("status = %q", res.Outcome.Status)
	}
	reason := res.Outcome.NotMatchedReasons["涨100才报"]
	if !strings.Contains(reason.Text, "未达阈值") || reason.Code != models.ReasonCodeThresholdNotReached {
		t.Fatalf("reason = %q, want mention of threshold", reason)
	}

	// 事件解释应该能读到这条原因。
	detail, _ := json.Marshal(res.Outcome)
	ev := &models.ScreenEvent{TriggerDetail: string(detail), OldValue: 10, NewValue: 15, Change: 5}
	got := NewEventExplainerWithDB(db).Explain(ev)
	if got == nil || got.Params["not_matched_reasons"] == nil {
		t.Fatalf("explanation lost the reason: %+v", got)
	}
}

// 静默期抑制要记下「几点恢复」，解释才能说「11:20 才会再报」。
func TestOutcomeCarriesSuppressedUntil(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	product := models.Product{Name: "P", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "Stars", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)

	alert := models.MetricAlert{
		MetricID: metric.ID, Name: "每涨必报", AlertType: "audio", AudioType: "builtin",
		AudioFile: "builtin:bell", TriggerCondition: `{"type":"any"}`,
		CooldownMinutes: 30,
		LastTriggeredAt: ptrTime(time.Now()),
	}
	svc1MustCreate(t, db, &alert)
	if err := db.Model(&alert).Update("enabled", true).Error; err != nil {
		t.Fatalf("enable: %v", err)
	}

	res := svc.getAlertPlansForMetric(&metric, 1, 10, 11)
	if res.Outcome.Status != models.TriggerStatusCooldown {
		t.Fatalf("status = %q, want cooldown", res.Outcome.Status)
	}
	if _, ok := res.Outcome.SuppressedUntil["每涨必报"]; !ok {
		t.Fatalf("expected resume time recorded, got %+v", res.Outcome.SuppressedUntil)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
