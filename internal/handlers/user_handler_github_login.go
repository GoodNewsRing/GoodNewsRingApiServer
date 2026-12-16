package handlers

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/sso"
	"github.com/gin-gonic/gin"
)

// GitHub OAuth 的 state 握手 cookie。
const githubStateCookie = "gnr_gh_state"

func githubBaseURL(c *gin.Context) string {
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

// GitHubLogin 生成一次性 state 并 302 到 GitHub 授权页。
// 前端不再自己拼 client_id（构建期写死会把客户自带 OAuth App 堵死）。
func (h *UserHandler) GitHubLogin(c *gin.Context) {
	clientID := strings.TrimSpace(config.AppConfig.GithubClientID)
	if clientID == "" {
		redirectLoginError(c, "github_not_configured")
		return
	}

	stateBytes := make([]byte, 32)
	if _, err := rand.Read(stateBytes); err != nil {
		c.JSON(500, gin.H{"error": "failed to init state"})
		return
	}
	state := base64.RawURLEncoding.EncodeToString(stateBytes)
	// 与 OIDC 一致：state 带时间戳并做 HMAC 签名，回调时验签+验过期。
	sealed, err := sso.SealState([]byte(fmt.Sprintf("%s|%d", state, time.Now().Add(githubStateTTL).Unix())))
	if err != nil {
		c.JSON(500, gin.H{"error": "failed to seal state"})
		return
	}
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(githubStateCookie, sealed, int(githubStateTTL.Seconds()), "/api/auth/github", "", requestIsHTTPS(c), true)

	values := url.Values{}
	values.Set("client_id", clientID)
	// 优先用显式配置的回调地址：GitHub OAuth App 只登记一个 callback URL，
	// 由部署方决定（见 GITHUB_OAUTH_CALLBACK_URL）。
	callbackURL := strings.TrimSpace(config.AppConfig.GithubOAuthCallbackURL)
	if callbackURL == "" {
		callbackURL = githubBaseURL(c) + "/api/auth/github/callback"
	}
	values.Set("redirect_uri", callbackURL)
	values.Set("scope", "user:email")
	values.Set("state", state)
	c.Redirect(302, "https://github.com/login/oauth/authorize?"+values.Encode())
}

// githubStateTTL 是 GitHub 登录握手 state 的有效期。
const githubStateTTL = 10 * time.Minute

// validateGitHubState 验签、验过期，并比对回调携带的 state，最后清掉一次性 cookie。
func (h *UserHandler) validateGitHubState(c *gin.Context) bool {
	cookie, err := c.Cookie(githubStateCookie)
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(githubStateCookie, "", -1, "/api/auth/github", "", requestIsHTTPS(c), true)
	if err != nil || cookie == "" {
		return false
	}
	payload, err := sso.OpenState(cookie)
	if err != nil {
		return false
	}
	parts := strings.Split(string(payload), "|")
	if len(parts) != 2 {
		return false
	}
	expiresAt, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().Unix() > expiresAt {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(c.Query("state")), []byte(parts[0])) == 1
}
