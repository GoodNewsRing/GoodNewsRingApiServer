package services

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// TestReportMetricMultipleActionKinds 验证「事件 → 动作」抽象：
// 同一指标的语音、铃声、视觉、通知、提示条五类提醒应全部进入计划并广播。
func TestReportMetricMultipleActionKinds(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	product := models.Product{Name: "P", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "Stars", Type: "custom", Unit: "个", Enabled: true}
	svc1MustCreate(t, db, &metric)

	alerts := []models.MetricAlert{
		{MetricID: metric.ID, Name: "sound", AlertType: "audio", AudioType: "builtin", AudioFile: "builtin:bell", Enabled: true, TriggerCondition: `{"type":"any"}`},
		{MetricID: metric.ID, Name: "speech", AlertType: "speech", SpeechText: "${metric_name}+${change_value}${unit}", Enabled: true, TriggerCondition: `{"type":"any"}`},
		{MetricID: metric.ID, Name: "visual", AlertType: "visual", AudioType: "celebrate", Enabled: true, TriggerCondition: `{"type":"any"}`},
		{MetricID: metric.ID, Name: "notify", AlertType: "browser_ping", Enabled: true, TriggerCondition: `{"type":"any"}`},
		{MetricID: metric.ID, Name: "toast", AlertType: "toast", Enabled: true, TriggerCondition: `{"type":"any"}`},
	}
	for i := range alerts {
		svc1MustCreate(t, db, &alerts[i])
	}

	// screen_event 经 GlobalEventService 异步发布，metric_update 是同步直调；
	// 两者可能在 ReportMetric 返回后才到达，故捕获必须加锁并用通道等待。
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
	if err := svc.ReportMetric(&models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 17}); err != nil {
		t.Fatalf("ReportMetric: %v", err)
	}

	var screenEvent map[string]interface{}
	select {
	case screenEvent = <-screenCh:
	case <-time.After(2 * time.Second):
		mu.Lock()
		got := broadcasts
		mu.Unlock()
		t.Fatalf("no screen_event broadcast within 2s, got %v", got)
	}

	rawPlans, ok := screenEvent["audio_plans"].([]map[string]interface{})
	if !ok || len(rawPlans) != 5 {
		t.Fatalf("expected 5 plans (one per alert), got %v", screenEvent["audio_plans"])
	}

	kinds := map[string]bool{}
	for _, plan := range rawPlans {
		actions, _ := plan["actions"].([]map[string]interface{})
		for _, am := range actions {
			kind, _ := am["kind"].(string)
			kinds[kind] = true
			if kind == "visual" && am["intensity"] != "celebrate" {
				t.Fatalf("visual intensity lost: %v", am)
			}
			if kind == "speech" {
				text, _ := am["text"].(string)
				if text == "" {
					t.Fatalf("speech text empty: %v", am)
				}
				if text != "Stars+7个" {
					t.Fatalf("unexpected speech text %q", text)
				}
			}
			if kind == "browser_ping" || kind == "toast" {
				if am["body"] == "" || am["body"] == nil {
					t.Fatalf("%s body should fall back to event text: %v", kind, am)
				}
			}
		}
	}
	for _, k := range []string{"sound", "speech", "visual", "browser_ping", "toast"} {
		if !kinds[k] {
			t.Fatalf("action kind %q missing from broadcast; got %v", k, kinds)
		}
	}

	// 事件表里也要留下完整动作列表
	var event models.ScreenEvent
	if err := db.Where("metric_id = ?", metric.ID).Order("id DESC").First(&event).Error; err != nil {
		t.Fatalf("event not persisted: %v", err)
	}
	var persisted []models.AlertPlan
	if err := json.Unmarshal([]byte(event.AudioPlans), &persisted); err != nil {
		t.Fatalf("audio_plans not valid JSON: %v", err)
	}
	if len(persisted) != 5 {
		t.Fatalf("expected 5 persisted plans, got %d", len(persisted))
	}
}
