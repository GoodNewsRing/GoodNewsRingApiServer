package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// pullAlertFixture 建一个「所有者 + 一个成员 + 一个产品 + 一个 http_api 拉取指标」的最小现场。
func pullAlertFixture(t *testing.T) (db *gorm.DB, product models.Product, metric models.Metric, userID uint) {
	t.Helper()
	db = svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := models.User{Username: "pullowner", Email: "pullowner@test.local", ApiToken: "tok-pull-owner"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	member := models.User{Username: "pullmember", Email: "pullmember@test.local", ApiToken: "tok-pull-member"}
	if err := db.Create(&member).Error; err != nil {
		t.Fatalf("create member: %v", err)
	}

	product = models.Product{Name: "拉取产品", OwnerID: owner.ID}
	if err := db.Create(&product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}
	if err := db.Create(&models.ProductMember{ProductID: product.ID, UserID: member.ID}).Error; err != nil {
		t.Fatalf("create member link: %v", err)
	}

	metric = models.Metric{
		ProductID: product.ID, Name: "外部订单数", Type: "http_api", Enabled: true,
		Config: `{"mode":"pull","apiUrl":"https://example.com/x","pullInterval":"5min"}`,
	}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	return db, product, metric, owner.ID
}

func pullFailureEventOf(product models.Product, metric models.Metric, err error) PullFailureEvent {
	return PullFailureEvent{
		ProductID:  product.ID,
		MetricID:   metric.ID,
		MetricName: metric.Name,
		Source:     models.PullSourceHttpPull,
		Err:        err,
	}
}

func pullMessagesOf(t *testing.T, db *gorm.DB, productID uint, relatedType string) []models.Message {
	t.Helper()
	var msgs []models.Message
	if err := db.Where("type = ? AND related_type = ? AND related_id = ?",
		models.MessageTypeSystem, relatedType, productID).Order("id ASC").Find(&msgs).Error; err != nil {
		t.Fatalf("query messages: %v", err)
	}
	return msgs
}

// 连续 3 次普通失败才告警：偶发网络抖动不该打扰用户。
func TestPullFailureAlertsAfterThreshold(t *testing.T) {
	db, product, metric, _ := pullAlertFixture(t)
	svc := NewPullFailureAlertServiceWithDB(db)
	ev := pullFailureEventOf(product, metric, errors.New("发送HTTP请求失败: connection reset"))

	for i := 1; i <= PullAlertThreshold; i++ {
		wrote, err := svc.ReportFailure(ev)
		if err != nil {
			t.Fatalf("ReportFailure #%d: %v", i, err)
		}
		if i < PullAlertThreshold && wrote {
			t.Fatalf("第 %d 次失败不应告警（阈值 %d）", i, PullAlertThreshold)
		}
		if i == PullAlertThreshold && !wrote {
			t.Fatalf("第 %d 次失败应当告警", PullAlertThreshold)
		}
	}

	msgs := pullMessagesOf(t, db, product.ID, PullFailureCode)
	// 所有者 + 成员各一条。
	if len(msgs) != 2 {
		t.Fatalf("want 2 alert messages (owner+member), got %d", len(msgs))
	}
	for _, m := range msgs {
		if m.Status != models.MessageStatusUnread {
			t.Fatalf("告警应为未读: %+v", m)
		}
		if !strings.Contains(m.Title, "外部订单数") && !strings.Contains(m.Title, "拉取") {
			t.Fatalf("标题应指明是哪条数据: %q", m.Title)
		}
		if !strings.Contains(m.Content, "最后一次成功拉取") {
			t.Fatalf("内容应说明数字停在哪: %q", m.Content)
		}
	}
}

// 数据源明确 500（硬失败）一次就告警，不必等 3 次。
func TestPullFailureHardErrorAlertsImmediately(t *testing.T) {
	db, product, metric, _ := pullAlertFixture(t)
	svc := NewPullFailureAlertServiceWithDB(db)

	ev := pullFailureEventOf(product, metric, &PullTargetError{StatusCode: 500, Detail: "boom"})
	wrote, err := svc.ReportFailure(ev)
	if err != nil {
		t.Fatalf("ReportFailure: %v", err)
	}
	if !wrote {
		t.Fatal("5xx 硬失败应一次告警")
	}
	msgs := pullMessagesOf(t, db, product.ID, PullFailureCode)
	if len(msgs) != 2 {
		t.Fatalf("want 2, got %d", len(msgs))
	}
}

// 同一产品 24 小时内只产生一条失败告警（去重），即使持续失败。
func TestPullFailureDedupedPerDay(t *testing.T) {
	db, product, metric, _ := pullAlertFixture(t)
	svc := NewPullFailureAlertServiceWithDB(db)
	ev := pullFailureEventOf(product, metric, &PullTargetError{StatusCode: 502, Detail: "bad gateway"})

	wrote1, err := svc.ReportFailure(ev)
	if err != nil || !wrote1 {
		t.Fatalf("first failure: wrote=%v err=%v", wrote1, err)
	}
	// 再失败 5 次，全部落在 24 小时窗口内。
	for i := 0; i < 5; i++ {
		wrote, err := svc.ReportFailure(ev)
		if err != nil {
			t.Fatalf("repeat #%d: %v", i, err)
		}
		if wrote {
			t.Fatalf("窗口内第 %d 次重复失败不该再告警", i)
		}
	}
	msgs := pullMessagesOf(t, db, product.ID, PullFailureCode)
	if len(msgs) != 2 {
		t.Fatalf("24h 内只该有 2 条（owner+member），got %d", len(msgs))
	}
}

// 恢复成功写「已恢复」，并把旧的失败告警标为已处理（闭环）。
func TestPullRecoveredClosesAlert(t *testing.T) {
	db, product, metric, _ := pullAlertFixture(t)
	svc := NewPullFailureAlertServiceWithDB(db)
	ev := pullFailureEventOf(product, metric, &PullTargetError{StatusCode: 503, Detail: "unavailable"})

	if wrote, err := svc.ReportFailure(ev); err != nil || !wrote {
		t.Fatalf("alert: wrote=%v err=%v", wrote, err)
	}

	wrote, err := svc.ReportSuccess(PullFailureEvent{
		ProductID: product.ID, MetricID: metric.ID, MetricName: metric.Name, Source: models.PullSourceHttpPull,
	})
	if err != nil {
		t.Fatalf("ReportSuccess: %v", err)
	}
	if !wrote {
		t.Fatal("恢复后应写一条恢复消息")
	}

	recovered := pullMessagesOf(t, db, product.ID, PullRecoveredCode)
	if len(recovered) != 2 {
		t.Fatalf("want 2 recovered messages, got %d", len(recovered))
	}
	for _, m := range recovered {
		if !strings.Contains(m.Content, "重新取到数据") {
			t.Fatalf("恢复消息内容: %q", m.Content)
		}
	}

	// 旧告警必须被标成已读，且 extra_data 带 resolved:true。
	old := pullMessagesOf(t, db, product.ID, PullFailureCode)
	for _, m := range old {
		if m.Status != models.MessageStatusRead {
			t.Fatalf("旧告警应已被处理: %+v", m)
		}
		if !strings.Contains(m.ExtraData, `"resolved":true`) {
			t.Fatalf("旧告警 extra_data 应标 resolved: %q", m.ExtraData)
		}
	}

	// 计数清零：再成功一次不会重复写恢复消息。
	wrote2, err := svc.ReportSuccess(PullFailureEvent{
		ProductID: product.ID, MetricID: metric.ID, MetricName: metric.Name, Source: models.PullSourceHttpPull,
	})
	if err != nil {
		t.Fatalf("second success: %v", err)
	}
	if wrote2 {
		t.Fatal("已恢复后再次成功不该重复写恢复消息")
	}
}

// 从未告警过的成功不写恢复消息（成功是常态，不打扰）。
func TestPullSuccessWithoutAlertIsQuiet(t *testing.T) {
	db, product, metric, _ := pullAlertFixture(t)
	svc := NewPullFailureAlertServiceWithDB(db)
	wrote, err := svc.ReportSuccess(PullFailureEvent{
		ProductID: product.ID, MetricID: metric.ID, Source: models.PullSourceHttpPull,
	})
	if err != nil {
		t.Fatalf("ReportSuccess: %v", err)
	}
	if wrote {
		t.Fatal("没有失败告警时不该写恢复消息")
	}
	if msgs := pullMessagesOf(t, db, product.ID, PullRecoveredCode); len(msgs) != 0 {
		t.Fatalf("got %d recovered messages", len(msgs))
	}
}

// GitHub 仓库级失败：MetricID=0，按产品一条，指向产品编辑页。
func TestPullFailureGitHubRepoLevelAlertsOnce(t *testing.T) {
	db, product, _, _ := pullAlertFixture(t)
	svc := NewPullFailureAlertServiceWithDB(db)

	ev := PullFailureEvent{
		ProductID: product.ID,
		Source:    models.PullSourceGitHubSync,
		Repo:      "https://github.com/o/r",
		Err:       errors.New("同步GitHub仓库失败: 404 Not Found"),
	}
	wrote, err := svc.ReportFailure(ev)
	if err != nil {
		t.Fatalf("ReportFailure: %v", err)
	}
	if !wrote {
		t.Fatal("仓库 404 属于硬失败，应一次告警")
	}

	msgs := pullMessagesOf(t, db, product.ID, PullFailureCode)
	if len(msgs) != 2 {
		t.Fatalf("want 2, got %d", len(msgs))
	}
	for _, m := range msgs {
		if !strings.Contains(m.Content, "404") && !strings.Contains(m.Content, "仓库") {
			t.Fatalf("仓库级告警应说明仓库与错误: %q", m.Content)
		}
		if !strings.Contains(m.ExtraData, `"path":"/products/`) {
			t.Fatalf("extra_data 应带直达路径: %q", m.ExtraData)
		}
	}

	// 仓库级计数只有一行（metric_id=0），不按指标各记一条。
	var rows []models.MetricPullFailure
	if err := db.Where("product_id = ? AND source = ?", product.ID, models.PullSourceGitHubSync).Find(&rows).Error; err != nil {
		t.Fatalf("query rows: %v", err)
	}
	if len(rows) != 1 || rows[0].MetricID != 0 {
		t.Fatalf("want exactly 1 repo-level row, got %+v", rows)
	}
}

// 同一条拉取失败必须出现在今日建议里，且优先级与「数据断流」同档（1），
// 路径直达指标编辑页。
func TestPullFailureAdviceAppearsWithTopPriority(t *testing.T) {
	db, product, metric, userID := pullAlertFixture(t)
	// 补一条正常上报，避免该指标被 stale/never_reported 抢走。
	db.Create(&models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: userID, Value: 10})

	svc := NewPullFailureAlertServiceWithDB(db)
	if wrote, err := svc.ReportFailure(pullFailureEventOf(product, metric, &PullTargetError{StatusCode: 500, Detail: "boom"})); err != nil || !wrote {
		t.Fatalf("alert: wrote=%v err=%v", wrote, err)
	}

	adv := NewAdviceServiceWithDB(db).BuildToday(userID, time.Now())
	var found *Advice
	var staleFound *Advice
	for i := range adv.Advices {
		switch adv.Advices[i].TitleCode {
		case AdvicePullFailure:
			found = &adv.Advices[i]
		case AdviceMetricStale, AdviceMetricPullFailing, AdviceMetricNeverReported:
			if adv.Advices[i].MetricID == metric.ID {
				staleFound = &adv.Advices[i]
			}
		}
	}
	if found == nil {
		t.Fatalf("今日建议里应出现 %s，实际: %+v", AdvicePullFailure, adv.Advices)
	}
	if found.Priority != advicePriorityStale {
		t.Fatalf("优先级 = %d, want %d", found.Priority, advicePriorityStale)
	}
	if want := fmt.Sprintf("/products/%d/metrics/%d/edit", product.ID, metric.ID); found.Path != want {
		t.Fatalf("path = %q, want %q", found.Path, want)
	}
	if staleFound != nil && staleFound.TitleCode == AdviceMetricPullFailing {
		// 同一指标只给一个入口：体检已经报过 pull_failing 时，告警表不再重复。
		t.Fatal("同一指标的 pull_failing 不应同时出现在建议里两次")
	}
	if s := AdviceSentence(*found); !strings.Contains(s, "连续") || !strings.Contains(s, "鉴权") {
		t.Fatalf("建议句应说明连续失败与修法: %q", s)
	}

	// 排在第一档：所有 priority=1 之后才是 onboarding(2)。
	for i, a := range adv.Advices {
		if a.Priority > adv.Advices[0].Priority && found.Priority > adv.Advices[0].Priority {
			t.Fatalf("第 %d 条优先级更高，拉取失败应在前: %+v", i, a)
		}
		break
	}
}

// 响应 200 但取不到配置字段：属于目标端契约变了，一次就告警。
func TestPullTargetExtractErrorIsHardFailure(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"200 但字段缺失", &PullTargetError{Detail: "提取响应值失败（字段 value）: 路径不存在"}, true},
		{"5xx", &PullTargetError{StatusCode: 503, Detail: "down"}, true},
		{"超时", &PullTargetError{Timeout: true, Detail: "deadline"}, true},
		{"普通网络错误", errors.New("发送HTTP请求失败: connection reset"), false},
	}
	for _, c := range cases {
		if got := isHardPullError(c.err); got != c.want {
			t.Fatalf("%s: isHardPullError = %v, want %v", c.name, got, c.want)
		}
	}
}

// 同一产品下两条不同指标的断流，冷却窗口不能互相顶掉：
// related_id 是产品级的，去重必须按 extra_data 里的 metric_id 过滤。
func TestPullFailureDedupeIsPerMetricNotPerProduct(t *testing.T) {
	db, product, metricA, _ := pullAlertFixture(t)
	svc := NewPullFailureAlertServiceWithDB(db)

	metricB := models.Metric{
		ProductID: product.ID, Name: "退款金额", Type: "http_api", Enabled: true,
		Config: `{"mode":"pull","apiUrl":"https://example.com/y","pullInterval":"5min"}`,
	}
	if err := db.Create(&metricB).Error; err != nil {
		t.Fatalf("create metricB: %v", err)
	}

	hard := &PullTargetError{StatusCode: 500, Detail: "boom"}
	wroteA, err := svc.ReportFailure(pullFailureEventOf(product, metricA, hard))
	if err != nil || !wroteA {
		t.Fatalf("metricA first failure: wrote=%v err=%v", wroteA, err)
	}
	wroteB, err := svc.ReportFailure(pullFailureEventOf(product, metricB, hard))
	if err != nil {
		t.Fatalf("metricB failure: %v", err)
	}
	if !wroteB {
		t.Fatal("另一条指标断流也要告警，不能因为同产品已有告警被顶掉")
	}

	msgA := pullMessagesOf(t, db, product.ID, PullFailureCode)
	var bodyA, bodyB bool
	for _, m := range msgA {
		if strings.Contains(m.ExtraData, fmt.Sprintf(`"metric_id":%d`, metricA.ID)) {
			bodyA = true
		}
		if strings.Contains(m.ExtraData, fmt.Sprintf(`"metric_id":%d`, metricB.ID)) {
			bodyB = true
		}
	}
	if !bodyA || !bodyB {
		t.Fatalf("两条指标的告警都应存在（A=%v B=%v），实际 %d 条", bodyA, bodyB, len(msgA))
	}

	// 同一指标第二次硬失败仍在 24h 窗口内：不再写。
	wroteA2, err := svc.ReportFailure(pullFailureEventOf(product, metricA, hard))
	if err != nil || wroteA2 {
		t.Fatalf("metricA repeat: wrote=%v err=%v", wroteA2, err)
	}
}

// 断流告警必须进前 5 条：同档的 stale_metric 会覆盖多个产品，只按产品 ID 排
// 会把正在失败的断流挤出首页。真机上 product_id 靠后的断流就是这样消失的：
// 消息中心有、首页没有，用户以为首页没跟上。
func TestPullFailureAdviceRanksAboveQuietStale(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := models.User{Username: "rankowner", Email: "rankowner@test.local", ApiToken: "tok-rank-owner"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}

	// 先建 6 个「早就静默」的产品（ID 更小），各带一条 72 小时没更新的指标：
	// 真实账号里 stale_metric 就是这样占满前 5 条的。
	for i := 0; i < adviceLimit+1; i++ {
		p := models.Product{Name: fmt.Sprintf("静默产品%d", i), OwnerID: owner.ID,
			WebhookToken: fmt.Sprintf("rankquiet%d", i)}
		if err := db.Create(&p).Error; err != nil {
			t.Fatalf("create quiet product: %v", err)
		}
		m := models.Metric{ProductID: p.ID, Name: "静默指标", Type: "custom", Enabled: true, Config: "{}"}
		if err := db.Create(&m).Error; err != nil {
			t.Fatalf("create quiet metric: %v", err)
		}
		old := time.Now().Add(-72 * time.Hour)
		if err := db.Create(&models.MetricReport{MetricID: m.ID, ProductID: p.ID, UserID: owner.ID, Value: 1, CreatedAt: old}).Error; err != nil {
			t.Fatalf("create quiet report: %v", err)
		}
	}

	// 断流产品最后建（ID 最大），模拟「刚接进来就坏了」。
	product := models.Product{Name: "断流产品", OwnerID: owner.ID, WebhookToken: "rankbroken"}
	if err := db.Create(&product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}
	metric := models.Metric{
		ProductID: product.ID, Name: "外部订单数", Type: "http_api", Enabled: true,
		Config: `{"mode":"pull","apiUrl":"https://example.com/x","pullInterval":"5min"}`,
	}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	db.Create(&models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: owner.ID, Value: 10})

	if wrote, err := NewPullFailureAlertServiceWithDB(db).ReportFailure(
		pullFailureEventOf(product, metric, &PullTargetError{StatusCode: 500, Detail: "boom"}),
	); err != nil || !wrote {
		t.Fatalf("alert: wrote=%v err=%v", wrote, err)
	}

	out := NewAdviceServiceWithDB(db).BuildToday(owner.ID, time.Now())
	found := false
	for _, a := range out.Advices {
		if a.TitleCode == AdvicePullFailure && a.MetricID == metric.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("断流建议应在展示的前 %d 条里，实际: %+v", adviceLimit, out.Advices)
	}
}

// 经过 PullMetricData 的 fmt.Errorf 包装后，类型仍要能认出来：
// 2026-12-30 真机上出现过「404 等了 3 次才报」，根因就是外层用 %v 把
// PullTargetError 抹成了字符串，isHardPullError 认不出来。
func TestPullTargetErrorSurvivesWrapping(t *testing.T) {
	db := newServices1DB(t)
	svc := newHttpPullServiceForTest()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not here", http.StatusNotFound)
	}))
	defer server.Close()

	product := models.Product{Name: "p", OwnerID: 1, WebhookToken: "wraptoken"}
	if err := db.Create(&product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}
	cfg, _ := json.Marshal(HttpPullConfig{Mode: "pull", ApiUrl: server.URL, ResponseValuePath: "v"})
	metric := models.Metric{ProductID: product.ID, Name: "m", Type: "http_api", Config: string(cfg), Enabled: true}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}

	err := svc.PullMetricData(metric.ID)
	if err == nil {
		t.Fatal("want error")
	}
	if !isHardPullError(err) {
		t.Fatalf("404 经包装后仍应判为硬失败，实际 err = %v", err)
	}
}

// 响应 200 但字段取不到，同样是一次即告警（目标端契约变了）。
func TestPullExtractFailureIsHardAfterWrapping(t *testing.T) {
	db := newServices1DB(t)
	svc := newHttpPullServiceForTest()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"other":1}`))
	}))
	defer server.Close()

	product := models.Product{Name: "p", OwnerID: 1, WebhookToken: "extracttoken"}
	if err := db.Create(&product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}
	cfg, _ := json.Marshal(HttpPullConfig{Mode: "pull", ApiUrl: server.URL, ResponseValuePath: "value"})
	metric := models.Metric{ProductID: product.ID, Name: "m", Type: "http_api", Config: string(cfg), Enabled: true}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}

	err := svc.PullMetricData(metric.ID)
	if err == nil {
		t.Fatal("want error")
	}
	if !isHardPullError(err) {
		t.Fatalf("字段缺失一次即应判硬失败，实际 err = %v", err)
	}
}
