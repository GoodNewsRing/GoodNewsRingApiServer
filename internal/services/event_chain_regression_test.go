package services

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 锁定通知链路与上报并发的三条契约：
//   - 禁用指标 / 无变化一律不扇出外部通知
//   - 更新通知配置时触发条件、静默期、重试策略必须持久化
//   - 同一指标的并发上报按顺序计算变化量，不重复触发

func TestEvaluatorSkipsDisabledMetricAndZeroChange(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	db := svc2SetupDB(t)
	e := NewNotificationEvaluatorWithDB(db)

	product := &models.Product{Name: "P", OwnerID: 1}
	db.Create(product)
	metric := &models.Metric{ProductID: product.ID, Name: "M", Enabled: true}
	db.Create(metric)
	db.Create(&models.ProductNotification{
		ProductID: product.ID, Name: "hook", Type: models.NotificationTypeWebHook,
		Enabled: true, Config: svc2NotificationJSON(WebHookConfig{URL: srv.URL}),
		TriggerType: models.TriggerTypeAnyChange,
	})

	// 禁用指标：即便有变化也不扇出
	disabled := *metric
	disabled.Enabled = false
	e.EvaluateAndSend(disabled, models.MetricReport{MetricID: metric.ID, Value: 200, Change: 100})
	var records int64
	db.Model(&models.NotificationRecord{}).Count(&records)
	if records != 0 {
		t.Fatalf("disabled metric must not fan out, got %d records", records)
	}

	// 启用但本次无变化（首条上报/同值改写）：也不扇出
	e.EvaluateAndSend(*metric, models.MetricReport{MetricID: metric.ID, Value: 200, Change: 0})
	records = 0
	db.Model(&models.NotificationRecord{}).Count(&records)
	if records != 0 {
		t.Fatalf("zero-change report must not fan out, got %d records", records)
	}

	// 正常变化：扇出并成功
	e.EvaluateAndSend(*metric, models.MetricReport{MetricID: metric.ID, Value: 200, Change: 100})
	records = 0
	db.Model(&models.NotificationRecord{}).Count(&records)
	if records != 1 {
		t.Fatalf("expected one record, got %d", records)
	}
}

func TestProductNotificationUpdatePersistsTriggerFields(t *testing.T) {
	svc := NewProductNotificationService()
	owner, _, product := svc2NotificationFixture(t)
	db := svc2GetDB(t)

	n := &models.ProductNotification{
		ProductID: product.ID, Name: "old", Type: models.NotificationTypeWorkWechat,
		Config: `{"webhook_url":"http://x"}`, TriggerType: models.TriggerTypeAnyChange,
		CooldownMinutes: 0, MaxRetries: 3, RetryInterval: 30,
	}
	db.Create(n)

	updates := &models.ProductNotification{
		Name: "new", Type: models.NotificationTypeWorkWechat, Enabled: true,
		Config: `{"webhook_url":"http://y"}`, Description: "desc",
		TriggerType: models.TriggerTypeAbsolute, TriggerThreshold: 12,
		CooldownMinutes: 45, TitleTemplate: "${metric_name} 增长",
		ContentTemplate: "${change_value}", MaxRetries: 7, RetryInterval: 90,
	}
	if err := svc.UpdateNotification(n.ID, updates, owner.ID); err != nil {
		t.Fatalf("UpdateNotification: %v", err)
	}

	var got models.ProductNotification
	db.First(&got, n.ID)
	if got.TriggerType != models.TriggerTypeAbsolute || got.TriggerThreshold != 12 {
		t.Fatalf("trigger condition lost: %+v", got)
	}
	if got.CooldownMinutes != 45 || got.MaxRetries != 7 || got.RetryInterval != 90 {
		t.Fatalf("cooldown/retry policy lost: %+v", got)
	}
	if got.TitleTemplate != "${metric_name} 增长" || got.ContentTemplate != "${change_value}" {
		t.Fatalf("templates lost: %+v", got)
	}
}

func TestReportMetricConcurrentReportsComputeChangeInOrder(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	product := models.Product{Name: "P", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "Stars", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)

	// 基准值 100
	if err := svc.ReportMetric(&models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 100}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	const n = 10
	var wg sync.WaitGroup
	reports := make([]*models.MetricReport, n)
	for i := 0; i < n; i++ {
		reports[i] = &models.MetricReport{
			MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: float64(101 + i),
		}
	}
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := svc.ReportMetric(reports[i]); err != nil {
				t.Errorf("ReportMetric[%d]: %v", i, err)
			}
		}(i)
	}
	wg.Wait()

	// 所有报告都计算出了非零变化量（首条 101→100 起，逐条差值为 1）
	for i, r := range reports {
		if r.Change == 0 {
			t.Fatalf("report %d kept change=0; change not computed serialized: %+v", i, r)
		}
	}
	var total int64
	db.Model(&models.MetricReport{}).Where("metric_id = ?", metric.ID).Count(&total)
	if total != n+1 {
		t.Fatalf("expected %d reports, got %d", n+1, total)
	}
}
