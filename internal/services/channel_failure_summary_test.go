package services

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// summaryFixture 摘要相关用例的最小数据集：一个产品、一个指标、一个外部渠道。
// 摘要里的每个字段都派生自这三张既有表，不新增任何表。
type summaryFixture struct {
	Owner   models.User
	Product models.Product
	Metric  models.Metric
	Notif   models.ProductNotification
}

func seedSummaryFixture(t *testing.T, db *gorm.DB, slug string) summaryFixture {
	t.Helper()
	owner := models.User{Username: "owner-" + slug, Email: slug + "@test.local", ApiToken: "tok-" + slug}
	db.Create(&owner)
	product := models.Product{Name: "增长看板", OwnerID: owner.ID}
	db.Create(&product)
	metric := models.Metric{ProductID: product.ID, Name: "注册数", Unit: "人"}
	db.Create(&metric)
	notif := models.ProductNotification{ProductID: product.ID, Name: "运营群", Type: models.NotificationTypeWebHook, Enabled: true, Config: `{"url":"http://x"}`}
	db.Create(&notif)
	return summaryFixture{Owner: owner, Product: product, Metric: metric, Notif: notif}
}

func summaryRecordPayload(t *testing.T) string {
	t.Helper()
	raw, err := json.Marshal(map[string]string{
		"title":   "注册数突破 1200",
		"content": "指标「注册数」从 1204 变成 1260（+56人）",
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return string(raw)
}

// 摘要必须说清「这次没送达的是哪次增长」：产品、指标、旧值→新值、变化量。
// 这是用户在消息中心里判断「要不要马上换渠道」的唯一依据。
func TestFailureSummaryIncludesLostEvent(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	f := seedSummaryFixture(t, db, "lost")

	report := models.MetricReport{MetricID: f.Metric.ID, ProductID: f.Product.ID, UserID: f.Owner.ID, Value: 1260, Change: 56}
	db.Create(&report)

	rec := models.NotificationRecord{
		NotificationConfigID: f.Notif.ID,
		MetricID:             f.Metric.ID,
		MetricReportID:       report.ID,
		Status:               models.NotificationStatusFailed,
		RetryCount:           2,
		ErrorMessage:         "状态码: 401",
		RequestPayload:       summaryRecordPayload(t),
	}
	db.Create(&rec)

	sum := BuildFailureSummary(db, &rec)
	if sum == nil {
		t.Fatal("summary should not be nil")
	}
	if sum.ProductName != "增长看板" {
		t.Fatalf("product name = %q, want 增长看板", sum.ProductName)
	}
	if sum.MetricName != "注册数" || sum.Unit != "人" {
		t.Fatalf("metric = %q/%q, want 注册数/人", sum.MetricName, sum.Unit)
	}
	if sum.NewValue != 1260 || sum.OldValue != 1204 || sum.Change != 56 {
		t.Fatalf("values = old %.1f new %.1f change %.1f, want 1204/1260/56", sum.OldValue, sum.NewValue, sum.Change)
	}
	if !sum.HasEvent {
		t.Fatal("has_event should be true when a metric report is linked")
	}
	if sum.Title != "注册数突破 1200" || sum.Content == "" {
		t.Fatalf("payload title/content = %q / %q", sum.Title, sum.Content)
	}
}

// 连续失败次数按「同渠道 + 同指标」数：渠道挂两个指标时，A 连坏 3 次、
// B 只坏 1 次，告警不能把两件事混成「连续 4 次」。
func TestFailureSummaryConsecutiveCount(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := models.User{Username: "c-owner", Email: "c@test.local", ApiToken: "tok-c"}
	db.Create(&owner)
	product := models.Product{Name: "增长看板", OwnerID: owner.ID}
	db.Create(&product)
	metricA := models.Metric{ProductID: product.ID, Name: "注册数", Unit: "人"}
	metricB := models.Metric{ProductID: product.ID, Name: "支付额", Unit: "元"}
	db.Create(&metricA)
	db.Create(&metricB)
	notif := models.ProductNotification{ProductID: product.ID, Name: "运营群", Type: models.NotificationTypeWebHook, Enabled: true, Config: `{"url":"http://x"}`}
	db.Create(&notif)

	base := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	mk := func(metricID uint, at time.Time) models.NotificationRecord {
		r := models.NotificationRecord{
			NotificationConfigID: notif.ID,
			MetricID:             metricID,
			Status:               models.NotificationStatusFailed,
			ErrorMessage:         "状态码: 401",
		}
		db.Create(&r)
		// 显式写回 created_at，避免被 GORM 的自动时间覆盖。
		db.Model(&r).UpdateColumn("created_at", at)
		return r
	}

	oldestA := mk(metricA.ID, base.Add(-3*time.Hour))
	mk(metricA.ID, base.Add(-2*time.Hour))
	mk(metricA.ID, base.Add(-1*time.Hour))
	mk(metricB.ID, base.Add(-30*time.Minute))

	var latestA models.NotificationRecord
	db.Where("notification_config_id = ? AND metric_id = ?", notif.ID, metricA.ID).
		Order("created_at DESC, id DESC").First(&latestA)
	sumA := BuildFailureSummary(db, &latestA)
	if sumA.Consecutive != 3 || sumA.LostCount != 3 {
		t.Fatalf("metric A consecutive/lost = %d/%d, want 3/3", sumA.Consecutive, sumA.LostCount)
	}
	if !sumA.FirstFailureAt.Equal(base.Add(-3 * time.Hour)) {
		t.Fatalf("first failure at = %v, want %v", sumA.FirstFailureAt, base.Add(-3*time.Hour))
	}

	var onlyB models.NotificationRecord
	db.Where("notification_config_id = ? AND metric_id = ?", notif.ID, metricB.ID).First(&onlyB)
	sumB := BuildFailureSummary(db, &onlyB)
	if sumB.Consecutive != 1 {
		t.Fatalf("metric B consecutive = %d, want 1 (must not merge other metrics)", sumB.Consecutive)
	}

	// 中间插入一次成功（同渠道同指标），连号必须断开。
	db.Model(&models.NotificationRecord{}).Where("id = ?", oldestA.ID).Update("status", models.NotificationStatusSuccess)
	sumAfterSuccess := BuildFailureSummary(db, &latestA)
	if sumAfterSuccess.Consecutive != 2 {
		t.Fatalf("after a success in between, consecutive = %d, want 2", sumAfterSuccess.Consecutive)
	}
}

// 告警正文必须把「丢了什么」写进去：这是用户唯一会看到的渠道失败出口。
func TestChannelAlertContentContainsSummary(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	f := seedSummaryFixture(t, db, "alert")

	report := models.MetricReport{MetricID: f.Metric.ID, ProductID: f.Product.ID, UserID: f.Owner.ID, Value: 1260, Change: 56}
	db.Create(&report)

	// 三条失败，让「连续 N 次」真的 > 1。
	var last models.NotificationRecord
	for i := 0; i < 3; i++ {
		last = models.NotificationRecord{
			NotificationConfigID: f.Notif.ID,
			MetricID:             f.Metric.ID,
			MetricReportID:       report.ID,
			Status:               models.NotificationStatusFailed,
			ErrorMessage:         "状态码: 401",
			RequestPayload:       summaryRecordPayload(t),
		}
		db.Create(&last)
	}

	svc := NewChannelAlertServiceWithDB(db)
	ok, err := svc.NotifyChannelFailure(last.ID)
	if err != nil {
		t.Fatalf("notify: %v", err)
	}
	if !ok {
		t.Fatal("expected alert to be written")
	}

	var msgs []models.Message
	db.Where("related_type = ? AND related_id = ?", ChannelAlertCode, f.Product.ID).Find(&msgs)
	if len(msgs) == 0 {
		t.Fatal("expected alert message")
	}
	for _, m := range msgs {
		for _, want := range []string{
			"增长看板",                 // 产品名
			"注册数",                  // 指标名
			"连续 3 次",               // 连续失败次数
			"状态码: 401",             // 最近错误
			"1204", "1260", "+56人", // 值变化
		} {
			if !strings.Contains(m.Content, want) {
				t.Fatalf("alert content missing %q:\n%s", want, m.Content)
			}
		}
	}
}

// 摘要拿不到数据时（老记录没有 report / payload 不是 JSON）不能空正文，
// 必须回退到旧一句话文案，且告警照常写出。
func TestChannelAlertFallsBackWhenNoReport(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	f := seedSummaryFixture(t, db, "fb")

	rec := models.NotificationRecord{
		NotificationConfigID: f.Notif.ID,
		Status:               models.NotificationStatusFailed,
		ErrorMessage:         "状态码: 401",
		RequestPayload:       "not-json",
	}
	db.Create(&rec)

	svc := NewChannelAlertServiceWithDB(db)
	ok, err := svc.NotifyChannelFailure(rec.ID)
	if err != nil {
		t.Fatalf("notify: %v", err)
	}
	if !ok {
		t.Fatal("alert must still be written even without a summary")
	}

	var msgs []models.Message
	db.Where("related_type = ? AND related_id = ?", ChannelAlertCode, f.Product.ID).Find(&msgs)
	if len(msgs) == 0 {
		t.Fatal("expected alert message")
	}
	for _, m := range msgs {
		if strings.TrimSpace(m.Content) == "" || strings.TrimSpace(m.Title) == "" {
			t.Fatal("fallback alert must keep a non-empty title and content")
		}
		if !strings.Contains(m.Content, "状态码: 401") {
			t.Fatalf("fallback content should still carry the raw error, got %q", m.Content)
		}
	}
}

// 批量版只对 failed 记录生成，key 是记录 ID（给列表接口用，避免 N+1）。
func TestBuildFailureSummariesOnlyForFailed(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	f := seedSummaryFixture(t, db, "batch")

	failed := models.NotificationRecord{
		NotificationConfigID: f.Notif.ID,
		MetricID:             f.Metric.ID,
		Status:               models.NotificationStatusFailed,
		ErrorMessage:         "状态码: 401",
	}
	db.Create(&failed)
	success := models.NotificationRecord{
		NotificationConfigID: f.Notif.ID,
		MetricID:             f.Metric.ID,
		Status:               models.NotificationStatusSuccess,
	}
	db.Create(&success)

	records := []models.NotificationRecord{failed, success}
	got := BuildFailureSummaries(db, records)
	if got[failed.ID] == nil {
		t.Fatal("failed record should have a summary")
	}
	if _, ok := got[success.ID]; ok {
		t.Fatal("success record must not get a failure summary")
	}
	if len(got) != 1 {
		t.Fatalf("summaries count = %d, want 1", len(got))
	}
}

// 长故障（60 条）必须数成 60，不能被「按行数截断」数成 50：
// 告警说错量级会让用户低估影响面。
func TestFailureSummaryLongChainCountsExactly(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	f := seedSummaryFixture(t, db, "long")

	base := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	var last models.NotificationRecord
	for i := 0; i < 60; i++ {
		r := models.NotificationRecord{
			NotificationConfigID: f.Notif.ID,
			MetricID:             f.Metric.ID,
			Status:               models.NotificationStatusFailed,
			ErrorMessage:         "状态码: 401",
		}
		db.Create(&r)
		at := base.Add(-time.Duration(i) * time.Hour)
		db.Model(&r).UpdateColumn("created_at", at)
		r.CreatedAt = at
		if i == 0 {
			last = r // i=0 是最新的一条
		}
	}

	sum := BuildFailureSummary(db, &last)
	if sum.Consecutive != 60 || sum.LostCount != 60 {
		t.Fatalf("long chain consecutive/lost = %d/%d, want 60/60", sum.Consecutive, sum.LostCount)
	}
}

// 报告存在但没有任何值变化时，正文不能出现「从 0 变成 0（+0）」。
func TestAlertContentSkipsMeaninglessZeroChange(t *testing.T) {
	rec := &models.NotificationRecord{
		ID:                   1,
		NotificationConfigID: 7,
		ErrorMessage:         "timeout",
		CreatedAt:            time.Now(),
	}
	sum := &FailureSummary{
		ProductName: "增长看板",
		MetricName:  "注册数",
		HasEvent:    true,
		Consecutive: 1,
		LostCount:   1,
	}
	content := AlertContentWithSummary("运营群", rec, sum)
	if strings.Contains(content, "+0") || strings.Contains(content, "从 0 变成 0") {
		t.Fatalf("content should not print a meaningless zero change:\n%s", content)
	}
	if !strings.Contains(content, "增长看板") || !strings.Contains(content, "注册数") {
		t.Fatalf("content should still name product/metric:\n%s", content)
	}
	if !strings.Contains(content, "timeout") {
		t.Fatalf("content should still carry the raw error:\n%s", content)
	}
}

// 「已达最大重试次数」只是结论，告警必须把根因带出来，否则用户不知道该修什么。
func TestFailureWithLastErrorKeepsRootCause(t *testing.T) {
	got := failureWithLastError(`发送请求失败: Post "http://127.0.0.1:59999/notify": dial tcp: connect: connection refused`, "已达最大重试次数")
	if !strings.Contains(got, "已达最大重试次数") || !strings.Contains(got, "connection refused") {
		t.Fatalf("conclusion + root cause expected, got %q", got)
	}

	// 没有上次错误时只留结论，不能出现空括号。
	if only := failureWithLastError("", "已达最大重试次数"); only != "已达最大重试次数" {
		t.Fatalf("empty last error should yield conclusion only, got %q", only)
	}

	// 不要重复拼接同一句。
	if dup := failureWithLastError("已达最大重试次数", "已达最大重试次数"); dup != "已达最大重试次数" {
		t.Fatalf("should not duplicate conclusion, got %q", dup)
	}
}

// 真机复现的文案：用户打开这条告警就能同时看到「连续 N 次」和根因错误。
func TestAlertContentShowsRootCauseAtMaxRetries(t *testing.T) {
	rec := &models.NotificationRecord{
		ID:                   100,
		NotificationConfigID: 56,
		ErrorMessage:         `已达最大重试次数（最近一次错误：dial tcp: connect: connection refused）`,
		CreatedAt:            time.Now(),
	}
	sum := &FailureSummary{
		ProductName: "内容社区",
		MetricName:  "日活用户",
		OldValue:    3124,
		NewValue:    3130,
		Change:      6,
		Unit:        "人",
		HasEvent:    true,
		Consecutive: 1,
		LostCount:   1,
	}
	content := AlertContentWithSummary("备用告警通道", rec, sum)
	for _, want := range []string{"备用告警通道", "连续 1 次", "connection refused", "内容社区", "日活用户", "3124", "3130"} {
		if !strings.Contains(content, want) {
			t.Fatalf("content missing %q:\n%s", want, content)
		}
	}
}

// 错误文案自带「最近一次错误：」时不能二次前置，否则读起来是
// 「最近一次错误：已达最大重试次数（最近一次错误：…）」。
func TestAlertContentAvoidsNestedErrorPrefix(t *testing.T) {
	rec := &models.NotificationRecord{
		ErrorMessage: `已达最大重试次数（最近一次错误：dial tcp: connect: connection refused）`,
		CreatedAt:    time.Now(),
	}
	content := AlertContentWithSummary("备用告警通道", rec, &FailureSummary{Consecutive: 1})
	if strings.Count(content, "最近一次错误") != 1 {
		t.Fatalf("error prefix should appear exactly once:\n%s", content)
	}
	if !strings.Contains(content, "connection refused") {
		t.Fatalf("root cause must survive:\n%s", content)
	}
}
