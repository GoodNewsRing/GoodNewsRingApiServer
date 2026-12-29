package services

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// TestBuildDigestStaleSectionListsYesterdaySilentMetrics 覆盖 T4 验收 #1：
// 昨天没有新上报的指标必须出现在 stale 段里，且每条带机器码 reason。
//
// 背景：旧实现遇到「昨天没有新值」直接 continue，日报只字不提，用户读到的是
// 「昨天什么都没发生」；而其中一条已经因为数据源 404 断流了。
func TestBuildDigestStaleSectionListsYesterdaySilentMetrics(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "digest-stale")
	product := models.Product{Name: "断流产品", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)

	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	// 前后各两天都断：最后一次上报在 3 天前，超过 24h 阈值。
	threeDaysAgo := now.AddDate(0, 0, -3)

	// 配了自动拉取、拉取从没成功过 → pull_failing。
	broken := models.Metric{
		ProductID: product.ID, Name: "外部订单数", Type: "http_api", Unit: "单",
		Enabled: true, Config: `{"mode":"pull","api_url":"https://example.com/x","response_value_path":"count","pull_interval":"5min"}`,
	}
	svc1MustCreate(t, db, &broken)
	svc1MustCreate(t, db, &models.MetricReport{
		MetricID: broken.ID, ProductID: product.ID, UserID: owner.ID,
		Value: 3, CreatedAt: threeDaysAgo,
	})

	// 没配自动拉取、只是昨天没有 → silent_gap（「可能没变化」而不是「去配接入」）。
	manual := models.Metric{
		ProductID: product.ID, Name: "今日调用量", Type: "custom", Unit: "次", Enabled: true,
	}
	svc1MustCreate(t, db, &manual)
	svc1MustCreate(t, db, &models.MetricReport{
		MetricID: manual.ID, ProductID: product.ID, UserID: owner.ID,
		Value: 42, CreatedAt: threeDaysAgo,
	})

	// 昨天有数据的那条不该进 stale 段。
	alive := models.Metric{
		ProductID: product.ID, Name: "Stars", Type: "github_star", Unit: "个", Enabled: true,
	}
	svc1MustCreate(t, db, &alive)
	svc1MustCreate(t, db, &models.MetricReport{
		MetricID: alive.ID, ProductID: product.ID, UserID: owner.ID,
		Value: 100, CreatedAt: now.AddDate(0, 0, -2),
	})
	svc1MustCreate(t, db, &models.MetricReport{
		MetricID: alive.ID, ProductID: product.ID, UserID: owner.ID,
		Value: 130, CreatedAt: now.AddDate(0, 0, -1).Truncate(time.Hour),
	})

	res, err := NewDigestService().BuildDigest(product.ID, now)
	if err != nil {
		t.Fatalf("build digest: %v", err)
	}
	if res.StaleMetrics != 2 {
		t.Fatalf("stale_metrics = %d, want 2 (stale=%+v)", res.StaleMetrics, res.Stale)
	}
	if len(res.Stale) != 2 {
		t.Fatalf("stale lines = %d, want 2", len(res.Stale))
	}

	byName := map[string]DigestStaleLine{}
	for _, l := range res.Stale {
		byName[l.Name] = l
	}
	brokenLine, ok := byName["外部订单数"]
	if !ok {
		t.Fatalf("broken metric must appear in stale section: %+v", res.Stale)
	}
	if brokenLine.Reason != StaleReasonPullFailing {
		t.Fatalf("broken reason = %q, want %q", brokenLine.Reason, StaleReasonPullFailing)
	}
	if brokenLine.FixPath != fmt.Sprintf("/products/%d/metrics/%d/edit", product.ID, broken.ID) {
		t.Fatalf("broken fix_path = %q, want metric edit page", brokenLine.FixPath)
	}
	if brokenLine.AgeHours == nil {
		t.Fatal("broken age_hours must be set: it did report 3 days ago")
	}
	if !strings.Contains(res.Content, "昨天没有新数据的指标（2 个）") {
		t.Fatalf("digest body must carry the stale header, got:\n%s", res.Content)
	}
	if !strings.Contains(res.Content, "外部订单数") || !strings.Contains(res.Content, "数据源一直没送来新数据") {
		t.Fatalf("stale note for a dead pull source must say so, got:\n%s", res.Content)
	}
	// 量词要补全：真机预览里出现过「数字停在 1 小时」这种半句话，读起来像被截断。
	if strings.Contains(res.Content, "数字停在") {
		t.Fatalf("stale note must not end at a bare duration, got:\n%s", res.Content)
	}
	if !strings.Contains(brokenLine.Note, "前的") {
		t.Fatalf("pull_failing note must say how old the last number is: %q", brokenLine.Note)
	}

	manualLine, ok := byName["今日调用量"]
	if !ok {
		t.Fatalf("manual metric must appear in stale section: %+v", res.Stale)
	}
	if manualLine.Reason != StaleReasonSilentGap {
		t.Fatalf("manual reason = %q, want %q", manualLine.Reason, StaleReasonSilentGap)
	}
	if _, ok := byName["Stars"]; ok {
		t.Fatal("metric with yesterday data must not be in stale section")
	}
	// 昨天有数据的那条仍是变化行：断流段不能把正常的能力挤掉。
	if !strings.Contains(res.Content, "↑ 30") {
		t.Fatalf("grown metric must still be reported, got:\n%s", res.Content)
	}
}

// TestBuildDigestStaleSectionSpeaksWhenNothingReported 全产品昨天都没数据时，
// 原来只有一句「昨天没有新的指标上报」，用户不知道是没变化还是断了。
func TestBuildDigestStaleSectionSpeaksWhenNothingReported(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "digest-stale-empty")
	product := models.Product{Name: "全静默产品", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)

	// 从没上报过、也没配接入 → never_reported（引导去配接入，而不是说「昨天没变化」）。
	never := models.Metric{ProductID: product.ID, Name: "新指标", Type: "custom", Unit: "次", Enabled: true}
	svc1MustCreate(t, db, &never)

	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	res, err := NewDigestService().BuildDigest(product.ID, now)
	if err != nil {
		t.Fatalf("build digest: %v", err)
	}
	if len(res.Stale) != 1 || res.Stale[0].Reason != StaleReasonNeverReported {
		t.Fatalf("stale = %+v, want one never_reported line", res.Stale)
	}
	if res.Stale[0].AgeHours != nil {
		t.Fatal("never reported metric must carry nil age_hours, not 0")
	}
	if !strings.Contains(res.Content, "还没有接过数据") {
		t.Fatalf("never_reported note must ask for onboarding, got:\n%s", res.Content)
	}
}

// TestSendDigestWritesDigestRecordNotManualTest 覆盖 T4 验收 #2：
// 日报发送成功后只写 trigger=digest 的独立记录，不再写 notification_test_results。
func TestSendDigestWritesDigestRecordNotManualTest(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "digest-record")
	product := models.Product{Name: "日报记录产品", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)

	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer webhook.Close()

	channel := models.ProductNotification{
		ProductID: product.ID, Name: "本地 WebHook", Type: models.NotificationTypeWebHook,
		Enabled: true, TriggerType: models.TriggerTypeAnyChange,
		Config:        `{"url":"` + webhook.URL + `","method":"POST"}`,
		DigestEnabled: true, DigestTime: "09:00",
	}
	if err := db.Create(&channel).Error; err != nil {
		t.Fatalf("create channel: %v", err)
	}

	metric := models.Metric{ProductID: product.ID, Name: "增长", Type: "custom", Unit: "次", Enabled: true}
	svc1MustCreate(t, db, &metric)
	now := time.Date(2026, 12, 30, 9, 0, 0, 0, time.Local)
	svc1MustCreate(t, db, &models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: owner.ID,
		Value: 10, CreatedAt: now.AddDate(0, 0, -2)})
	svc1MustCreate(t, db, &models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: owner.ID,
		Value: 20, CreatedAt: now.AddDate(0, 0, -1).Truncate(time.Hour)})

	res, err := NewDigestService().SendDigestForProduct(product.ID, now)
	if err != nil {
		t.Fatalf("send digest: %v", err)
	}
	if !res.Delivered || res.DigestRecords != 1 {
		t.Fatalf("delivered=%v digest_records=%d, want true/1", res.Delivered, res.DigestRecords)
	}

	// 1) 独立事实记录：trigger=digest，status=success，且 metric 外键列为 NULL。
	var digestRecords []models.NotificationRecord
	db.Where("notification_config_id = ? AND trigger = ?", channel.ID, models.NotificationTriggerDigest).Find(&digestRecords)
	if len(digestRecords) != 1 {
		t.Fatalf("digest records = %d, want 1", len(digestRecords))
	}
	if digestRecords[0].Status != models.NotificationStatusSuccess {
		t.Fatalf("digest record status = %q, want success", digestRecords[0].Status)
	}
	var metricID *uint
	db.Raw("SELECT metric_id FROM notification_records WHERE id = ?", digestRecords[0].ID).Scan(&metricID)
	if metricID != nil && *metricID != 0 {
		t.Fatalf("digest record metric_id = %v, want NULL (FK-safe)", *metricID)
	}

	// 2) 不再冒充手动测试。
	var testResults int64
	db.Model(&models.NotificationTestResult{}).Where("notification_config_id = ?", channel.ID).Count(&testResults)
	if testResults != 0 {
		t.Fatalf("notification_test_results = %d, want 0", testResults)
	}

	// 3) 「昨晚日报发了没」可以直接查：trigger=digest 过滤。
	records, total, err := NewNotificationRecordServiceWithDB(db).GetRecordsByConfigID(
		channel.ID, 1, 10, &RecordFilter{Trigger: models.NotificationTriggerDigest})
	if err != nil {
		t.Fatalf("query digest records: %v", err)
	}
	if total != 1 || len(records) != 1 {
		t.Fatalf("digest query total=%d len=%d, want 1/1", total, len(records))
	}
	if records[0].Trigger != models.NotificationTriggerDigest {
		t.Fatalf("queried record trigger = %q", records[0].Trigger)
	}

	// 4) 真实送达仍能参与可用性判定（不是 verified，因为没做过手动测试）。
	stats, err := NewNotificationRecordServiceWithDB(db).GetConfigStats(channel.ID)
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if stats.Availability != models.AvailabilityOK {
		t.Fatalf("availability = %q, want %q (digest send is a real success)", stats.Availability, models.AvailabilityOK)
	}
	if stats.LastManualAt != nil {
		t.Fatal("digest must not be recorded as a manual test")
	}
}

// TestSendDigestRecordsFailureToo 覆盖真机发现的一处缺口：日报只在发送成功时留
// 独立记录，渠道坏掉的那个早晨，产品通知记录页显示「昨晚没有日报」——用户会
// 读成「日报没开」，而不是「日报发了但没送到」。失败也必须留一条 trigger=digest 的记录。
func TestSendDigestRecordsFailureToo(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "digest-fail-record")
	product := models.Product{Name: "日报失败产品", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)
	svc1MustCreate(t, db, &models.Metric{ProductID: product.ID, Name: "订单", Type: "custom",
		Unit: "单", Enabled: true})

	// 指向一个必然拒绝连接的端口：真实失败路径，不用 mock 假报错。
	channel := models.ProductNotification{
		ProductID: product.ID, Name: "坏掉的 WebHook", Type: models.NotificationTypeWebHook,
		Enabled: true, TriggerType: models.TriggerTypeAnyChange,
		Config:        `{"url":"http://127.0.0.1:59999/notify","method":"POST"}`,
		DigestEnabled: true, DigestTime: "09:00",
	}
	if err := db.Create(&channel).Error; err != nil {
		t.Fatalf("create channel: %v", err)
	}

	res, err := NewDigestService().SendDigestForProduct(product.ID,
		time.Date(2026, 12, 30, 9, 0, 0, 0, time.Local))
	if err != nil {
		t.Fatalf("send digest: %v", err)
	}
	if res.Delivered {
		t.Fatal("unreachable webhook must not be reported as delivered")
	}
	if res.DigestRecords != 1 {
		t.Fatalf("digest_records = %d, want 1 (failure is a fact too)", res.DigestRecords)
	}
	if res.DeliveryError == "" {
		t.Fatal("delivery_error must explain why the digest did not arrive")
	}

	var rec models.NotificationRecord
	if err := db.Where("notification_config_id = ? AND trigger = ?", channel.ID,
		models.NotificationTriggerDigest).First(&rec).Error; err != nil {
		t.Fatalf("digest failure record not written: %v", err)
	}
	if rec.Status != models.NotificationStatusFailed {
		t.Fatalf("status = %q, want failed", rec.Status)
	}
	if rec.ErrorMessage == "" {
		t.Fatal("failed digest record must carry the error message")
	}

	// 失败不能写成「手动测试失败」：它同样是真实发送，只是没送达。
	var testResults int64
	db.Model(&models.NotificationTestResult{}).Where("notification_config_id = ?", channel.ID).Count(&testResults)
	if testResults != 0 {
		t.Fatalf("notification_test_results = %d, want 0", testResults)
	}
}

// TestAdviceSentenceReadsIntCounts 覆盖一条真机发现：params 里的次数是 int，
// 而 AdviceSentence 只认 float64，于是日报印出「已经连续 0 次拉取失败」——
// 一句既不真实又让人泄气的话。次数读不出来时宁可不提次数，也绝不印 0。
func TestAdviceSentenceReadsIntCounts(t *testing.T) {
	cases := []struct {
		name    string
		params  map[string]interface{}
		code    string
		mustHas []string
		mustNot []string
	}{
		{
			name: "int 次数必须读对",
			code: AdvicePullFailure,
			params: map[string]interface{}{
				"metric_name": "外部订单数", "consecutive_failures": 7, "age_hours": 1.2,
			},
			mustHas: []string{"7 次", "鉴权"},
			mustNot: []string{"0 次", "1 次"},
		},
		{
			name: "float64 次数仍然读对",
			code: AdvicePullFailure,
			params: map[string]interface{}{
				"metric_name": "外部订单数", "consecutive_failures": float64(3),
			},
			mustHas: []string{"3 次"},
			mustNot: []string{"0 次"},
		},
		{
			name: "次数缺失时不硬编 0",
			code: AdvicePullFailure,
			params: map[string]interface{}{
				"metric_name": "外部订单数",
			},
			mustHas: []string{"拉取已连续失败", "鉴权"},
			mustNot: []string{"0 次", "0 次拉取"},
		},
		{
			name: "体检 pull_failing 带次数时换成次数句",
			code: AdviceMetricPullFailing,
			params: map[string]interface{}{
				"metric_name": "外部订单数", "consecutive_failures": 5, "age_hours": 2,
			},
			mustHas: []string{"5 次", "数据源"},
			mustNot: []string{"0 次"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := AdviceSentence(Advice{TitleCode: c.code, Params: c.params})
			if s == "" {
				t.Fatalf("%s 渲染成空句", c.code)
			}
			for _, want := range c.mustHas {
				if !strings.Contains(s, want) {
					t.Fatalf("句子缺少 %q: %q", want, s)
				}
			}
			for _, bad := range c.mustNot {
				if strings.Contains(s, bad) {
					t.Fatalf("句子出现了不该有的 %q: %q", bad, s)
				}
			}
		})
	}
}

// TestStaleAdviceCarriesFailureCount 覆盖「体检已报 pull_failing + 拉取正在连续失败」
// 的指标：首页仍然只有一条入口，但那一条要能说出现在到底失败了几次。
func TestStaleAdviceCarriesFailureCount(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "stale-failcount")
	product := models.Product{Name: "断流计数产品", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)

	metric := models.Metric{
		ProductID: product.ID, Name: "外部订单数", Type: "http_api", Enabled: true,
		Config: `{"mode":"pull","apiUrl":"https://example.com/x","pullInterval":"5min"}`,
	}
	svc1MustCreate(t, db, &metric)

	// 直接落一行「已告警、连续失败 9 次」：体检侧会因此报 metric_pull_failing。
	alerted := time.Now().Add(-time.Minute)
	if err := db.Create(&models.MetricPullFailure{
		ProductID: product.ID, MetricID: metric.ID, Source: models.PullSourceHttpPull,
		ConsecutiveFailures: 9, LastError: "404", LastFailureAt: &alerted, AlertedAt: &alerted,
	}).Error; err != nil {
		t.Fatalf("seed failure row: %v", err)
	}

	adv := NewAdviceServiceWithDB(db).BuildToday(owner.ID, time.Now())
	var stale *Advice
	dup := 0
	for i := range adv.Advices {
		switch adv.Advices[i].TitleCode {
		case AdviceMetricPullFailing:
			stale = &adv.Advices[i]
		case AdvicePullFailure:
			if adv.Advices[i].MetricID == metric.ID {
				dup++
			}
		}
	}
	if stale == nil {
		t.Fatalf("体检侧 pull_failing 应出现在建议里: %+v", adv.Advices)
	}
	if dup != 0 {
		t.Fatal("同一指标不应同时出现 pull_failure 与 metric_pull_failing 两条")
	}
	if got := stale.Params["consecutive_failures"]; got != 9 {
		t.Fatalf("consecutive_failures = %v(%T), want 9 —— 首页那条建议必须说得出真实次数", got, got)
	}
	if s := AdviceSentence(*stale); !strings.Contains(s, "9 次") {
		t.Fatalf("建议句应带真实次数: %q", s)
	}
}
