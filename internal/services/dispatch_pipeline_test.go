package services

import (
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// TestDispatchPipeline 固定「执行器」的几条关键语义：
// 禁用指标不再产生事件；事件表保存可回放的拍平动作；负向变化不丢。
func TestDispatchPipeline_DisabledMetricProducesNoEvent(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	product := models.Product{Name: "P", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "Stars", Type: "custom", Enabled: false}
	svc1MustCreate(t, db, &metric)
	// GORM 的 `default:true` 会把零值 false 覆盖成 true，必须显式改回禁用。
	if err := db.Model(&models.Metric{}).Where("id = ?", metric.ID).Update("enabled", false).Error; err != nil {
		t.Fatalf("disable metric: %v", err)
	}
	metric.Enabled = false
	svc1MustCreate(t, db, &models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 10})

	if err := svc.ReportMetric(&models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 20}); err != nil {
		t.Fatalf("ReportMetric: %v", err)
	}

	var count int64
	db.Model(&models.ScreenEvent{}).Count(&count)
	if count != 0 {
		t.Fatalf("disabled metric should not create screen events, got %d", count)
	}
	// 数据本身仍要入库。
	var reportCount int64
	db.Model(&models.MetricReport{}).Where("metric_id = ?", metric.ID).Count(&reportCount)
	if reportCount != 2 {
		t.Fatalf("report should still be persisted, got %d", reportCount)
	}
}

func TestDispatchPipeline_PersistsReplayableActions(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	product := models.Product{Name: "P", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "Stars", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)
	svc1MustCreate(t, db, &models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 10})

	svc1MustCreate(t, db, &models.MetricAlert{
		MetricID: metric.ID, Name: "drum", AlertType: "audio",
		AudioType: "builtin", AudioFile: "builtin:gong", Enabled: true,
		TriggerCondition: `{"type":"any"}`,
	})
	svc1MustCreate(t, db, &models.MetricAlert{
		MetricID: metric.ID, Name: "cheer", AlertType: "visual", AudioType: "celebrate",
		Enabled: true, TriggerCondition: `{"type":"any"}`,
	})

	if err := svc.ReportMetric(&models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 20}); err != nil {
		t.Fatalf("ReportMetric: %v", err)
	}

	var event models.ScreenEvent
	if err := db.Where("metric_id = ?", metric.ID).Order("id DESC").First(&event).Error; err != nil {
		t.Fatalf("screen event not created: %v", err)
	}
	if event.ActionsJSON == "" {
		t.Fatalf("expected flattened actions persisted for replay")
	}
	actions, err := ActionsFromEventJSON(event.ActionsJSON)
	if err != nil {
		t.Fatalf("actions_json invalid: %v", err)
	}
	if len(actions) != 2 {
		t.Fatalf("expected 2 actions, got %d: %+v", len(actions), actions)
	}
	if actions[0].Kind != models.ClientActionSound || actions[0].Audio.ID != "builtin:gong" {
		t.Fatalf("first action should be the gong, got %+v", actions[0])
	}
	if actions[1].Kind != models.ClientActionVisual || actions[1].Intensity != "celebrate" {
		t.Fatalf("second action should be celebrate, got %+v", actions[1])
	}
	// 触发来源要能追溯。
	if event.TriggerName != "drum" {
		t.Fatalf("trigger name = %q, want drum", event.TriggerName)
	}
}

func TestDispatchPipeline_DecreaseEventCopy(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	product := models.Product{Name: "P", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "Churn", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)
	svc1MustCreate(t, db, &models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 20})

	// 下降时也要落事件，且文案不能写成「下降了 -5」。
	if err := svc.ReportMetric(&models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 15}); err != nil {
		t.Fatalf("ReportMetric: %v", err)
	}

	var event models.ScreenEvent
	if err := db.Where("metric_id = ?", metric.ID).Order("id DESC").First(&event).Error; err != nil {
		t.Fatalf("screen event not created: %v", err)
	}
	if event.Change != -5 {
		t.Fatalf("change = %v, want -5", event.Change)
	}
	if event.EventType != models.EventTypeMetricDecrease {
		t.Fatalf("event type = %q, want %q", event.EventType, models.EventTypeMetricDecrease)
	}
	if event.Title != "Churn 下降了 5" {
		t.Fatalf("unexpected decrease title: %q", event.Title)
	}
}
