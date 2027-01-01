package services

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 本文件覆盖「夜间勿扰窗口」的全部契约。
//
// 为什么需要它：现在的静默期只有「分钟」一个维度，配 60 分钟也只是每小时响一次，
// 凌晨三点照样被叫醒。用户真实的处境是「上班时间随时可以响，睡觉时间一秒都不想响」，
// 这需要一个按钟点定义的窗口，而不是靠调大分钟数去凑。

func TestQuietHoursInWindowSameDay(t *testing.T) {
	cases := []struct {
		name string
		at   time.Time
		want bool
	}{
		{"窗口内·开始时刻", time.Date(2027, 1, 1, 12, 0, 0, 0, time.Local), true},
		{"窗口内·中间", time.Date(2027, 1, 1, 13, 0, 0, 0, time.Local), true},
		{"结束时刻", time.Date(2027, 1, 1, 14, 0, 0, 0, time.Local), false},
		{"窗口前", time.Date(2027, 1, 1, 11, 59, 0, 0, time.Local), false},
		{"午夜", time.Date(2027, 1, 1, 0, 30, 0, 0, time.Local), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := InQuietHours(c.at, "12:00", "14:00")
			if got != c.want {
				t.Fatalf("InQuietHours(%s, 12:00-14:00) = %v, want %v", c.at.Format("15:04"), got, c.want)
			}
		})
	}
}

func TestQuietHoursInWindowAcrossMidnight(t *testing.T) {
	cases := []struct {
		name string
		at   time.Time
		want bool
	}{
		{"开始时刻", time.Date(2027, 1, 1, 22, 0, 0, 0, time.Local), true},
		{"深夜", time.Date(2027, 1, 1, 23, 30, 0, 0, time.Local), true},
		{"凌晨", time.Date(2027, 1, 1, 3, 0, 0, 0, time.Local), true},
		{"结束前一分钟", time.Date(2027, 1, 1, 7, 59, 0, 0, time.Local), true},
		{"结束时刻", time.Date(2027, 1, 1, 8, 0, 0, 0, time.Local), false},
		{"白天", time.Date(2027, 1, 1, 12, 0, 0, 0, time.Local), false},
		{"开始前一分钟", time.Date(2027, 1, 1, 21, 59, 0, 0, time.Local), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := InQuietHours(c.at, "22:00", "08:00")
			if got != c.want {
				t.Fatalf("InQuietHours(%s, 22:00-08:00) = %v, want %v", c.at.Format("15:04"), got, c.want)
			}
		})
	}
}

// 空值、非法值、起止相同都不构成窗口：用户没填就等于没开，
// 不能让一条写坏的时间把通知永久静音。
func TestQuietHoursEmptyOrInvalidIsNoop(t *testing.T) {
	cases := []struct {
		name, start, end string
	}{
		{"两端都空", "", ""},
		{"只填开始", "22:00", ""},
		{"只填结束", "", "08:00"},
		{"起止相同", "09:00", "09:00"},
		{"非法格式", "25:00", "08:00"},
		{"乱写", "abc", "08:00"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if InQuietHours(time.Date(2027, 1, 1, 23, 0, 0, 0, time.Local), c.start, c.end) {
				t.Fatalf("expected no quiet window for start=%q end=%q", c.start, c.end)
			}
			if !NextQuietHoursEnd(time.Date(2027, 1, 1, 23, 0, 0, 0, time.Local), c.start, c.end).IsZero() {
				t.Fatalf("expected zero next end for start=%q end=%q", c.start, c.end)
			}
		})
	}
}

// 开关关掉时即便填了时间也不生效：用户关掉的意思是立刻恢复响。
func TestQuietHoursChannelMethodRespectsEnabledFlag(t *testing.T) {
	n := models.ProductNotification{
		QuietHoursEnabled: true,
		QuietHoursStart:   "22:00",
		QuietHoursEnd:     "08:00",
	}
	if !quietChannelNow(&n, time.Date(2027, 1, 1, 3, 0, 0, 0, time.Local)) {
		t.Fatal("expected channel to be in quiet hours at 03:00")
	}
	n.QuietHoursEnabled = false
	if quietChannelNow(&n, time.Date(2027, 1, 1, 3, 0, 0, 0, time.Local)) {
		t.Fatal("disabled quiet hours must never suppress")
	}
}

func TestQuietHoursNextEnd(t *testing.T) {
	// 跨午夜：23:30 的结束时刻在第二天 08:00。
	at := time.Date(2027, 1, 1, 23, 30, 0, 0, time.Local)
	got := NextQuietHoursEnd(at, "22:00", "08:00")
	want := time.Date(2027, 1, 2, 8, 0, 0, 0, time.Local)
	if !got.Equal(want) {
		t.Fatalf("NextQuietHoursEnd(23:30, 22:00-08:00) = %v, want %v", got, want)
	}

	// 凌晨的时刻：结束时间仍在同一天。
	at = time.Date(2027, 1, 1, 3, 0, 0, 0, time.Local)
	got = NextQuietHoursEnd(at, "22:00", "08:00")
	want = time.Date(2027, 1, 1, 8, 0, 0, 0, time.Local)
	if !got.Equal(want) {
		t.Fatalf("NextQuietHoursEnd(03:00, 22:00-08:00) = %v, want %v", got, want)
	}

	// 同一天窗口。
	at = time.Date(2027, 1, 1, 12, 30, 0, 0, time.Local)
	got = NextQuietHoursEnd(at, "12:00", "14:00")
	want = time.Date(2027, 1, 1, 14, 0, 0, 0, time.Local)
	if !got.Equal(want) {
		t.Fatalf("NextQuietHoursEnd(12:30, 12:00-14:00) = %v, want %v", got, want)
	}
}

func TestQuietHoursNormalize(t *testing.T) {
	// 合法值按 HH:MM 归一化（"8:00" 这种单位数小时也接受，落库统一成 "08:00"）。
	start, end, err := NormalizeQuietHours(" 8:00 ", "22:00")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if start != "08:00" || end != "22:00" {
		t.Fatalf("got start=%q end=%q, want 08:00 / 22:00", start, end)
	}

	// 空值合法：等于没填，存空串。
	start, end, err = NormalizeQuietHours("", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if start != "" || end != "" {
		t.Fatalf("got start=%q end=%q, want empty", start, end)
	}

	// 非法值必须报错：让用户在保存时就看到，而不是存下一个永不触发的字符串。
	if _, _, err := NormalizeQuietHours("25:00", "08:00"); err == nil {
		t.Fatal("expected error for 25:00")
	}
	if _, _, err := NormalizeQuietHours("22:00", "abc"); err == nil {
		t.Fatal("expected error for abc")
	}
}

// TestQuietHoursEvaluatorDefersInsteadOfSending 端到端：夜间勿扰窗口内命中触发条件，
// 不能调用外部渠道，而要落一条 deferred 记录，下次发送时间 = 窗口结束。
func TestQuietHoursEvaluatorDefersInsteadOfSending(t *testing.T) {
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

	// 构造一个「现在必然处于其中」的窗口：从半小时前到半小时后。
	now := time.Now().Truncate(time.Minute)
	start := now.Add(-30 * time.Minute).Format("15:04")
	end := now.Add(30 * time.Minute).Format("15:04")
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
	e.EvaluateAndSend(*metric, report)

	if hits != 0 {
		t.Fatalf("quiet hours must not hit the channel, got %d requests", hits)
	}
	var record models.NotificationRecord
	if err := db.First(&record).Error; err != nil {
		t.Fatalf("expected a deferred record, got %v", err)
	}
	if record.Status != models.NotificationStatusDeferred {
		t.Fatalf("status = %s, want %s", record.Status, models.NotificationStatusDeferred)
	}
	if record.NextRetryAt == nil {
		t.Fatal("deferred record must carry next_retry_at")
	}
	if d := record.NextRetryAt.Sub(time.Now()); d < 20*time.Minute || d > 40*time.Minute {
		t.Fatalf("next_retry_at should be ~30m out, got %v", d)
	}
}

// TestQuietHoursWorkerSendsDeferredWithoutConsumingRetry 窗口结束后 worker 把它发出去，
// 且这次补发不应被记成一次失败重试。
func TestQuietHoursWorkerSendsDeferredWithoutConsumingRetry(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	db := svc2SetupDB(t)
	product := &models.Product{Name: "夜间产品", OwnerID: 1}
	db.Create(product)
	notification := &models.ProductNotification{
		ProductID:  product.ID,
		Name:       "夜间渠道",
		Type:       models.NotificationTypeWebHook,
		Enabled:    true,
		Config:     svc2NotificationJSON(WebHookConfig{URL: srv.URL}),
		MaxRetries: 1,
	}
	db.Create(notification)

	past := time.Now().Add(-time.Minute)
	record := &models.NotificationRecord{
		NotificationConfigID: notification.ID,
		Status:               models.NotificationStatusDeferred,
		Trigger:              models.NotificationTriggerMetric,
		RequestPayload:       `{"title":"t","content":"c"}`,
		NextRetryAt:          &past,
	}
	if err := db.Create(record).Error; err != nil {
		t.Fatalf("create deferred record: %v", err)
	}

	w := NewRetryWorkerWithDB(db)
	w.ProcessRetries()

	var got models.NotificationRecord
	if err := db.First(&got, record.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got.Status != models.NotificationStatusSuccess {
		t.Fatalf("status = %s, want success (err=%q)", got.Status, got.ErrorMessage)
	}
	if got.RetryCount != 0 {
		t.Fatalf("deferred send must not consume retries, retry_count = %d", got.RetryCount)
	}
}

// 未到补发时刻的 deferred 记录不能被提前捞走：否则「勿扰」就成了「早发」。
func TestQuietHoursWorkerSkipsDeferredNotYetDue(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("should not send before quiet hours end")
	}))
	defer srv.Close()

	db := svc2SetupDB(t)
	product := &models.Product{Name: "夜间产品", OwnerID: 1}
	db.Create(product)
	notification := &models.ProductNotification{
		ProductID: product.ID, Name: "夜间渠道", Type: models.NotificationTypeWebHook,
		Enabled: true, Config: svc2NotificationJSON(WebHookConfig{URL: srv.URL}),
	}
	db.Create(notification)

	future := time.Now().Add(time.Hour)
	record := &models.NotificationRecord{
		NotificationConfigID: notification.ID,
		Status:               models.NotificationStatusDeferred,
		RequestPayload:       `{"title":"t","content":"c"}`,
		NextRetryAt:          &future,
	}
	db.Create(record)

	NewRetryWorkerWithDB(db).ProcessRetries()

	var got models.NotificationRecord
	if err := db.First(&got, record.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got.Status != models.NotificationStatusDeferred {
		t.Fatalf("status = %s, want still deferred", got.Status)
	}
}

// 同一夜同一指标的多次变化只留一条待补发记录：后到的改写内容，
// 不再新建。用户早上要的是「昨晚一共涨了多少」，不是一串「3 点涨了」「4 点又涨了」。
func TestQuietHoursFoldsRepeatedChangesIntoOneRecord(t *testing.T) {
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

	now := time.Now().Truncate(time.Minute)
	start := now.Add(-30 * time.Minute).Format("15:04")
	end := now.Add(30 * time.Minute).Format("15:04")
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

	e.EvaluateAndSend(*metric, models.MetricReport{ID: 11, MetricID: metric.ID, Value: 120, Change: 20})
	e.EvaluateAndSend(*metric, models.MetricReport{ID: 12, MetricID: metric.ID, Value: 150, Change: 30})

	if hits != 0 {
		t.Fatalf("quiet hours must not hit the channel, got %d requests", hits)
	}
	var records []models.NotificationRecord
	if err := db.Find(&records).Error; err != nil {
		t.Fatalf("query records: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("expected one folded deferred record, got %d", len(records))
	}
	if records[0].Status != models.NotificationStatusDeferred {
		t.Fatalf("status = %s, want deferred", records[0].Status)
	}
	// 折叠后的 payload 是最后一次的数值：150 而不是 120。
	if !strings.Contains(records[0].RequestPayload, "150") {
		t.Fatalf("payload should carry the latest value, got %q", records[0].RequestPayload)
	}
	if records[0].MetricReportID != 12 {
		t.Fatalf("metric_report_id = %d, want 12", records[0].MetricReportID)
	}
	// 折叠必须留下账：两次变化（+20、+30），补发时才能说「昨夜共 2 次变化，合计 +50」。
	// 只改写 payload 不计数，用户早上读到的仍是「最后一次」的 +30，看不出前面那条去哪了。
	if records[0].DeferredCount != 2 {
		t.Fatalf("deferred_count = %d, want 2", records[0].DeferredCount)
	}
	if records[0].DeferredChange != 50 {
		t.Fatalf("deferred_change = %v, want 50 (20+30)", records[0].DeferredChange)
	}
}
