package services

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// countingNotifier 是只为「有没有调过 SendNotification」而存在的假投递器。
//
// 用真实 *NotificationService 时，本地执行型渠道也会被它返回一个
// BROWSER_PUSH_LOCAL 错误——「调了但失败」与「根本没调」在外部观察上
// 几乎一样（都没有外部请求发出），只有数调用次数才能把两者分开。
// 这正是本任务要保证的事：服务端对浏览器推送连「尝试发送」都不该有。
type countingNotifier struct {
	mu    sync.Mutex
	calls int
	err   error
}

func (n *countingNotifier) SendNotification(_ *models.ProductNotification, _, _ string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.calls++
	return n.err
}

func (n *countingNotifier) callCount() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.calls
}

// 验收 #1：本地执行型渠道的日报不调用 SendNotification，直接落 trigger=digest
// 的 local_exec 记录并带说明文案。
func TestSendDigestSkipsSendNotificationForLocalExecChannel(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := seedScenarioOwner(t, db, "digest-local-only")
	product := models.Product{Name: "浏览器推送日报产品", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)

	channel := models.ProductNotification{
		ProductID: product.ID, Name: "浏览器", Type: models.NotificationTypeBrowserPush,
		Enabled: true, TriggerType: models.TriggerTypeAnyChange,
		DigestEnabled: true, DigestTime: "09:00",
		Config:     `{"title":"{{metric_name}}","body":"{{metric_value}}"}`,
		MaxRetries: 3,
	}
	if err := db.Create(&channel).Error; err != nil {
		t.Fatalf("create channel: %v", err)
	}

	notifier := &countingNotifier{}
	svc := NewDigestService()
	svc.notifier = notifier

	now := time.Date(2026, 12, 30, 9, 0, 0, 0, time.Local)
	res, err := svc.SendDigestForProduct(product.ID, now)
	if err != nil {
		t.Fatalf("send digest: %v", err)
	}

	if calls := notifier.callCount(); calls != 0 {
		t.Fatalf("local-exec digest must not call SendNotification, got %d calls", calls)
	}
	if res.LocalOnly != 1 {
		t.Fatalf("local_only = %d, want 1", res.LocalOnly)
	}
	if res.ServerDelivered != 0 || res.Failed != 0 {
		t.Fatalf("local-exec digest must not count as server-delivered/failed, got server=%d failed=%d",
			res.ServerDelivered, res.Failed)
	}
	if res.Delivered {
		t.Fatal("local-exec only digest must not be reported as server delivered")
	}
	// 关键回归：旧实现会把 BROWSER_PUSH_LOCAL 当成 DeliveryError 带出去，
	// 前端于是显示「日报没送到 + 机器码」。
	if res.DeliveryError != "" {
		t.Fatalf("local-exec digest must carry no delivery error, got %q", res.DeliveryError)
	}
	if res.LocalChannels != 1 {
		t.Fatalf("local_channels = %d, want 1", res.LocalChannels)
	}
	// 正文里必须有那句解释，否则用户不知道日报为什么不走服务端。
	if !strings.Contains(res.Content, "浏览器本地送达") {
		t.Fatalf("digest body must explain local delivery, got %s", res.Content)
	}

	var rec models.NotificationRecord
	if err := db.Where("notification_config_id = ? AND trigger = ?", channel.ID,
		models.NotificationTriggerDigest).First(&rec).Error; err != nil {
		t.Fatalf("digest record missing: %v", err)
	}
	if rec.Status != models.NotificationStatusLocalExec {
		t.Fatalf("status = %s, want local_exec（本地执行不是失败也不是服务端送达）", rec.Status)
	}
	if rec.ResponsePayload != DigestLocalOnlyNote {
		t.Fatalf("response_payload = %q, want %q", rec.ResponsePayload, DigestLocalOnlyNote)
	}
	if rec.ErrorMessage != "" {
		t.Fatalf("local_exec record must not carry an error message, got %q", rec.ErrorMessage)
	}
	if rec.NextRetryAt != nil {
		t.Fatal("local_exec record must not be scheduled for retry")
	}
	if !strings.Contains(rec.RequestPayload, res.Title) {
		t.Fatalf("payload should carry the digest title, got %s", rec.RequestPayload)
	}
}

// 验收 #2：混合渠道时三个分桶各自独立、互不串味。
// 浏览器推送 → local_only；坏掉的 webhook → failed；两者都不算 server_delivered。
func TestDigestResultBucketsMixedChannels(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := seedScenarioOwner(t, db, "digest-buckets")
	product := models.Product{Name: "混合渠道产品", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)

	local := models.ProductNotification{
		ProductID: product.ID, Name: "浏览器", Type: models.NotificationTypeBrowserPush,
		Enabled: true, TriggerType: models.TriggerTypeAnyChange,
		DigestEnabled: true, DigestTime: "09:00", MaxRetries: 3,
		Config: `{"title":"t","body":"b"}`,
	}
	// 指向一个必然连不上的端口：这就是「渠道坏了」的真实形态。
	broken := models.ProductNotification{
		ProductID: product.ID, Name: "坏掉的webhook", Type: models.NotificationTypeWebHook,
		Enabled: true, TriggerType: models.TriggerTypeAnyChange,
		DigestEnabled: true, DigestTime: "09:00", MaxRetries: 3,
		Config: svc2NotificationJSON(WebHookConfig{URL: "http://127.0.0.1:1/hook"}),
	}
	if err := db.Create(&local).Error; err != nil {
		t.Fatalf("create local channel: %v", err)
	}
	if err := db.Create(&broken).Error; err != nil {
		t.Fatalf("create broken channel: %v", err)
	}

	notifier := &countingNotifier{err: NewNonRetryableError("WEBHOOK_FAILED", "连不上", nil)}
	svc := NewDigestService()
	svc.notifier = notifier

	now := time.Date(2026, 12, 30, 9, 0, 0, 0, time.Local)
	res, err := svc.SendDigestForProduct(product.ID, now)
	if err != nil {
		t.Fatalf("send digest: %v", err)
	}

	if res.LocalOnly != 1 {
		t.Fatalf("local_only = %d, want 1", res.LocalOnly)
	}
	if res.Failed != 1 {
		t.Fatalf("failed = %d, want 1", res.Failed)
	}
	if res.ServerDelivered != 0 {
		t.Fatalf("server_delivered = %d, want 0", res.ServerDelivered)
	}
	if res.Delivered {
		t.Fatal("delivered must stay false when only a failing webhook exists")
	}
	if res.DeferredDigests != 0 {
		t.Fatalf("deferred = %d, want 0", res.DeferredDigests)
	}
	// 本地执行渠道不该被调用，webhook 应该被调用一次。
	if calls := notifier.callCount(); calls != 1 {
		t.Fatalf("SendNotification calls = %d, want 1（只有 webhook）", calls)
	}
	// 两条记录两种终态，分桶与记录一一对应。
	var recs []models.NotificationRecord
	db.Where("trigger = ?", models.NotificationTriggerDigest).Find(&recs)
	if len(recs) != 2 {
		t.Fatalf("digest records = %d, want 2", len(recs))
	}
	seen := map[string]int{}
	for _, r := range recs {
		seen[r.Status]++
	}
	if seen[models.NotificationStatusLocalExec] != 1 || seen[models.NotificationStatusFailed] != 1 {
		t.Fatalf("record statuses = %v, want 1 local_exec + 1 failed", seen)
	}
}

// 验收 #2：全部渠道本地执行时任务日志必须说真话——
// 不能报「成功」，也不能把「本地执行」判成「所有摘要均发送失败」。
func TestDailyDigestTaskReportsLocalOnlyWithoutFailing(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := seedScenarioOwner(t, db, "digest-task-local")
	product := models.Product{Name: "只有浏览器推送的产品", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)

	// 任务按「当前分钟」匹配 digest_time，所以这里必须用真实的当前时刻。
	hm := time.Now().Format("15:04")
	n := models.ProductNotification{
		ProductID: product.ID, Name: "浏览器", Type: models.NotificationTypeBrowserPush,
		Enabled: true, TriggerType: models.TriggerTypeAnyChange,
		DigestEnabled: true, DigestTime: hm, MaxRetries: 3,
		Config: `{"title":"t","body":"b"}`,
	}
	if err := db.Create(&n).Error; err != nil {
		t.Fatalf("create channel: %v", err)
	}

	task := &models.ScheduledTask{Type: "daily_digest", Name: "每日摘要"}
	output, err := NewTaskExecutorService().executeDailyDigestTask(task)
	if err != nil {
		t.Fatalf("local-only digest must not be returned as an error, got %v", err)
	}
	if !strings.Contains(output, "本地执行") {
		t.Fatalf("task output must name the local-exec deliveries, got %q", output)
	}
	if !strings.Contains(output, "服务端送达 0 个产品") {
		t.Fatalf("task output must not pretend the server delivered anything, got %q", output)
	}
}

// 验收 #2：渠道真的失败时，任务日志要带出错误原文，而不是把它混成一句
// 「没有可投递渠道」——运维看日志时，「渠道坏了」和「没配渠道」是两件事。
func TestDailyDigestTaskReportsRealFailureWithReason(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := seedScenarioOwner(t, db, "digest-task-failed")
	product := models.Product{Name: "坏渠道产品", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)

	hm := time.Now().Format("15:04")
	n := models.ProductNotification{
		ProductID: product.ID, Name: "坏掉的webhook", Type: models.NotificationTypeWebHook,
		Enabled: true, TriggerType: models.TriggerTypeAnyChange,
		DigestEnabled: true, DigestTime: hm, MaxRetries: 3,
		Config: svc2NotificationJSON(WebHookConfig{URL: "http://127.0.0.1:1/hook"}),
	}
	if err := db.Create(&n).Error; err != nil {
		t.Fatalf("create channel: %v", err)
	}

	task := &models.ScheduledTask{Type: "daily_digest", Name: "每日摘要"}
	output, err := NewTaskExecutorService().executeDailyDigestTask(task)
	if err == nil {
		t.Fatalf("all-failed digest should be reported as an error, output=%q", output)
	}
	if !strings.Contains(output, "失败") {
		t.Fatalf("task output must report the failure, got %q", output)
	}
	if !strings.Contains(output, "个渠道发送失败") {
		t.Fatalf("task output must carry the per-channel failure reason, got %q", output)
	}
}

// 回归：浏览器推送的重发不该报「渠道仍不可用」。
// RetryRecordNow 对本地执行型渠道直接收成 local_exec，handler 必须把
// 「本地执行」和「失败」分开表达，否则用户点一次重发就收到一条假失败。
func TestRetryRecordOnLocalExecChannelStaysNeutralWithDigestNote(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := seedScenarioOwner(t, db, "digest-local-retry")
	product := models.Product{Name: "重发产品", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)

	n := models.ProductNotification{
		ProductID: product.ID, Name: "浏览器", Type: models.NotificationTypeBrowserPush,
		Enabled: true, TriggerType: models.TriggerTypeAnyChange,
		DigestEnabled: true, DigestTime: "09:00", MaxRetries: 3,
		Config: `{"title":"t","body":"b"}`,
	}
	if err := db.Create(&n).Error; err != nil {
		t.Fatalf("create channel: %v", err)
	}

	// 修复前留下的历史记录：浏览器推送渠道上一条 failed 的日报。
	// 重发按钮只对 failed/retrying 出现，这正是用户会点到的那个状态。
	rec := models.NotificationRecord{
		NotificationConfigID: n.ID,
		Status:               models.NotificationStatusFailed,
		Trigger:              models.NotificationTriggerDigest,
		RequestPayload:       `{"title":"昨日摘要","content":"昨日触发了 3 次提醒"}`,
		ErrorMessage:         "BROWSER_PUSH_LOCAL",
	}
	if err := db.Omit("MetricID", "MetricReportID").Create(&rec).Error; err != nil {
		t.Fatalf("create failed record: %v", err)
	}

	svc := NewNotificationRecordServiceWithDB(db)
	after, err := svc.RetryRecordNow(rec.ID)
	if err != nil {
		t.Fatalf("retry on local-exec must not return a business error, got %v", err)
	}
	if after.Status != models.NotificationStatusLocalExec {
		t.Fatalf("status = %s, want local_exec", after.Status)
	}
	// 日报触发走日报专属说明：用户点开的是「昨晚那份摘要」。
	if after.ResponsePayload != DigestLocalOnlyNote {
		t.Fatalf("response_payload = %q, want the digest-specific note %q",
			after.ResponsePayload, DigestLocalOnlyNote)
	}
	if after.ErrorMessage != "" {
		t.Fatalf("local-exec retry must not write an error message, got %q", after.ErrorMessage)
	}
}
