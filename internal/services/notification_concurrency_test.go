package services

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 并发上报同一指标 + 同一通知开启静默期时，「静默期」必须真正生效：
// 不能因为两条事件在发送完成前都看到「无成功记录」而各发一次。
func TestConcurrentReportsRespectCooldown(t *testing.T) {
	// 渠道刻意慢一点，放并发窗口。
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		time.Sleep(60 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	product := &models.Product{Name: "p", OwnerID: 1}
	db.Create(product)
	metric := &models.Metric{ProductID: product.ID, Name: "Stars", Type: "github_star", Enabled: true}
	db.Create(metric)
	cfg := svc2NotificationJSON(WebHookConfig{URL: srv.URL})
	n := &models.ProductNotification{
		ProductID: product.ID, Name: "ch", Type: models.NotificationTypeWebHook,
		Enabled: true, Config: cfg, CooldownMinutes: 10, TriggerType: models.TriggerTypeAnyChange,
	}
	db.Create(n)

	// 多个并发事件，每个都带正向变化。
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			e := NewNotificationEvaluatorWithDB(db)
			e.EvaluateAndSend(*metric, models.MetricReport{
				ID: uint(i + 1), MetricID: metric.ID, ProductID: product.ID,
				Value: 100 + float64(i+1), Change: 1,
			})
		}(i)
	}
	wg.Wait()

	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("cooldown should allow exactly 1 send under concurrency, got %d", got)
	}
}

// 同一批待重试记录被两个 worker 同时领取时，每条只应发送一次。
func TestConcurrentRetryWorkersDoNotDoubleSend(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	product := &models.Product{Name: "p", OwnerID: 1}
	db.Create(product)
	metric := &models.Metric{ProductID: product.ID, Name: "m", Enabled: true}
	db.Create(metric)
	cfg := svc2NotificationJSON(WebHookConfig{URL: srv.URL})
	n := &models.ProductNotification{
		ProductID: product.ID, Name: "ch", Type: models.NotificationTypeWebHook,
		Enabled: true, Config: cfg, MaxRetries: 3, TriggerType: models.TriggerTypeAnyChange,
	}
	db.Create(n)

	// 造 5 条到期可重试记录
	for i := 0; i < 5; i++ {
		past := time.Now().Add(-time.Minute)
		payload, _ := json.Marshal(map[string]string{"title": "t", "content": "c"})
		db.Create(&models.NotificationRecord{
			NotificationConfigID: n.ID, MetricID: metric.ID,
			Status: models.NotificationStatusRetrying, NextRetryAt: &past, RetryCount: 1,
			RequestPayload: string(payload),
		})
	}

	w1 := NewRetryWorkerWithDB(db)
	w2 := NewRetryWorkerWithDB(db)

	var wg sync.WaitGroup
	for _, w := range []*RetryWorker{w1, w2} {
		wg.Add(1)
		go func(worker *RetryWorker) { defer wg.Done(); worker.ProcessRetries() }(w)
	}
	wg.Wait()

	if got := atomic.LoadInt32(&calls); got != 5 {
		t.Fatalf("each retry record must be sent exactly once, got %d sends for 5 records", got)
	}
}

// worker 领取后崩溃：记录停在 processing 且 next_retry_at 已过期，必须能被重新领取。
func TestStaleProcessingRecordIsReclaimed(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	product := &models.Product{Name: "p", OwnerID: 1}
	db.Create(product)
	metric := &models.Metric{ProductID: product.ID, Name: "m", Enabled: true}
	db.Create(metric)
	cfg := svc2NotificationJSON(WebHookConfig{URL: srv.URL})
	n := &models.ProductNotification{ProductID: product.ID, Name: "ch", Type: models.NotificationTypeWebHook,
		Enabled: true, Config: cfg, MaxRetries: 3, TriggerType: models.TriggerTypeAnyChange}
	db.Create(n)

	payload, _ := json.Marshal(map[string]string{"title": "t", "content": "c"})
	expired := time.Now().Add(-time.Minute)
	rec := &models.NotificationRecord{
		NotificationConfigID: n.ID, MetricID: metric.ID,
		Status: models.NotificationStatusProcessing, NextRetryAt: &expired, RetryCount: 1,
		RequestPayload: string(payload),
	}
	db.Create(rec)

	records, err := NewNotificationRecordServiceWithDB(db).GetPendingRetries()
	if err != nil {
		t.Fatalf("get pending: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("stale processing record should be retried, got %d", len(records))
	}

	w := NewRetryWorkerWithDB(db)
	w.ProcessRetries()
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("reclaimed record should be sent once, got %d", calls)
	}
}
