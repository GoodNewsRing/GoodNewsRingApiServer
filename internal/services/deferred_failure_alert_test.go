package services

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 本文件锁定「夜间勿扰推迟出来的消息，补发失败时告警要说真话」。
//
// 现状（T4 之前）：推迟记录补发失败确实会写出一条 channel_failure 告警，
// 但正文套的是普通指标失败的模板——「连续 1 次发送失败」「这次增长」。
// 用户手里明明攒了一夜（2 次变化、合计 +50），告警却只说「刚才那一下丢了」。
// 三个方向都要说清：这条是攒的（几次、合计多少、原定几点补发）、
// 连号里有多少条是推迟来的、以及标题别再写「这次增长」。

// 延迟补发失败：正文必须带折叠账，且不能再说「这次增长」。
func TestDeferredFailureSummaryCarriesFoldedOvernightNumbers(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	f := seedSummaryFixture(t, db, "deferred-plain")

	report := models.MetricReport{MetricID: f.Metric.ID, ProductID: f.Product.ID,
		UserID: f.Owner.ID, Value: 1260, Change: 30}
	db.Create(&report)

	rec := models.NotificationRecord{
		NotificationConfigID: f.Notif.ID,
		MetricID:             f.Metric.ID,
		MetricReportID:       report.ID,
		Status:               models.NotificationStatusFailed,
		ErrorMessage:         "WebHook 返回错误状态码 401",
		RequestPayload:       summaryRecordPayload(t),
		DeferredCount:        2,
		DeferredChange:       50,
	}
	db.Create(&rec)

	sum := BuildFailureSummary(db, &rec)
	if !sum.DeferredConfirmed {
		t.Fatal("deferred_count/deferred_change > 0 must mark the record as deferred")
	}
	if sum.DeferredCount != 2 || sum.DeferredChange != 50 {
		t.Fatalf("deferred facts = %d/%v, want 2/50", sum.DeferredCount, sum.DeferredChange)
	}
	if sum.DeferredSince.IsZero() {
		t.Fatal("deferred_since must fall back to the record creation time")
	}

	content := AlertContentWithSummary("运营群", &rec, sum)
	for _, want := range []string{
		"夜间勿扰推迟",  // 说清它是推迟出来的
		"昨夜共 2 次变化", // 折叠次数
		"合计 +50",    // 折叠合计
		"注册数",      // 指标名
		"状态码 401",  // 根因
		"补发也没送达",  // 补发这一次也失败了
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("content missing %q:\n%s", want, content)
		}
	}
	// 「这次增长」是普通失败的口径，推迟失败说它会让人以为只丢了刚才那一下。
	if strings.Contains(content, "这次增长") {
		t.Fatalf("deferred failure must not use the one-shot wording:\n%s", content)
	}
}

// 折叠只有 1 次（记录本列上线前的旧数据）：不能说「昨夜共 1 次变化」，
// 那是把正文里的数字再念一遍；但仍然要说明它是推迟后补发失败。
func TestDeferredFailureSummarySingleCountSaysJustDeferred(t *testing.T) {
	rec := &models.NotificationRecord{
		NotificationConfigID: 3, MetricID: 4,
		ErrorMessage:    "状态码: 401",
		RequestPayload: `{"title":"t","content":"c"}`,
		Status:         models.NotificationStatusFailed,
		// 旧数据：deferred_change = 0 但确实被推迟过。
		CreatedAt: time.Date(2026, 12, 31, 22, 30, 0, 0, time.Local),
	}
	sum := &FailureSummary{
		DeferredConfirmed: true,
		DeferredCount:     1,
		DeferredSince:     rec.CreatedAt,
		Consecutive:       1,
	}
	content := AlertContentWithSummary("运营群", rec, sum)
	if strings.Contains(content, "昨夜共 1 次变化") {
		t.Fatalf("single deferred change must not be reported as a fold:\n%s", content)
	}
	for _, want := range []string{"夜间勿扰推迟", "仍然没送达", "12-31 22:30"} {
		if !strings.Contains(content, want) {
			t.Fatalf("content missing %q:\n%s", want, content)
		}
	}
}

// 跨夜累积：三夜各一条推迟记录，全部补发失败。连续次数必须是 3，
// 且要点明其中 3 条是推迟来的——现状只数 failed 且口径不一，会数成 1。
func TestConsecutiveFailuresCountsDeferredRecordsAcrossNights(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	f := seedSummaryFixture(t, db, "deferred-chain")

	base := time.Now().Add(-3 * 24 * time.Hour)
	var last models.NotificationRecord
	for i := 0; i < 3; i++ {
		r := models.NotificationRecord{
			NotificationConfigID: f.Notif.ID,
			MetricID:             f.Metric.ID,
			Status:               models.NotificationStatusFailed,
			ErrorMessage:         "状态码: 401",
			RequestPayload:       summaryRecordPayload(t),
			DeferredCount:        2,
			DeferredChange:       float64(10 + i),
		}
		if err := db.Create(&r).Error; err != nil {
			t.Fatalf("create deferred record: %v", err)
		}
		at := base.Add(time.Duration(i) * 24 * time.Hour)
		db.Model(&r).UpdateColumn("created_at", at)
		r.CreatedAt = at
		last = r
	}

	sum := BuildFailureSummary(db, &last)
	if sum.Consecutive != 3 {
		t.Fatalf("consecutive = %d, want 3 (each night's deferred resend failed)", sum.Consecutive)
	}
	if sum.DeferredInChain != 3 {
		t.Fatalf("deferred_in_chain = %d, want 3", sum.DeferredInChain)
	}

	content := AlertContentWithSummary("运营群", &last, sum)
	if !strings.Contains(content, "这 3 次连续失败") {
		t.Fatalf("content should count three nights:\n%s", content)
	}
	if !strings.Contains(content, "其中 3 次是夜间勿扰推迟后的补发") {
		t.Fatalf("content should point out how many were deferred:\n%s", content)
	}
}

// 待发/重试中的记录既不是「已经丢了」也不是「送达了」，不能打断连号：
// 一条 deferred、一条 retrying、一条 failed 属于同一段故障，连号应为 2。
func TestConsecutiveFailuresIgnoresInFlightRecords(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	f := seedSummaryFixture(t, db, "deferred-inflight")

	base := time.Now().Add(-3 * time.Hour)
	mk := func(status string, at time.Time) models.NotificationRecord {
		r := models.NotificationRecord{
			NotificationConfigID: f.Notif.ID,
			MetricID:             f.Metric.ID,
			Status:               status,
			ErrorMessage:         "状态码: 401",
		}
		db.Create(&r)
		db.Model(&r).UpdateColumn("created_at", at)
		r.CreatedAt = at
		return r
	}
	mk(models.NotificationStatusFailed, base)
	mk(models.NotificationStatusRetrying, base.Add(time.Hour))
	mk(models.NotificationStatusDeferred, base.Add(2*time.Hour))
	last := mk(models.NotificationStatusFailed, base.Add(3*time.Hour))

	// 成功会断开连号：这条留给下面的对照。
	sum := BuildFailureSummary(db, &last)
	if sum.Consecutive != 3 {
		t.Fatalf("consecutive = %d, want 3 (failed + deferred, retrying ignored)", sum.Consecutive)
	}

	// 中间插入一次成功：连号必须断开到 2（deferred + 最新 failed）。
	db.Model(&models.NotificationRecord{}).
		Where("notification_config_id = ? AND status = ?", f.Notif.ID, models.NotificationStatusRetrying).
		Update("created_at", base.Add(90*time.Minute))
	var success models.NotificationRecord
	db.Where("notification_config_id = ? AND status = ?", f.Notif.ID, models.NotificationStatusRetrying).First(&success)
	db.Model(&success).Updates(map[string]interface{}{
		"status": models.NotificationStatusSuccess, "created_at": base.Add(100 * time.Minute),
	})
	sum2 := BuildFailureSummary(db, &last)
	if sum2.Consecutive != 2 {
		t.Fatalf("after a success, consecutive = %d, want 2", sum2.Consecutive)
	}
}

// 日报被勿扰推迟后补发失败：文案要说「这份摘要撞上了夜间勿扰、推迟到窗口结束补发」，
// 否则用户按「07:00 没收到」去查，与真实补发时刻对不上。
func TestDigestDeferredFailureExplainsTheQuietHoursResend(t *testing.T) {
	rec := &models.NotificationRecord{
		NotificationConfigID: 7,
		Trigger:              models.NotificationTriggerDigest,
		Status:               models.NotificationStatusFailed,
		ErrorMessage:         "WebHook 返回错误状态码 401",
		RequestPayload:       `{"title":"每日摘要 01-02","content":"昨天…"}`,
		ResponsePayload:      DeferredRecordNote(time.Date(2026, 12, 31, 8, 0, 0, 0, time.Local)),
		DeferredCount:        1,
		CreatedAt:            time.Date(2026, 12, 31, 7, 0, 0, 0, time.Local),
	}
	sum := &FailureSummary{
		DeferredConfirmed: true,
		DeferredCount:     1,
		DeferredSince:     rec.CreatedAt,
		Consecutive:       1,
		Trigger:           models.NotificationTriggerDigest,
		Title:             "每日摘要 01-02",
	}
	content := AlertContentForDigest("坏掉的日报通道", rec, sum)
	for _, want := range []string{"每日摘要", "夜间勿扰", "推迟到窗口结束后补发", "补发这一次也没送达", "12-31 07:00"} {
		if !strings.Contains(content, want) {
			t.Fatalf("digest deferred content missing %q:\n%s", want, content)
		}
	}
	// 日报文案不得借用指标口径。
	if strings.Contains(content, "昨夜共") {
		t.Fatalf("digest content must not reuse the metric fold wording:\n%s", content)
	}
}

// 端到端：真实的 deferred 指标记录走 retry worker（渠道 401 不可重试），
// 落 failed 之后告警正文必须带折叠账，并写进站内消息。
func TestRetryWorkerDeferredFailureAlertCarriesFoldedNumbers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	f := seedSummaryFixture(t, db, "deferred-e2e")
	db.Model(&models.ProductNotification{}).Where("id = ?", f.Notif.ID).
		Updates(map[string]interface{}{
			"config":      svc2NotificationJSON(WebHookConfig{URL: srv.URL}),
			"max_retries": 3,
		})

	report := models.MetricReport{MetricID: f.Metric.ID, ProductID: f.Product.ID,
		UserID: f.Owner.ID, Value: 150, Change: 30}
	db.Create(&report)

	past := time.Now().Add(-time.Minute)
	rec := &models.NotificationRecord{
		NotificationConfigID: f.Notif.ID,
		MetricID:             f.Metric.ID,
		MetricReportID:       report.ID,
		Status:               models.NotificationStatusDeferred,
		Trigger:              models.NotificationTriggerMetric,
		RequestPayload:       summaryRecordPayload(t),
		// 真实链路由 evaluator 落库时就写（notification_evaluator.go:207），
		// 这里手工构造要带上，否则测不到「补发失败后说明仍在记录上」。
		ResponsePayload: DeferredRecordNote(past),
		DeferredCount:   2,
		DeferredChange:  50,
		NextRetryAt:     &past,
	}
	if err := db.Create(rec).Error; err != nil {
		t.Fatalf("create deferred record: %v", err)
	}

	NewRetryWorkerWithDB(db).ProcessRetries()

	var got models.NotificationRecord
	if err := db.First(&got, rec.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got.Status != models.NotificationStatusFailed {
		t.Fatalf("status = %s, want failed", got.Status)
	}

	var msgs []models.Message
	db.Where("type = ? AND related_type = ? AND related_id = ?",
		models.MessageTypeSystem, ChannelAlertCode, f.Product.ID).Find(&msgs)
	if len(msgs) != 1 {
		t.Fatalf("want exactly 1 channel_failure alert, got %d", len(msgs))
	}
	for _, want := range []string{"夜间勿扰推迟", "昨夜共 2 次变化", "合计 +50", "注册数"} {
		if !strings.Contains(msgs[0].Content, want) {
			t.Fatalf("alert content missing %q:\n%s", want, msgs[0].Content)
		}
	}
	if strings.Contains(msgs[0].Content, "这次增长") {
		t.Fatalf("alert must not claim a one-shot loss:\n%s", msgs[0].Content)
	}

	// 记录上留着「原本要几点补发」，用户点开失败记录能对上号。
	if !strings.Contains(got.ResponsePayload, "夜间勿扰，推迟到") {
		t.Fatalf("failed record should keep the deferral note, got %q", got.ResponsePayload)
	}
}

// 指标 deferred 占位记录落库时就带上「推迟到几点补发」。
// 只写 next_retry_at 不写说明，用户点开记录只看到一个时间戳，读不出那是什么。
func TestEvaluatorDeferredRecordCarriesResumeNote(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	e := NewNotificationEvaluatorWithDB(db)
	product := &models.Product{Name: "夜间产品", OwnerID: 1}
	db.Create(product)
	metric := &models.Metric{ProductID: product.ID, Name: "星标", Unit: "个"}
	db.Create(metric)

	now := time.Now().Truncate(time.Minute)
	notification := &models.ProductNotification{
		ProductID:         product.ID,
		Name:              "夜间渠道",
		Type:              models.NotificationTypeWebHook,
		Enabled:           true,
		Config:            svc2NotificationJSON(WebHookConfig{URL: srv.URL}),
		TriggerType:       models.TriggerTypeAnyChange,
		QuietHoursEnabled: true,
		QuietHoursStart:   now.Add(-30 * time.Minute).Format("15:04"),
		QuietHoursEnd:     now.Add(30 * time.Minute).Format("15:04"),
	}
	db.Create(notification)

	e.EvaluateAndSend(*metric, models.MetricReport{ID: 21, MetricID: metric.ID, Value: 120, Change: 20})

	if hits != 0 {
		t.Fatalf("quiet hours must not hit the channel, got %d", hits)
	}
	var rec models.NotificationRecord
	if err := db.First(&rec).Error; err != nil {
		t.Fatalf("expected a deferred record: %v", err)
	}
	if rec.Status != models.NotificationStatusDeferred {
		t.Fatalf("status = %s, want deferred", rec.Status)
	}
	if !strings.Contains(rec.ResponsePayload, "夜间勿扰，推迟到") {
		t.Fatalf("deferred record must carry the resume note, got %q", rec.ResponsePayload)
	}
	if !strings.Contains(rec.ResponsePayload, notification.QuietHoursEnd) {
		t.Fatalf("resume note should name the window end %q, got %q",
			notification.QuietHoursEnd, rec.ResponsePayload)
	}
	if rec.DeferredCount != 1 || rec.DeferredChange != 20 {
		t.Fatalf("deferred counters = %d/%v, want 1/20", rec.DeferredCount, rec.DeferredChange)
	}
}
