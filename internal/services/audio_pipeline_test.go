package services

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// TestReportMetricEndToEndCarriesAudioConfig 覆盖这次修复的核心断链：
// 上报 → 命中提醒 → 事件落库写 audio_kind/audio_id → WS 广播带 audio_config。
func TestReportMetricEndToEndCarriesAudioConfig(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	product := models.Product{Name: "P", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "Stars", Type: "custom", Unit: "个", Enabled: true}
	svc1MustCreate(t, db, &metric)

	alert := models.MetricAlert{
		MetricID:         metric.ID,
		Name:             "bell",
		AlertType:        "audio",
		AudioType:        "builtin",
		AudioFile:        "/audios/bell.mp3",
		Enabled:          true,
		TriggerCondition: `{"type":"any"}`,
	}
	svc1MustCreate(t, db, &alert)

	// screen_event 经全局事件总线异步投递，需用通道等待，且捕获列表加锁
	var mu sync.Mutex
	var broadcasts []map[string]interface{}
	screenCh := make(chan map[string]interface{}, 1)
	prev := GlobalWebSocketBroadcaster
	GlobalWebSocketBroadcaster = func(productID uint, message interface{}) {
		m, ok := message.(map[string]interface{})
		if !ok {
			return
		}
		mu.Lock()
		broadcasts = append(broadcasts, m)
		mu.Unlock()
		if m["type"] == "screen_event" {
			select {
			case screenCh <- m:
			default:
			}
		}
	}
	t.Cleanup(func() { GlobalWebSocketBroadcaster = prev })

	svc1MustCreate(t, db, &models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 10})
	report := &models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 12}
	if err := svc.ReportMetric(report); err != nil {
		t.Fatalf("ReportMetric: %v", err)
	}

	// 1) 事件表里存了结构化音频字段
	var event models.ScreenEvent
	if err := db.Where("metric_id = ?", metric.ID).Order("id DESC").First(&event).Error; err != nil {
		t.Fatalf("screen event not created: %v", err)
	}
	if event.AudioKind != "builtin" || event.AudioID != "builtin:bell" {
		t.Fatalf("event audio fields wrong: kind=%q id=%q", event.AudioKind, event.AudioID)
	}
	if event.AudioPlans == "" {
		t.Fatalf("expected audio_plans JSON persisted")
	}
	var plans []models.AlertPlan
	if err := json.Unmarshal([]byte(event.AudioPlans), &plans); err != nil {
		t.Fatalf("audio_plans not valid JSON: %v", err)
	}
	if len(plans) != 1 || len(plans[0].Actions) != 1 {
		t.Fatalf("unexpected plans: %+v", plans)
	}
	if act := plans[0].Actions[0]; act.Kind != models.ClientActionSound || act.Audio.ID != "builtin:bell" {
		t.Fatalf("unexpected first action: %+v", act)
	}

	// 2) WS 广播里必须有 audio_config（前端只读这个字段）
	var screenEvent map[string]interface{}
	select {
	case screenEvent = <-screenCh:
	case <-time.After(2 * time.Second):
		mu.Lock()
		got := broadcasts
		mu.Unlock()
		t.Fatalf("no screen_event broadcast within 2s, got %v", got)
	}
	cfg, ok := screenEvent["audio_config"].(map[string]interface{})
	if !ok {
		t.Fatalf("audio_config missing from broadcast: %v", screenEvent)
	}
	if cfg["kind"] != "sound" {
		t.Fatalf("audio_config.kind = %v, want sound", cfg["kind"])
	}
	audio, ok := cfg["audio"].(map[string]interface{})
	if !ok || audio["kind"] != "builtin" || audio["id"] != "builtin:bell" {
		t.Fatalf("audio_config.audio wrong: %v", cfg["audio"])
	}
}

// TestReportMetricWithoutAlertStillSpeaks 没配提醒时也要有兜底语音，避免大屏全哑。
func TestReportMetricWithoutAlertStillSpeaks(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	product := models.Product{Name: "P", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "Downloads", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)
	svc1MustCreate(t, db, &models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 1})

	if err := svc.ReportMetric(&models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 6}); err != nil {
		t.Fatalf("ReportMetric: %v", err)
	}

	var event models.ScreenEvent
	if err := db.Where("metric_id = ?", metric.ID).Order("id DESC").First(&event).Error; err != nil {
		t.Fatalf("screen event not created: %v", err)
	}
	var plans []models.AlertPlan
	if err := json.Unmarshal([]byte(event.AudioPlans), &plans); err != nil {
		t.Fatalf("audio_plans not valid JSON: %v", err)
	}
	if len(plans) != 1 || len(plans[0].Actions) != 1 {
		t.Fatalf("expected fallback speech plan, got %+v", plans)
	}
	if act := plans[0].Actions[0]; act.Kind != models.ClientActionSpeech || act.Text == "" {
		t.Fatalf("expected fallback speech action, got %+v", act)
	}
}
