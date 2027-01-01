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

// 验收 #1：日报时刻与勿扰窗口的冲突判定必须与 InQuietHours 同一口径，
// 覆盖跨午夜、不冲突、没开日报、没开勿扰、非法时刻几种情况。
func TestDigestQuietConflictUsesInQuietHoursBoundary(t *testing.T) {
	cases := []struct {
		name     string
		channel  models.ProductNotification
		at       time.Time
		wantRes  string
		conflict bool
	}{
		{
			// 跨午夜窗口 22:00–08:00，日报 07:00 落在后半段 → 冲突，推到 08:00。
			name: "cross-midnight digest inside second half",
			channel: models.ProductNotification{
				DigestEnabled: true, DigestTime: "07:00",
				QuietHoursEnabled: true, QuietHoursStart: "22:00", QuietHoursEnd: "08:00",
			},
			at:       time.Date(2026, 12, 30, 6, 0, 0, 0, time.Local),
			wantRes:  "08:00",
			conflict: true,
		},
		{
			// 跨午夜窗口 22:00–08:00，日报 23:30 落在前半段 → 冲突，推到次日 08:00。
			name: "cross-midnight digest inside first half",
			channel: models.ProductNotification{
				DigestEnabled: true, DigestTime: "23:30",
				QuietHoursEnabled: true, QuietHoursStart: "22:00", QuietHoursEnd: "08:00",
			},
			at:       time.Date(2026, 12, 30, 12, 0, 0, 0, time.Local),
			wantRes:  "08:00",
			conflict: true,
		},
		{
			// 边界：窗口是 [start,end)，08:00 整不在窗口内。
			name: "digest exactly at window end is not a conflict",
			channel: models.ProductNotification{
				DigestEnabled: true, DigestTime: "08:00",
				QuietHoursEnabled: true, QuietHoursStart: "22:00", QuietHoursEnd: "08:00",
			},
			at:       time.Date(2026, 12, 30, 12, 0, 0, 0, time.Local),
			conflict: false,
		},
		{
			// 边界：22:00 整在窗口内。
			name: "digest exactly at window start is a conflict",
			channel: models.ProductNotification{
				DigestEnabled: true, DigestTime: "22:00",
				QuietHoursEnabled: true, QuietHoursStart: "22:00", QuietHoursEnd: "08:00",
			},
			at:       time.Date(2026, 12, 30, 12, 0, 0, 0, time.Local),
			wantRes:  "08:00",
			conflict: true,
		},
		{
			// 常规不冲突：09:00 日报 + 22:00–08:00 勿扰。
			name: "ordinary 09:00 digest is outside the window",
			channel: models.ProductNotification{
				DigestEnabled: true, DigestTime: "09:00",
				QuietHoursEnabled: true, QuietHoursStart: "22:00", QuietHoursEnd: "08:00",
			},
			at:       time.Date(2026, 12, 30, 12, 0, 0, 0, time.Local),
			conflict: false,
		},
		{
			// 没开日报：不该被算成冲突。
			name: "digest disabled",
			channel: models.ProductNotification{
				DigestEnabled: false, DigestTime: "07:00",
				QuietHoursEnabled: true, QuietHoursStart: "22:00", QuietHoursEnd: "08:00",
			},
			at:       time.Date(2026, 12, 30, 12, 0, 0, 0, time.Local),
			conflict: false,
		},
		{
			// 没开勿扰：日报照发，不是冲突。
			name: "quiet hours disabled",
			channel: models.ProductNotification{
				DigestEnabled: true, DigestTime: "07:00",
				QuietHoursEnabled: false, QuietHoursStart: "22:00", QuietHoursEnd: "08:00",
			},
			at:       time.Date(2026, 12, 30, 12, 0, 0, 0, time.Local),
			conflict: false,
		},
		{
			// 写坏的日报时刻不能让日报永久推迟。
			name: "malformed digest time",
			channel: models.ProductNotification{
				DigestEnabled: true, DigestTime: "早上七点",
				QuietHoursEnabled: true, QuietHoursStart: "22:00", QuietHoursEnd: "08:00",
			},
			at:       time.Date(2026, 12, 30, 12, 0, 0, 0, time.Local),
			conflict: false,
		},
		{
			// 当天窗口（不跨午夜）：12:00–14:00 勿扰、13:00 日报 → 推到 14:00。
			name: "same-day window",
			channel: models.ProductNotification{
				DigestEnabled: true, DigestTime: "13:00",
				QuietHoursEnabled: true, QuietHoursStart: "12:00", QuietHoursEnd: "14:00",
			},
			at:       time.Date(2026, 12, 30, 9, 0, 0, 0, time.Local),
			wantRes:  "14:00",
			conflict: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ch := c.channel
			resume, conflict := DigestQuietConflict(&ch, c.at)
			if conflict != c.conflict {
				t.Fatalf("conflict = %v, want %v", conflict, c.conflict)
			}
			if !conflict {
				return
			}
			if got := resume.Format("15:04"); got != c.wantRes {
				t.Fatalf("resume = %s, want %s", got, c.wantRes)
			}
			// 口径一致性：同一时刻用 InQuietHours 复算，必须一致。
			h, m, _ := quietClock(ch.DigestTime)
			digestAt := time.Date(c.at.Year(), c.at.Month(), c.at.Day(), h, m, 0, 0, c.at.Location())
			if !InQuietHours(digestAt, ch.QuietHoursStart, ch.QuietHoursEnd) {
				t.Fatal("conflict reported but InQuietHours disagrees")
			}
		})
	}
}

// 验收 #3：汇总事实必须能区分「没开日报」与「开了但没冲突」，并点名冲突渠道。
func TestBuildDigestQuietSummaryListsConflictingChannels(t *testing.T) {
	at := time.Date(2026, 12, 30, 12, 0, 0, 0, time.Local)
	notifications := []models.ProductNotification{
		{
			ID: 11, Name: "早早日报", Enabled: true,
			DigestEnabled: true, DigestTime: "07:00",
			QuietHoursEnabled: true, QuietHoursStart: "22:00", QuietHoursEnd: "08:00",
		},
		{
			ID: 12, Name: "正常日报", Enabled: true,
			DigestEnabled: true, DigestTime: "09:00",
			QuietHoursEnabled: true, QuietHoursStart: "22:00", QuietHoursEnd: "08:00",
		},
		{
			ID: 13, Name: "没开日报", Enabled: true,
			DigestEnabled: false, DigestTime: "07:00",
			QuietHoursEnabled: true, QuietHoursStart: "22:00", QuietHoursEnd: "08:00",
		},
		{
			ID: 14, Name: "被禁用的日报", Enabled: false,
			DigestEnabled: true, DigestTime: "07:00",
			QuietHoursEnabled: true, QuietHoursStart: "22:00", QuietHoursEnd: "08:00",
		},
	}

	sum := BuildDigestQuietSummary(notifications, at, 3)
	if sum.DigestEnabledCount != 2 {
		t.Fatalf("digest enabled count = %d, want 2（禁用渠道不算）", sum.DigestEnabledCount)
	}
	if len(sum.Channels) != 1 {
		t.Fatalf("want 1 conflicting channel, got %+v", sum.Channels)
	}
	c := sum.Channels[0]
	if c.NotificationID != 11 || c.Name != "早早日报" || c.DigestTime != "07:00" || c.ResumeAt != "08:00" {
		t.Fatalf("conflicting channel facts wrong: %+v", c)
	}
	// 两条事实各算各的：待补发条数是查库得到的，不能由冲突渠道数推出来。
	if sum.PendingDeferred != 3 {
		t.Fatalf("pending deferred = %d, want 3", sum.PendingDeferred)
	}
}

// 没开日报的产品：空切片而不是 nil，前端可以直接遍历；且不谎报冲突。
func TestBuildDigestQuietSummaryEmptyIsNotNil(t *testing.T) {
	sum := BuildDigestQuietSummary(nil, time.Now(), 0)
	if sum.Channels == nil {
		t.Fatal("channels must be an empty slice, not nil")
	}
	if sum.DigestEnabledCount != 0 || len(sum.Channels) != 0 {
		t.Fatalf("unexpected non-empty summary: %+v", sum)
	}
}

// 验收 #2：日报时刻落在勿扰窗口时不投递、落一条 deferred 日报记录，
// 且窗口结束后由 retry worker 真的补发出去，正文带推迟说明。
func TestSendDigestDefersWhenDigestTimeFallsInQuietHours(t *testing.T) {
	type delivered struct{ Title, Content string }
	var (
		mu     sync.Mutex
		bodies []delivered
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		title, _ := body["title"].(string)
		content, _ := body["content"].(string)
		mu.Lock()
		bodies = append(bodies, delivered{Title: title, Content: content})
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := seedScenarioOwner(t, db, "digest-quiet")
	product := models.Product{Name: "日报勿扰产品", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)

	// 用一个能收的服务端 webhook：若代码没走推迟分支，投递会成功并落 success 记录，
	// 下面的 deferred 断言就会失败——用它区分「真的没发」与「发了」。
	channel := models.ProductNotification{
		ProductID: product.ID, Name: "早报通道", Type: models.NotificationTypeWebHook,
		Enabled: true, TriggerType: models.TriggerTypeAnyChange,
		Config:            svc2NotificationJSON(WebHookConfig{URL: srv.URL}),
		DigestEnabled:     true,
		DigestTime:        "07:00",
		QuietHoursEnabled: true, QuietHoursStart: "22:00", QuietHoursEnd: "08:00",
		MaxRetries: 3, RetryInterval: 1,
	}
	if err := db.Create(&channel).Error; err != nil {
		t.Fatalf("create channel: %v", err)
	}

	now := time.Date(2026, 12, 30, 7, 0, 0, 0, time.Local)
	res, err := NewDigestService().SendDigestForProduct(product.ID, now)
	if err != nil {
		t.Fatalf("send digest: %v", err)
	}
	if res.Delivered {
		t.Fatal("digest in quiet hours must not be reported as delivered")
	}
	if res.DeferredDigests != 1 {
		t.Fatalf("deferred digests = %d, want 1", res.DeferredDigests)
	}
	if res.DeliveryError != "" {
		t.Fatalf("deferred is not a failure, got error %q", res.DeliveryError)
	}
	// 窗口内这一次调用不能真的打到渠道。
	mu.Lock()
	got := len(bodies)
	mu.Unlock()
	if got != 0 {
		t.Fatalf("quiet-hours digest must not hit the channel, got %d deliveries", got)
	}

	var rec models.NotificationRecord
	if err := db.Where("notification_config_id = ? AND trigger = ?", channel.ID,
		models.NotificationTriggerDigest).First(&rec).Error; err != nil {
		t.Fatalf("deferred digest record missing: %v", err)
	}
	if rec.Status != models.NotificationStatusDeferred {
		t.Fatalf("status = %s, want deferred（不能静默跳过、也不能当失败）", rec.Status)
	}
	if rec.NextRetryAt == nil {
		t.Fatal("deferred digest must carry next_retry_at")
	}
	wantResume := time.Date(2026, 12, 30, 8, 0, 0, 0, time.Local)
	if !rec.NextRetryAt.Equal(wantResume) {
		t.Fatalf("next_retry_at = %v, want %v", *rec.NextRetryAt, wantResume)
	}
	if !strings.Contains(rec.RequestPayload, res.Title) {
		t.Fatalf("payload should carry the real digest title %q, got %s", res.Title, rec.RequestPayload)
	}

	// 待补发条数：接口那条事实的来源。
	pending, err := NewNotificationRecordServiceWithDB(db).CountPendingDeferredDigests(product.ID, now)
	if err != nil {
		t.Fatalf("count pending: %v", err)
	}
	if pending != 1 {
		t.Fatalf("pending deferred digests = %d, want 1", pending)
	}

	// 窗口结束后：retry worker 应当把它捞出来真的发出去。
	due := time.Now().Add(-time.Minute)
	if err := db.Model(&models.NotificationRecord{}).Where("id = ?", rec.ID).
		Update("next_retry_at", due).Error; err != nil {
		t.Fatalf("make record due: %v", err)
	}
	NewRetryWorkerWithDB(db).ProcessRetries()

	var after models.NotificationRecord
	if err := db.First(&after, rec.ID).Error; err != nil {
		t.Fatalf("reload record: %v", err)
	}
	if after.Status != models.NotificationStatusSuccess {
		t.Fatalf("status after resume = %s, want success（error=%s）", after.Status, after.ErrorMessage)
	}
	mu.Lock()
	deferredBodies := append([]delivered{}, bodies...)
	mu.Unlock()
	if len(deferredBodies) != 1 {
		t.Fatalf("want 1 resumed delivery, got %d", len(deferredBodies))
	}
	final := deferredBodies[0]
	if !strings.Contains(final.Content, "夜间勿扰推迟") {
		t.Fatalf("resumed digest must explain it was deferred, got %s", final.Content)
	}
	// 标题里带着「日报 + 产品名」，正文是推迟说明 + 摘要原文本，两者都要在。
	if final.Title != res.Title {
		t.Fatalf("resumed title = %q, want %q", final.Title, res.Title)
	}
	// 正文里要带上摘要原文（用户早上读到的仍是昨天那份汇总，不是空壳说明）。
	if !strings.Contains(final.Content, "昨日摘要") && !strings.Contains(final.Content, "昨日触发了") {
		t.Fatalf("resumed body lost the digest content: %s", final.Content)
	}
}

// 不冲突时行为不变：正常投递、落 success 记录、不新增 deferred。
func TestSendDigestOutsideQuietHoursStaysImmediate(t *testing.T) {
	type delivered struct{ Title, Content string }
	var (
		mu     sync.Mutex
		bodies []delivered
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		title, _ := body["title"].(string)
		content, _ := body["content"].(string)
		mu.Lock()
		bodies = append(bodies, delivered{Title: title, Content: content})
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := seedScenarioOwner(t, db, "digest-quiet-ok")
	product := models.Product{Name: "正常日报产品", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)

	channel := models.ProductNotification{
		ProductID: product.ID, Name: "正常通道", Type: models.NotificationTypeWebHook,
		Enabled: true, TriggerType: models.TriggerTypeAnyChange,
		Config:            svc2NotificationJSON(WebHookConfig{URL: srv.URL}),
		DigestEnabled:     true,
		DigestTime:        "09:00",
		QuietHoursEnabled: true, QuietHoursStart: "22:00", QuietHoursEnd: "08:00",
	}
	if err := db.Create(&channel).Error; err != nil {
		t.Fatalf("create channel: %v", err)
	}

	res, err := NewDigestService().SendDigestForProduct(product.ID,
		time.Date(2026, 12, 30, 9, 0, 0, 0, time.Local))
	if err != nil {
		t.Fatalf("send digest: %v", err)
	}
	if !res.Delivered {
		t.Fatalf("digest outside quiet hours must be delivered, got %+v", res)
	}
	if res.DeferredDigests != 0 {
		t.Fatalf("deferred digests = %d, want 0", res.DeferredDigests)
	}

	var rec models.NotificationRecord
	if err := db.Where("notification_config_id = ? AND trigger = ?", channel.ID,
		models.NotificationTriggerDigest).First(&rec).Error; err != nil {
		t.Fatalf("digest record missing: %v", err)
	}
	if rec.Status != models.NotificationStatusSuccess {
		t.Fatalf("status = %s, want success", rec.Status)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 1 {
		t.Fatalf("want exactly 1 delivery, got %d", len(bodies))
	}
	// 正常日报不带推迟说明——那句话会在「今天本来就不该推迟」时说谎。
	if strings.Contains(bodies[0].Content, "夜间勿扰推迟") {
		t.Fatalf("immediate digest must not carry the deferred note: %s", bodies[0].Content)
	}
}
