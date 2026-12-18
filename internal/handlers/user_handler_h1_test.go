package handlers

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/auth"
	"github.com/golang-jwt/jwt/v5"
)

// ---------- GetCurrentUser ----------

func TestH1GetCurrentUser(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "current", "current@example.com")

	handler := NewUserHandler()
	c, w := h1NewContext("GET", "/api/user", nil)
	h1SetUser(c, user)
	handler.GetCurrentUser(c)

	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	if _, ok := body["user"]; !ok {
		t.Fatalf("missing user: %v", body)
	}
}

func TestH1GetCurrentUserUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewUserHandler()
	c, w := h1NewContext("GET", "/api/user", nil)
	handler.GetCurrentUser(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1GetCurrentUserNotFound(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewUserHandler()
	c, w := h1NewContext("GET", "/api/user", nil)
	c.Set("user_id", uint(9999))
	handler.GetCurrentUser(c)
	h1ExpectStatus(t, w, http.StatusNotFound)
}

func TestH1GetCurrentUserDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "erruser", "erruser@example.com")
	h1DropTable(t, db, "users")

	handler := NewUserHandler()
	c, w := h1NewContext("GET", "/api/user", nil)
	h1SetUser(c, user)
	handler.GetCurrentUser(c)
	h1ExpectStatus(t, w, http.StatusNotFound)
}

// ---------- RenewApiToken ----------

func TestH1RenewApiToken(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "renew", "renew@example.com")

	handler := NewUserHandler()
	c, w := h1NewContext("POST", "/api/user/renew-token", nil)
	h1SetUser(c, user)
	handler.RenewApiToken(c)

	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	newToken, _ := body["api_token"].(string)
	if !strings.HasPrefix(newToken, "goodnewsring-") {
		t.Fatalf("unexpected token: %q", newToken)
	}

	var updated models.User
	if err := db.First(&updated, user.ID).Error; err != nil {
		t.Fatalf("query user: %v", err)
	}
	if updated.ApiToken != newToken {
		t.Fatalf("db token %q != response %q", updated.ApiToken, newToken)
	}
}

func TestH1RenewApiTokenUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewUserHandler()
	c, w := h1NewContext("POST", "/api/user/renew-token", nil)
	handler.RenewApiToken(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1RenewApiTokenDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	h1DropTable(t, db, "users")
	handler := NewUserHandler()
	c, w := h1NewContext("POST", "/api/user/renew-token", nil)
	c.Set("user_id", uint(1))
	handler.RenewApiToken(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- RefreshJWTToken ----------

func TestH1RefreshJWTTokenSuccess(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "refresh", "refresh@example.com")
	token, err := auth.GenerateToken(user.ID, user.Username)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	handler := NewUserHandler()
	c, w := h1NewContext("POST", "/api/auth/refresh", nil)
	c.Request.Header.Set("Authorization", "Bearer "+token)
	handler.RefreshJWTToken(c)

	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	newToken, _ := body["token"].(string)
	if newToken == "" {
		t.Fatalf("missing token: %v", body)
	}
	if _, ok := body["user"]; !ok {
		t.Fatalf("missing user: %v", body)
	}
}

func TestH1RefreshJWTTokenMissingHeader(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewUserHandler()
	c, w := h1NewContext("POST", "/api/auth/refresh", nil)
	handler.RefreshJWTToken(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
	body := h1Decode(t, w)
	if body["error"] != "Authorization header required" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1RefreshJWTTokenNotBearer(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewUserHandler()
	c, w := h1NewContext("POST", "/api/auth/refresh", nil)
	c.Request.Header.Set("Authorization", "Basic abc")
	handler.RefreshJWTToken(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
	body := h1Decode(t, w)
	if body["error"] != "Bearer token required" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1RefreshJWTTokenInvalid(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewUserHandler()
	c, w := h1NewContext("POST", "/api/auth/refresh", nil)
	c.Request.Header.Set("Authorization", "Bearer not-a-jwt")
	handler.RefreshJWTToken(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1RefreshJWTTokenUserNotFound(t *testing.T) {
	// 构造一个合法签名的 token，但用户不存在于数据库。
	setupTestDBForH1(t)
	token, err := auth.GenerateToken(4242, "ghost")
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	handler := NewUserHandler()
	c, w := h1NewContext("POST", "/api/auth/refresh", nil)
	c.Request.Header.Set("Authorization", "Bearer "+token)
	handler.RefreshJWTToken(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1RefreshJWTTokenBannedUser(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "bannedrefresh", "bannedrefresh@example.com")
	if err := db.Model(&models.User{}).Where("id = ?", user.ID).Update("is_banned", true).Error; err != nil {
		t.Fatalf("ban user: %v", err)
	}
	token, err := auth.GenerateToken(user.ID, user.Username)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	handler := NewUserHandler()
	c, w := h1NewContext("POST", "/api/auth/refresh", nil)
	c.Request.Header.Set("Authorization", "Bearer "+token)
	handler.RefreshJWTToken(c)
	h1ExpectStatus(t, w, http.StatusForbidden)
}

// ---------- GuestLogin ----------

func TestH1GuestLoginDisabled(t *testing.T) {
	setupTestDBForH1(t)
	setGuestMode(t, false)
	handler := NewUserHandler()
	c, w := h1NewContext("POST", "/api/auth/guest/login", nil)
	handler.GuestLogin(c)
	h1ExpectStatus(t, w, http.StatusForbidden)
}

func TestH1GuestLoginSuccess(t *testing.T) {
	db := setupTestDBForH1(t)
	h1CreateUser(t, db, "Guest", "guest@goodnewsring.local")
	setGuestMode(t, true)

	handler := NewUserHandler()
	c, w := h1NewContext("POST", "/api/auth/guest/login", nil)
	handler.GuestLogin(c)

	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	if token, _ := body["token"].(string); token == "" {
		t.Fatalf("missing token: %v", body)
	}
	if _, ok := body["user"]; !ok {
		t.Fatalf("missing user: %v", body)
	}
}

func TestH1GuestLoginUserMissing(t *testing.T) {
	setupTestDBForH1(t)
	setGuestMode(t, true)
	handler := NewUserHandler()
	c, w := h1NewContext("POST", "/api/auth/guest/login", nil)
	handler.GuestLogin(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH1GuestLoginBanned(t *testing.T) {
	db := setupTestDBForH1(t)
	guest := h1CreateUser(t, db, "Guest", "guest2@goodnewsring.local")
	if err := db.Model(&models.User{}).Where("id = ?", guest.ID).Update("is_banned", true).Error; err != nil {
		t.Fatalf("ban guest: %v", err)
	}
	setGuestMode(t, true)

	handler := NewUserHandler()
	c, w := h1NewContext("POST", "/api/auth/guest/login", nil)
	handler.GuestLogin(c)
	h1ExpectStatus(t, w, http.StatusForbidden)
}

// ---------- GitHubCallback ----------

func TestH1GitHubCallbackMissingCode(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewUserHandler()
	c, w := h1NewContext("GET", "/api/auth/github/callback", nil)
	handler.GitHubCallback(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
	body := h1Decode(t, w)
	if body["error"] != "Authorization code is required" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1GitHubCallbackOAuthError(t *testing.T) {
	setupTestDBForH1(t)
	// 拦截 GitHub OAuth 的硬编码外呼（http.DefaultClient 使用 DefaultTransport）。
	h1OverrideTransport(t, h1RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return h1HTTPResponse(http.StatusOK, "error=bad_verification_code&error_description=bad"), nil
	}))

	handler := NewUserHandler()
	c, w := h1NewContext("GET", "/api/auth/github/callback?code=badcode", nil)
	h1WithGitHubState(c, "st-oauth")
	handler.GitHubCallback(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
	body := h1Decode(t, w)
	if body["error"] != "Failed to get GitHub user info" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1GitHubCallbackSuccess(t *testing.T) {
	db := setupTestDBForH1(t)
	h1OverrideTransport(t, h1RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "github.com" && req.URL.Path == "/login/oauth/access_token" {
			return h1HTTPResponse(http.StatusOK, "access_token=at123&token_type=bearer&scope=user"), nil
		}
		if req.URL.Host == "api.github.com" && req.URL.Path == "/user" {
			return h1HTTPResponse(http.StatusOK, `{"id":777,"login":"octocat","email":"octocat@example.com","avatar_url":"http://avatar"}`), nil
		}
		return h1HTTPResponse(http.StatusNotFound, "not found"), nil
	}))
	t.Setenv("FRONTEND_URL", "http://frontend.local")

	handler := NewUserHandler()
	c, w := h1NewContext("GET", "/api/auth/github/callback?code=good", nil)
	h1WithGitHubState(c, "st-good")
	handler.GitHubCallback(c)

	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302, body=%s", w.Code, w.Body.String())
	}
	loc := w.Header().Get("Location")
	if !strings.HasPrefix(loc, "http://frontend.local/login?token=") {
		t.Fatalf("unexpected redirect: %q", loc)
	}

	var user models.User
	if err := db.Where("username = ?", "octocat").First(&user).Error; err != nil {
		t.Fatalf("github user not created: %v", err)
	}
}

func TestH1GitHubCallbackBannedRedirect(t *testing.T) {
	setupTestDBForH1(t)
	h1OverrideTransport(t, h1RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "github.com" && req.URL.Path == "/login/oauth/access_token" {
			return h1HTTPResponse(http.StatusOK, "access_token=at123"), nil
		}
		return h1HTTPResponse(http.StatusOK, `{"id":888,"login":"bannedgh","email":"bgh@example.com"}`), nil
	}))
	t.Setenv("FRONTEND_URL", "http://frontend.local")

	handler := NewUserHandler()
	c, w := h1NewContext("GET", "/api/auth/github/callback?code=good", nil)
	h1WithGitHubState(c, "st-good")
	handler.GitHubCallback(c)
	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302, body=%s", w.Code, w.Body.String())
	}

	// 封禁后重放回调，应重定向到 /login?error=user_banned
	_ = database.DB
	var user models.User
	if err := database.DB.Where("username = ?", "bannedgh").First(&user).Error; err != nil {
		t.Fatalf("query user: %v", err)
	}
	if err := database.DB.Model(&models.User{}).Where("id = ?", user.ID).Update("is_banned", true).Error; err != nil {
		t.Fatalf("ban: %v", err)
	}

	c2, w2 := h1NewContext("GET", "/api/auth/github/callback?code=good", nil)
	h1WithGitHubState(c2, "st-good-2")
	handler.GitHubCallback(c2)
	if w2.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", w2.Code)
	}
	loc := w2.Header().Get("Location")
	if !strings.HasSuffix(loc, "/login?error=user_banned") {
		t.Fatalf("unexpected redirect: %q", loc)
	}
}

func TestH1GitHubCallbackUserInfoError(t *testing.T) {
	setupTestDBForH1(t)
	h1OverrideTransport(t, h1RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "github.com" && req.URL.Path == "/login/oauth/access_token" {
			return h1HTTPResponse(http.StatusOK, "access_token=bad"), nil
		}
		return h1HTTPResponse(http.StatusUnauthorized, `{"message":"Bad credentials"}`), nil
	}))

	handler := NewUserHandler()
	c, w := h1NewContext("GET", "/api/auth/github/callback?code=x", nil)
	h1WithGitHubState(c, "st-x")
	handler.GitHubCallback(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

// TestH1GitHubCallbackCreateUserError 覆盖 CreateUserFromGitHub 失败分支（users 表被删）。
func TestH1GitHubCallbackCreateUserError(t *testing.T) {
	db := setupTestDBForH1(t)
	h1OverrideTransport(t, h1RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "github.com" && req.URL.Path == "/login/oauth/access_token" {
			return h1HTTPResponse(http.StatusOK, "access_token=at123"), nil
		}
		return h1HTTPResponse(http.StatusOK, `{"id":999,"login":"broken","email":"broken@example.com"}`), nil
	}))
	h1DropTable(t, db, "users")

	handler := NewUserHandler()
	c, w := h1NewContext("GET", "/api/auth/github/callback?code=good", nil)
	h1WithGitHubState(c, "st-good")
	handler.GitHubCallback(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
	body := h1Decode(t, w)
	if body["error"] != "Failed to create user" {
		t.Fatalf("unexpected: %v", body)
	}
}

// TestH1GitHubCallbackUserBannedNoFrontendURL 覆盖封禁用户分支中根据 Host 推导前端地址。
func TestH1GitHubCallbackBannedHostBranch(t *testing.T) {
	setupTestDBForH1(t)
	h1OverrideTransport(t, h1RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "github.com" && req.URL.Path == "/login/oauth/access_token" {
			return h1HTTPResponse(http.StatusOK, "access_token=at123"), nil
		}
		return h1HTTPResponse(http.StatusOK, `{"id":9991,"login":"hostbanned","email":"hb@example.com"}`), nil
	}))
	t.Setenv("FRONTEND_URL", "")

	handler := NewUserHandler()
	c, w := h1NewContext("GET", "/api/auth/github/callback?code=good", nil)
	c.Request.Host = "api.goodnewsring.online"
	h1WithGitHubState(c, "st-host")
	handler.GitHubCallback(c)
	if w.Code != http.StatusFound {
		t.Fatalf("status = %d", w.Code)
	}
	_ = database.DB
	var user models.User
	if err := database.DB.Where("username = ?", "hostbanned").First(&user).Error; err != nil {
		t.Fatalf("query: %v", err)
	}
	if err := database.DB.Model(&models.User{}).Where("id = ?", user.ID).Update("is_banned", true).Error; err != nil {
		t.Fatalf("ban: %v", err)
	}

	c2, w2 := h1NewContext("GET", "/api/auth/github/callback?code=good", nil)
	c2.Request.Host = "api.goodnewsring.online"
	h1WithGitHubState(c2, "st-host-2")
	handler.GitHubCallback(c2)
	if w2.Code != http.StatusFound {
		t.Fatalf("status = %d", w2.Code)
	}
	if loc := w2.Header().Get("Location"); !strings.HasPrefix(loc, "https://goodnewsring.online/login?error=user_banned") {
		t.Fatalf("unexpected: %q", loc)
	}
}

// TestH1GitHubCallbackLocalHostBranch 覆盖非线上 Host 的默认前端地址。
func TestH1GitHubCallbackLocalHostBranch(t *testing.T) {
	setupTestDBForH1(t)
	h1OverrideTransport(t, h1RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "github.com" && req.URL.Path == "/login/oauth/access_token" {
			return h1HTTPResponse(http.StatusOK, "access_token=at123"), nil
		}
		return h1HTTPResponse(http.StatusOK, `{"id":9992,"login":"localhostgh","email":"lh@example.com"}`), nil
	}))
	t.Setenv("FRONTEND_URL", "")

	handler := NewUserHandler()
	c, w := h1NewContext("GET", "/api/auth/github/callback?code=good", nil)
	c.Request.Host = "localhost:58306"
	h1WithGitHubState(c, "st-local")
	handler.GitHubCallback(c)
	if w.Code != http.StatusFound {
		t.Fatalf("status = %d", w.Code)
	}
	if loc := w.Header().Get("Location"); !strings.HasPrefix(loc, "http://localhost:58307/login?token=") {
		t.Fatalf("unexpected: %q", loc)
	}
}

// TestH1GenerateTokenEmptySecret 验证 JWT 生成在密钥为空时仍成功（说明 handler 中
// GenerateToken 的失败分支在本地配置下不可达）。
func TestH1GenerateTokenEmptySecret(t *testing.T) {
	old := config.AppConfig
	config.AppConfig = &config.Config{JWTSecret: "", JWTExpireHours: 1}
	t.Cleanup(func() { config.AppConfig = old })
	if _, err := auth.GenerateToken(1, "u"); err != nil {
		t.Fatalf("expected no error: %v", err)
	}
}

// TestH1RefreshJWTTokenExpiredWithinWindow 覆盖 ParseTokenForRefresh 允许过期 token 的分支。
func TestH1RefreshJWTTokenExpiredWithinWindow(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "expiredok", "expiredok@example.com")

	// 构造一个已过期但仍在 24h 刷新窗口内的 token。
	claims := auth.Claims{
		UserID:   user.ID,
		Username: user.Username,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(-time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now().Add(-2 * time.Hour)),
		},
	}
	expired, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(config.AppConfig.JWTSecret))
	if err != nil {
		t.Fatalf("sign: %v", err)
	}

	handler := NewUserHandler()
	c, w := h1NewContext("POST", "/api/auth/refresh", nil)
	c.Request.Header.Set("Authorization", "Bearer "+expired)
	handler.RefreshJWTToken(c)
	h1ExpectStatus(t, w, http.StatusOK)
}

// TestH1RefreshJWTTokenExpiredBeyondWindow 覆盖过期超出刷新窗口。
func TestH1RefreshJWTTokenExpiredBeyondWindow(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "expiredbad", "expiredbad@example.com")

	claims := auth.Claims{
		UserID:   user.ID,
		Username: user.Username,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(-48 * time.Hour)),
		},
	}
	expired, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(config.AppConfig.JWTSecret))
	if err != nil {
		t.Fatalf("sign: %v", err)
	}

	handler := NewUserHandler()
	c, w := h1NewContext("POST", "/api/auth/refresh", nil)
	c.Request.Header.Set("Authorization", "Bearer "+expired)
	handler.RefreshJWTToken(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

// TestH1GuestLoginNilConfig 覆盖 config.AppConfig 为 nil 时按未启用处理，不 panic。
func TestH1GuestLoginNilConfig(t *testing.T) {
	setupTestDBForH1(t)
	prev := config.AppConfig
	config.AppConfig = nil
	t.Cleanup(func() { config.AppConfig = prev })

	handler := NewUserHandler()
	c, w := h1NewContext("POST", "/api/auth/guest/login", nil)
	handler.GuestLogin(c)
	h1ExpectStatus(t, w, http.StatusForbidden)
}
