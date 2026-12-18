package handlers

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/auth"
	"github.com/gin-gonic/gin"
)

// ===== 兼容性：GitHub 指标的 Config 历史写法 =====

func TestH2GitHubRepositoryURLCompatibility(t *testing.T) {
	cases := []struct {
		name   string
		config string
		want   string
	}{
		{"empty", "", ""},
		{"current form", `{"repositoryUrl":"https://github.com/o/r"}`, "https://github.com/o/r"},
		{"bare url", `https://github.com/o/r`, "https://github.com/o/r"},
		{"quoted bare url", `"https://github.com/o/r"`, "https://github.com/o/r"},
		{"legacy alias", `{"repo_url":"https://github.com/o/r"}`, "https://github.com/o/r"},
		{"legacy alias 2", `{"repository_url":"https://github.com/o/r"}`, "https://github.com/o/r"},
		{"unrelated json", `{"mode":"push"}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := githubRepositoryURL(tc.config)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}

	if _, err := githubRepositoryURL(`{not json`); err == nil {
		t.Fatal("invalid JSON should error")
	}
}

// 早期自动创建的产品指标把裸 URL 写进 Config；这条路径必须还能手动同步。
func TestH2SyncGitHubAcceptsLegacyBareConfig(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "sync-owner", "sync@example.com")
	product := h2CreateProduct(t, db, owner, "sync-prod")
	metric := h2CreateMetric(t, db, product.ID, "stars", "github_star", `https://github.com/o/r`)

	h := NewMetricHandler()
	c, w := h2NewBodyContext("POST", "/api/metrics/"+strconv.FormatUint(uint64(metric.ID), 10)+"/sync-github", nil)
	h2SetParams(c, "metric_id", strconv.FormatUint(uint64(metric.ID), 10))
	h2SetUser(c, owner)
	h.SyncGitHubData(c)

	// 后续会去真实 GitHub 拉取，网络层面失败是允许的；
	// 但不应再出现「配置解析不到仓库」这类本地错误。
	body := h2Decode(t, w)
	if errMsg, ok := body["error"].(string); ok && errMsg == "GitHub repository URL not configured" {
		t.Fatalf("legacy bare config should be parsed, got %v", body)
	}
}

// ===== AI 配置管理 =====

func TestH2AdminAIGetSettingNeverLeaksKey(t *testing.T) {
	db := setupTestDBForH2(t)
	admin := h2CreateUser(t, db, "ai-admin", "ai-admin@example.com")
	admin.IsAdmin = true
	db.Save(&admin)

	ciphertext, err := services.EncryptSecret("sk-secret-value")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	db.Create(&models.AISetting{
		ID: 1, Enabled: true, BaseURL: "https://api.example.com/v1", Model: "test-model", APIKey: ciphertext,
	})

	h := NewAIHandler()
	c, w := h2NewContext("GET", "/api/admin/ai/setting")
	h2SetUser(c, admin)
	h.AdminGetSetting(c)
	h2ExpectStatus(t, w, http.StatusOK)

	raw := w.Body.String()
	if strings.Contains(raw, "sk-secret-value") || strings.Contains(raw, ciphertext) {
		t.Fatalf("response leaked key material: %s", raw)
	}
	body := h2Decode(t, w)
	setting := body["setting"].(map[string]interface{})
	if setting["api_key_configured"] != true {
		t.Fatalf("api_key_configured = %v", setting["api_key_configured"])
	}
}

func TestH2AdminAIUpdateSettingValidation(t *testing.T) {
	db := setupTestDBForH2(t)
	admin := h2CreateUser(t, db, "ai-admin2", "ai-admin2@example.com")
	admin.IsAdmin = true
	db.Save(&admin)

	h := NewAIHandler()

	// 启用但没有 Base URL。
	c, w := h2NewJSONContext("PUT", "/api/admin/ai/setting", `{"enabled":true,"model":"m"}`)
	h2SetUser(c, admin)
	h.AdminUpdateSetting(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)

	// 启用但既没有 Key 也没有已存储的 Key。
	c, w = h2NewJSONContext("PUT", "/api/admin/ai/setting", `{"enabled":true,"base_url":"https://api.example.com/v1","model":"m"}`)
	h2SetUser(c, admin)
	h.AdminUpdateSetting(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)

	// 合法的未启用配置。
	c, w = h2NewJSONContext("PUT", "/api/admin/ai/setting", `{"enabled":false,"base_url":"https://api.example.com/v1","model":"m","temperature":0.5}`)
	h2SetUser(c, admin)
	h.AdminUpdateSetting(c)
	h2ExpectStatus(t, w, http.StatusOK)

	// 启用并带 Key。
	c, w = h2NewJSONContext("PUT", "/api/admin/ai/setting", `{"enabled":true,"base_url":"https://api.example.com/v1","model":"m","api_key":"sk-abc"}`)
	h2SetUser(c, admin)
	h.AdminUpdateSetting(c)
	h2ExpectStatus(t, w, http.StatusOK)

	var setting models.AISetting
	db.First(&setting, 1)
	if !setting.Enabled || !setting.HasAPIKey() {
		t.Fatalf("setting not saved: enabled=%v hasKey=%v", setting.Enabled, setting.HasAPIKey())
	}
	if strings.Contains(setting.APIKey, "sk-abc") {
		t.Fatalf("api key stored in plaintext")
	}

	// 再次提交时不带 api_key：应保留原密钥。
	c, w = h2NewJSONContext("PUT", "/api/admin/ai/setting", `{"enabled":true,"base_url":"https://api.example.com/v1","model":"m2"}`)
	h2SetUser(c, admin)
	h.AdminUpdateSetting(c)
	h2ExpectStatus(t, w, http.StatusOK)
	db.First(&setting, 1)
	if !setting.HasAPIKey() {
		t.Fatal("api key should be preserved when omitted")
	}
	if setting.Model != "m2" {
		t.Fatalf("model = %q", setting.Model)
	}
}

// AI 状态公开接口不暴露 Base URL / 密钥。
func TestH2AIPublicStatusMinimal(t *testing.T) {
	db := setupTestDBForH2(t)
	db.Create(&models.AISetting{ID: 1, Enabled: true, BaseURL: "https://internal.example.com", Model: "m", APIKey: "cipher"})

	h := NewAIHandler()
	c, w := h2NewContext("GET", "/api/ai/status")
	h.GetPublicStatus(c)
	h2ExpectStatus(t, w, http.StatusOK)
	raw := w.Body.String()
	if strings.Contains(raw, "internal.example.com") || strings.Contains(raw, "cipher") {
		t.Fatalf("public status leaked config: %s", raw)
	}
	body := h2Decode(t, w)
	if body["enabled"] != true || body["model"] != "m" {
		t.Fatalf("unexpected status: %v", body)
	}
	tools, ok := body["tools"].([]interface{})
	if !ok || len(tools) == 0 {
		t.Fatal("tools list missing")
	}
	// 每个需授权的动作都必须能在界面上单独触发测试：至少包含 test_notification。
	found := false
	for _, raw := range tools {
		m, _ := raw.(map[string]interface{})
		if m["name"] == "test_notification" {
			found = true
		}
	}
	if !found {
		t.Fatalf("test_notification tool missing: %v", body["tools"])
	}
}

// AI 对话接口只接受交互式登录用户（JWT），API Token 被拒绝。
func TestH2AIPlanRequiresJWT(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ai-token-user", "ai-token-user@example.com")

	h := NewAIHandler()
	c, w := h2NewJSONContext("POST", "/api/ai/plan", `{"message":"帮我接入仓库"}`)
	h2SetAPIToken(c, owner.ID, "user", nil, nil)
	c.Set("user", owner)
	h.Plan(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

// ===== 场景 =====

func TestH2ScenarioListAndApply(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "sc-owner", "sc-owner@example.com")

	h := NewScenarioHandler()
	c, w := h2NewContext("GET", "/api/scenarios")
	h.ListScenarios(c)
	h2ExpectStatus(t, w, http.StatusOK)

	c, w = h2NewJSONContext("POST", "/api/scenarios/custom_push_celebrate/apply", `{"product_name":"订单","metric_name":"今日订单"}`)
	h2SetParams(c, "key", "custom_push_celebrate")
	h2SetUser(c, owner)
	h.ApplyScenario(c)
	h2ExpectStatus(t, w, http.StatusCreated)

	body := h2Decode(t, w)
	result := body["result"].(map[string]interface{})
	if result["product_id"].(float64) == 0 {
		t.Fatalf("no product created: %v", result)
	}
	if result["webhook_url"] == "" {
		t.Fatal("webhook url missing")
	}

	// 产品级 token 不能应用场景。
	c, w = h2NewJSONContext("POST", "/api/scenarios/custom_push_celebrate/apply", `{"product_name":"x","metric_name":"y"}`)
	h2SetParams(c, "key", "custom_push_celebrate")
	pid := uint(1)
	h2SetAPIToken(c, owner.ID, "product", nil, &pid)
	c.Set("user", owner)
	c.Set("auth_type", "api_token")
	h.ApplyScenario(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2ScenarioUnknownKey(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScenarioHandler()
	c, w := h2NewContext("GET", "/api/scenarios/nope")
	h2SetParams(c, "key", "nope")
	h.GetScenario(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

// ===== 路由级：确保新端点真的挂在预期路径与权限组下 =====

func TestH2RoutesRegistrationForScenarioAndAI(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "route-owner", "route-owner@example.com")
	owner.IsAdmin = true
	db.Save(&owner)
	token, err := auth.GenerateToken(owner.ID, owner.Username)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	r := gin.New()
	SetupRoutes(r, false)

	// 公开：AI 状态（无需认证）
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/ai/status", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/ai/status = %d, body=%s", w.Code, w.Body.String())
	}

	// 登录后：场景列表
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/scenarios", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/scenarios = %d, body=%s", w.Code, w.Body.String())
	}

	// 未认证访问受保护端点必须 401
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/scenarios", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /api/scenarios = %d", w.Code)
	}

	// 管理员端点：非管理员被拒绝（这里用同一个 admin 用户验证 200，
	// 越权路径由 AdminMiddleware 的既有测试覆盖）。
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/admin/ai/setting", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/admin/ai/setting = %d, body=%s", w.Code, w.Body.String())
	}
	raw := w.Body.String()
	if strings.Contains(raw, "api_key\":\"") {
		t.Fatalf("admin setting route leaked a key field: %s", raw)
	}
}

// 非管理员访问 AI 管理端点必须 403。
func TestH2AdminAIRouteRejectsNonAdmin(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "plain-user", "plain@example.com")
	token, err := auth.GenerateToken(user.ID, user.Username)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	r := gin.New()
	SetupRoutes(r, false)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/admin/ai/setting", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("non-admin PUT /api/admin/ai/setting = %d, body=%s", w.Code, w.Body.String())
	}
}
