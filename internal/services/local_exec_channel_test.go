package services

import (
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// 本文件守「本地执行型渠道」的语义分层（T6）：
//
//	浏览器推送（browser_push）的送达发生在用户浏览器里，服务端本就不是它的投递方。
//	修复前，评测器把 SendNotification 返回的 BROWSER_PUSH_LOCAL 当成一次不可重试失败：
//	写 failed 记录 + 写「这个渠道不会再真实送达」的站内告警 + 体检判 broken。
//	真机演示库实测有 6 条此类渠道、9 条 100% failed 记录、6 个产品各挂一条假告警。
//
// 这一组的两个方向都要守：
//   - 本地渠道：不 failed、不告警、不进重试、可用性判 local；
//   - 真外部渠道（webhook）：失败照旧 failed + 告警（不能一刀切全放行）。

// seedLocalExecTriggerFixture 造一个「产品 + 指标 + 一条已触发的通知配置」的最小场景。
func seedLocalExecTriggerFixture(t *testing.T, db *gorm.DB, ntype models.NotificationType) (models.Product, models.Metric, models.MetricReport, models.ProductNotification) {
	t.Helper()

	owner := models.User{Username: "owner-" + string(ntype), Email: "o-" + string(ntype) + "@test.local", ApiToken: "tok-" + string(ntype)}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	product := models.Product{Name: "演示产品", OwnerID: owner.ID}
	if err := db.Create(&product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}
	metric := models.Metric{ProductID: product.ID, Name: "Stars", Unit: "个", Enabled: true}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	report := models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: owner.ID, Value: 10, Change: 1}
	if err := db.Create(&report).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}
	n := models.ProductNotification{
		ProductID:   product.ID,
		Name:        "渠道-" + string(ntype),
		Type:        ntype,
		Enabled:     true,
		TriggerType: models.TriggerTypeAnyChange,
		MaxRetries:  3,
		Config:      `{"url":"http://127.0.0.1:1/hook"}`,
	}
	if err := db.Create(&n).Error; err != nil {
		t.Fatalf("create notification: %v", err)
	}
	return product, metric, report, n
}

// 本地执行型渠道的真实触发：不产生 failed 记录，也不写 channel_failure 站内消息。
func TestLocalExecChannelDoesNotProduceFailureOrAlert(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	product, metric, report, n := seedLocalExecTriggerFixture(t, db, models.NotificationTypeBrowserPush)

	evaluator := NewNotificationEvaluatorWithDB(db)
	evaluator.EvaluateAndSend(metric, report)

	// 1) 记录：恰好一条，状态是 local_exec，不是 failed。
	var records []models.NotificationRecord
	db.Where("notification_config_id = ?", n.ID).Find(&records)
	if len(records) != 1 {
		t.Fatalf("want exactly 1 record, got %d", len(records))
	}
	rec := records[0]
	if rec.Status != models.NotificationStatusLocalExec {
		t.Fatalf("want status %q, got %q", models.NotificationStatusLocalExec, rec.Status)
	}
	if rec.ErrorMessage != "" {
		t.Fatalf("local_exec record must not carry an error message, got %q", rec.ErrorMessage)
	}
	if rec.ResponsePayload == "" {
		t.Fatal("local_exec record should explain why it is neither success nor failure")
	}
	if rec.NextRetryAt != nil {
		t.Fatal("local_exec record must not be scheduled for retry")
	}
	if rec.MetricID != metric.ID {
		t.Fatalf("record should still point at the triggering metric, got %d", rec.MetricID)
	}

	// 2) 告警：整张 messages 表里没有任何 channel_failure。
	var alerts []models.Message
	db.Where("type = ? AND related_type = ?", models.MessageTypeSystem, ChannelAlertCode).Find(&alerts)
	if len(alerts) != 0 {
		t.Fatalf("local-exec channel must not write channel_failure alerts, got %d", len(alerts))
	}

	// 3) 可用性：local，而不是 broken/failed。
	avail := NewNotificationRecordServiceWithDB(db).GetAvailability(n.ID)
	if avail == nil || avail.Availability != models.AvailabilityLocal {
		t.Fatalf("want availability %q, got %+v", models.AvailabilityLocal, avail)
	}

	// 4) 下次变化仍会被记录（不是一次性）：静默期关闭时应再落一条。
	report2 := models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 11, Change: 1}
	db.Create(&report2)
	evaluator.EvaluateAndSend(metric, report2)
	var again []models.NotificationRecord
	db.Where("notification_config_id = ?", n.ID).Find(&again)
	if len(again) != 2 {
		t.Fatalf("second change should record another local_exec row, got %d rows", len(again))
	}
}

// 真外部渠道失败必须照旧：failed 记录 + channel_failure 告警。守「不能一刀切放行」。
func TestRealWebhookFailureStillAlerts(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	product, metric, report, n := seedLocalExecTriggerFixture(t, db, models.NotificationTypeWebHook)

	// 配置成非法 JSON：SendNotification 解析失败 → 不可重试的配置错误，
	// 首轮就落 failed 并告警（这正是「webhook 配错」在真机上的表现）。
	// 不用空 URL：那是 HTTP 层错误，会被判可重试而进入重试队列。
	n.Config = `{"url": bad json`
	if err := db.Save(&n).Error; err != nil {
		t.Fatalf("update notification: %v", err)
	}

	evaluator := NewNotificationEvaluatorWithDB(db)
	evaluator.EvaluateAndSend(metric, report)

	var records []models.NotificationRecord
	db.Where("notification_config_id = ?", n.ID).Find(&records)
	if len(records) != 1 {
		t.Fatalf("want 1 record, got %d", len(records))
	}
	if records[0].Status != models.NotificationStatusFailed {
		t.Fatalf("real webhook failure must stay failed, got %q (error: %s)",
			records[0].Status, records[0].ErrorMessage)
	}

	var alerts []models.Message
	db.Where("type = ? AND related_type = ? AND related_id = ?",
		models.MessageTypeSystem, ChannelAlertCode, product.ID).Find(&alerts)
	if len(alerts) == 0 {
		t.Fatal("real webhook failure must still raise a channel_failure alert")
	}
	for _, m := range alerts {
		if m.Title == "" || m.Content == "" {
			t.Fatal("alert must carry title and content")
		}
	}

	avail := NewNotificationRecordServiceWithDB(db).GetAvailability(n.ID)
	if avail == nil || avail.Availability != models.AvailabilityBroken {
		t.Fatalf("real webhook with only failures should be broken, got %+v", avail)
	}
}

// 告警入口自己也要拦：即使有人拿一条本地渠道的 failed 记录来调用，也不写消息。
func TestChannelAlertIgnoresLocalExecChannel(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	_, _, _, n := seedLocalExecTriggerFixture(t, db, models.NotificationTypeBrowserPush)
	rec := models.NotificationRecord{
		NotificationConfigID: n.ID,
		Status:               models.NotificationStatusFailed,
		ErrorMessage:         "BROWSER_PUSH_LOCAL",
	}
	if err := db.Create(&rec).Error; err != nil {
		t.Fatalf("create record: %v", err)
	}

	wrote, err := NewChannelAlertServiceWithDB(db).NotifyChannelFailure(rec.ID)
	if err != nil {
		t.Fatalf("notify: %v", err)
	}
	if wrote {
		t.Fatal("channel alert must ignore local-exec channels even on a legacy failed row")
	}
	var count int64
	db.Model(&models.Message{}).Where("related_type = ?", ChannelAlertCode).Count(&count)
	if count != 0 {
		t.Fatalf("want 0 alerts, got %d", count)
	}
}

// 体检：只配了浏览器推送的产品，不应出现 broken_channel / untested_channel。
func TestHealthCheckSkipsLocalExecChannel(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	_, _, _, n := seedLocalExecTriggerFixture(t, db, models.NotificationTypeBrowserPush)
	// 历史残留的失败记录（修复前那条假失败）。
	rec := models.NotificationRecord{
		NotificationConfigID: n.ID,
		Status:               models.NotificationStatusFailed,
		ErrorMessage:         "浏览器推送由前端本地执行，请在浏览器里点击测试按钮",
	}
	if err := db.Create(&rec).Error; err != nil {
		t.Fatalf("create record: %v", err)
	}

	svc := NewHealthCheckService()
	// 产品 ID 从配置反查，避免 fixture 返回值没用上。
	var productID uint
	db.Model(&models.ProductNotification{}).Select("product_id").Where("id = ?", n.ID).Scan(&productID)
	report, err := svc.CheckProduct(productID, 1)
	if err != nil {
		t.Fatalf("health check: %v", err)
	}
	for _, issue := range report.Issues {
		if issue.Code == HealthBrokenChannel && issue.Level == "warn" {
			t.Fatalf("local-exec channel must not be reported as broken: %+v", issue)
		}
		if issue.Code == HealthUntestedChannel {
			t.Fatalf("local-exec channel must not be reported as untested: %+v", issue)
		}
	}
	_ = productID
}

// 手动重发：对本地渠道不再制造第二条 failed，直接落中性终态。
// RetryWorker 跑到本地渠道的历史行时必须收成中性终态：不重试、不告警，
// 且不走「已达最大重试次数 / 请求内容损坏」这两条失败分支（否则用户会在
// 一个根本不投递的渠道上收到「已达最大重试次数」的假失败）。
func TestRetryWorkerOnLocalExecChannelStaysNeutral(t *testing.T) {
	shapes := []struct {
		name       string
		retryCount int
		maxRetries int
		payload    string
	}{
		{name: "exhausted", retryCount: 2, maxRetries: 2, payload: `{"title":"t","content":"c"}`},
		{name: "bad-payload", retryCount: 0, maxRetries: 3, payload: "{not-json}"},
		{name: "in-flight", retryCount: 0, maxRetries: 3, payload: `{"title":"t","content":"c"}`},
	}

	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			db := svc2SetupDB(t)
			worker := NewRetryWorkerWithDB(db)

			n := &models.ProductNotification{
				ProductID: 1, Name: "push-" + shape.name, Type: models.NotificationTypeBrowserPush,
				Enabled: true, MaxRetries: shape.maxRetries,
			}
			if err := db.Create(n).Error; err != nil {
				t.Fatalf("create notification: %v", err)
			}
			past := time.Now().Add(-time.Minute)
			rec := &models.NotificationRecord{
				NotificationConfigID: n.ID, MetricID: 1, Status: models.NotificationStatusRetrying,
				RetryCount: shape.retryCount, RequestPayload: shape.payload, NextRetryAt: &past,
			}
			if err := db.Create(rec).Error; err != nil {
				t.Fatalf("create record: %v", err)
			}

			worker.ProcessRetries()

			var got models.NotificationRecord
			if err := db.First(&got, rec.ID).Error; err != nil {
				t.Fatalf("reload record: %v", err)
			}
			if got.Status != models.NotificationStatusLocalExec {
				t.Fatalf("want %q, got %q", models.NotificationStatusLocalExec, got.Status)
			}
			if got.ErrorMessage != "" {
				t.Fatalf("local_exec must clear error message, got %q", got.ErrorMessage)
			}
			if got.NextRetryAt != nil {
				t.Fatalf("local_exec must not schedule another retry, got %v", got.NextRetryAt)
			}

			var alerts int64
			db.Model(&models.Message{}).Where("related_type = ?", ChannelAlertCode).Count(&alerts)
			if alerts != 0 {
				t.Fatalf("local channel must not write channel_failure alert, got %d", alerts)
			}
			var failed int64
			db.Model(&models.NotificationRecord{}).Where("status = ?", models.NotificationStatusFailed).Count(&failed)
			if failed != 0 {
				t.Fatalf("local channel must not produce failed records, got %d", failed)
			}
		})
	}
}

func TestRetryRecordNowOnLocalExecChannelEndsNeutral(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	_, _, _, n := seedLocalExecTriggerFixture(t, db, models.NotificationTypeBrowserPush)
	rec := models.NotificationRecord{
		NotificationConfigID: n.ID,
		Status:               models.NotificationStatusFailed,
		RequestPayload:       `{"title":"t","content":"c"}`,
		ErrorMessage:         "BROWSER_PUSH_LOCAL",
		CreatedAt:            time.Now(),
	}
	if err := db.Create(&rec).Error; err != nil {
		t.Fatalf("create record: %v", err)
	}

	got, err := NewNotificationRecordServiceWithDB(db).RetryRecordNow(rec.ID)
	if err != nil {
		t.Fatalf("retry now: %v", err)
	}
	if got.Status != models.NotificationStatusLocalExec {
		t.Fatalf("want %q, got %q", models.NotificationStatusLocalExec, got.Status)
	}
	if got.ErrorMessage != "" {
		t.Fatalf("local_exec after manual retry must clear error message, got %q", got.ErrorMessage)
	}
}

// 日报发送记录：本地渠道的「日报没送到」不能记成 failed，否则每个开浏览器推送的
// 渠道都会因为日报而变红。
func TestRecordDigestSendOnLocalExecStaysNeutral(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	_, _, _, n := seedLocalExecTriggerFixture(t, db, models.NotificationTypeBrowserPush)
	svc := NewNotificationRecordServiceWithDB(db)

	localErr := NewNonRetryableError(LocalExecOnlyCode, "浏览器推送由前端本地执行", nil)
	if _, err := svc.RecordDigestSend(n.ID, "标题", "正文", localErr); err != nil {
		t.Fatalf("record digest: %v", err)
	}
	var recs []models.NotificationRecord
	db.Where("notification_config_id = ?", n.ID).Find(&recs)
	if len(recs) != 1 {
		t.Fatalf("want 1 record, got %d", len(recs))
	}
	if recs[0].Status != models.NotificationStatusLocalExec {
		t.Fatalf("digest record on local channel must be %q, got %q",
			models.NotificationStatusLocalExec, recs[0].Status)
	}
}

// IsLocalExecOnlyType 是白名单：不能把真渠道误判成本地型。
func TestIsLocalExecOnlyTypeWhitelist(t *testing.T) {
	if !models.IsLocalExecOnlyType(models.NotificationTypeBrowserPush) {
		t.Fatal("browser_push must be local-exec only")
	}
	for _, tp := range []models.NotificationType{
		models.NotificationTypeWebHook,
		models.NotificationTypeWorkWechat,
		models.NotificationTypeDingTalk,
		models.NotificationTypeFeishu,
		models.NotificationTypeTelegram,
		models.NotificationTypeEmail,
		models.NotificationTypeNtfy,
		models.NotificationTypePagerDuty,
	} {
		if models.IsLocalExecOnlyType(tp) {
			t.Fatalf("%q must NOT be treated as local-exec only", tp)
		}
	}
}

// 错误识别只看类型化 Code：文案里出现「浏览器」的真错误不能被吞掉。
func TestIsLocalExecOnlyErrorRequiresCode(t *testing.T) {
	if !IsLocalExecOnlyError(NewNonRetryableError(LocalExecOnlyCode, "浏览器推送由前端本地执行", nil)) {
		t.Fatal("typed BROWSER_PUSH_LOCAL error must be recognized")
	}
	if IsLocalExecOnlyError(newPlainTestError("浏览器推送 webhook 400")) {
		t.Fatal("a plain error mentioning 浏览器 must not be treated as local-exec")
	}
	if IsLocalExecOnlyError(nil) {
		t.Fatal("nil must not be local-exec")
	}
	if IsRetryableError(NewNonRetryableError(LocalExecOnlyCode, "", nil)) {
		t.Fatal("local-exec flag error must stay non-retryable")
	}
}

// newPlainTestError 用一个不是 *NotificationError 的错误，验证识别逻辑不做文案兜底。
type plainTestError string

func (e plainTestError) Error() string { return string(e) }

func newPlainTestError(s string) error { return plainTestError(s) }
