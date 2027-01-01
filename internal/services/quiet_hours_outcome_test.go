package services

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 本文件锁定「夜间勿扰推迟必须留在事件表里」这条契约（T3）。
//
// 用户处境：夜里涨了 20 个 star，渠道被勿扰窗口挡住，第二天早上 08:00 补发。
// 用户早上回家看事件页，必须能找到「昨晚这条没当时响，08:00 补发」的事件；
// 否则他收到的消息在事件页里查无此条，日报还写着「另有 N 次被挡下」——
// 两处对不上，用户会以为系统在说谎。

// quietHoursWindowAroundNow 构造一个「此刻必然处于其中」的窗口，
// 返回 HH:MM 的起止值。与 quiet_hours_test.go 中的做法一致，
// 用真实时钟而不是注入时刻，因为求值器内部用的是 time.Now()。
func quietHoursWindowAroundNow(t *testing.T) (start, end string) {
	t.Helper()
	now := time.Now().Truncate(time.Minute)
	return now.Add(-30 * time.Minute).Format("15:04"), now.Add(30 * time.Minute).Format("15:04")
}

func TestQuietHoursEvaluateAndSendReturnsHold(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	db := svc2SetupDB(t)
	e := NewNotificationEvaluatorWithDB(db)

	product := &models.Product{Name: "夜间产品", OwnerID: 1}
	db.Create(product)
	metric := &models.Metric{ProductID: product.ID, Name: "星标", Unit: "个"}
	db.Create(metric)

	start, end := quietHoursWindowAroundNow(t)
	notification := &models.ProductNotification{
		ProductID:         product.ID,
		Name:              "夜间渠道",
		Type:              models.NotificationTypeWebHook,
		Enabled:           true,
		Config:            svc2NotificationJSON(WebHookConfig{URL: srv.URL}),
		TriggerType:       models.TriggerTypeAnyChange,
		QuietHoursEnabled: true,
		QuietHoursStart:   start,
		QuietHoursEnd:     end,
	}
	db.Create(notification)

	report := models.MetricReport{ID: 3, MetricID: metric.ID, Value: 120, Change: 20}
	hold := e.EvaluateAndSend(*metric, report)

	if hits != 0 {
		t.Fatalf("quiet hours must not hit the channel, got %d requests", hits)
	}
	if hold == nil {
		t.Fatal("EvaluateAndSend must report the quiet-hours hold, otherwise the event table cannot say 何时补发")
	}
	if len(hold.Channels) != 1 || hold.Channels[0] != "夜间渠道" {
		t.Fatalf("channels = %v, want [夜间渠道]", hold.Channels)
	}
	if hold.ResumeAt.IsZero() {
		t.Fatal("hold must carry the resume time (window end)")
	}
	// 补发时刻应落在窗口结束附近（±40 分钟足够宽松，避免边界抖动）。
	if d := time.Until(hold.ResumeAt); d < 20*time.Minute || d > 40*time.Minute {
		t.Fatalf("resume_at should be ~30m out, got %v", d)
	}
}

// 非勿扰窗口不得返回 hold：白天正常发送，事件表不该多出一条 quiet_hours。
func TestQuietHoursEvaluateAndSendNoHoldOutsideWindow(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	db := svc2SetupDB(t)
	e := NewNotificationEvaluatorWithDB(db)

	product := &models.Product{Name: "白天产品", OwnerID: 1}
	db.Create(product)
	metric := &models.Metric{ProductID: product.ID, Name: "星标", Unit: "个"}
	db.Create(metric)

	// 窗口放在「现在前后各 12 小时之外」必然不成立的位置：直接用一个不可能命中的窗口
	// ——起点=终点是非法窗口（NormalizeQuietHours 也拒绝），这里用「现在±12小时」构造
	// 一个此刻必定在外面的合法窗口。
	now := time.Now().Truncate(time.Minute)
	start := now.Add(12 * time.Hour).Format("15:04")
	end := now.Add(13 * time.Hour).Format("15:04")
	notification := &models.ProductNotification{
		ProductID:         product.ID,
		Name:              "白天渠道",
		Type:              models.NotificationTypeWebHook,
		Enabled:           true,
		Config:            svc2NotificationJSON(WebHookConfig{URL: srv.URL}),
		TriggerType:       models.TriggerTypeAnyChange,
		QuietHoursEnabled: true,
		QuietHoursStart:   start,
		QuietHoursEnd:     end,
	}
	db.Create(notification)

	hold := e.EvaluateAndSend(*metric, models.MetricReport{ID: 4, MetricID: metric.ID, Value: 120, Change: 20})
	if hold != nil {
		t.Fatalf("no hold expected outside the window, got %+v", hold)
	}
	if hits != 1 {
		t.Fatalf("expected exactly one channel request, got %d", hits)
	}
}

// 端到端：先建事件拿 id → 扇出 hook 回传 hold → sink 回写 trigger_detail。
// 断言的是用户在事件页真正会读到的那个字符串。
func TestQuietHoursSinkWritesOutcomeIntoEvent(t *testing.T) {
	// 用 newServices1DB：CreateScreenEventRecord 走包级 database.DB，这个 helper 会一并指向测试库。
	db := newServices1DB(t)
	db.Create(&models.Product{Name: "夜间产品", OwnerID: 1})
	events := NewScreenEventService()

	created, err := events.CreateScreenEventRecord(
		1, 1, models.EventTypeMetricIncrease, "星标", 100, 120, 20,
		nil, &models.TriggerOutcome{Status: models.TriggerStatusFired},
	)
	if err != nil {
		t.Fatalf("create screen event: %v", err)
	}
	if created.ID == 0 {
		t.Fatal("event must have an id for write-back")
	}

	resume := time.Now().Add(30 * time.Minute).Truncate(time.Minute)
	sink := newQuietHoursSink(events)
	sink.Report(&QuietHoursHold{Channels: []string{"夜间渠道"}, ResumeAt: resume})
	sink.Listen(created.ID)

	var got models.ScreenEvent
	if err := db.First(&got, created.ID).Error; err != nil {
		t.Fatalf("reload event: %v", err)
	}
	if !strings.Contains(got.TriggerDetail, `"status":"quiet_hours"`) {
		t.Fatalf("trigger_detail must record quiet_hours, got %q", got.TriggerDetail)
	}
	var outcome models.TriggerOutcome
	if err := json.Unmarshal([]byte(got.TriggerDetail), &outcome); err != nil {
		t.Fatalf("trigger_detail is not valid JSON: %v (%q)", err, got.TriggerDetail)
	}
	if outcome.Status != models.TriggerStatusQuietHours {
		t.Fatalf("status = %q", outcome.Status)
	}
	if len(outcome.QuietHoursChannels) != 1 || outcome.QuietHoursChannels[0] != "夜间渠道" {
		t.Fatalf("channels = %v", outcome.QuietHoursChannels)
	}
	if outcome.ResumeAt == nil {
		t.Fatal("resume_at must be present so the detail page can say 将于 HH:MM 补发")
	}
	// 落库的补发时刻要与 hold 一致（秒级误差容忍）。
	if d := outcome.ResumeAt.Sub(resume); d < -time.Minute || d > time.Minute {
		t.Fatalf("resume_at drifted: got %v, want %v", *outcome.ResumeAt, resume)
	}
}

// 没有 hold 时 sink 不得改动事件：白天正常的 fired 事件不能因为等待超时被改写成 quiet_hours。
func TestQuietHoursSinkNoopWithoutHold(t *testing.T) {
	db := newServices1DB(t)
	db.Create(&models.Product{Name: "白天产品", OwnerID: 1})
	events := NewScreenEventService()

	created, err := events.CreateScreenEventRecord(
		1, 1, models.EventTypeMetricIncrease, "星标", 100, 120, 20,
		nil, &models.TriggerOutcome{Status: models.TriggerStatusFired},
	)
	if err != nil {
		t.Fatalf("create screen event: %v", err)
	}
	before := created.TriggerDetail

	sink := newQuietHoursSink(events)
	sink.Report(nil)
	sink.Listen(created.ID)

	var got models.ScreenEvent
	if err := db.First(&got, created.ID).Error; err != nil {
		t.Fatalf("reload event: %v", err)
	}
	if got.TriggerDetail != before {
		t.Fatalf("trigger_detail must stay untouched, before=%q after=%q", before, got.TriggerDetail)
	}
}

// 日报：quiet_hours 计入「被挡下」，但单独计数，并在正文里说明「会补发」。
// 口径必须与事件表一致：事件表里是 quiet_hours，日报就不能把它算成普通触发。
func TestDigestCountsQuietHoursAsSuppressedWithReason(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "digest-quiet")
	product := models.Product{Name: "摘要产品", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)
	stars := models.Metric{ProductID: product.ID, Name: "Stars", Type: "github_star", Unit: "个", Enabled: true}
	svc1MustCreate(t, db, &stars)

	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.Local)
	yesterday := now.AddDate(0, 0, -1)
	dayStart := time.Date(yesterday.Year(), yesterday.Month(), yesterday.Day(), 0, 0, 0, 0, time.Local)
	svc1MustCreate(t, db, &models.MetricReport{
		MetricID: stars.ID, ProductID: product.ID, UserID: owner.ID,
		Value: 100, CreatedAt: dayStart.AddDate(0, 0, -1),
	})
	svc1MustCreate(t, db, &models.MetricReport{
		MetricID: stars.ID, ProductID: product.ID, UserID: owner.ID,
		Value: 130, CreatedAt: dayStart.Add(10 * time.Hour),
	})

	resume := dayStart.Add(8 * time.Hour)
	detail, _ := json.Marshal(models.TriggerOutcome{
		Status:             models.TriggerStatusQuietHours,
		Evaluated:          1,
		QuietHoursChannels: []string{"微信"},
		ResumeAt:           &resume,
	})
	svc1MustCreate(t, db, &models.ScreenEvent{
		ProductID:     product.ID,
		MetricID:      stars.ID,
		EventType:     models.EventTypeMetricIncrease,
		Title:         "Stars 增长了 30 个",
		OldValue:      100,
		NewValue:      130,
		Change:        30,
		TriggerDetail: string(detail),
		CreatedAt:     dayStart.Add(3 * time.Hour),
	})
	// 再放一条真正的 fired，确认分桶不把两者混在一起。
	svc1MustCreate(t, db, &models.ScreenEvent{
		ProductID: product.ID, MetricID: stars.ID, EventType: models.EventTypeMetricIncrease,
		Title: "Stars 增长了 5 个", OldValue: 130, NewValue: 135, Change: 5,
		TriggerDetail: `{"status":"fired"}`, CreatedAt: dayStart.Add(5 * time.Hour),
	})

	res, err := NewDigestService().BuildDigest(product.ID, now)
	if err != nil {
		t.Fatalf("build digest: %v", err)
	}
	if res.QuietHoursEvents != 1 {
		t.Fatalf("quiet_hours_events = %d, want 1", res.QuietHoursEvents)
	}
	if res.SuppressedEvents != 1 {
		t.Fatalf("suppressed_events = %d, want 1 (quiet hours counts as suppressed)", res.SuppressedEvents)
	}
	if res.TriggeredEvents != 1 {
		t.Fatalf("triggered_events = %d, want 1", res.TriggeredEvents)
	}
	if !strings.Contains(res.Content, "其中 1 次因夜间勿扰推迟") {
		t.Fatalf("digest must explain the quiet-hours bucket:\n%s", res.Content)
	}
	if !strings.Contains(res.Content, "补发") {
		t.Fatalf("digest must say the messages are re-sent after the window:\n%s", res.Content)
	}
}

// 解释器：quiet_hours 给出「夜间勿扰，将于 HH:MM 补发」的人话，
// 且逐条 explain_items 的 kind 与 cooldown 区分开。
func TestEventExplainerQuietHours(t *testing.T) {
	e := NewEventExplainerWithDB(newServices1DB(t))
	resume := time.Date(2027, 1, 2, 8, 0, 0, 0, time.Local)
	detail, _ := json.Marshal(models.TriggerOutcome{
		Status:             models.TriggerStatusQuietHours,
		Evaluated:          2,
		QuietHoursChannels: []string{"微信", "Webhook"},
		ResumeAt:           &resume,
	})
	ev := eventWithDetail(t, string(detail))

	got := e.Explain(ev)
	if got == nil {
		t.Fatal("expected explanation for quiet_hours event")
	}
	if got.Code != ExplanationQuietHours {
		t.Fatalf("code = %q, want %q", got.Code, ExplanationQuietHours)
	}
	if got.Params["channel_count"] != 2 {
		t.Fatalf("channel_count = %v, want 2", got.Params["channel_count"])
	}
	if got.Params["resume_at"] != "08:00" {
		t.Fatalf("resume_at = %v, want 08:00", got.Params["resume_at"])
	}
	if got.Params["resume_at_full"] != "2027-01-02 08:00" {
		t.Fatalf("resume_at_full = %v", got.Params["resume_at_full"])
	}

	items := e.ExplainDetail(ev)
	if len(items) != 2 {
		t.Fatalf("explain items = %d, want 2", len(items))
	}
	for _, it := range items {
		if it.Kind != "quiet_hours" {
			t.Fatalf("kind = %q, want quiet_hours (must not be confused with cooldown)", it.Kind)
		}
		if it.ResumeAt != "08:00" {
			t.Fatalf("item resume_at = %q, want 08:00", it.ResumeAt)
		}
	}
}

// 未知状态仍回落到原有行为（返回 nil，前端隐藏解释行），不能被新分支吞掉。
func TestEventExplainerUnknownStatusStillNil(t *testing.T) {
	e := NewEventExplainerWithDB(newServices1DB(t))
	ev := eventWithDetail(t, `{"status":"brand_new_status"}`)
	if got := e.Explain(ev); got != nil {
		t.Fatalf("unknown status must not invent an explanation, got %+v", got)
	}
}
