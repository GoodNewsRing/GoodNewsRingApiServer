package sso

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// AuthCodeFlow 封装一次 OIDC 授权码 + PKCE 流程的握手状态。
//
// 安全要点（这些都在单元测试里有对应用例）：
//   - state 防止登录 CSRF（攻击者把自己的授权码塞给受害者）；
//   - nonce 防止 ID Token 重放；
//   - PKCE 防止授权码在回调途中被窃取复用；
//   - state 与 nonce/PKCE 一起放在签名 cookie 里，回调时逐项比对。
type AuthCodeFlow struct {
	Provider Provider
	Config   *oauth2.Config
	Verifier *oidc.IDTokenVerifier
}

// NewFlow 通过 discovery 拉取 provider 元数据。网络不可达时返回错误，
// 由 handler 回跳到登录页并给出提示，不 panic。
func NewFlow(ctx context.Context, p Provider, redirectURL string) (*AuthCodeFlow, error) {
	provider, err := oidc.NewProvider(ctx, p.Issuer)
	if err != nil {
		return nil, fmt.Errorf("连接身份提供方 %q 失败: %w", p.ID, err)
	}

	scopes := strings.Fields(p.Scopes)
	if len(scopes) == 0 {
		scopes = []string{oidc.ScopeOpenID, "profile", "email"}
	}

	cfg := &oauth2.Config{
		ClientID:     p.ClientID,
		ClientSecret: p.ClientSecret,
		Endpoint:     provider.Endpoint(),
		RedirectURL:  redirectURL,
		Scopes:       scopes,
	}

	return &AuthCodeFlow{
		Provider: p,
		Config:   cfg,
		Verifier: provider.Verifier(&oidc.Config{ClientID: p.ClientID}),
	}, nil
}

// LoginState 是一次登录握手需要跨请求保存的状态。
type LoginState struct {
	State    string `json:"state"`
	Nonce    string `json:"nonce"`
	Verifier string `json:"verifier"`
	Expires  int64  `json:"exp"`
}

// NewLoginState 生成新的 state/nonce/PKCE verifier。
func NewLoginState() (*LoginState, error) {
	state, err := randomToken(32)
	if err != nil {
		return nil, err
	}
	nonce, err := randomToken(24)
	if err != nil {
		return nil, err
	}
	verifier, err := randomToken(40)
	if err != nil {
		return nil, err
	}
	return &LoginState{
		State:    state,
		Nonce:    nonce,
		Verifier: verifier,
		Expires:  time.Now().Add(StateTTL).Unix(),
	}, nil
}

// AuthCodeURL 生成跳转到 IdP 的授权地址，带上 state、nonce 与 PKCE challenge。
func (f *AuthCodeFlow) AuthCodeURL(st *LoginState) string {
	return f.Config.AuthCodeURL(
		st.State,
		oauth2.SetAuthURLParam("nonce", st.Nonce),
		oauth2.S256ChallengeOption(st.Verifier),
	)
}

// Identity 是从 ID Token 中归一整出来的登录身份。
type Identity struct {
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
	PreferredName string
	Picture       string
	Groups        []string
	RawClaims     map[string]any
}

// Exchange 用授权码换 token，并严格校验 ID Token（签名/iss/aud/exp），
// 同时核对 nonce 与 state 是否与本次握手一致。
func (f *AuthCodeFlow) Exchange(ctx context.Context, st *LoginState, code, gotState string) (*Identity, error) {
	if code == "" {
		return nil, errors.New("回调缺少 code")
	}
	// 常量时间比对意义不大（state 是随机值），但必须严格相等。
	if gotState == "" || st == nil || gotState != st.State {
		return nil, errors.New("state 校验失败（登录请求可能已过期或遭篡改）")
	}

	// PKCE：换 token 时必须附带本次握手的 verifier（oauth2 用 AuthCodeOption 传递）。
	tok, err := f.Config.Exchange(ctx, code, oauth2.VerifierOption(st.Verifier))
	if err != nil {
		return nil, fmt.Errorf("换取 token 失败: %w", err)
	}

	rawIDToken, ok := tok.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		return nil, errors.New("身份提供方未返回 id_token")
	}

	idToken, err := f.Verifier.Verify(ctx, rawIDToken)
	if err != nil {
		return nil, fmt.Errorf("id_token 验签失败: %w", err)
	}

	claims := map[string]any{}
	if err := idToken.Claims(&claims); err != nil {
		return nil, fmt.Errorf("解析 id_token claims 失败: %w", err)
	}

	// nonce 校验（部分 IdP 允许省略，但返回了就必须匹配）。
	if got, _ := claims["nonce"].(string); got != "" && got != st.Nonce {
		return nil, errors.New("nonce 校验失败")
	}

	return identityFromClaims(idToken.Subject, claims), nil
}

// oauth2VerifierKey 是往 context 里挂 PKCE verifier 的私有键（预留给需要
// context 注入 verifier 的自定义 Transport 场景）。
type oauth2VerifierKey struct{}

func identityFromClaims(subject string, claims map[string]any) *Identity {
	str := func(k string) string { v, _ := claims[k].(string); return v }
	identity := &Identity{
		Subject:       subject,
		Email:         str("email"),
		EmailVerified: boolClaim(claims, "email_verified"),
		Name:          str("name"),
		PreferredName: str("preferred_username"),
		Picture:       str("picture"),
		RawClaims:     claims,
	}
	identity.Groups = groupClaimAsStrings(claims["groups"])
	return identity
}

// groupClaimAsStrings 把 claim 里的 groups 归一成字符串列表。
func groupClaimAsStrings(v any) []string {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		if x == "" {
			return nil
		}
		return []string{x}
	case []string:
		return append([]string(nil), x...)
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

// boolClaim 同时兼容布尔值与字符串 "true"/"false"（部分 IdP 用字符串）。
func boolClaim(claims map[string]any, key string) bool {
	switch v := claims[key].(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(v, "true")
	default:
		return false
	}
}

func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
