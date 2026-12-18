package services

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// TestAIAssistantPrecheckRejectsUnknownTool 未知工具不能被规划/执行。
func TestAIAssistantPrecheckRejectsUnknownTool(t *testing.T) {
	newServices1DB(t)
	assistant := NewAIAssistantService()
	user := models.User{ID: 1}
	if err := assistant.precheckAction(user, AIAction{Tool: "drop_database", Args: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("unknown tool should be rejected")
	}
	// 只读工具不允许作为待执行动作（避免前端把查询混进授权列表）。
	if err := assistant.precheckAction(user, AIAction{Tool: "list_products", Args: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("read-only tool should not be executable")
	}
}

// TestAIAssistantExecuteEnforcesOwnership 绕过权限校验的伪造动作必须被拒绝，且不落库。
func TestAIAssistantExecuteEnforcesOwnership(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "ai-owner")
	stranger := models.User{Username: "ai-stranger", Email: "ai-stranger@example.com", ApiToken: "ai-stranger-api", GithubID: "ai-stranger-gh", TenantID: 0}
	svc1MustCreateUser(t, db, &stranger)

	product := models.Product{Name: "ai-prod", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)

	assistant := NewAIAssistantService()
	result := assistant.executeWithClient(stranger, newTestPlatformClient(stranger), []AIAction{{
		Tool: "update_product",
		Args: json.RawMessage(`{"product_id": ` + fmt.Sprintf("%d", product.ID) + `, "name": "被篡改"}`),
	}})
	if len(result.Applied) != 0 || len(result.Failed) != 1 {
		t.Fatalf("cross-tenant update must fail, applied=%d failed=%d", len(result.Applied), len(result.Failed))
	}
	var reloaded models.Product
	db.First(&reloaded, product.ID)
	if reloaded.Name != "ai-prod" {
		t.Fatalf("product was modified by unauthorized action: %q", reloaded.Name)
	}
}

// TestAIAssistantExecuteCreateGithubMetrics 验证授权后的动作确实落库，且重复执行不会重复建指标。
func TestAIAssistantExecuteCreateGithubMetrics(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "ai-create")
	product := models.Product{Name: "ai-create-prod", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)

	assistant := NewAIAssistantService()
	action := AIAction{
		Tool: "create_github_metrics",
		Args: json.RawMessage(`{"product_id": ` + fmt.Sprintf("%d", product.ID) + `, "repo_url": "https://github.com/o/r", "metrics": ["github_star","github_fork"]}`),
	}
	res := assistant.executeWithClient(owner, newTestPlatformClient(owner), []AIAction{action})
	if len(res.Applied) != 1 {
		t.Fatalf("action should apply: %+v", res.Failed)
	}

	var count int64
	db.Model(&models.Metric{}).Where("product_id = ? AND type LIKE ?", product.ID, "github_%").Count(&count)
	if count != 2 {
		t.Fatalf("want 2 metrics, got %d", count)
	}
	var rep models.Product
	db.First(&rep, product.ID)
	if rep.GithubRepo != "https://github.com/o/r" {
		t.Fatalf("product repo not updated: %q", rep.GithubRepo)
	}

	// 幂等：再次授权同一动作不应产生重复指标。
	res = assistant.executeWithClient(owner, newTestPlatformClient(owner), []AIAction{action})
	if len(res.Applied) != 1 {
		t.Fatalf("second apply should still succeed: %+v", res.Failed)
	}
	db.Model(&models.Metric{}).Where("product_id = ? AND type LIKE ?", product.ID, "github_%").Count(&count)
	if count != 2 {
		t.Fatalf("duplicate metrics created, got %d", count)
	}
}

// TestAIAssistantExecuteCreateNotificationRequiresConfig 无凭据的通知动作必须失败，
// 而不是替用户伪造 webhook。
func TestAIAssistantExecuteCreateNotificationRequiresConfig(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "ai-notify")
	product := models.Product{Name: "ai-notify-prod", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)

	assistant := NewAIAssistantService()
	res := assistant.executeWithClient(owner, newTestPlatformClient(owner), []AIAction{{
		Tool: "create_notification",
		Args: json.RawMessage(`{"product_id": ` + fmt.Sprintf("%d", product.ID) + `, "name": "飞书", "type": "feishu", "config": {}}`),
	}})
	if len(res.Failed) != 1 {
		t.Fatalf("empty config notification must fail, applied=%d", len(res.Applied))
	}
	if !strings.Contains(res.Failed[0].Detail, "配置为空") {
		t.Fatalf("unexpected error: %q", res.Failed[0].Detail)
	}
}

// TestParseAIPlanToleratesCodeFence 模型输出常带 ```json 包裹，解析必须兼容。
func TestParseAIPlanToleratesCodeFence(t *testing.T) {
	raw := "```json\n{\"reply\":\"好的\",\"actions\":[{\"tool\":\"update_product\",\"args\":{\"product_id\":1},\"summary\":\"更新\"}]}\n```"
	plan, err := parseAIPlan(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if plan.Reply != "好的" || len(plan.Actions) != 1 || plan.Actions[0].Tool != "update_product" {
		t.Fatalf("unexpected plan: %+v", plan)
	}

	// 前后带说明文字时也能截取 JSON。
	raw2 := "这是计划：{\"reply\":\"嗯\",\"actions\":[]} 完"
	plan2, err := parseAIPlan(raw2)
	if err != nil {
		t.Fatalf("parse noisy: %v", err)
	}
	if plan2.Reply != "嗯" {
		t.Fatalf("unexpected reply: %q", plan2.Reply)
	}

	if _, err := parseAIPlan("完全不是 JSON"); err == nil {
		t.Fatal("non-JSON output should error")
	}
}

// TestSecretBoxRoundTrip 平台密钥加解密往返，且密文不含明文。
func TestSecretBoxRoundTrip(t *testing.T) {
	prev := config.AppConfig
	config.AppConfig = &config.Config{JWTSecret: "unit-test-jwt-secret-32-bytes-long"}
	defer func() { config.AppConfig = prev }()
	plain := "sk-test-1234567890"
	ciphertext, err := EncryptSecret(plain)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if strings.Contains(ciphertext, plain) {
		t.Fatal("ciphertext must not contain plaintext")
	}
	got, err := DecryptSecret(ciphertext)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if got != plain {
		t.Fatalf("roundtrip mismatch")
	}
}

// TestAIAssistantCreateAlertDefaults 验证 AI 创建的提醒能用默认音效与阈值，
// 并且 audio_file 的自定义音效不会被错误归一化成 builtin。
func TestAIAssistantCreateAlertDefaults(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "ai-alert")
	product := models.Product{Name: "ai-alert-prod", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "stars", Type: "github_star", Enabled: true}
	svc1MustCreate(t, db, &metric)

	assistant := NewAIAssistantService()

	res := assistant.executeWithClient(owner, newTestPlatformClient(owner), []AIAction{{
		Tool: "create_alert",
		Args: json.RawMessage(`{"metric_id": ` + fmt.Sprintf("%d", metric.ID) + `, "name": "涨 10 敲锣", "alert_type": "audio", "audio_id": "gong", "condition": {"type": "absolute", "threshold": 10}, "cooldown_minutes": 30}`),
	}})
	if len(res.Applied) != 1 {
		t.Fatalf("create alert failed: %+v", res.Failed)
	}

	var alert models.MetricAlert
	db.Where("metric_id = ?", metric.ID).First(&alert)
	if alert.AudioFile != "builtin:gong" {
		t.Fatalf("audio file = %q, want builtin:gong", alert.AudioFile)
	}
	if alert.CooldownMinutes != 30 {
		t.Fatalf("cooldown = %d", alert.CooldownMinutes)
	}
	var cond models.TriggerCondition
	if err := json.Unmarshal([]byte(alert.TriggerCondition), &cond); err != nil {
		t.Fatalf("condition not JSON: %v", err)
	}
	if cond.Type != models.TriggerConditionTypeAbsolute || cond.Threshold != 10 {
		t.Fatalf("unexpected condition: %+v", cond)
	}

	// 自定义音效必须原样保留。
	res = assistant.executeWithClient(owner, newTestPlatformClient(owner), []AIAction{{
		Tool: "create_alert",
		Args: json.RawMessage(`{"metric_id": ` + fmt.Sprintf("%d", metric.ID) + `, "name": "自定义铃", "alert_type": "audio", "audio_file": "/api/audio-files/abc123", "audio_type": "custom"}`),
	}})
	if len(res.Applied) != 1 {
		t.Fatalf("custom audio alert failed: %+v", res.Failed)
	}
	var custom models.MetricAlert
	db.Where("metric_id = ? AND name = ?", metric.ID, "自定义铃").First(&custom)
	if custom.AudioFile != "/api/audio-files/abc123" {
		t.Fatalf("custom audio was rewritten: %q", custom.AudioFile)
	}
}

// TestAIAssistantUpdateAlertPartial 只改静默期不应覆盖其它字段。
func TestAIAssistantUpdateAlertPartial(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "ai-upd")
	product := models.Product{Name: "ai-upd-prod", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "stars", Type: "github_star", Enabled: true}
	svc1MustCreate(t, db, &metric)

	alertSvc := NewMetricAlertService()
	alert := &models.MetricAlert{
		MetricID:         metric.ID,
		Name:             "原名",
		AlertType:        "speech",
		Enabled:          true,
		TriggerCondition: `{"type":"any"}`,
		SpeechText:       "原始播报",
		VoiceType:        "zh-CN-XiaoxiaoNeural",
		CooldownMinutes:  5,
	}
	if err := alertSvc.CreateAlert(alert); err != nil {
		t.Fatalf("seed alert: %v", err)
	}

	assistant := NewAIAssistantService()
	res := assistant.executeWithClient(owner, newTestPlatformClient(owner), []AIAction{{
		Tool: "update_alert",
		Args: json.RawMessage(`{"alert_id": ` + fmt.Sprintf("%d", alert.ID) + `, "cooldown_minutes": 90}`),
	}})
	if len(res.Applied) != 1 {
		t.Fatalf("update failed: %+v", res.Failed)
	}

	var reloaded models.MetricAlert
	db.First(&reloaded, alert.ID)
	if reloaded.CooldownMinutes != 90 {
		t.Fatalf("cooldown = %d", reloaded.CooldownMinutes)
	}
	if reloaded.Name != "原名" || reloaded.SpeechText != "原始播报" || reloaded.VoiceType != "zh-CN-XiaoxiaoNeural" {
		t.Fatalf("partial update overwrote other fields: %+v", reloaded)
	}
}

// TestAIAssistantPlanEndToEndWithFakeModel 用本地假模型服务跑完整链路：
// 配置 → 规划（模型返回 JSON 计划）→ 授权执行 → 落库。
func TestAIAssistantPlanEndToEndWithFakeModel(t *testing.T) {
	db := newServices1DB(t)

	// 加密需要 JWT_SECRET。
	prevCfg := config.AppConfig
	config.AppConfig = &config.Config{JWTSecret: "e2e-test-jwt-secret-xxxxxxxxxxxxxxxx"}
	defer func() { config.AppConfig = prevCfg }()

	owner := seedScenarioOwner(t, db, "ai-e2e")
	product := models.Product{Name: "e2e-prod", OwnerID: owner.ID, TenantID: owner.TenantID}
	svc1MustCreate(t, db, &product)

	var lastSystemPrompt string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") == "" {
			http.Error(w, "missing auth", http.StatusUnauthorized)
			return
		}
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		for _, m := range req.Messages {
			if m.Role == "system" {
				lastSystemPrompt += m.Content
			}
		}
		plan := `{"reply":"我来帮你接入","actions":[{"tool":"create_github_metrics","args":{"product_id":` +
			fmt.Sprintf("%d", product.ID) +
			`,"repo_url":"https://github.com/o/r","metrics":["github_star"]},"summary":"接入仓库并创建 Star 指标"}]}`
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{{"message": map[string]string{"content": plan}, "finish_reason": "stop"}},
		})
	}))
	defer server.Close()

	encrypted, err := EncryptSecret("sk-fake")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	settingSvc := NewAISettingService()
	if _, err := settingSvc.UpdateSetting(AISettingUpdate{
		Enabled: true, BaseURL: server.URL + "/v1", Model: "fake-model", APIKey: "sk-fake", MaxTokens: 500,
	}, owner.ID); err != nil {
		t.Fatalf("update setting: %v", err)
	}
	// 确认库里存的是密文。
	var stored models.AISetting
	db.First(&stored, 1)
	if stored.APIKey != encrypted && stored.APIKey == "sk-fake" {
		t.Fatal("key stored in plaintext")
	}

	assistant := NewAIAssistantService()
	plan, err := assistant.planWithClient(owner, newTestPlatformClient(owner), AIPlanRequest{Message: "帮我接入仓库", ProductID: product.ID})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if plan.Reply != "我来帮你接入" || len(plan.Actions) != 1 {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	if !strings.Contains(lastSystemPrompt, "create_github_metrics") || !strings.Contains(lastSystemPrompt, "用户授权后才执行") {
		t.Fatalf("system prompt missing tool contract: %q", lastSystemPrompt)
	}

	// 规划阶段不能落库。
	var count int64
	db.Model(&models.Metric{}).Where("product_id = ?", product.ID).Count(&count)
	if count != 0 {
		t.Fatalf("planning must not write data, found %d metrics", count)
	}

	res := assistant.executeWithClient(owner, newTestPlatformClient(owner), plan.Actions)
	if len(res.Applied) != 1 || len(res.Failed) != 0 {
		t.Fatalf("execute failed: %+v", res.Failed)
	}
	db.Model(&models.Metric{}).Where("product_id = ?", product.ID).Count(&count)
	if count != 1 {
		t.Fatalf("expected 1 metric after execute, got %d", count)
	}
}

// 未启用时规划直接报错，不发外部请求。
func TestAIAssistantPlanDisabled(t *testing.T) {
	newServices1DB(t)
	prevCfg := config.AppConfig
	config.AppConfig = &config.Config{JWTSecret: "e2e-test-jwt-secret-xxxxxxxxxxxxxxxx"}
	defer func() { config.AppConfig = prevCfg }()

	assistant := NewAIAssistantService()
	_, err := assistant.planWithClient(models.User{ID: 1}, nil, AIPlanRequest{Message: "hi"})
	if err == nil || !strings.Contains(err.Error(), "未启用") {
		t.Fatalf("expected disabled error, got %v", err)
	}
}

// TestAIAssistantApplyScenarioToExistingProduct 验证 AI 能应用到已有产品。
func TestAIAssistantApplyScenarioToExistingProduct(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "ai-scenario")
	product := models.Product{Name: "ai-scenario-prod", OwnerID: owner.ID, WebhookToken: "wh-ai-scenario"}
	if err := db.Create(&product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}

	assistant := NewAIAssistantService()
	res := assistant.executeWithClient(owner, newTestPlatformClient(owner), []AIAction{{
		Tool: "apply_scenario",
		Args: json.RawMessage(`{"scenario_key":"github_star_celebrate","product_id":` + fmt.Sprintf("%d", product.ID) + `,"github_repo":"https://github.com/o/r"}`),
	}})
	if len(res.Applied) != 1 {
		t.Fatalf("apply scenario failed: %+v", res.Failed)
	}
	var count int64
	db.Model(&models.Product{}).Where("owner_id = ?", owner.ID).Count(&count)
	if count != 1 {
		t.Fatalf("should not create a second product, got %d", count)
	}
	db.Model(&models.Metric{}).Where("product_id = ?", product.ID).Count(&count)
	if count != 5 {
		t.Fatalf("want 5 metrics, got %d", count)
	}
}

// AI 创建「只推 Star 的 Server 酱通知」必须绑定指标、保留 SendKey，并且不能凭空编造凭据。
func TestAIAssistantCreateMetricScopedServerChan(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "ai-chan")
	product := models.Product{Name: "chan-prod", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)
	stars := models.Metric{ProductID: product.ID, Name: "Stars", Type: "github_star", Enabled: true}
	svc1MustCreate(t, db, &stars)

	assistant := NewAIAssistantService()
	res := assistant.executeWithClient(owner, newTestPlatformClient(owner), []AIAction{{
		Tool: "create_notification",
		Args: json.RawMessage(`{"product_id": ` + fmt.Sprintf("%d", product.ID) +
			`, "name": "星标微信推送", "type": "serverchan", "config": {"send_key": "SCTabcdef123"}, "metric_id": ` +
			fmt.Sprintf("%d", stars.ID) + `, "cooldown_minutes": 30}`),
	}})
	if len(res.Applied) != 1 {
		t.Fatalf("create notification failed: %+v", res.Failed)
	}

	var n models.ProductNotification
	db.Where("product_id = ?", product.ID).First(&n)
	if n.Type != models.NotificationTypeServerChan {
		t.Fatalf("type = %q", n.Type)
	}
	if n.MetricID == nil || *n.MetricID != stars.ID {
		t.Fatalf("metric binding missing: %+v", n.MetricID)
	}
	var cfg models.ServerChanConfig
	if err := json.Unmarshal([]byte(n.Config), &cfg); err != nil || cfg.SendKey != "SCTabcdef123" {
		t.Fatalf("send key not preserved: %q / %v", n.Config, err)
	}

	// 没有任何凭据时必须失败，不能生成空配置。
	res = assistant.executeWithClient(owner, newTestPlatformClient(owner), []AIAction{{
		Tool: "create_notification",
		Args: json.RawMessage(`{"product_id": ` + fmt.Sprintf("%d", product.ID) + `, "name": "x", "type": "serverchan", "config": {}}`),
	}})
	if len(res.Failed) != 1 {
		t.Fatal("empty config must be rejected")
	}
}

// AI 创建 Bark / PushPlus / PushDeer 通知时必须保留用户提供的凭据。
func TestAIAssistantCreatePushChannelNotifications(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "ai-push")
	product := models.Product{Name: "push-prod", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)

	assistant := NewAIAssistantService()
	cases := []struct {
		typ  string
		cfg  string
		want string // 凭据字段
	}{
		{"bark", `{"device_key":"barkk"}`, "barkk"},
		{"pushplus", `{"token":"pptoken"}`, "pptoken"},
		{"pushdeer", `{"push_key":"pdkey"}`, "pdkey"},
	}
	for _, tc := range cases {
		res := assistant.executeWithClient(owner, newTestPlatformClient(owner), []AIAction{{
			Tool: "create_notification",
			Args: json.RawMessage(`{"product_id": ` + fmt.Sprintf("%d", product.ID) + `, "name": "` + tc.typ + `", "type": "` + tc.typ + `", "config": ` + tc.cfg + `}`),
		}})
		if len(res.Applied) != 1 {
			t.Fatalf("%s create failed: %+v", tc.typ, res.Failed)
		}
		var n models.ProductNotification
		db.Where("name = ?", tc.typ).First(&n)
		if !strings.Contains(n.Config, tc.want) {
			t.Fatalf("%s credential not preserved: %q", tc.typ, n.Config)
		}
	}
}

// AI 可以对已创建的通知发一条真实测试消息；浏览器推送必须拒绝（只能前端本地）。
func TestAIAssistantTestNotification(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "ai-testn")
	product := models.Product{Name: "testn-prod", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)

	// 假 WebHook 渠道。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cfg, _ := json.Marshal(WebHookConfig{URL: srv.URL})
	hook := models.ProductNotification{
		ProductID: product.ID, Name: "hook", Type: models.NotificationTypeWebHook,
		Enabled: true, Config: string(cfg),
	}
	svc1MustCreate(t, db, &hook)
	browser := models.ProductNotification{
		ProductID: product.ID, Name: "browser", Type: models.NotificationTypeBrowserPush,
		Enabled: true, Config: "{}",
	}
	svc1MustCreate(t, db, &browser)

	assistant := NewAIAssistantService()
	args, _ := json.Marshal(map[string]uint{"notification_id": hook.ID})
	res := assistant.executeWithClient(owner, newTestPlatformClient(owner), []AIAction{{Tool: "test_notification", Args: args}})
	if len(res.Applied) != 1 {
		t.Fatalf("test notification failed: %+v", res.Failed)
	}

	args, _ = json.Marshal(map[string]uint{"notification_id": browser.ID})
	res = assistant.executeWithClient(owner, newTestPlatformClient(owner), []AIAction{{Tool: "test_notification", Args: args}})
	if len(res.Failed) != 1 || !strings.Contains(res.Failed[0].Detail, "前端本地") {
		t.Fatalf("browser push must be rejected: %+v", res)
	}

	// 别的用户不能测试别人的通知。
	stranger := models.User{Username: "ai-testn-stranger", Email: "ts@example.com", ApiToken: "ts-api", GithubID: "ts-gh"}
	svc1MustCreateUser(t, db, &stranger)
	args, _ = json.Marshal(map[string]uint{"notification_id": hook.ID})
	res = assistant.executeWithClient(stranger, newTestPlatformClient(stranger), []AIAction{{Tool: "test_notification", Args: args}})
	if len(res.Failed) != 1 {
		t.Fatalf("cross-user test must fail: %+v", res)
	}
}

// TestAIAssistantContextSeesAlertsAndHidesCredentials 锁住两条上下文契约：
//
//  1. 模型能看到目标产品的真实提醒 ID 与触发条件——否则 update_alert 只能靠编造 ID；
//  2. 通知渠道（38 个渠道的 bot token / SendKey / webhook）与指标推送凭据
//     绝不能出现在上下文里，只允许出现「凭据已生成 / 可用性」这类元信息。
func TestAIAssistantContextSeesAlertsAndHidesCredentials(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "ai-ctx")
	product := models.Product{Name: "ctx-prod", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)

	stars := models.Metric{
		ProductID: product.ID, Name: "Stars", Type: "github_star", Enabled: true,
		Config: `{"repositoryUrl":"https://github.com/o/r"}`,
	}
	svc1MustCreate(t, db, &stars)
	push := models.Metric{
		ProductID: product.ID, Name: "订单", Type: "http_api", Enabled: true,
		// 带凭据的配置：值本身不得进上下文。
		Config: `{"mode":"push","webhookToken":"webhook-secret-xyz","authToken":"auth-secret-xyz"}`,
	}
	svc1MustCreate(t, db, &push)

	alert := models.MetricAlert{
		MetricID: stars.ID, Name: "每涨 10 颗敲锣", AlertType: "audio", Enabled: true,
		TriggerCondition: `{"type":"absolute","threshold":10}`,
		// 音频类提醒需要 audio_type 与 audio_file：前者决定播放哪种音频，
		// 缺了会在 CreateAlert 校验阶段被拒（invalid audio type）。
		AudioFile: "builtin:gong", AudioType: string(models.AudioKindBuiltin),
		CooldownMinutes: 30,
	}
	if err := NewMetricAlertService().CreateAlert(&alert); err != nil {
		t.Fatalf("create alert: %v", err)
	}

	notification := models.ProductNotification{
		ProductID: product.ID, Name: "星标微信推送", Type: models.NotificationTypeServerChan,
		Enabled: true, TriggerType: models.TriggerTypeAnyChange,
		// SendKey 是凭据，不能出现在上下文。
		Config: `{"send_key":"SCT-super-secret"}`,
	}
	if err := NewProductNotificationService().CreateNotification(&notification, owner.ID); err != nil {
		t.Fatalf("create notification: %v", err)
	}

	settingSvc := NewAISettingService()
	prevCfg := config.AppConfig
	config.AppConfig = &config.Config{JWTSecret: "ctx-test-jwt-secret-xxxxxxxxxxxxxxxx"}
	defer func() { config.AppConfig = prevCfg }()
	if _, err := settingSvc.UpdateSetting(AISettingUpdate{
		Enabled: true, BaseURL: "https://example.invalid/v1", Model: "m", APIKey: "sk-x",
	}, owner.ID); err != nil {
		t.Fatalf("update setting: %v", err)
	}

	assistant := NewAIAssistantService()
	contextLines, err := assistant.collectContext(owner, newTestPlatformClient(owner),
		AIPlanRequest{Message: "把阈值改成 5", ProductID: product.ID})
	if err != nil {
		t.Fatalf("collect context: %v", err)
	}
	joined := strings.Join(contextLines, "\n")

	// 1. 真实提醒 ID 与条件必须在上下文里。
	if !strings.Contains(joined, fmt.Sprintf("提醒 %d", alert.ID)) ||
		!strings.Contains(joined, "每涨 10 颗敲锣") ||
		!strings.Contains(joined, "threshold") {
		t.Fatalf("alerts missing from context:\n%s", joined)
	}
	// 2. 凭据绝不出现在上下文里。
	for _, secret := range []string{
		"webhook-secret-xyz", "auth-secret-xyz", "SCT-super-secret",
	} {
		if strings.Contains(joined, secret) {
			t.Fatalf("credential %q leaked into AI context:\n%s", secret, joined)
		}
	}
	// 3. 但要告诉模型「凭据已生成」，避免它以为需要重新填。
	if !strings.Contains(joined, "凭据已生成") {
		t.Fatalf("push metric credential state missing:\n%s", joined)
	}
	// 4. 通知渠道的类型与可用性可给，凭据不给。
	if !strings.Contains(joined, "serverchan") || !strings.Contains(joined, "unknown") {
		t.Fatalf("notification channel metadata missing:\n%s", joined)
	}
}

// TestAIAssistantContextRequiresOwnership 上下文读取同样受归属约束：
// 用别人的 product_id 问上下文必须被拒，而不是把别人的提醒列表拼出来。
func TestAIAssistantContextRequiresOwnership(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "ai-ctx-owner")
	victimProd := models.Product{Name: "victim", OwnerID: owner.ID}
	svc1MustCreate(t, db, &victimProd)

	stranger := models.User{
		Username: "ai-ctx-stranger", Email: "ctx-s@example.com",
		ApiToken: "ctx-s-api", GithubID: "ctx-s-gh",
	}
	svc1MustCreateUser(t, db, &stranger)

	assistant := NewAIAssistantService()
	_, err := assistant.collectContext(stranger, newTestPlatformClient(stranger),
		AIPlanRequest{Message: "看看这个产品", ProductID: victimProd.ID})
	if err == nil {
		t.Fatal("cross-user context read must be rejected")
	}
}

// TestBuildSystemPromptTellsModelReadToolsArePreset 提示词必须与实现一致：
// 只读数据是后端注入的，模型不该把只读工具写进 actions（那会被静默剔除）。
func TestBuildSystemPromptTellsModelReadToolsArePreset(t *testing.T) {
	prompt := buildSystemPrompt("")
	if !strings.Contains(prompt, "不需要、也无法调用任何查询工具") {
		t.Fatalf("prompt must say read-only data is preset, got:\n%s", prompt)
	}
	if !strings.Contains(prompt, "update_alert") {
		t.Fatalf("prompt must list writable tools, got:\n%s", prompt)
	}
	if strings.Contains(prompt, "- list_products：") {
		t.Fatalf("read-only tool must not be listed as executable, got:\n%s", prompt)
	}
}

// TestAIAssistantContextFocusesMetricFromQuery 从指标页打开对话时，上下文必须锁定
// 该指标（它的提醒与最近上报），并且不属于该产品的 metric_id 不能借上下文越权读取。
func TestAIAssistantContextFocusesMetricFromQuery(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "ai-focus")
	product := models.Product{Name: "focus-prod", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)

	stars := models.Metric{ProductID: product.ID, Name: "Stars", Type: "github_star", Enabled: true}
	svc1MustCreate(t, db, &stars)
	for i := 0; i < 3; i++ {
		svc1MustCreate(t, db, &models.MetricReport{
			MetricID: stars.ID, ProductID: product.ID, UserID: owner.ID,
			Value: float64(100 + i), Change: float64(i),
		})
	}
	alert := models.MetricAlert{
		MetricID: stars.ID, Name: "聚焦提醒", AlertType: "audio", Enabled: true,
		AudioFile: "builtin:gong", AudioType: string(models.AudioKindBuiltin),
		TriggerCondition: `{"type":"any"}`,
	}
	if err := NewMetricAlertService().CreateAlert(&alert); err != nil {
		t.Fatalf("create alert: %v", err)
	}

	// 另一个产品的指标：不得被聚焦。
	other := models.Product{Name: "other-prod", OwnerID: owner.ID, WebhookToken: "wh-focus-other"}
	svc1MustCreate(t, db, &other)
	otherMetric := models.Metric{ProductID: other.ID, Name: "Other", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &otherMetric)

	assistant := NewAIAssistantService()
	lines, err := assistant.collectContext(owner, newTestPlatformClient(owner),
		AIPlanRequest{Message: "这个指标怎么样", ProductID: product.ID, MetricID: stars.ID})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "当前聚焦指标") || !strings.Contains(joined, "聚焦提醒") {
		t.Fatalf("focused metric context missing:\n%s", joined)
	}
	if !strings.Contains(joined, "最近的上报") {
		t.Fatalf("history missing from focused context:\n%s", joined)
	}

	// 把 metric_id 换成别的产品的指标：不能借聚焦把别人的提醒读出来。
	lines, err = assistant.collectContext(owner, newTestPlatformClient(owner),
		AIPlanRequest{Message: "看看", ProductID: product.ID, MetricID: otherMetric.ID})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	joined = strings.Join(lines, "\n")
	if strings.Contains(joined, "当前聚焦指标") {
		t.Fatalf("cross-product metric must not be focused:\n%s", joined)
	}
}

// TestAIAssistantContextExplainsEvent 事件页发起解释时，上下文必须带上该事件的
// 触发判定摘要（fired/suppressed/action_count），并且不能借 event_id 读别人的事件。
func TestAIAssistantContextExplainsEvent(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "ai-event")
	product := models.Product{Name: "event-prod", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)
	stars := models.Metric{ProductID: product.ID, Name: "Stars", Type: "github_star", Enabled: true}
	svc1MustCreate(t, db, &stars)

	event := models.ScreenEvent{
		ProductID: product.ID, MetricID: stars.ID, EventType: models.EventTypeMetricIncrease,
		Title: "GitHub Stars", OldValue: 100, NewValue: 110, Change: 10,
		TriggerName: "每涨 10 颗敲锣",
		TriggerDetail: `{"status":"cooldown","evaluated":1,"suppressed":["每涨 10 颗敲锣"],"action_count":0}`,
	}
	svc1MustCreate(t, db, &event)

	assistant := NewAIAssistantService()
	lines, err := assistant.collectContext(owner, newTestPlatformClient(owner),
		AIPlanRequest{Message: "为什么这次没响", ProductID: product.ID, EventID: event.ID})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "触发判定明细") || !strings.Contains(joined, `"status":"cooldown"`) {
		t.Fatalf("trigger detail missing from context:\n%s", joined)
	}
	if !strings.Contains(joined, "每涨 10 颗敲锣") {
		t.Fatalf("triggered alert name missing:\n%s", joined)
	}

	// 别人的事件不得被读出。
	stranger := models.User{Username: "ai-event-s", Email: "es@example.com", ApiToken: "es-api", GithubID: "es-gh"}
	svc1MustCreateUser(t, db, &stranger)
	lines, err = assistant.collectContext(stranger, newTestPlatformClient(stranger),
		AIPlanRequest{Message: "看看", ProductID: product.ID, EventID: event.ID})
	if err == nil && strings.Contains(strings.Join(lines, "\n"), "触发判定明细") {
		t.Fatalf("cross-user event must not be explained:\n%s", strings.Join(lines, "\n"))
	}
}

// TestCollectContextRecentEventsUsesTitle 事件接口没有 metric_name 字段，只有 title；
// 上下文不能因此出现 <nil>（真实联调时就是这么暴露的）。
func TestCollectContextRecentEventsUsesTitle(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "ai-evt-title")
	product := models.Product{Name: "evt-title-prod", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)
	stars := models.Metric{ProductID: product.ID, Name: "Stars", Type: "github_star", Enabled: true}
	svc1MustCreate(t, db, &stars)
	svc1MustCreate(t, db, &models.ScreenEvent{
		ProductID: product.ID, MetricID: stars.ID, EventType: models.EventTypeMetricIncrease,
		Title: "GitHub Stars 增长了 10", OldValue: 100, NewValue: 110, Change: 10,
		TriggerDetail: `{"status":"fired","action_count":2}`,
	})

	assistant := NewAIAssistantService()
	lines, err := assistant.collectContext(owner, newTestPlatformClient(owner),
		AIPlanRequest{Message: "看下最近事件", ProductID: product.ID})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	joined := strings.Join(lines, "\n")
	if strings.Contains(joined, "<nil>") {
		t.Fatalf("context must not contain nil placeholders:\n%s", joined)
	}
	if !strings.Contains(joined, "GitHub Stars 增长了 10") || !strings.Contains(joined, "fired(actions=2)") {
		t.Fatalf("recent events missing title/decision:\n%s", joined)
	}
}
