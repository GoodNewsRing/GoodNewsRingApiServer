package services

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 本文件锁定「补发正文的推迟说明必须跟着记录状态走」。
//
// 场景：勿扰补发那条消息第一次发送就失败（渠道 5xx），worker 把它放回重试链。
// 之后每次重试这段记录的 status 都是 retrying，正文里那句「夜间勿扰推迟」的
// 前提已经不存在——再发出去就是对用户撒谎。所以一旦走失败分支，正文要退回原样。

func TestRetryWorkerDeferredBriefingDroppedAfterFailure(t *testing.T) {
	var (
		mu     sync.Mutex
		bodies []string
	)
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		bodies = append(bodies, body["content"].(string))
		mu.Unlock()
		// 第一次 503（可重试），之后成功。
		if calls == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	db := svc2SetupDB(t)
	product := &models.Product{Name: "夜间产品", OwnerID: 1}
	db.Create(product)
	notification := &models.ProductNotification{
		ProductID: product.ID, Name: "夜间渠道", Type: models.NotificationTypeWebHook,
		Enabled: true, Config: svc2NotificationJSON(WebHookConfig{URL: srv.URL}),
		MaxRetries: 3, RetryInterval: 1,
	}
	db.Create(notification)

	past := time.Now().Add(-time.Minute)
	record := &models.NotificationRecord{
		NotificationConfigID: notification.ID,
		Status:               models.NotificationStatusDeferred,
		Trigger:              models.NotificationTriggerMetric,
		RequestPayload:       `{"title":"星标上涨","content":"星标涨到 150"}`,
		DeferredCount:        2,
		DeferredChange:       30,
		NextRetryAt:          &past,
	}
	if err := db.Create(record).Error; err != nil {
		t.Fatalf("create deferred record: %v", err)
	}

	w := NewRetryWorkerWithDB(db)
	w.ProcessRetries()

	var afterFail models.NotificationRecord
	if err := db.First(&afterFail, record.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if afterFail.Status != models.NotificationStatusRetrying {
		t.Fatalf("first attempt should land in retrying, got %s", afterFail.Status)
	}
	// 失败后正文退回原样：下一轮它只是一条普通重试。
	if strings.Contains(afterFail.RequestPayload, "夜间勿扰推迟") {
		t.Fatalf("payload must be restored after failure:\n%s", afterFail.RequestPayload)
	}
	if !strings.Contains(afterFail.RequestPayload, "星标涨到 150") {
		t.Fatalf("original content must survive the restore:\n%s", afterFail.RequestPayload)
	}
	// 折叠的账不能丢：次数与合计仍留在列上，用户查记录时能看到「昨夜共 2 次」。
	if afterFail.DeferredCount != 2 || afterFail.DeferredChange != 30 {
		t.Fatalf("deferred counters must survive: count=%d change=%v", afterFail.DeferredCount, afterFail.DeferredChange)
	}

	// 把 next_retry_at 拉回过去，让 worker 再捞一次（RetryInterval=1 分钟太慢）。
	db.Model(&models.NotificationRecord{}).Where("id = ?", record.ID).
		Update("next_retry_at", time.Now().Add(-time.Minute))
	w.ProcessRetries()

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 {
		t.Fatalf("expected two attempts, got %d", len(bodies))
	}
	if !strings.Contains(bodies[0], "夜间勿扰推迟") {
		t.Fatalf("first attempt must explain the deferral:\n%s", bodies[0])
	}
	if strings.Contains(bodies[1], "夜间勿扰推迟") {
		t.Fatalf("second attempt is a plain retry and must not claim a deferral:\n%s", bodies[1])
	}

	var final models.NotificationRecord
	if err := db.First(&final, record.ID).Error; err != nil {
		t.Fatalf("reload final: %v", err)
	}
	if final.Status != models.NotificationStatusSuccess {
		t.Fatalf("status = %s, want success (err=%q)", final.Status, final.ErrorMessage)
	}
}

// 默认 WebHook 请求体必须是合法 JSON：补发说明句自带换行与冒号，
// 用 fmt.Sprintf 拼出来接收方会 400，用户看到的是「渠道坏了」。
func TestWebHookDefaultBodyIsValidJSON(t *testing.T) {
	var raw string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("receiver got invalid JSON: %v", err)
		}
		mu.Lock()
		raw = body["content"].(string)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	notification := &models.ProductNotification{
		Name: "夜间渠道", Type: models.NotificationTypeWebHook, Enabled: true,
		Config: svc2NotificationJSON(WebHookConfig{URL: srv.URL}),
	}
	multiline := "⏰ 夜间勿扰推迟：昨夜共 2 次变化，合计 +30\n星标涨到 150"
	if err := NewNotificationService().sendWebHookNotification(notification, "星标上涨", multiline); err != nil {
		t.Fatalf("send: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if raw != multiline {
		t.Fatalf("content must survive the multiline round-trip, got %q", raw)
	}
}
