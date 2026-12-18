package services

import (
	"encoding/json"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// seedScenarioOwner 建一个 owner 用户（唯一字段显式设置，SQLite 把空串视为重复）。
func seedScenarioOwner(t *testing.T, db *gorm.DB, suffix string) models.User {
	t.Helper()
	user := models.User{
		Username: "scenario-owner-" + suffix,
		Email:    "scenario-" + suffix + "@example.com",
		ApiToken: "scenario-api-" + suffix,
		GithubID: "scenario-gh-" + suffix,
	}
	svc1MustCreateUser(t, db, &user)
	return user
}

// TestScenarioGitHubStarCelebrate 验证「星标庆祝」场景的完整产物。
func TestScenarioGitHubStarCelebrate(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "star")

	svc := NewScenarioService()
	result, err := svc.ApplyScenario(owner.ID, 0, "github_star_celebrate", ScenarioApplyRequest{
		ProductName: "捷音坊",
		GithubRepo:  "https://github.com/goodnewsring/goodnewsring",
		Description: "指标增长庆祝",
	})
	if err != nil {
		t.Fatalf("apply scenario: %v", err)
	}
	if result.ProductID == 0 {
		t.Fatal("product not created")
	}
	if len(result.MetricIDs) != 5 {
		t.Fatalf("want 5 metrics, got %d (%v)", len(result.MetricIDs), result.MetricNames)
	}
	if len(result.AlertIDs) < 2 {
		t.Fatalf("want at least 2 alerts (gong + celebrate), got %d", len(result.AlertIDs))
	}
	if result.WebhookURL == "" {
		t.Fatal("webhook url missing")
	}

	// 指标 Config 必须是 {"repositoryUrl": ...}，否则手动同步 / 定时同步解析不到仓库。
	var metric models.Metric
	if err := db.First(&metric, result.MetricIDs[0]).Error; err != nil {
		t.Fatalf("load metric: %v", err)
	}
	var cfg map[string]interface{}
	if err := json.Unmarshal([]byte(metric.Config), &cfg); err != nil {
		t.Fatalf("metric config is not JSON: %q", metric.Config)
	}
	if cfg["repositoryUrl"] != "https://github.com/goodnewsring/goodnewsring" {
		t.Fatalf("repositoryUrl = %v", cfg["repositoryUrl"])
	}

	var product models.Product
	if err := db.First(&product, result.ProductID).Error; err != nil {
		t.Fatalf("load product: %v", err)
	}
	if product.GithubRepo != "https://github.com/goodnewsring/goodnewsring" {
		t.Fatalf("product repo = %q", product.GithubRepo)
	}
	if product.OwnerID != owner.ID || product.TenantID != 0 {
		t.Fatalf("product ownership wrong: owner=%d tenant=%d", product.OwnerID, product.TenantID)
	}

	var memberCount int64
	db.Model(&models.ProductMember{}).Where("product_id = ? AND user_id = ?", product.ID, owner.ID).Count(&memberCount)
	if memberCount != 1 {
		t.Fatalf("owner membership missing")
	}
}

// TestScenarioLaunchWatchUsesThreshold 验证发布日看护场景使用阈值触发与静默期。
func TestScenarioLaunchWatchUsesThreshold(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "launch")

	svc := NewScenarioService()
	result, err := svc.ApplyScenario(owner.ID, 0, "github_launch_watch", ScenarioApplyRequest{
		ProductName: "发布日",
		GithubRepo:  "github.com/goodnewsring/goodnewsring",
	})
	if err != nil {
		t.Fatalf("apply scenario: %v", err)
	}
	if len(result.MetricIDs) != 2 {
		t.Fatalf("launch watch should create 2 metrics, got %d", len(result.MetricIDs))
	}

	var alerts []models.MetricAlert
	db.Where("metric_id IN ?", result.MetricIDs).Find(&alerts)
	if len(alerts) == 0 {
		t.Fatal("no alerts created")
	}
	hasThreshold := false
	sawIssueGrowth := false
	for _, a := range alerts {
		var cond models.TriggerCondition
		if err := json.Unmarshal([]byte(a.TriggerCondition), &cond); err != nil {
			t.Fatalf("alert condition not JSON: %q", a.TriggerCondition)
		}
		if cond.Type == models.TriggerConditionTypeAbsolute && cond.Threshold > 0 {
			hasThreshold = true
			if a.CooldownMinutes <= 0 {
				t.Fatalf("threshold alert should have cooldown, got %d", a.CooldownMinutes)
			}
		}
		// 「Issue 增长提醒」必须按增长触发：文案写的是 Issue 增长，条件用 decrease
		// 会在 Issue 被关闭时才响，和场景描述完全相反。
		if a.Name == "Issue 增长提醒" {
			if cond.Type != models.TriggerConditionTypeAny {
				t.Fatalf("issue alert should fire on growth (any), got %q", cond.Type)
			}
			sawIssueGrowth = true
		}
	}
	if !hasThreshold {
		t.Fatal("launch watch should include an absolute-threshold alert")
	}
	if !sawIssueGrowth {
		t.Fatal("launch watch should include an Issue growth alert")
	}
}

// TestScenarioCustomPushGeneratesWebhook 验证自定义 Push 场景生成可用的 webhook 与鉴权 token。
func TestScenarioCustomPushGeneratesWebhook(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "push")

	svc := NewScenarioService()
	result, err := svc.ApplyScenario(owner.ID, 0, "custom_push_celebrate", ScenarioApplyRequest{
		ProductName: "订单系统",
		MetricName:  "今日订单",
		MetricUnit:  "单",
	})
	if err != nil {
		t.Fatalf("apply scenario: %v", err)
	}
	if len(result.MetricIDs) != 1 {
		t.Fatalf("want 1 metric, got %d", len(result.MetricIDs))
	}
	if result.WebhookURL == "" || result.AuthToken == "" {
		t.Fatalf("push scenario must expose webhook + auth token, got %q / %q", result.WebhookURL, result.AuthToken)
	}

	var metric models.Metric
	if err := db.First(&metric, result.MetricIDs[0]).Error; err != nil {
		t.Fatalf("load metric: %v", err)
	}
	if metric.Type != "http_api" {
		t.Fatalf("metric type = %q, want http_api", metric.Type)
	}
	var cfg map[string]interface{}
	if err := json.Unmarshal([]byte(metric.Config), &cfg); err != nil {
		t.Fatalf("config not JSON: %v", err)
	}
	if cfg["mode"] != "push" {
		t.Fatalf("mode = %v", cfg["mode"])
	}
	if cfg["authToken"] != result.AuthToken {
		t.Fatal("auth token mismatch between result and stored config")
	}
}

// TestScenarioRejectsBadInput 校验输入校验与未知场景，失败时不应留下产品。
func TestScenarioRejectsBadInput(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "bad")
	svc := NewScenarioService()

	if _, err := svc.ApplyScenario(owner.ID, 0, "nope", ScenarioApplyRequest{ProductName: "x"}); err == nil {
		t.Fatal("unknown scenario should fail")
	}
	if _, err := svc.ApplyScenario(owner.ID, 0, "github_star_celebrate", ScenarioApplyRequest{ProductName: "x"}); err == nil {
		t.Fatal("missing repo should fail")
	}
	if _, err := svc.ApplyScenario(owner.ID, 0, "github_star_celebrate", ScenarioApplyRequest{ProductName: "x", GithubRepo: "not-a-repo"}); err == nil {
		t.Fatal("invalid repo should fail")
	}
	if _, err := svc.ApplyScenario(owner.ID, 0, "custom_push_celebrate", ScenarioApplyRequest{ProductName: "x"}); err == nil {
		t.Fatal("missing metric name should fail")
	}

	var count int64
	db.Model(&models.Product{}).Where("owner_id = ?", owner.ID).Count(&count)
	if count != 0 {
		t.Fatalf("failed scenarios must not leave products behind, got %d", count)
	}
}

// TestScenarioAppliesToExistingProduct 验证场景可以应用到已有产品：
// 不新建产品、只补指标、重复执行幂等。
func TestScenarioAppliesToExistingProduct(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "existing")
	product := models.Product{Name: "已有产品", OwnerID: owner.ID, WebhookToken: "wh-existing"}
	if err := db.Create(&product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}

	svc := NewScenarioService()
	result, err := svc.ApplyScenario(owner.ID, 0, "github_star_celebrate", ScenarioApplyRequest{
		ProductID:  product.ID,
		GithubRepo: "https://github.com/o/r",
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.ProductID != product.ID {
		t.Fatalf("should reuse existing product, got %d want %d", result.ProductID, product.ID)
	}

	var products int64
	db.Model(&models.Product{}).Where("owner_id = ?", owner.ID).Count(&products)
	if products != 1 {
		t.Fatalf("scenario must not create a second product, got %d", products)
	}

	var count int64
	db.Model(&models.Metric{}).Where("product_id = ?", product.ID).Count(&count)
	if count != 5 {
		t.Fatalf("want 5 metrics, got %d", count)
	}

	// 再执行一次：不新增指标。
	_, err = svc.ApplyScenario(owner.ID, 0, "github_star_celebrate", ScenarioApplyRequest{
		ProductID:  product.ID,
		GithubRepo: "https://github.com/o/r",
	})
	if err != nil {
		t.Fatalf("second apply: %v", err)
	}
	db.Model(&models.Metric{}).Where("product_id = ?", product.ID).Count(&count)
	if count != 5 {
		t.Fatalf("second apply duplicated metrics, got %d", count)
	}

	// 产品仓库应被更新。
	var reloaded models.Product
	db.First(&reloaded, product.ID)
	if reloaded.GithubRepo != "https://github.com/o/r" {
		t.Fatalf("product repo = %q", reloaded.GithubRepo)
	}

	// 非成员无法把场景应用到别人的产品。
	stranger := models.User{Username: "existing-stranger", Email: "es@example.com", ApiToken: "es-api", GithubID: "es-gh"}
	svc1MustCreateUser(t, db, &stranger)
	if _, err := svc.ApplyScenario(stranger.ID, 0, "github_star_celebrate", ScenarioApplyRequest{
		ProductID:  product.ID,
		GithubRepo: "https://github.com/o/r",
	}); err == nil {
		t.Fatal("cross-tenant apply should fail")
	}
}

// TestScenarioStarWechat 验证「星标微信提醒」场景：只建一个绑定 Stars 的 Server 酱通知，
// 大屏提醒与微信共用阈值和静默期。
func TestScenarioStarWechat(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "wechat")

	svc := NewScenarioService()
	result, err := svc.ApplyScenario(owner.ID, 0, "github_star_wechat", ScenarioApplyRequest{
		ProductName:          "微信产品",
		GithubRepo:           "https://github.com/o/r",
		SendKey:              "SCT1234567890abcdef",
		StarStep:             "5",
		CooldownMinutesInput: "60",
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if len(result.MetricIDs) != 5 {
		t.Fatalf("want 5 metrics, got %d", len(result.MetricIDs))
	}
	if len(result.NotificationIDs) != 1 {
		t.Fatalf("want 1 wechat notification, got %d (%v)", len(result.NotificationIDs), result.Warnings)
	}

	var notification models.ProductNotification
	if err := db.First(&notification, result.NotificationIDs[0]).Error; err != nil {
		t.Fatalf("load notification: %v", err)
	}
	if notification.Type != models.NotificationTypeServerChan {
		t.Fatalf("type = %q", notification.Type)
	}
	if notification.MetricID == nil {
		t.Fatal("wechat notification must bind a metric")
	}
	// 绑定的必须是 star 指标。
	var metric models.Metric
	db.First(&metric, *notification.MetricID)
	if metric.Type != "github_star" {
		t.Fatalf("bound metric type = %q, want github_star", metric.Type)
	}
	if notification.CooldownMinutes != 60 {
		t.Fatalf("cooldown = %d, want 60", notification.CooldownMinutes)
	}
	var cfg models.ServerChanConfig
	if err := json.Unmarshal([]byte(notification.Config), &cfg); err != nil {
		t.Fatalf("config not JSON: %v", err)
	}
	if cfg.SendKey != "SCT1234567890abcdef" {
		t.Fatalf("send key = %q", cfg.SendKey)
	}

	// 大屏提醒使用同一个阈值。
	var alert models.MetricAlert
	db.Where("metric_id = ?", metric.ID).First(&alert)
	var cond models.TriggerCondition
	if err := json.Unmarshal([]byte(alert.TriggerCondition), &cond); err != nil {
		t.Fatalf("alert condition: %v", err)
	}
	if cond.Type != models.TriggerConditionTypeAbsolute || cond.Threshold != 5 {
		t.Fatalf("alert threshold = %+v, want absolute 5", cond)
	}
	if alert.CooldownMinutes != 60 {
		t.Fatalf("alert cooldown = %d, want 60", alert.CooldownMinutes)
	}
}

// 缺少 SendKey / 格式错误必须直接失败，不能建出「永远收不到」的通知。
func TestScenarioStarWechatRequiresSendKey(t *testing.T) {
	newServices1DB(t)
	owner := seedScenarioOwner(t, newServices1DB(t), "wechat-bad")
	svc := NewScenarioService()

	if _, err := svc.ApplyScenario(owner.ID, 0, "github_star_wechat", ScenarioApplyRequest{
		ProductName: "x", GithubRepo: "https://github.com/o/r",
	}); err == nil {
		t.Fatal("missing send key should fail")
	}
	if _, err := svc.ApplyScenario(owner.ID, 0, "github_star_wechat", ScenarioApplyRequest{
		ProductName: "x", GithubRepo: "https://github.com/o/r", SendKey: "short",
	}); err == nil {
		t.Fatal("short send key should fail")
	}
}

// 星标微信场景可以选择 Bark（iOS）渠道。
func TestScenarioStarNotifyChannelBark(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "bark-scenario")

	svc := NewScenarioService()
	result, err := svc.ApplyScenario(owner.ID, 0, "github_star_wechat", ScenarioApplyRequest{
		ProductName:   "Bark 产品",
		GithubRepo:    "https://github.com/o/r",
		NotifyChannel: "bark",
		SendKey:       "barkdevicekey01",
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if len(result.NotificationIDs) != 1 {
		t.Fatalf("want 1 notification, got %d (%v)", len(result.NotificationIDs), result.Warnings)
	}
	var n models.ProductNotification
	db.First(&n, result.NotificationIDs[0])
	if n.Type != models.NotificationTypeBark {
		t.Fatalf("type = %q, want bark", n.Type)
	}
	var cfg models.BarkConfig
	if err := json.Unmarshal([]byte(n.Config), &cfg); err != nil || cfg.DeviceKey != "barkdevicekey01" {
		t.Fatalf("bark config: %q / %v", n.Config, err)
	}

	// 不支持的渠道必须明确报错。
	if _, err := svc.ApplyScenario(owner.ID, 0, "github_star_wechat", ScenarioApplyRequest{
		ProductName: "x", GithubRepo: "https://github.com/o/r", NotifyChannel: "telegram", SendKey: "12345678",
	}); err == nil {
		t.Fatal("unsupported channel should fail")
	}
}

// TestScenarioIssueSentry 验证问题哨兵：只建 Issue/PR 指标，且「Issue 增长敲锣」
// 与「PR 下降播报」两条提醒方向相反——一个 any（正向），一个 decrease（负向）。
func TestScenarioIssueSentry(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "sentry")

	svc := NewScenarioService()
	result, err := svc.ApplyScenario(owner.ID, 0, "github_issue_sentry", ScenarioApplyRequest{
		ProductName:          "哨兵产品",
		GithubRepo:           "https://github.com/o/r",
		CooldownMinutesInput: "15",
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if len(result.MetricIDs) != 2 {
		t.Fatalf("sentry should create 2 metrics (issue/pr), got %d (%v)", len(result.MetricIDs), result.MetricNames)
	}
	var metrics []models.Metric
	db.Where("product_id = ?", result.ProductID).Order("id").Find(&metrics)
	types := map[string]bool{}
	for _, m := range metrics {
		types[m.Type] = true
	}
	if !types["github_issue"] || !types["github_pr"] {
		t.Fatalf("metric types = %v, want github_issue + github_pr", types)
	}
	if types["github_star"] {
		t.Fatal("sentry must not create star metric")
	}

	var alerts []models.MetricAlert
	db.Where("metric_id IN ?", result.MetricIDs).Find(&alerts)
	if len(alerts) != 2 {
		t.Fatalf("want 2 alerts, got %d", len(alerts))
	}
	wantDir := map[string]models.MetricAlert{}
	for _, a := range alerts {
		var m models.Metric
		// 同一次查询里按 metric 类型区分两条提醒的方向。
		db.First(&m, a.MetricID)
		wantDir[m.Type] = a
		if a.CooldownMinutes == 0 {
			t.Fatalf("alert %q 静默期应为 15 分钟，实际 0", a.Name)
		}
	}
	var issueCond models.TriggerCondition
	if err := json.Unmarshal([]byte(wantDir["github_issue"].TriggerCondition), &issueCond); err != nil {
		t.Fatalf("issue condition: %v", err)
	}
	if issueCond.Type != models.TriggerConditionTypeAny {
		t.Fatalf("issue alert should be any-direction, got %q", issueCond.Type)
	}
	var prCond models.TriggerCondition
	if err := json.Unmarshal([]byte(wantDir["github_pr"].TriggerCondition), &prCond); err != nil {
		t.Fatalf("pr condition: %v", err)
	}
	if prCond.Type != models.TriggerConditionTypeDecrease {
		t.Fatalf("pr alert should be decrease, got %q", prCond.Type)
	}
}

// TestScenarioHTTPPullCreatesPullConfig 验证 HTTP 拉取场景写出 mode=pull 的配置，
// 且不为它生成推送凭据（那是 mode=push 才有的东西）。
func TestScenarioHTTPPullCreatesPullConfig(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "pull")

	svc := NewScenarioService()
	result, err := svc.ApplyScenario(owner.ID, 0, "http_pull_celebrate", ScenarioApplyRequest{
		ProductName:       "拉取产品",
		MetricName:        "关注人数",
		MetricUnit:        "人",
		APIURL:            "https://api.example.com/stats",
		ResponseValuePath: "data.followers",
		PullInterval:      "10min",
		AuthHeader:        "Authorization: Bearer abc",
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if len(result.MetricIDs) != 1 {
		t.Fatalf("want 1 metric, got %d", len(result.MetricIDs))
	}
	if result.WebhookURL != "" || result.AuthToken != "" {
		t.Fatalf("pull scenario must not expose push credentials, got %q / %q", result.WebhookURL, result.AuthToken)
	}

	var metric models.Metric
	db.First(&metric, result.MetricIDs[0])
	if metric.Type != "http_api" {
		t.Fatalf("type = %q", metric.Type)
	}
	var cfg map[string]interface{}
	if err := json.Unmarshal([]byte(metric.Config), &cfg); err != nil {
		t.Fatalf("config not JSON: %q", metric.Config)
	}
	if cfg["mode"] != "pull" {
		t.Fatalf("mode = %v", cfg["mode"])
	}
	if cfg["apiUrl"] != "https://api.example.com/stats" {
		t.Fatalf("apiUrl = %v", cfg["apiUrl"])
	}
	if cfg["responseValuePath"] != "data.followers" {
		t.Fatalf("responseValuePath = %v", cfg["responseValuePath"])
	}
	if cfg["pullInterval"] != "10min" {
		t.Fatalf("pullInterval = %v", cfg["pullInterval"])
	}
	headers, _ := cfg["headers"].(map[string]interface{})
	if headers["Authorization"] != "Bearer abc" {
		t.Fatalf("headers = %v", cfg["headers"])
	}

	var alerts []models.MetricAlert
	db.Where("metric_id = ?", metric.ID).Find(&alerts)
	if len(alerts) != 1 {
		t.Fatalf("want 1 alert, got %d", len(alerts))
	}
}

// TestScenarioHTTPPullValidatesInput 校验缺失字段与非法间隔：非法间隔回落到 5min，
// 而不是让定时任务拿着解析不了的字符串去建任务。
func TestScenarioHTTPPullValidatesInput(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "pull-bad")
	svc := NewScenarioService()

	cases := map[string]ScenarioApplyRequest{
		"缺指标名": {ProductName: "p", APIURL: "https://a.example/x", ResponseValuePath: "v"},
		"缺地址":  {ProductName: "p", MetricName: "m", ResponseValuePath: "v"},
		"缺取值":  {ProductName: "p", MetricName: "m", APIURL: "https://a.example/x"},
		"协议非法": {ProductName: "p", MetricName: "m", APIURL: "ftp://a.example/x", ResponseValuePath: "v"},
	}
	for name, req := range cases {
		if _, err := svc.ApplyScenario(owner.ID, 0, "http_pull_celebrate", req); err == nil {
			t.Fatalf("%s: 应当失败", name)
		}
	}

	// 非法间隔不阻断创建，但会回落成 5min。
	result, err := svc.ApplyScenario(owner.ID, 0, "http_pull_celebrate", ScenarioApplyRequest{
		ProductName:       "p2",
		MetricName:        "m2",
		APIURL:            "https://a.example/y",
		ResponseValuePath: "v",
		PullInterval:      "banana",
	})
	if err != nil {
		t.Fatalf("apply with bad interval: %v", err)
	}
	var metric models.Metric
	db.First(&metric, result.MetricIDs[0])
	var cfg map[string]interface{}
	_ = json.Unmarshal([]byte(metric.Config), &cfg)
	if cfg["pullInterval"] != "5min" {
		t.Fatalf("bad interval should fall back to 5min, got %v", cfg["pullInterval"])
	}
}

// TestScenarioCustomPushValueField 回归：场景给的 cURL 示例用 {"value": 100}，
// 指标配置必须带上 valueField=value，否则 webhook 恒定返回 "Value field not configured"。
func TestScenarioCustomPushValueField(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "push-field")

	svc := NewScenarioService()
	result, err := svc.ApplyScenario(owner.ID, 0, "custom_push_celebrate", ScenarioApplyRequest{
		ProductName: "订单", MetricName: "今日订单",
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	var metric models.Metric
	db.First(&metric, result.MetricIDs[0])
	var cfg map[string]interface{}
	if err := json.Unmarshal([]byte(metric.Config), &cfg); err != nil {
		t.Fatalf("config: %v", err)
	}
	if cfg["valueField"] != "value" {
		t.Fatalf("valueField = %v, want \"value\" (cURL 示例按 {\"value\": N} 上报)", cfg["valueField"])
	}
}

// 回归：场景被「一键接入」反复点击时不能累积同名指标与同名提醒。
// 同名提醒重复会让大屏对同一次增长连播两遍。
func TestScenarioReapplyDoesNotDuplicateAlertsOrMetrics(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "reapply")
	product := models.Product{Name: "已有", OwnerID: owner.ID, WebhookToken: "wh-reapply"}
	if err := db.Create(&product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}
	svc := NewScenarioService()
	req := ScenarioApplyRequest{
		ProductID:  product.ID,
		GithubRepo: "https://github.com/o/r",
	}

	for i := 0; i < 3; i++ {
		if _, err := svc.ApplyScenario(owner.ID, 0, "github_star_celebrate", req); err != nil {
			t.Fatalf("apply #%d: %v", i+1, err)
		}
	}

	var alerts int64
	db.Model(&models.MetricAlert{}).
		Where("metric_id IN (?)", db.Model(&models.Metric{}).Select("id").Where("product_id = ?", product.ID)).
		Count(&alerts)
	if alerts != 3 {
		t.Fatalf("want 3 alerts (gong + speech + celebrate), got %d", alerts)
	}

	// Push 场景同理：同名的上报指标只保留一个。
	_, err := svc.ApplyScenario(owner.ID, 0, "custom_push_celebrate", ScenarioApplyRequest{
		ProductID: product.ID, MetricName: "今日订单", MetricUnit: "单",
	})
	if err != nil {
		t.Fatalf("push apply: %v", err)
	}
	second, err := svc.ApplyScenario(owner.ID, 0, "custom_push_celebrate", ScenarioApplyRequest{
		ProductID: product.ID, MetricName: "今日订单", MetricUnit: "单",
	})
	if err != nil {
		t.Fatalf("second push apply: %v", err)
	}
	var metricCount int64
	db.Model(&models.Metric{}).Where("product_id = ? AND name = ?", product.ID, "今日订单").Count(&metricCount)
	if metricCount != 1 {
		t.Fatalf("push metric duplicated, got %d", metricCount)
	}
	if len(second.MetricIDs) != 1 || second.WebhookURL == "" || second.AuthToken == "" {
		t.Fatalf("reused push result must still expose credentials: %+v", second)
	}
}

// 回归：应用场景到已有产品时，表单里的描述/主页/名称必须落库。
// 此前只比对仓库，用户填的描述被静默丢弃。
func TestScenarioApplyToExistingUpdatesProductFields(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "existing-fields")
	product := models.Product{Name: "旧名", OwnerID: owner.ID, WebhookToken: "wh-fields"}
	if err := db.Create(&product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}

	svc := NewScenarioService()
	_, err := svc.ApplyScenario(owner.ID, 0, "github_star_celebrate", ScenarioApplyRequest{
		ProductID:   product.ID,
		ProductName: "新名",
		GithubRepo:  "https://github.com/o/r",
		Description: "场景里填的描述",
		HomepageURL: "https://example.com",
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}

	var reloaded models.Product
	db.First(&reloaded, product.ID)
	if reloaded.Name != "新名" || reloaded.Description != "场景里填的描述" ||
		reloaded.HomepageURL != "https://example.com" || reloaded.GithubRepo != "https://github.com/o/r" {
		t.Fatalf("product fields not applied: %+v", reloaded)
	}

	// 空字段不覆盖：再次应用（仓库照传、描述留空）时原有描述必须保留。
	if _, err := svc.ApplyScenario(owner.ID, 0, "github_star_celebrate", ScenarioApplyRequest{
		ProductID: product.ID, GithubRepo: "https://github.com/o/r",
	}); err != nil {
		t.Fatalf("apply without description: %v", err)
	}
	db.First(&reloaded, product.ID)
	if reloaded.Description != "场景里填的描述" || reloaded.Name != "新名" {
		t.Fatalf("empty fields must not clear product: %+v", reloaded)
	}
}

// 回归：npm / PyPI 包场景由包名拼出拉取地址。包名非法或接口不可用时不建产品。
func TestScenarioNpmPackageWatch(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "npm")
	svc := NewScenarioService()

	// 包名非法时必须在建产品之前被挡下来，不留下任何产品。
	if _, err := svc.ApplyScenario(owner.ID, 0, "npm_package_watch", ScenarioApplyRequest{
		ProductName: "npm 假包", NPMPackage: "../../etc/passwd",
	}); err == nil {
		t.Fatal("bad package name should fail")
	}
	var count int64
	db.Model(&models.Product{}).Where("owner_id = ?", owner.ID).Count(&count)
	if count != 0 {
		t.Fatalf("failed scenario must not leave products, got %d", count)
	}

	// 两个包名字段同时出现时按场景取 npm_package（此处 npm_package 为空，PyPI 有值，
	// 应被判为「包名不能为空」而不是误用 PyPI 的值去建产品）。
	if _, err := svc.ApplyScenario(owner.ID, 0, "npm_package_watch", ScenarioApplyRequest{
		ProductName: "npm 混淆", PyPIPackage: "fastapi",
	}); err == nil {
		t.Fatal("npm scenario must not read pypi_package")
	}
	db.Model(&models.Product{}).Where("owner_id = ?", owner.ID).Count(&count)
	if count != 0 {
		t.Fatalf("mismatched field must not create product, got %d", count)
	}
}

// 包名模板的取值字段与接口必须与 pypistats / npm 官方返回结构一致。
func TestPackagePullSpecs(t *testing.T) {
	npm := npmPackagePull("vite")
	if npm.APIURL != "https://api.npmjs.org/downloads/point/last-week/vite" || npm.ValuePath != "downloads" {
		t.Fatalf("npm spec = %+v", npm)
	}
	pypi := pypiPackagePull("fastapi")
	if pypi.APIURL != "https://pypistats.org/api/packages/fastapi/recent" || pypi.ValuePath != "data.last_day" {
		t.Fatalf("pypi spec = %+v", pypi)
	}
	gem := rubygemPull("rails")
	if gem.APIURL != "https://rubygems.org/api/v1/gems/rails.json" || gem.ValuePath != "downloads" || gem.Field != "rubygem_name" {
		t.Fatalf("rubygem spec = %+v", gem)
	}
	bili := bilibiliFansPull("546195")
	if bili.APIURL != "https://api.bilibili.com/x/relation/stat?vmid=546195" ||
		bili.ValuePath != "data.follower" || bili.Field != "bilibili_uid" || bili.Unit != "人" {
		t.Fatalf("bilibili spec = %+v", bili)
	}
	gitee := giteeRepoPull("oschina/git-osc")
	if gitee.APIURL != "https://gitee.com/api/v5/repos/oschina/git-osc" ||
		gitee.ValuePath != "stargazers_count" || gitee.Field != "gitee_repo" {
		t.Fatalf("gitee spec = %+v", gitee)
	}
	gitlab := gitlabRepoPull("gitlab-org/gitlab")
	if gitlab.APIURL != "https://gitlab.com/api/v4/projects/gitlab-org%2Fgitlab" ||
		gitlab.ValuePath != "star_count" || gitlab.Field != "gitlab_repo" {
		t.Fatalf("gitlab spec = %+v", gitlab)
	}

	valid := []string{"vite", "@angular/core", "lodash.get", "react-dom"}
	for _, name := range valid {
		if !validPackageName(name) {
			t.Fatalf("%q should be valid", name)
		}
	}
	invalid := []string{"", "../etc", "a b", "x?y=1", "/leading", "trailing/", "a#b", "包名"}
	for _, name := range invalid {
		if validPackageName(name) {
			t.Fatalf("%q should be invalid", name)
		}
	}

	// UID 只允许数字：拼进 query 后不能夹带 & / ? 之类改变请求语义的字符。
	if !validNumericID("546195") || validNumericID("12&key=1") || validNumericID("") || validNumericID("../x") {
		t.Fatal("validNumericID 判断有误")
	}
	// Gitee 路径必须是 owner/repo 两段，防止 ../ 与三段以上注入。
	for _, p := range []string{"oschina/git-osc", "a/b"} {
		if !validSlashPath(p) {
			t.Fatalf("%q should be valid", p)
		}
	}
	for _, p := range []string{"", "a", "a/b/c", "../etc", "a/../b", "a/b?x=1", "a b/c"} {
		if validSlashPath(p) {
			t.Fatalf("%q should be invalid", p)
		}
	}
}

// 新场景必须读各自字段：别的场景字段里有残留值时不能误用。
func TestScenarioPullFieldRouting(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "pull-fields")
	svc := NewScenarioService()

	cases := []struct {
		key    string
		req    ScenarioApplyRequest
		metric string
	}{
		{"rubygem_watch", ScenarioApplyRequest{ProductName: "gem", RubyGemsName: "rails", NPMPackage: "vite"}, "RubyGems 下载量"},
		{"bilibili_fans_watch", ScenarioApplyRequest{ProductName: "bili", BilibiliUID: "546195", PyPIPackage: "fastapi"}, "B 站粉丝数"},
		{"gitee_repo_watch", ScenarioApplyRequest{ProductName: "gitee", GiteeRepoPath: "oschina/git-osc"}, "Gitee Star 数"},
		{"gitlab_repo_watch", ScenarioApplyRequest{ProductName: "gitlab", GitlabRepo: "gitlab-org/gitlab"}, "GitLab Star 数"},
	}
	for _, c := range cases {
		result, err := svc.ApplyScenario(owner.ID, 0, c.key, c.req)
		if err != nil {
			t.Fatalf("%s: %v", c.key, err)
		}
		if len(result.MetricNames) != 1 || result.MetricNames[0] != c.metric {
			t.Fatalf("%s metric = %v", c.key, result.MetricNames)
		}
		var metric models.Metric
		if err := db.First(&metric, result.MetricIDs[0]).Error; err != nil {
			t.Fatalf("load metric: %v", err)
		}
		var cfg map[string]interface{}
		_ = json.Unmarshal([]byte(metric.Config), &cfg)
		if cfg["mode"] != "pull" || cfg["apiUrl"] == "" {
			t.Fatalf("%s config = %v", c.key, cfg)
		}
	}

	// 各字段缺失或非法时必须在建产品之前拒绝。
	bads := []struct {
		key string
		req ScenarioApplyRequest
	}{
		{"rubygem_watch", ScenarioApplyRequest{ProductName: "x", RubyGemsName: "../../etc/passwd"}},
		{"bilibili_fans_watch", ScenarioApplyRequest{ProductName: "x", BilibiliUID: "12&x=1"}},
		{"gitee_repo_watch", ScenarioApplyRequest{ProductName: "x", GiteeRepoPath: "../etc"}},
		{"gitee_repo_watch", ScenarioApplyRequest{ProductName: "x", GiteeRepoPath: "a/b/c"}},
		{"gitlab_repo_watch", ScenarioApplyRequest{ProductName: "x", GitlabRepo: "../etc/passwd"}},
		{"gitlab_repo_watch", ScenarioApplyRequest{ProductName: "x", GitlabRepo: "a/b?x=1"}},
		{"gitlab_repo_watch", ScenarioApplyRequest{ProductName: "x", GitlabRepo: "single-segment"}},
		{"rubygem_watch", ScenarioApplyRequest{ProductName: "x"}},
	}
	for _, b := range bads {
		if _, err := svc.ApplyScenario(owner.ID, 0, b.key, b.req); err == nil {
			t.Fatalf("%s with %+v should fail", b.key, b.req)
		}
	}
	var count int64
	db.Model(&models.Product{}).Where("name = ?", "x").Count(&count)
	if count != 0 {
		t.Fatalf("failed scenarios must not leave products, got %d", count)
	}
}
