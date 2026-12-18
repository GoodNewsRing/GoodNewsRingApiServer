package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/sso"
	"github.com/gin-gonic/gin"
)

// h2SetSSOConfig 设置 OIDC_PROVIDERS 等 SSO 相关配置。
func h2SetSSOProviders(t *testing.T, providersJSON string) {
	t.Helper()
	if config.AppConfig == nil {
		t.Fatalf("config not initialized")
	}
	config.AppConfig.OIDCProvidersJSON = providersJSON
	config.AppConfig.OIDCAdminGroups = "gnr-admins"
}

func TestH2SSOProvidersEmpty(t *testing.T) {
	setupTestDBForH2(t)
	h2SetSSOProviders(t, "")
	config.AppConfig.GithubClientID = ""
	gin.SetMode(gin.TestMode)

	handler := NewSSOHandler()
	c, w := h2NewContext("GET", "/api/auth/providers")
	handler.GetProviders(c)

	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	list, _ := body["providers"].([]interface{})
	if len(list) != 0 {
		t.Fatalf("expected empty providers, got %v", list)
	}
}

func TestH2SSOProvidersIncludesGitHubAndOIDC(t *testing.T) {
	setupTestDBForH2(t)
	h2SetSSOProviders(t, `[{"id":"okta","display_name":"公司 Okta","issuer":"https://okta.example","client_id":"cid"}]`)
	config.AppConfig.GithubClientID = "gh-client"
	c, w := h2NewContext("GET", "/api/auth/providers")
	NewSSOHandler().GetProviders(c)

	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	list, _ := body["providers"].([]interface{})
	if len(list) != 2 {
		t.Fatalf("expected 2 providers, got %v", list)
	}
	first := list[0].(map[string]interface{})
	if first["kind"] != "github" {
		t.Fatalf("first should be github: %v", first)
	}
	second := list[1].(map[string]interface{})
	if second["id"] != "okta" || second["kind"] != "oidc" {
		t.Fatalf("second should be okta: %v", second)
	}
	// 绝不能把 client_secret 暴露给前端。
	for _, raw := range list {
		if _, leaked := raw.(map[string]interface{})["client_secret"]; leaked {
			t.Fatalf("provider secret leaked to client: %v", raw)
		}
	}
}

func TestH2SSOStartUnknownProvider(t *testing.T) {
	setupTestDBForH2(t)
	h2SetSSOProviders(t, `[{"id":"okta","issuer":"https://okta.example","client_id":"cid"}]`)
	c, w := h2NewContext("GET", "/api/auth/oidc/nope/login")
	NewSSOHandler().StartOIDCLogin(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

// 用本地 mock IdP 覆盖完整「/login → IdP → /callback」流程，
// 验证 state cookie、state 校验与最终 JWT 下发。
func TestH2SSOLoginCallbackFlow(t *testing.T) {
	db := setupTestDBForH2(t)
	gin.SetMode(gin.TestMode)

	idp := newH2MockOIDC(t, "gnr-client")
	h2SetSSOProviders(t, `[{"id":"okta","display_name":"Okta","issuer":"`+idp.URL+`","client_id":"gnr-client","client_secret":"sec"}]`)

	// 1) /login：应 302 到 IdP，并写入 state cookie。
	c, w := h2NewContext("GET", "/api/auth/oidc/okta/login")
	h2SetParams(c, "provider", "okta")
	c.Request.Host = "api.test"
	NewSSOHandler().StartOIDCLogin(c)
	h2ExpectStatus(t, w, http.StatusFound)
	loc := w.Header().Get("Location")
	if !strings.Contains(loc, idp.URL) {
		t.Fatalf("unexpected location: %q", loc)
	}
	stateCookie := h2CookieFromRecorder(t, w, ssoStateCookie)
	if stateCookie == "" {
		t.Fatalf("state cookie missing, headers=%v", w.Header())
	}

	// 2) 模拟 IdP 授权：回调时带上同一个 state cookie 与 code。
	st, err := decodeLoginState(stateCookie)
	if err != nil {
		t.Fatalf("decode state: %v", err)
	}
	code := idp.IssueCode(st.Nonce, st.Verifier)

	c2, w2 := h2NewContext("GET", "/api/auth/oidc/okta/callback?code="+code+"&state="+st.State)
	h2SetParams(c2, "provider", "okta")
	c2.Request.Host = "api.test"
	c2.Request.AddCookie(&http.Cookie{Name: ssoStateCookie, Value: stateCookie})
	NewSSOHandler().OIDCCallback(c2)

	if w2.Code != http.StatusFound {
		t.Fatalf("callback status = %d, body=%s", w2.Code, w2.Body.String())
	}
	if loc := w2.Header().Get("Location"); !strings.Contains(loc, "/login?token=") {
		t.Fatalf("unexpected redirect: %q", loc)
	}

	// 3) 用户应以 oidc:okta 身份落库，组映射为管理员。
	var user models.User
	if err := db.Where("provider = ? AND subject = ?", "oidc:okta", "u-1").First(&user).Error; err != nil {
		t.Fatalf("sso user not created: %v", err)
	}
	if !user.IsAdmin {
		t.Fatalf("user should be admin via group mapping: %+v", user)
	}
	if user.Email != "alice@corp.example" || !user.EmailVerified {
		t.Fatalf("identity not mapped: %+v", user)
	}
}

func TestH2SSOCallbackStateMismatch(t *testing.T) {
	setupTestDBForH2(t)
	idp := newH2MockOIDC(t, "gnr-client")
	h2SetSSOProviders(t, `[{"id":"okta","issuer":"`+idp.URL+`","client_id":"gnr-client","client_secret":"sec"}]`)

	// cookie 里的 state 与查询参数不一致 → 拒绝。
	st, _ := sso.NewLoginState()
	stateCookie := encodeLoginState(t, st)
	c, w := h2NewContext("GET", "/api/auth/oidc/okta/callback?code=any&state=attacker")
	h2SetParams(c, "provider", "okta")
	c.Request.Host = "api.test"
	c.Request.AddCookie(&http.Cookie{Name: ssoStateCookie, Value: stateCookie})
	NewSSOHandler().OIDCCallback(c)

	if w.Code != http.StatusFound {
		t.Fatalf("status = %d", w.Code)
	}
	if loc := w.Header().Get("Location"); !strings.Contains(loc, "error=") {
		t.Fatalf("expected error redirect, got %q", loc)
	}
}

func TestH2SSOCallbackMissingStateCookie(t *testing.T) {
	setupTestDBForH2(t)
	h2SetSSOProviders(t, `[{"id":"okta","issuer":"https://okta.example","client_id":"cid"}]`)
	c, w := h2NewContext("GET", "/api/auth/oidc/okta/callback?code=any&state=x")
	h2SetParams(c, "provider", "okta")
	c.Request.Host = "api.test"
	NewSSOHandler().OIDCCallback(c)
	if w.Code != http.StatusFound {
		t.Fatalf("status = %d", w.Code)
	}
	if loc := w.Header().Get("Location"); !strings.Contains(loc, "state_missing") {
		t.Fatalf("expected state_missing, got %q", loc)
	}
}

func TestH2SSOCallbackIdPError(t *testing.T) {
	setupTestDBForH2(t)
	h2SetSSOProviders(t, `[{"id":"okta","issuer":"https://okta.example","client_id":"cid"}]`)
	st, _ := sso.NewLoginState()
	c, w := h2NewContext("GET", "/api/auth/oidc/okta/callback?error=access_denied&state="+st.State)
	h2SetParams(c, "provider", "okta")
	c.Request.Host = "api.test"
	c.Request.AddCookie(&http.Cookie{Name: ssoStateCookie, Value: encodeLoginState(t, st)})
	NewSSOHandler().OIDCCallback(c)
	if loc := w.Header().Get("Location"); !strings.Contains(loc, "provider_access_denied") {
		t.Fatalf("unexpected: %q", loc)
	}
}

func TestH2SSOGitHubLoginRedirectsWithState(t *testing.T) {
	setupTestDBForH2(t)
	config.AppConfig.GithubClientID = "gh-cid"
	c, w := h2NewContext("GET", "/api/auth/github/login")
	c.Request.Host = "api.test"
	NewUserHandler().GitHubLogin(c)

	h2ExpectStatus(t, w, http.StatusFound)
	loc := w.Header().Get("Location")
	if !strings.Contains(loc, "github.com/login/oauth/authorize") || !strings.Contains(loc, "state=") {
		t.Fatalf("unexpected: %q", loc)
	}
	if h2CookieFromRecorder(t, w, githubStateCookie) == "" {
		t.Fatalf("github state cookie missing")
	}
}

func TestH2SSOGitHubCallbackRejectsMissingState(t *testing.T) {
	setupTestDBForH2(t)
	c, w := h2NewContext("GET", "/api/auth/github/callback?code=good")
	NewUserHandler().GitHubCallback(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

// h2CookieFromRecorder 从响应头的 Set-Cookie 中提取指定 cookie 的值。
func h2CookieFromRecorder(t *testing.T, rec *httptest.ResponseRecorder, name string) string {
	t.Helper()
	for _, raw := range rec.Header().Values("Set-Cookie") {
		c, err := http.ParseSetCookie(raw)
		if err != nil || c.Name != name {
			continue
		}
		if c.MaxAge < 0 || c.MaxAge == 0 && c.Value == "" {
			return ""
		}
		if c.Value != "" {
			return c.Value
		}
	}
	return ""
}

func encodeLoginState(t *testing.T, st *sso.LoginState) string {
	t.Helper()
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	sealed, err := sso.SealState(b)
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	return sealed
}

func decodeLoginState(raw string) (*sso.LoginState, error) {
	b, err := sso.OpenState(raw)
	if err != nil {
		return nil, err
	}
	var st sso.LoginState
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, err
	}
	return &st, nil
}
