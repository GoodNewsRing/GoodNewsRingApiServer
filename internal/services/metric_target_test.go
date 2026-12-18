package services

import (
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// TestUpdateMetricKeepsAndClearsTarget 目标值必须能被写入、也能被清空。
// 用 model.Updates 时 0/nil 是零值不会写入，导致「清空目标」永远存不进去。
func TestUpdateMetricKeepsAndClearsTarget(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	metric := models.Metric{ProductID: 1, Name: "orders", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)

	if err := svc.UpdateMetric(metric.ID, &models.Metric{
		Name: "orders", Type: "custom", Enabled: true, TargetValue: 2000,
	}); err != nil {
		t.Fatalf("set target: %v", err)
	}
	var loaded models.Metric
	db.First(&loaded, metric.ID)
	if loaded.TargetValue != 2000 {
		t.Fatalf("target not saved: %v", loaded.TargetValue)
	}

	// 清空目标：0 必须真的写进去。
	if err := svc.UpdateMetric(metric.ID, &models.Metric{
		Name: "orders", Type: "custom", Enabled: true, TargetValue: 0,
	}); err != nil {
		t.Fatalf("clear target: %v", err)
	}
	db.First(&loaded, metric.ID)
	if loaded.TargetValue != 0 {
		t.Fatalf("target not cleared: %v", loaded.TargetValue)
	}
}
