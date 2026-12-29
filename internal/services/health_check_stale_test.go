package services

// 数据断流的三类原因：从没接上 / 接上了但拉不回来 / 曾经有数最近静默。
// 这三类在体检里是同一个机器码（stale_metric），但修法完全不同：
// 说成同一句「可能是拉取或上报断了」，用户按提示修一次仍然没数，就不再信它。

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// staleTestProduct 建一个产品 + 一个指标（指标配置由调用方给）。
func staleTestProduct(t *testing.T, typ, config string) (*HealthCheckService, models.Product, models.Metric, *gorm.DB) {
	t.Helper()
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "stale-"+typ+"-"+itoa(uint(time.Now().UnixNano()%1000000)))
	product := models.Product{Name: "断流产品", OwnerID: owner.ID, WebhookToken: "wh-stale-" + itoa(uint(time.Now().UnixNano()%1000000))}
	svc1MustCreate(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "调用量", Type: typ, Enabled: true, Config: config}
	svc1MustCreate(t, db, &metric)
	return NewHealthCheckService(), product, metric, db
}

// addStaleReport 写入一条指定时间的上报。
func addStaleReport(t *testing.T, db *gorm.DB, product models.Product, metricID uint, at time.Time) {
	t.Helper()
	if err := db.Create(&models.MetricReport{
		MetricID: metricID, ProductID: product.ID, UserID: product.OwnerID, Value: 7,
		CreatedAt: at, UpdatedAt: at,
	}).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}
}

// staleIssueOf 返回该产品上的 stale_metric 问题（没有则失败）。
func staleIssueOf(t *testing.T, svc *HealthCheckService, product models.Product) HealthIssue {
	t.Helper()
	report, err := svc.CheckProduct(product.ID, product.OwnerID)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	for _, i := range report.Issues {
		if i.Code == HealthStaleMetric {
			return i
		}
	}
	t.Fatalf("缺少 stale_metric 问题：%+v", report.Issues)
	return HealthIssue{}
}

// 从没接上：没有数据、没有自动拉取、也不是 Push —— 要去配接入，不该吓成 warn。
func TestStaleIssueNeverReported(t *testing.T) {
	svc, product, _, _ := staleTestProduct(t, "custom", "")
	issue := staleIssueOf(t, svc, product)
	if issue.Reason != StaleReasonNeverReported {
		t.Fatalf("reason = %q, want %q", issue.Reason, StaleReasonNeverReported)
	}
	if issue.Level != "info" {
		t.Fatalf("level = %q，从没接上要引导而不是报警", issue.Level)
	}
	if issue.LastReportAt != nil || issue.AgeHours != nil {
		t.Fatalf("从没上报过时不能给出上报时间：%+v", issue)
	}
	// 从没接上的修复入口是指标详情页（去配接入），不是编辑页（改已有配置）。
	if strings.HasSuffix(issue.FixPath, "/edit") {
		t.Fatalf("fix_path = %q，从没接上应指向详情页", issue.FixPath)
	}
}

// 配了自动拉取却从没拉成功：不是「没接上」，是拉取一直在失败，要报 warn 并指向拉取配置。
func TestStaleIssuePullFailingNeverPulled(t *testing.T) {
	cfg, _ := json.Marshal(map[string]string{
		"mode": "pull", "apiUrl": "http://example.com/metric", "responseValuePath": "value", "pullInterval": "5min",
	})
	svc, product, metric, _ := staleTestProduct(t, "http_api", string(cfg))
	issue := staleIssueOf(t, svc, product)

	if issue.Reason != StaleReasonPullFailing {
		t.Fatalf("reason = %q, want %q", issue.Reason, StaleReasonPullFailing)
	}
	if issue.Level != "warn" {
		t.Fatalf("level = %q，自动拉取一直没成功属于会漏数的故障", issue.Level)
	}
	want := "/products/" + itoa(product.ID) + "/metrics/" + itoa(metric.ID) + "/edit"
	if issue.FixPath != want {
		t.Fatalf("fix_path = %q, want %q（要指向拉取配置）", issue.FixPath, want)
	}
}

// Pull 指标有旧数据但最后一次成功拉取已经超过两个周期：失败在反复发生，仍是拉取失败。
func TestStaleIssuePullFailingAfterSuccess(t *testing.T) {
	cfg, _ := json.Marshal(map[string]string{
		"mode": "pull", "apiUrl": "http://example.com/metric", "responseValuePath": "value", "pullInterval": "5min",
	})
	svc, product, metric, db := staleTestProduct(t, "http_api", string(cfg))

	// 三天前有数据，最后一次成功拉取也在三天前：此后每 5 分钟一次的拉取全部失败。
	old := time.Now().Add(-72 * time.Hour)
	addStaleReport(t, db, product, metric.ID, old)
	if err := db.Model(&models.Metric{}).Where("id = ?", metric.ID).
		Update("last_pull_at", old).Error; err != nil {
		t.Fatalf("set last_pull_at: %v", err)
	}

	issue := staleIssueOf(t, svc, product)
	if issue.Reason != StaleReasonPullFailing {
		t.Fatalf("reason = %q, want %q", issue.Reason, StaleReasonPullFailing)
	}
	if issue.LastReportAt == nil || issue.AgeHours == nil || *issue.AgeHours < 71 {
		t.Fatalf("断流问题必须带上「最后一次是什么时候」：%+v", issue)
	}
}

// 有数、最近也成功拉过（周期内）——只是数据本身没变：静默，不是故障。
func TestStaleIssueSilentGap(t *testing.T) {
	svc, product, metric, db := staleTestProduct(t, "custom", "")
	// 30 小时前有过上报，之后再没有：超过 24 小时阈值，但不是自动拉取。
	addStaleReport(t, db, product, metric.ID, time.Now().Add(-30*time.Hour))
	issue := staleIssueOf(t, svc, product)
	if issue.Reason != StaleReasonSilentGap {
		t.Fatalf("reason = %q, want %q", issue.Reason, StaleReasonSilentGap)
	}
	if issue.Level != "info" {
		t.Fatalf("level = %q，没有变化的指标不该报警", issue.Level)
	}
}

// 阈值口径：24 小时边界。23 小时内的数据在体检里不算断流。
func TestStaleIssueThresholdIs24Hours(t *testing.T) {
	svc, product, metric, db := staleTestProduct(t, "custom", "")
	addStaleReport(t, db, product, metric.ID, time.Now().Add(-23*time.Hour))
	report, err := svc.CheckProduct(product.ID, product.OwnerID)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	for _, i := range report.Issues {
		if i.Code == HealthStaleMetric {
			t.Fatalf("23 小时前上报的指标不该被判成断流：%+v", i)
		}
	}
}

// 建议层：断流建议排在第一档（与渠道并列），并带原因与相对时间。
func TestAdviceStaleMetricIsTopPriorityWithReason(t *testing.T) {
	db, userID, productID := adviceSetup(t)
	metric := models.Metric{ProductID: productID, Name: "今日调用量", Type: "custom", Enabled: true}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	old := time.Now().Add(-50 * time.Hour)
	if err := db.Create(&models.MetricReport{
		MetricID: metric.ID, ProductID: productID, UserID: userID, Value: 3, CreatedAt: old, UpdatedAt: old,
	}).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}

	out := NewAdviceServiceWithDB(db).BuildToday(userID, time.Now())
	var stale *Advice
	for i := range out.Advices {
		if out.Advices[i].Code == HealthStaleMetric {
			stale = &out.Advices[i]
		}
	}
	if stale == nil {
		t.Fatalf("期望有断流建议：%+v", out.Advices)
	}
	if stale.Priority != advicePriorityStale {
		t.Fatalf("priority = %d, want %d（数据断了要与渠道并列第一档）", stale.Priority, advicePriorityStale)
	}
	if stale.TitleCode != AdviceMetricStale {
		t.Fatalf("title_code = %q, want %q（silent_gap 用通用句）", stale.TitleCode, AdviceMetricStale)
	}
	if stale.Params["reason"] != StaleReasonSilentGap {
		t.Fatalf("params.reason = %v, want %q", stale.Params["reason"], StaleReasonSilentGap)
	}
	if age, ok := stale.Params["age_hours"].(float64); !ok || age < 49 || age > 51 {
		t.Fatalf("params.age_hours = %v（要能把「多久前」说清）", stale.Params["age_hours"])
	}
	// 句子必须和首页/AI/日报同源，且带相对时间而不是「最近 7 天」的旧口径。
	if s := AdviceSentence(*stale); !strings.Contains(s, "2 天") && !strings.Contains(s, "50 小时") {
		t.Fatalf("句子缺少相对时间：%q", s)
	}
	if out.Advices[0].Code != HealthStaleMetric {
		t.Fatalf("断流建议应排在第一条，实际第一条 = %q", out.Advices[0].Code)
	}
}

// 断流优先于上手步骤：两件事同时存在时，先让用户看见断流。
func TestAdviceStaleRanksBeforeOnboarding(t *testing.T) {
	db, userID, productID := adviceSetup(t)
	metric := models.Metric{ProductID: productID, Name: "订单", Type: "custom", Enabled: true}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	old := time.Now().Add(-30 * time.Hour)
	db.Create(&models.MetricReport{MetricID: metric.ID, ProductID: productID, UserID: userID, Value: 1, CreatedAt: old, UpdatedAt: old})

	out := NewAdviceServiceWithDB(db).BuildToday(userID, time.Now())
	staleIdx, onboardIdx := -1, -1
	for i, a := range out.Advices {
		if a.Code == HealthStaleMetric && staleIdx < 0 {
			staleIdx = i
		}
		if a.Code == AdviceOnboardingStep && onboardIdx < 0 {
			onboardIdx = i
		}
	}
	if staleIdx < 0 {
		t.Fatalf("缺少断流建议：%+v", out.Advices)
	}
	if onboardIdx >= 0 && staleIdx > onboardIdx {
		t.Fatalf("断流(%d) 必须排在上手步骤(%d) 之前：%+v", staleIdx, onboardIdx, out.Advices)
	}
}

// Pull 失败的建议用细分 title_code 与那条专属句。
func TestAdvicePullFailingTitleCode(t *testing.T) {
	db, userID, productID := adviceSetup(t)
	cfg, _ := json.Marshal(map[string]string{"mode": "pull", "apiUrl": "http://example.com/x", "responseValuePath": "value", "pullInterval": "5min"})
	metric := models.Metric{ProductID: productID, Name: "拉取指标", Type: "http_api", Enabled: true, Config: string(cfg)}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	old := time.Now().Add(-90 * time.Hour)
	db.Create(&models.MetricReport{MetricID: metric.ID, ProductID: productID, UserID: userID, Value: 2, CreatedAt: old, UpdatedAt: old})
	// 最后一次成功拉取也在 90 小时前，而周期是 5 分钟：连续失败。
	if err := db.Model(&models.Metric{}).Where("id = ?", metric.ID).Update("last_pull_at", old).Error; err != nil {
		t.Fatalf("update last_pull_at: %v", err)
	}

	out := NewAdviceServiceWithDB(db).BuildToday(userID, time.Now())
	var got *Advice
	for i := range out.Advices {
		if out.Advices[i].Code == HealthStaleMetric {
			got = &out.Advices[i]
		}
	}
	if got == nil {
		t.Fatalf("缺少断流建议：%+v", out.Advices)
	}
	if got.TitleCode != AdviceMetricPullFailing {
		t.Fatalf("title_code = %q, want %q", got.TitleCode, AdviceMetricPullFailing)
	}
	if s := AdviceSentence(*got); !strings.Contains(s, "数据源") {
		t.Fatalf("拉取失败的句子必须指向数据源：%q", s)
	}
}
