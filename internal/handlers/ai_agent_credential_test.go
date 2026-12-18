package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/auth"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// ===== AI Agent「以用户凭证调 API」的端到端验证 =====
//
// 这一组用例不加任何桩：起一个真实的 gin 引擎 + 真实中间件，用真 JWT 打到
// /api/ai/execute。因此它验证的不是「服务层又写了一遍权限判断」，而是
// 「Agent 手上只有用户自己的凭证，它调 API 时被中间件按该用户的身份裁决」。
// A 的凭证改不了 B 的数据，是因为 B 的数据 B 才过得了 RequireProductAccess。

type aiAgentHarness struct {
	t        *testing.T
	db       *gorm.DB
	router   *gin.Engine
	server   *httptest.Server
	prevBase string
}

// newAIAgentHarness 建立临时 SQLite、真实路由与指向该路由的网关基址。
func newAIAgentHarness(t *testing.T) *aiAgentHarness {
	t.Helper()
	db := setupTestDBForH2(t)
	router := gin.New()
	SetupRoutes(router, false)
	srv := httptest.NewServer(router)

	prevBase := config.AppConfig.AIGatewayBaseURL
	config.AppConfig.AIGatewayBaseURL = srv.URL
	t.Cleanup(func() {
		config.AppConfig.AIGatewayBaseURL = prevBase
		srv.Close()
	})
	return &aiAgentHarness{t: t, db: db, router: router, server: srv, prevBase: prevBase}
}

// token 为指定用户签发真实 JWT。
func (h *aiAgentHarness) token(user models.User) string {
	h.t.Helper()
	tok, err := auth.GenerateToken(user.ID, user.Username)
	if err != nil {
		h.t.Fatalf("generate token: %v", err)
	}
	return tok
}

// execute 以 token 调用 POST /api/ai/execute，返回服务层结果。
func (h *aiAgentHarness) execute(token string, actions []services.AIAction) services.AIExecuteResult {
	h.t.Helper()
	payload, _ := json.Marshal(map[string]interface{}{"actions": actions})
	req := httptest.NewRequest(http.MethodPost, "/api/ai/execute", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		h.t.Fatalf("POST /api/ai/execute = %d, body=%s", w.Code, w.Body.String())
	}
	var out services.AIExecuteResult
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		h.t.Fatalf("decode execute result: %v (body=%s)", err, w.Body.String())
	}
	return out
}

// TestAIAgentUsesUserCredentialAgainstRealAPI 带用户凭证执行写操作能成功，
// 证明 Agent 确实以该用户身份过了 API 中间件。
func TestAIAgentUsesUserCredentialAgainstRealAPI(t *testing.T) {
	h := newAIAgentHarness(t)
	owner := h2CreateUser(t, h.db, "agent-owner", "agent-owner@example.com")
	product := h2CreateProduct(t, h.db, owner, "agent-prod")
	metric := models.Metric{ProductID: product.ID, Name: "stars", Type: "github_star", Enabled: true}
	if err := h.db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}

	tok := h.token(owner)
	res := h.execute(tok, []services.AIAction{{
		Tool: "create_alert",
		Args: json.RawMessage(fmt.Sprintf(
			`{"metric_id":%d,"name":"涨 10 敲锣","alert_type":"audio","audio_id":"gong","condition":{"type":"absolute","threshold":10},"cooldown_minutes":30}`,
			metric.ID)),
		Summary: "建提醒",
	}})
	if len(res.Applied) != 1 || len(res.Failed) != 0 {
		t.Fatalf("owner action should apply: applied=%+v failed=%+v", res.Applied, res.Failed)
	}

	var alert models.MetricAlert
	h.db.Where("metric_id = ?", metric.ID).First(&alert)
	if alert.AudioFile != "builtin:gong" || alert.CooldownMinutes != 30 {
		t.Fatalf("alert not created via API: %+v", alert)
	}
}

// TestAIAgentCannotWriteOtherUsersDataWithOwnToken 用户 A 的 JWT 无法写 B 的数据。
// 这是本轮最核心的断言：隔离性来自「凭证 + 中间件」，而不是 Agent 自己数 ID。
func TestAIAgentCannotWriteOtherUsersDataWithOwnToken(t *testing.T) {
	h := newAIAgentHarness(t)
	userA := h2CreateUser(t, h.db, "agent-a", "agent-a@example.com")
	userB := h2CreateUser(t, h.db, "agent-b", "agent-b@example.com")
	prodB := h2CreateProduct(t, h.db, userB, "prod-b")
	metricB := models.Metric{ProductID: prodB.ID, Name: "b-stars", Type: "github_star", Enabled: true}
	if err := h.db.Create(&metricB).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}

	tokenA := h.token(userA)
	// A 用 B 的产品 / 指标 ID 发起写操作。
	cases := []services.AIAction{
		{Tool: "update_product", Args: json.RawMessage(fmt.Sprintf(`{"product_id":%d,"name":"被 A 改名"}`, prodB.ID)), Summary: "改 B 产品"},
		{Tool: "create_custom_metric", Args: json.RawMessage(fmt.Sprintf(`{"product_id":%d,"name":"A 建的"}`, prodB.ID)), Summary: "往 B 产品建指标"},
		{Tool: "create_alert", Args: json.RawMessage(fmt.Sprintf(`{"metric_id":%d,"name":"A 建的提醒","alert_type":"audio","audio_id":"gong"}`, metricB.ID)), Summary: "往 B 指标建提醒"},
		{Tool: "create_github_metrics", Args: json.RawMessage(fmt.Sprintf(`{"product_id":%d,"repo_url":"https://github.com/x/y"}`, prodB.ID)), Summary: "绑 B 仓库"},
	}
	for _, action := range cases {
		res := h.execute(tokenA, []services.AIAction{action})
		if len(res.Applied) != 0 {
			t.Fatalf("%s must fail with A's token: %+v", action.Tool, res.Applied)
		}
	}

	// B 的数据必须原样。
	var reloaded models.Product
	h.db.First(&reloaded, prodB.ID)
	if reloaded.Name != prodB.Name {
		t.Fatalf("product B was modified: %q", reloaded.Name)
	}
	var metricCount, alertCount int64
	h.db.Model(&models.Metric{}).Where("product_id = ?", prodB.ID).Count(&metricCount)
	if metricCount != 1 {
		t.Fatalf("metric leaked into product B: %d", metricCount)
	}
	h.db.Model(&models.MetricAlert{}).Where("metric_id = ?", metricB.ID).Count(&alertCount)
	if alertCount != 0 {
		t.Fatalf("alert leaked into metric B: %d", alertCount)
	}
}

// TestAIAgentWithoutTokenCannotWrite 没有登录凭证时，任何写操作都必须失败。
// 这条路径如果被绕过（例如退回直连数据库），凭证隔离就失效了。
func TestAIAgentWithoutTokenCannotWrite(t *testing.T) {
	h := newAIAgentHarness(t)
	owner := h2CreateUser(t, h.db, "agent-nocred-owner", "agent-nocred@example.com")
	product := h2CreateProduct(t, h.db, owner, "agent-nocred-prod")

	// 直接调服务层、token 为空：模拟凭证缺失。
	assistant := services.NewAIAssistantService()
	res := assistant.Execute(owner, "", []services.AIAction{{
		Tool: "create_custom_metric",
		Args: json.RawMessage(fmt.Sprintf(`{"product_id":%d,"name":"无凭证创建"}`, product.ID)),
	}})
	if len(res.Applied) != 0 {
		t.Fatalf("write without token must fail: %+v", res.Applied)
	}
	if len(res.Failed) != 1 || res.Failed[0].Detail == "" {
		t.Fatalf("expected a concrete failure: %+v", res.Failed)
	}
	var count int64
	h.db.Model(&models.Metric{}).Where("product_id = ? AND name = ?", product.ID, "无凭证创建").Count(&count)
	if count != 0 {
		t.Fatalf("write happened without credential")
	}
}

// TestAIAgentBTokenDoesNotAffectA 双向隔离：B 的凭证同样改不了 A 的数据。
func TestAIAgentBTokenDoesNotAffectA(t *testing.T) {
	h := newAIAgentHarness(t)
	userA := h2CreateUser(t, h.db, "agent-rev-a", "agent-rev-a@example.com")
	userB := h2CreateUser(t, h.db, "agent-rev-b", "agent-rev-b@example.com")
	prodA := h2CreateProduct(t, h.db, userA, "prod-rev-a")

	tokenB := h.token(userB)
	res := h.execute(tokenB, []services.AIAction{{
		Tool: "update_product",
		Args: json.RawMessage(fmt.Sprintf(`{"product_id":%d,"description":"B 改的"}`, prodA.ID)),
		Summary: "B 改 A 的产品",
	}})
	if len(res.Applied) != 0 {
		t.Fatalf("B's token must not modify A's product: %+v", res.Applied)
	}
	var reloaded models.Product
	h.db.First(&reloaded, prodA.ID)
	if reloaded.Description == "B 改的" {
		t.Fatalf("A's product modified by B's token")
	}
}

// TestAIAgentMemberCredentialIsNotOwner 成员凭证能过「成员级」中间件，
// 但 create_github_metrics（写产品仓库）仍需所有者——API 侧与手工接口一致。
func TestAIAgentMemberCredentialIsNotOwner(t *testing.T) {
	h := newAIAgentHarness(t)
	owner := h2CreateUser(t, h.db, "agent-own2", "agent-own2@example.com")
	member := h2CreateUser(t, h.db, "agent-mem2", "agent-mem2@example.com")
	product := h2CreateProduct(t, h.db, owner, "agent-mem-prod")
	h2AddMember(t, h.db, product.ID, member.ID)

	tokenMember := h.token(member)
	res := h.execute(tokenMember, []services.AIAction{{
		Tool: "create_github_metrics",
		Args: json.RawMessage(fmt.Sprintf(`{"product_id":%d,"repo_url":"https://github.com/x/y","metrics":["github_star"]}`, product.ID)),
		Summary: "成员绑仓库",
	}})
	if len(res.Applied) != 0 {
		t.Fatalf("member must not bind repo: %+v", res.Applied)
	}
	var reloaded models.Product
	h.db.First(&reloaded, product.ID)
	if reloaded.GithubRepo == "https://github.com/x/y" {
		t.Fatalf("member bound repo via API")
	}
	_ = strconv.Itoa
}
