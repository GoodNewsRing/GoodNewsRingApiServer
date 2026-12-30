package services

import (
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// digestFailFixture 造一个「有日报、有坏渠道」的最小产品：owner 一人即可。
// 渠道指向必然拒绝连接的端口，走真实失败路径，不用 mock 假报错。
func digestFailFixture(t *testing.T, db *gorm.DB, slug string) (models.User, models.Product, models.ProductNotification) {
	t.Helper()
	owner := seedScenarioOwner(t, db, slug)
	product := models.Product{Name: "日报告警产品-" + slug, OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)
	svc1MustCreate(t, db, &models.Metric{ProductID: product.ID, Name: "订单", Type: "custom",
		Unit: "单", Enabled: true})

	channel := models.ProductNotification{
		ProductID: product.ID, Name: "坏掉的日报通道", Type: models.NotificationTypeWebHook,
		Enabled: true, TriggerType: models.TriggerTypeAnyChange,
		Config:        `{"url":"http://127.0.0.1:59999/notify","method":"POST"}`,
		DigestEnabled: true, DigestTime: "09:00",
	}
	if err := db.Create(&channel).Error; err != nil {
		t.Fatalf("create channel: %v", err)
	}
	return owner, product, channel
}

func digestAlertsOf(t *testing.T, db *gorm.DB, productID uint) []models.Message {
	t.Helper()
	var msgs []models.Message
	db.Where("type = ? AND related_type = ? AND related_id = ?",
		models.MessageTypeSystem, ChannelAlertCode, productID).
		Order("id ASC").Find(&msgs)
	return msgs
}

// 验收 #1：日报发送失败要写出一条 channel_failure 系统消息，且正文标明来源
// 是「每日摘要」而不是指标触发。T4 之后日报失败只落记录不写消息，渠道坏掉
// 的那个早晨，用户不看记录页就完全不知道摘要没送到。
func TestDigestFailureWritesChannelAlert(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner, product, channel := digestFailFixture(t, db, "digest-alert")

	res, err := NewDigestService().SendDigestForProduct(product.ID,
		time.Date(2026, 12, 30, 9, 0, 0, 0, time.Local))
	if err != nil {
		t.Fatalf("send digest: %v", err)
	}
	if res.Delivered {
		t.Fatal("unreachable webhook must not be reported as delivered")
	}

	msgs := digestAlertsOf(t, db, product.ID)
	if len(msgs) != 1 {
		t.Fatalf("want 1 channel_failure message for the owner, got %d", len(msgs))
	}
	msg := msgs[0]
	if msg.ReceiverID != owner.ID {
		t.Fatalf("alert receiver = %d, want owner %d", msg.ReceiverID, owner.ID)
	}
	for _, want := range []string{"每日摘要", "坏掉的日报通道"} {
		if !strings.Contains(msg.Title, want) {
			t.Fatalf("title %q missing %q", msg.Title, want)
		}
	}
	for _, want := range []string{"每日摘要", "不是指标触发的通知", "坏掉的日报通道", "connection refused"} {
		if !strings.Contains(msg.Content, want) {
			t.Fatalf("content missing %q:\n%s", want, msg.Content)
		}
	}
	// 正文不能写成增长口径：日报丢的不是某次指标变化。
	for _, bad := range []string{"这次增长", "变成"} {
		if strings.Contains(msg.Content, bad) {
			t.Fatalf("digest alert must not use metric wording %q:\n%s", bad, msg.Content)
		}
	}

	// extra_data 要能区分来源，前端可据此在消息中心换图标/文案。
	if !strings.Contains(msg.ExtraData, `"source":"digest"`) {
		t.Fatalf("extra_data should mark digest source, got %s", msg.ExtraData)
	}
	if messageNotificationID(msg.ExtraData) != channel.ID {
		t.Fatalf("extra_data channel id mismatch: %s", msg.ExtraData)
	}

	// 底层事实不变：日报失败记录仍落库，metric 外键仍为 NULL。
	var rec models.NotificationRecord
	if err := db.Where("notification_config_id = ? AND trigger = ?", channel.ID,
		models.NotificationTriggerDigest).First(&rec).Error; err != nil {
		t.Fatalf("digest failure record missing: %v", err)
	}
	if rec.Status != models.NotificationStatusFailed {
		t.Fatalf("digest record status = %q, want failed", rec.Status)
	}
}

// 验收 #2 + #3：同一渠道已在冷却窗口内告警过，日报失败不再重复推送。
// 先指标后日报、先日报后指标两个方向都要成立——去重只认渠道身份，不认触发来源。
func TestDigestFailureDedupedByExistingAlert(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	_, product, channel := digestFailFixture(t, db, "digest-dedupe")
	alert := NewChannelAlertServiceWithDB(db)

	// 方向一：先来一条指标失败告警（同一渠道、同 6h 窗口）。
	metricFailed := models.NotificationRecord{
		NotificationConfigID: channel.ID, MetricID: 1, Trigger: models.NotificationTriggerMetric,
		Status: models.NotificationStatusFailed, ErrorMessage: "状态码: 401",
	}
	if err := db.Create(&metricFailed).Error; err != nil {
		t.Fatalf("seed metric failure: %v", err)
	}
	// MetricID=1 不存在也要能告警：摘要读不到指标只降级，不能阻止写消息。
	if ok, err := alert.NotifyChannelFailure(metricFailed.ID); err != nil || !ok {
		t.Fatalf("metric alert should be written: ok=%v err=%v", ok, err)
	}
	if got := len(digestAlertsOf(t, db, product.ID)); got != 1 {
		t.Fatalf("seed: want 1 alert, got %d", got)
	}

	// 同一渠道当天日报失败 → 冷却窗口内，必须被抑制。
	res, err := NewDigestService().SendDigestForProduct(product.ID,
		time.Date(2026, 12, 30, 9, 0, 0, 0, time.Local))
	if err != nil {
		t.Fatalf("send digest: %v", err)
	}
	if res.DigestRecords != 1 {
		t.Fatalf("digest record should still be written, got %d", res.DigestRecords)
	}
	if got := len(digestAlertsOf(t, db, product.ID)); got != 1 {
		t.Fatalf("digest failure within dedupe window must not push again, got %d alerts", got)
	}

	// 方向二：另一产品的同一窗口里，先日报失败、再指标失败，指标失败也应被抑制。
	_, product2, channel2 := digestFailFixture(t, db, "digest-dedupe-2")
	if _, err := NewDigestService().SendDigestForProduct(product2.ID,
		time.Date(2026, 12, 30, 9, 0, 0, 0, time.Local)); err != nil {
		t.Fatalf("send digest 2: %v", err)
	}
	if got := len(digestAlertsOf(t, db, product2.ID)); got != 1 {
		t.Fatalf("digest alert for second product: want 1, got %d", got)
	}
	metricFailed2 := models.NotificationRecord{
		NotificationConfigID: channel2.ID, MetricID: 2, Trigger: models.NotificationTriggerMetric,
		Status: models.NotificationStatusFailed, ErrorMessage: "状态码: 500",
	}
	if err := db.Create(&metricFailed2).Error; err != nil {
		t.Fatalf("seed metric failure 2: %v", err)
	}
	if ok, err := alert.NotifyChannelFailure(metricFailed2.ID); err != nil || ok {
		t.Fatalf("metric alert after digest alert must be deduped: ok=%v err=%v", ok, err)
	}
	if got := len(digestAlertsOf(t, db, product2.ID)); got != 1 {
		t.Fatalf("second product alerts leaked: got %d", got)
	}
}

// 同一渠道每天的日报都失败：连号必须按「日报」数（连续 3 天 = 3 次），
// 不能把同渠道的指标失败也算进去，也不能把 3 天说成「连续 1 次」。
func TestDigestConsecutiveCountsOnlyDigests(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	_, _, channel := digestFailFixture(t, db, "digest-count")
	base := time.Now().Add(-72 * time.Hour)

	// 中间插一条指标失败：它不该被算进「连续几天日报没送到」。
	if err := db.Create(&models.NotificationRecord{
		NotificationConfigID: channel.ID, Trigger: models.NotificationTriggerMetric,
		Status: models.NotificationStatusFailed, ErrorMessage: "指标失败",
		CreatedAt: base.Add(30 * time.Hour),
	}).Error; err != nil {
		t.Fatalf("seed metric failure: %v", err)
	}
	for i := 0; i < 3; i++ {
		if err := db.Create(&models.NotificationRecord{
			NotificationConfigID: channel.ID, Trigger: models.NotificationTriggerDigest,
			Status: models.NotificationStatusFailed, ErrorMessage: "connection refused",
			CreatedAt: base.Add(time.Duration(i) * 24 * time.Hour),
		}).Error; err != nil {
			t.Fatalf("seed digest failure %d: %v", i, err)
		}
	}

	var last models.NotificationRecord
	if err := db.Where("notification_config_id = ? AND trigger = ?", channel.ID,
		models.NotificationTriggerDigest).Order("created_at DESC").First(&last).Error; err != nil {
		t.Fatalf("last digest record: %v", err)
	}
	sum := BuildFailureSummary(db, &last)
	if sum.Consecutive != 3 {
		t.Fatalf("consecutive = %d, want 3 (digest-only chain)", sum.Consecutive)
	}
	if sum.Trigger != models.NotificationTriggerDigest {
		t.Fatalf("summary trigger = %q, want digest (record drawer must tell digest from growth)", sum.Trigger)
	}
	content := AlertContentForDigest("坏掉的日报通道", &last, sum)
	for _, want := range []string{"连续 3 次", "每日摘要", "从 "} {
		if !strings.Contains(content, want) {
			t.Fatalf("content missing %q:\n%s", want, content)
		}
	}
	// 日期只精确到分钟，断言「从哪一天开始」避免时间漂移导致误红。
	if !strings.Contains(content, base.Format("2006-01-02")) {
		t.Fatalf("content should name first failure day %s:\n%s", base.Format("2006-01-02"), content)
	}
}

// 本地执行型渠道（浏览器推送）的日报「失败」是必然的正常结果，不能写告警。
func TestDigestFailureOnLocalExecChannelWritesNoAlert(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	product, _, _, channel := seedLocalExecTriggerFixture(t, db, models.NotificationTypeBrowserPush)
	// 打开日报：日报对本地执行型渠道同样「服务端投递失败」。
	if err := db.Model(&models.ProductNotification{}).Where("id = ?", channel.ID).
		Updates(map[string]interface{}{"digest_enabled": true, "digest_time": "09:00"}).Error; err != nil {
		t.Fatalf("enable digest: %v", err)
	}

	res, err := NewDigestService().SendDigestForProduct(product.ID,
		time.Date(2026, 12, 30, 9, 0, 0, 0, time.Local))
	if err != nil {
		t.Fatalf("send digest: %v", err)
	}
	if res.DigestRecords == 0 {
		t.Fatal("digest record should still be written (as local_exec)")
	}
	if got := len(digestAlertsOf(t, db, product.ID)); got != 0 {
		t.Fatalf("local-exec channel digest must not alert, got %d messages", got)
	}
}

// 渠道在本条日报失败之后又真实发送成功：旧失败记录被标 failed 时不应再告警。
// 日报失败记录本身带 created_at，用一条更晚的 success 记录模拟「用户已经修好」。
func TestDigestFailureSkippedWhenChannelRecovered(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	_, product, channel := digestFailFixture(t, db, "digest-recovered")

	// 先写一条日报失败记录（真实失败路径）。
	failed, err := NewNotificationRecordServiceWithDB(db).RecordDigestSend(
		channel.ID, "昨日报", "正文", NewNonRetryableError("connection_refused", "connection refused", nil))
	if err != nil || failed == nil {
		t.Fatalf("record digest failure: rec=%v err=%v", failed, err)
	}
	// 再写一条更晚的日报成功记录：渠道已恢复。
	if _, err := NewNotificationRecordServiceWithDB(db).RecordDigestSend(channel.ID, "今日报", "正文", nil); err != nil {
		t.Fatalf("record digest success: %v", err)
	}

	// 迟到的失败记录被标 failed 时进告警入口：恢复判断必须静默。
	gated := models.NotificationRecord{
		NotificationConfigID: channel.ID, Trigger: models.NotificationTriggerDigest,
		Status: models.NotificationStatusFailed, ErrorMessage: "connection refused",
	}
	if err := db.Create(&gated).Error; err != nil {
		t.Fatalf("seed late failure: %v", err)
	}
	if err := db.Model(&models.NotificationRecord{}).Where("id = ?", gated.ID).
		UpdateColumn("created_at", failed.CreatedAt.Add(-time.Minute)).Error; err != nil {
		t.Fatalf("backdate: %v", err)
	}
	if err := db.Model(&models.NotificationRecord{}).Where("id = ?", gated.ID).
		UpdateColumn("updated_at", failed.UpdatedAt.Add(-time.Second)).Error; err != nil {
		t.Fatalf("backdate updated_at: %v", err)
	}

	ok, err := NewChannelAlertServiceWithDB(db).NotifyChannelFailure(gated.ID)
	if err != nil {
		t.Fatalf("notify: %v", err)
	}
	if ok {
		t.Fatal("a late failure after a newer success must not alert")
	}
	if got := len(digestAlertsOf(t, db, product.ID)); got != 0 {
		t.Fatalf("recovered channel must stay quiet, got %d alerts", got)
	}
}
