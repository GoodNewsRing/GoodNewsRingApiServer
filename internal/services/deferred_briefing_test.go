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

// 本文件锁定「补发的那条消息要说真话」：勿扰窗口把一夜多次变化折叠成一条，
// 补发正文必须带上次数、合计与原发生时刻；普通重试不得改写正文。

func TestDeferredBriefingNoteWording(t *testing.T) {
	since := time.Date(2026, 12, 31, 22, 10, 0, 0, time.Local)
	sameDay := time.Date(2027, 1, 1, 8, 0, 0, 0, time.Local)

	got := DeferredBriefingNote(3, 40, since, sameDay)
	if !strings.Contains(got, "夜间勿扰推迟") {
		t.Fatalf("note must name the reason, got %q", got)
	}
	if !strings.Contains(got, "3 次变化") {
		t.Fatalf("note must carry the folded count, got %q", got)
	}
	if !strings.Contains(got, "合计 +40") {
		t.Fatalf("note must carry the summed change, got %q", got)
	}
	// 跨天必须带日期：早上读到「22:10」分不清是昨晚还是今天上午。
	if !strings.Contains(got, "原发生于 12-31 22:10") {
		t.Fatalf("cross-day note must carry the date, got %q", got)
	}

	// 同一天内只写钟点，避免「01-01 22:10」这种多余的日期。
	sameDaySince := time.Date(2027, 1, 1, 2, 5, 0, 0, time.Local)
	sameNote := DeferredBriefingNote(2, -3.5, sameDaySince, sameDay)
	if !strings.Contains(sameNote, "原发生于 02:05") || strings.Contains(sameNote, "01-01 02:05") {
		t.Fatalf("same-day note should carry the clock only, got %q", sameNote)
	}
	if !strings.Contains(sameNote, "合计 -3.5") {
		t.Fatalf("negative change must keep its sign, got %q", sameNote)
	}
}

// 补发端到端：deferred 记录被打补发时，发出去的正文前多一句摘要。
// 这里断言的是渠道真正收到的 body，而不是我们自己的结构体。
func TestRetryWorkerDeferredBriefingOnResend(t *testing.T) {
	var (
		mu     sync.Mutex
		bodies []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		bodies = append(bodies, body["content"].(string))
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	db := svc2SetupDB(t)
	product := &models.Product{Name: "夜间产品", OwnerID: 1}
	db.Create(product)
	notification := &models.ProductNotification{
		ProductID: product.ID, Name: "夜间渠道", Type: models.NotificationTypeWebHook,
		Enabled: true, Config: svc2NotificationJSON(WebHookConfig{URL: srv.URL}),
		MaxRetries: 1,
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
	// 记录创建时刻即首次发生时刻；补发句要按它写钟点。
	db.Model(&models.NotificationRecord{}).Where("id = ?", record.ID).
		Update("created_at", time.Now().Add(-6*time.Hour))

	NewRetryWorkerWithDB(db).ProcessRetries()

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 1 {
		t.Fatalf("expected exactly one delivery, got %d", len(bodies))
	}
	body := bodies[0]
	if !strings.Contains(body, "夜间勿扰推迟") {
		t.Fatalf("resend must explain it was deferred:\n%s", body)
	}
	if !strings.Contains(body, "2 次变化") || !strings.Contains(body, "合计 +30") {
		t.Fatalf("resend must carry count and summed change:\n%s", body)
	}
	if !strings.Contains(body, "原发生于") {
		t.Fatalf("resend must carry the original time:\n%s", body)
	}
	// 摘要在前、正文在后：用户先看到「这是攒的」，再去读数值。
	if !strings.HasPrefix(body, "⏰ 夜间勿扰推迟") {
		t.Fatalf("briefing must lead the content:\n%s", body)
	}
	if !strings.Contains(body, "星标涨到 150") {
		t.Fatalf("original content must survive:\n%s", body)
	}

	var got models.NotificationRecord
	if err := db.First(&got, record.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got.Status != models.NotificationStatusSuccess {
		t.Fatalf("status = %s, want success (err=%q)", got.Status, got.ErrorMessage)
	}
}

// 普通重试（发送失败后重发）不得改写正文：那条消息本来就是即时通知，
// 给它加「夜间推迟」等于对用户撒谎。
func TestRetryWorkerPlainRetryLeavesContentAlone(t *testing.T) {
	var bodies []string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		bodies = append(bodies, body["content"].(string))
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	db := svc2SetupDB(t)
	product := &models.Product{Name: "白天产品", OwnerID: 1}
	db.Create(product)
	notification := &models.ProductNotification{
		ProductID: product.ID, Name: "白天渠道", Type: models.NotificationTypeWebHook,
		Enabled: true, Config: svc2NotificationJSON(WebHookConfig{URL: srv.URL}),
		MaxRetries: 3,
	}
	db.Create(notification)

	next := time.Now().Add(-time.Minute)
	record := &models.NotificationRecord{
		NotificationConfigID: notification.ID,
		Status:               models.NotificationStatusRetrying,
		Trigger:              models.NotificationTriggerMetric,
		RequestPayload:       `{"title":"星标上涨","content":"星标涨到 150"}`,
		// 即便数值存在，只要状态不是 deferred 就不许插话。
		DeferredCount:  2,
		DeferredChange: 30,
		RetryCount:     1,
		NextRetryAt:    &next,
	}
	if err := db.Create(record).Error; err != nil {
		t.Fatalf("create record: %v", err)
	}

	NewRetryWorkerWithDB(db).ProcessRetries()

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 1 {
		t.Fatalf("expected one delivery, got %d", len(bodies))
	}
	if strings.Contains(bodies[0], "夜间勿扰推迟") {
		t.Fatalf("plain retry must not claim a quiet-hours deferral:\n%s", bodies[0])
	}
	if bodies[0] != "星标涨到 150" {
		t.Fatalf("plain retry must resend verbatim, got %q", bodies[0])
	}
}

func TestDeferredBriefingSkipsNonDeferredAndZeroCount(t *testing.T) {
	deferred := &models.NotificationRecord{Status: models.NotificationStatusDeferred, DeferredCount: 2}
	if got := deferredBriefing(deferred, "正文", time.Now()); !strings.HasPrefix(got, "⏰") {
		t.Fatalf("deferred record should get the note, got %q", got)
	}

	// 只有 1 次变化（没被折叠）只说「推迟」与原发生时刻，不念一遍正文里的数字。
	single := &models.NotificationRecord{Status: models.NotificationStatusDeferred, DeferredCount: 1}
	singleNote := deferredBriefing(single, "只有一次", time.Date(2027, 1, 2, 8, 0, 0, 0, time.Local))
	if strings.Contains(singleNote, "次变化") {
		t.Fatalf("uncollided deferred record must not claim a fold count, got %q", singleNote)
	}
	if !strings.Contains(singleNote, "夜间勿扰推迟") {
		t.Fatalf("uncollided deferred record still needs the 推迟 prefix, got %q", singleNote)
	}

	if got := deferredBriefing(nil, "正文", time.Now()); got != "正文" {
		t.Fatalf("nil record must pass through, got %q", got)
	}

	// 本列上线前的旧 deferred 行 deferred_count=0：仍要说「这是推迟的」，
	// 只是按 1 次算，不能默默补发一条来路不明的消息。
	legacy := &models.NotificationRecord{Status: models.NotificationStatusDeferred}
	legacyNote := deferredBriefing(legacy, "旧消息", time.Now())
	if !strings.HasPrefix(legacyNote, "⏰ 夜间勿扰推迟") {
		t.Fatalf("legacy deferred row must still be explained, got %q", legacyNote)
	}
	if strings.Contains(legacyNote, "次变化") {
		t.Fatalf("legacy row has no fold count to report, got %q", legacyNote)
	}

	// 普通状态（哪怕列上有数）一律不动正文。
	retrying := &models.NotificationRecord{Status: models.NotificationStatusRetrying, DeferredCount: 3, DeferredChange: 9}
	if got := deferredBriefing(retrying, "正文", time.Now()); got != "正文" {
		t.Fatalf("non-deferred status must stay verbatim, got %q", got)
	}
}
