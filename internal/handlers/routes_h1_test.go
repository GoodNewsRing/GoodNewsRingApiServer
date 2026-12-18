package handlers

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/auth"
	"github.com/gin-gonic/gin"
)

// TestH1SetupRoutesHealth 验证健康检查公开端点。
func TestH1SetupRoutesHealth(t *testing.T) {
	setupTestDBForH1(t)
	r := gin.New()
	SetupRoutes(r, true)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	r.ServeHTTP(w, req)

	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	if body["status"] != "ok" || body["service"] != "GoodNewsRingApiServer" {
		t.Fatalf("unexpected health body: %v", body)
	}
	if _, ok := body["timestamp"]; !ok {
		t.Fatalf("missing timestamp: %v", body)
	}
}

// TestH1SetupRoutesSetupMode 验证 setup 模式下只注册公开路由。
func TestH1SetupRoutesSetupMode(t *testing.T) {
	setupTestDBForH1(t)
	r := gin.New()
	SetupRoutes(r, true)

	// setup 状态下新建未完成的 GetSetupStatus
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/setup/status", nil)
	r.ServeHTTP(w, req)
	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	if body["initialized"] != false || body["setup_mode"] != true {
		t.Fatalf("unexpected setup status: %v", body)
	}

	// setup 模式不应注册需要认证的路由
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/user", nil)
	r.ServeHTTP(w, req)
	h1ExpectStatus(t, w, http.StatusNotFound)
}

// TestH1SetupRoutesFullMode 验证完整模式下受保护路由需要认证。
func TestH1SetupRoutesFullMode(t *testing.T) {
	setupTestDBForH1(t)
	r := gin.New()
	SetupRoutes(r, false)

	// 未认证访问受保护路由应 401
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/user", nil)
	r.ServeHTTP(w, req)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
	body := h1Decode(t, w)
	if body["error"] != "Authorization required" {
		t.Fatalf("unexpected error body: %v", body)
	}

	// 公开配置路由无需认证
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/config/guest-mode", nil)
	r.ServeHTTP(w, req)
	h1ExpectStatus(t, w, http.StatusOK)

	// 公开 setup 路由仍可访问
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/setup/status", nil)
	r.ServeHTTP(w, req)
	h1ExpectStatus(t, w, http.StatusOK)
	body = h1Decode(t, w)
	if body["initialized"] != true || body["setup_mode"] != false {
		t.Fatalf("unexpected setup status: %v", body)
	}
}

// TestH1SetupRoutesAuthenticatedUser 验证合法 JWT 能访问 GET /api/user。
func TestH1SetupRoutesAuthenticatedUser(t *testing.T) {
	setupTestDBForH1(t)

	user := h1CreateUser(t, database.DB, "routeduser", "routed@example.com")
	token, err := auth.GenerateToken(user.ID, user.Username)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	r := gin.New()
	SetupRoutes(r, false)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/user", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	r.ServeHTTP(w, req)
	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	if _, ok := body["user"]; !ok {
		t.Fatalf("missing user in body: %v", body)
	}
}

// TestH1SetupRoutesAdminRequiresAdmin 验证管理员路由对非管理员返回 403。
func TestH1SetupRoutesAdminRequiresAdmin(t *testing.T) {
	setupTestDBForH1(t)

	user := h1CreateUser(t, database.DB, "notadmin", "notadmin@example.com")
	token, err := auth.GenerateToken(user.ID, user.Username)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	r := gin.New()
	SetupRoutes(r, false)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/users", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	r.ServeHTTP(w, req)
	h1ExpectStatus(t, w, http.StatusForbidden)
	body := h1Decode(t, w)
	if body["error"] != "需要管理员权限" {
		t.Fatalf("unexpected error: %v", body)
	}
}

// TestH1SetupRoutesStaticUploads 验证静态资源路由注册。
func TestH1SetupRoutesStaticUploads(t *testing.T) {
	setupTestDBForH1(t)

	uploadsDir := filepath.Join(t.TempDir(), "uploads")
	if err := os.MkdirAll(uploadsDir, 0o755); err != nil {
		t.Fatalf("create uploads dir: %v", err)
	}
	filePath := filepath.Join(uploadsDir, "hello.txt")
	if err := os.WriteFile(filePath, []byte("static"), 0o644); err != nil {
		t.Fatalf("write static file: %v", err)
	}

	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(filepath.Dir(uploadsDir)); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })

	r := gin.New()
	SetupRoutes(r, true)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/uploads/hello.txt", nil)
	r.ServeHTTP(w, req)
	h1ExpectStatus(t, w, http.StatusOK)
	if !strings.Contains(w.Body.String(), "static") {
		t.Fatalf("unexpected static body: %q", w.Body.String())
	}
	_ = wd
}

// TestH1SetupRoutesTokenCreationRequiresUserLevel 锁定 P0：产品级/指标级 API Token
// 不能用来签发新的用户级 Token，否则受限的上报凭证能升权为完整用户凭证。
func TestH1SetupRoutesTokenCreationRequiresUserLevel(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "tokowner", "tokowner@example.com")
	product := h1CreateProduct(t, db, owner, "tokprod")

	// 一个有效的产品级 Token。
	apiToken := models.ApiToken{
		Token:     "prod-token-xyz",
		Type:      models.ApiTokenTypeProduct,
		Name:      "prod",
		UserID:    owner.ID,
		ProductID: &product.ID,
		IsActive:  true,
	}
	if err := db.Create(&apiToken).Error; err != nil {
		t.Fatalf("create api token: %v", err)
	}

	r := gin.New()
	SetupRoutes(r, false)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/api-tokens/user", strings.NewReader(`{"name":"escalate"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Token", apiToken.Token)
	r.ServeHTTP(w, req)
	h1ExpectStatus(t, w, http.StatusForbidden)
}
