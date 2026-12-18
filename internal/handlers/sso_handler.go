package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/sso"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/auth"
	"github.com/gin-gonic/gin"
)

// ssoStateCookie 保存一次登录握手的状态（state/nonce/PKCE verifier）。
const ssoStateCookie = "gnr_sso_state"

type SSOHandler struct{}

func NewSSOHandler() *SSOHandler { return &SSOHandler{} }

// requestBaseURL 推断本服务对外地址（用于拼 OAuth redirect_uri）。
// 优先用显式配置，其次按 X-Forwarded-* / 请求协议与 Host。
func requestBaseURL(c *gin.Context) string {
	if u := strings.TrimSpace(config.AppConfig.PublicBaseURL); u != "" {
		return strings.TrimRight(u, "/")
	}
	scheme := "http"
	if c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := c.GetHeader("X-Forwarded-Host")
	if host == "" {
		host = c.Request.Host
	}
	return scheme + "://" + host
}

func requestIsHTTPS(c *gin.Context) bool {
	return c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https")
}

// GetProviders 列出当前可用的登录方式（公开接口，前端据此渲染按钮）。
func (h *SSOHandler) GetProviders(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"providers": sso.Summarize()})
}

// StartOIDCLogin 生成 state/nonce/PKCE，写入签名 cookie 后跳转到 IdP 授权页。
func (h *SSOHandler) StartOIDCLogin(c *gin.Context) {
	provider, ok := sso.GetProvider(c.Param("provider"))
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "unknown provider"})
		return
	}

	flow, err := sso.NewFlow(c.Request.Context(), provider, provider.RedirectURL(requestBaseURL(c)))
	if err != nil {
		redirectLoginError(c, "provider_unavailable")
		return
	}

	st, err := sso.NewLoginState()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to init login state"})
		return
	}
	payload, err := json.Marshal(st)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to encode login state"})
		return
	}

	sealed, err := sso.SealState(payload)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to seal login state"})
		return
	}
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(ssoStateCookie, sealed, int(sso.StateTTL.Seconds()), "/api/auth/oidc", "", requestIsHTTPS(c), true)
	c.Redirect(http.StatusFound, flow.AuthCodeURL(st))
}

// OIDCCallback 处理 IdP 回调：校验 state、换 token、验 ID Token，然后签发本地 JWT。
func (h *SSOHandler) OIDCCallback(c *gin.Context) {
	provider, ok := sso.GetProvider(c.Param("provider"))
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "unknown provider"})
		return
	}

	st := readLoginState(c)
	// state 是一次性的：无论成败都先清掉 cookie，避免重放。
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(ssoStateCookie, "", -1, "/api/auth/oidc", "", requestIsHTTPS(c), true)
	if st == nil {
		redirectLoginError(c, "state_missing")
		return
	}

	// IdP 报错时直接回跳，不继续换 token。
	if e := c.Query("error"); e != "" {
		redirectLoginError(c, "provider_"+sanitizeRedirectReason(e))
		return
	}

	flow, err := sso.NewFlow(c.Request.Context(), provider, provider.RedirectURL(requestBaseURL(c)))
	if err != nil {
		redirectLoginError(c, "provider_unavailable")
		return
	}

	ident, err := flow.Exchange(c.Request.Context(), st, c.Query("code"), c.Query("state"))
	if err != nil {
		redirectLoginError(c, "invalid_assertion")
		return
	}

	res, err := userServiceLogin(provider.ID, ident)
	if err != nil {
		if errors.Is(err, services.ErrEmailConflict) {
			redirectLoginError(c, "email_conflict")
			return
		}
		redirectLoginError(c, "user_provision_failed")
		return
	}
	if res.User.IsBanned {
		redirectLoginError(c, "user_banned")
		return
	}

	token, err := auth.GenerateToken(res.User.ID, res.User.Username)
	if err != nil {
		redirectLoginError(c, "token_failed")
		return
	}

	redirectURL := sso.FrontendURL(requestIsHTTPS(c), c.Request.Host) + "/login?token=" + url.QueryEscape(token)
	c.Redirect(http.StatusFound, redirectURL)
}

func readLoginState(c *gin.Context) *sso.LoginState {
	raw, err := c.Cookie(ssoStateCookie)
	if err != nil || raw == "" {
		return nil
	}
	// 验签：任何被改写过的 cookie 都视为不存在。
	b, err := sso.OpenState(raw)
	if err != nil {
		return nil
	}
	var st sso.LoginState
	if err := json.Unmarshal(b, &st); err != nil {
		return nil
	}
	// 过期检查：state 只在短时间内有效，过期后即使未使用也作废。
	if st.Expires == 0 || time.Now().Unix() > st.Expires {
		return nil
	}
	return &st
}

// 回跳登录页并带错误码。前端 Login 页据此提示，不泄露 IdP 内部细节。
func redirectLoginError(c *gin.Context, reason string) {
	redirectURL := sso.FrontendURL(requestIsHTTPS(c), c.Request.Host) + "/login?error=" + url.QueryEscape(reason)
	c.Redirect(http.StatusFound, redirectURL)
}

func sanitizeRedirectReason(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "error"
	}
	return b.String()
}
