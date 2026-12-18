package sso

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// mockIdP 是一个最小的 OIDC 提供方：discovery / JWKS / token 三个端点。
type mockIdP struct {
	*httptest.Server
	key    *rsa.PrivateKey
	kid    string
	client string

	mu sync.Mutex
	// 每个 code 对应一份 claims，用 code 区分不同授权码。
	codes map[string]map[string]any
}

func newMockIdP(t *testing.T, clientID string) *mockIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	idp := &mockIdP{key: key, kid: "test-kid", client: clientID, codes: map[string]map[string]any{}}

	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                idp.URL,
			"authorization_endpoint":                idp.URL + "/authorize",
			"token_endpoint":                        idp.URL + "/token",
			"jwks_uri":                              idp.URL + "/jwks",
			"response_types_supported":              []string{"code"},
			"subject_types_supported":               []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		n := base64.RawURLEncoding.EncodeToString(key.PublicKey.N.Bytes())
		e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.PublicKey.E)).Bytes())
		json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]any{{"kty": "RSA", "kid": idp.kid, "use": "sig", "alg": "RS256", "n": n, "e": e}},
		})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		code := r.Form.Get("code")
		idp.mu.Lock()
		claims, ok := idp.codes[code]
		idp.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]any{"error": "invalid_grant"})
			return
		}
		// PKCE：客户端必须带上 verifier，且其 S256 与 challenge 一致。
		verifier := r.Form.Get("code_verifier")
		if want := verifierFromCode(code); want != "" && verifier != want {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]any{"error": "invalid_grant", "error_description": "pkce mismatch"})
			return
		}
		full := map[string]any{}
		for k, v := range claims {
			full[k] = v
		}
		full["iss"] = idp.URL
		full["aud"] = clientID
		full["iat"] = time.Now().Unix()
		full["exp"] = time.Now().Add(time.Hour).Unix()

		h := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","kid":"test-kid","typ":"JWT"}`))
		payload, _ := json.Marshal(full)
		pp := base64.RawURLEncoding.EncodeToString(payload)
		msg := h + "." + pp
		digest := sha256.Sum256([]byte(msg))
		sig, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		idToken := msg + "." + base64.RawURLEncoding.EncodeToString(sig)

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"access_token": "at-" + code, "token_type": "Bearer", "id_token": idToken,
		})
	})

	idp.Server = httptest.NewServer(mux)
	t.Cleanup(idp.Close)
	return idp
}

// verifierFromCode 让 mock 能把 code 和期望的 PKCE verifier 关联（测试用）。
var codeVerifiers sync.Map

func verifierFromCode(code string) string {
	v, _ := codeVerifiers.Load(code)
	s, _ := v.(string)
	return s
}

func (idp *mockIdP) issueCode(subject string, extra map[string]any, verifier string) string {
	code := "code-" + subject + "-" + time.Now().Format("150405.000000")
	claims := map[string]any{"sub": subject}
	for k, v := range extra {
		claims[k] = v
	}
	idp.mu.Lock()
	idp.codes[code] = claims
	idp.mu.Unlock()
	codeVerifiers.Store(code, verifier)
	return code
}

func testFlow(t *testing.T, idp *mockIdP) *AuthCodeFlow {
	t.Helper()
	redirect := "http://api.localhost/api/auth/oidc/test/callback"
	f, err := NewFlow(context.Background(), Provider{
		ID: "test", Kind: KindOIDC, DisplayName: "Test", Issuer: idp.URL,
		ClientID: idp.client, ClientSecret: "sec", Scopes: "openid profile email",
	}, redirect)
	if err != nil {
		t.Fatalf("NewFlow: %v", err)
	}
	return f
}

func TestAuthCodeFlowHappyPath(t *testing.T) {
	idp := newMockIdP(t, "gnr-client")
	flow := testFlow(t, idp)
	st, err := NewLoginState()
	if err != nil {
		t.Fatalf("NewLoginState: %v", err)
	}

	authURL, err := url.Parse(flow.AuthCodeURL(st))
	if err != nil {
		t.Fatalf("parse auth url: %v", err)
	}
	if authURL.Query().Get("state") != st.State {
		t.Fatalf("state missing")
	}
	if authURL.Query().Get("nonce") != st.Nonce {
		t.Fatalf("nonce missing from auth url")
	}
	if authURL.Query().Get("code_challenge") == "" || authURL.Query().Get("code_challenge_method") != "S256" {
		t.Fatalf("PKCE challenge missing: %v", authURL.Query())
	}

	code := idp.issueCode("user-1", map[string]any{
		"email": "alice@corp.example", "email_verified": true,
		"name": "Alice", "preferred_username": "alice",
		"groups": []string{"gnr-admins", "dev"}, "nonce": st.Nonce,
	}, st.Verifier)

	ident, err := flow.Exchange(context.Background(), st, code, st.State)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if ident.Subject != "user-1" || ident.Email != "alice@corp.example" || !ident.EmailVerified {
		t.Fatalf("unexpected identity: %+v", ident)
	}
	if len(ident.Groups) != 2 || ident.Groups[0] != "gnr-admins" {
		t.Fatalf("groups = %v", ident.Groups)
	}
}

func TestAuthCodeFlowRejectsBadState(t *testing.T) {
	idp := newMockIdP(t, "gnr-client")
	flow := testFlow(t, idp)
	st, _ := NewLoginState()
	code := idp.issueCode("user-1", map[string]any{"email_verified": true}, st.Verifier)

	if _, err := flow.Exchange(context.Background(), st, code, "attacker-state"); err == nil {
		t.Fatal("state 不匹配必须拒绝")
	}
	if _, err := flow.Exchange(context.Background(), st, code, ""); err == nil {
		t.Fatal("缺 state 必须拒绝")
	}
}

func TestAuthCodeFlowRejectsBadNonce(t *testing.T) {
	idp := newMockIdP(t, "gnr-client")
	flow := testFlow(t, idp)
	st, _ := NewLoginState()
	code := idp.issueCode("user-1", map[string]any{"nonce": "other-nonce", "email_verified": true}, st.Verifier)

	if _, err := flow.Exchange(context.Background(), st, code, st.State); err == nil {
		t.Fatal("nonce 不匹配必须拒绝")
	}
}

func TestAuthCodeFlowRejectsWrongPKEVerifier(t *testing.T) {
	idp := newMockIdP(t, "gnr-client")
	flow := testFlow(t, idp)
	st, _ := NewLoginState()
	// IdP 期望的是 st.Verifier，这里用一个不同的 verifier 去换 token（模拟授权码被他人接管）。
	code := idp.issueCode("user-1", map[string]any{"email_verified": true}, "some-other-verifier")

	if _, err := flow.Exchange(context.Background(), st, code, st.State); err == nil {
		t.Fatal("PKCE verifier 不匹配必须拒绝")
	}
}

func TestAuthCodeFlowRejectsWrongAudience(t *testing.T) {
	// clientID 配错（aud 不匹配）时必须在验签阶段被拒。
	idp := newMockIdP(t, "idp-client")
	flow, err := NewFlow(context.Background(), Provider{
		ID: "test", Kind: KindOIDC, Issuer: idp.URL, ClientID: "different-client", ClientSecret: "sec",
	}, "http://api.local/api/auth/oidc/test/callback")
	if err != nil {
		t.Fatalf("NewFlow: %v", err)
	}
	st, _ := NewLoginState()
	code := idp.issueCode("user-1", map[string]any{"email_verified": true}, st.Verifier)
	if _, err := flow.Exchange(context.Background(), st, code, st.State); err == nil {
		t.Fatal("aud 不匹配必须拒绝")
	}
}

func TestAuthCodeFlowMissingIDToken(t *testing.T) {
	idp := newMockIdP(t, "gnr-client")
	flow := testFlow(t, idp)
	st, _ := NewLoginState()
	// 不存在的 code 会触发 IdP 返回 invalid_grant。
	if _, err := flow.Exchange(context.Background(), st, "unknown-code", st.State); err == nil {
		t.Fatal("未知 code 必须失败")
	}
}

func TestAuthCodeFlowRejectsSignedByOtherKey(t *testing.T) {
	idp := newMockIdP(t, "gnr-client")
	st, _ := NewLoginState()

	// 用另一个私钥伪造 id_token：从这里角度构造 code 并手动塞入假 token。
	otherKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	claims := map[string]any{
		"sub": "victim", "aud": "gnr-client", "iss": idp.URL,
		"exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(),
		"nonce": st.Nonce, "email": "victim@x", "email_verified": true,
	}
	h := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","kid":"test-kid","typ":"JWT"}`))
	payload, _ := json.Marshal(claims)
	pp := base64.RawURLEncoding.EncodeToString(payload)
	msg := h + "." + pp
	digest := sha256.Sum256([]byte(msg))
	sig, _ := rsa.SignPKCS1v15(rand.Reader, otherKey, crypto.SHA256, digest[:])
	forged := msg + "." + base64.RawURLEncoding.EncodeToString(sig)

	// 让 mock 直接把伪造 token 当 id_token 返回。
	forgedIDP := newMockIdPServingForged(t, "gnr-client", forged)
	f2 := testFlow(t, forgedIDP)
	if _, err := f2.Exchange(context.Background(), st, forgedIDP.issueCode("victim", nil, st.Verifier), st.State); err == nil {
		t.Fatal("非 IdP 签名的 id_token 必须拒绝")
	}
}

// newMockIdPServingForged 返回 unit-test 专用 IdP：token 端点直接吐出给定 id_token。
func newMockIdPServingForged(t *testing.T, clientID, forged string) *mockIdP {
	t.Helper()
	idp := newMockIdP(t, clientID)
	idp.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			_ = r.ParseForm()
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{
				"access_token": "at", "token_type": "Bearer", "id_token": forged,
			})
		default:
			// 其余端点沿用原 mock（需要 discovery 与 jwks）。
			if strings.HasPrefix(r.URL.Path, "/token") {
				return
			}
			idpSwitch(w, r, idp)
		}
	})
	return idp
}

func idpSwitch(w http.ResponseWriter, r *http.Request, idp *mockIdP) {
	// 复用 discovery/jwks 的逻辑（重新挂到一个临时 server 不可行，所以直接内联）。
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                idp.URL,
			"authorization_endpoint":                idp.URL + "/authorize",
			"token_endpoint":                        idp.URL + "/token",
			"jwks_uri":                              idp.URL + "/jwks",
			"response_types_supported":              []string{"code"},
			"subject_types_supported":               []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	case "/jwks":
		n := base64.RawURLEncoding.EncodeToString(idp.key.PublicKey.N.Bytes())
		e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(idp.key.PublicKey.E)).Bytes())
		json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]any{{"kty": "RSA", "kid": idp.kid, "use": "sig", "alg": "RS256", "n": n, "e": e}},
		})
	}
}

func TestNewFlowProviderUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	if _, err := NewFlow(context.Background(), Provider{ID: "x", Issuer: srv.URL, ClientID: "c"}, "http://cb"); err == nil {
		t.Fatal("discovery 失败必须返回错误")
	}
}

func TestProviderConfigValidation(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantLen int
		wantErr bool
	}{
		{"empty", "", 0, false},
		{"one valid", `[{"id":"okta","issuer":"https://x","client_id":"c"}]`, 1, false},
		{"missing id", `[{"issuer":"https://x","client_id":"c"}]`, 0, true},
		{"missing issuer", `[{"id":"a","client_id":"c"}]`, 0, true},
		{"bad json", `{not json`, 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			list, err := loadProviders(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(list) != tc.wantLen {
				t.Fatalf("len = %d, want %d", len(list), tc.wantLen)
			}
		})
	}
}

func TestRedirectURL(t *testing.T) {
	p := Provider{ID: "okta"}
	if got := p.RedirectURL("https://api.example.com/"); got != "https://api.example.com/api/auth/oidc/okta/callback" {
		t.Fatalf("redirect = %q", got)
	}
}

func TestAdminsFromGroups(t *testing.T) {
	old := testOverrideAdminGroups("gnr-admins, sre")
	defer old()
	if !AdminsFromGroups([]string{"dev", "sre"}) {
		t.Fatal("sre should map to admin")
	}
	if AdminsFromGroups([]string{"dev"}) {
		t.Fatal("dev should not map to admin")
	}
	if AdminsFromGroups(nil) {
		t.Fatal("nil groups should not map to admin")
	}
}

// 未签名 / 被篡改 / 用错误密钥签名的 state cookie 必须一律拒绝。
func TestSealOpenState(t *testing.T) {
	prev := config.AppConfig
	config.AppConfig = &config.Config{JWTSecret: "test-secret-for-state"}
	t.Cleanup(func() { config.AppConfig = prev })

	raw := []byte(`{"state":"a","nonce":"b"}`)
	sealed, err := SealState(raw)
	if err != nil {
		t.Fatalf("SealState: %v", err)
	}
	got, err := OpenState(sealed)
	if err != nil {
		t.Fatalf("OpenState: %v", err)
	}
	if string(got) != string(raw) {
		t.Fatalf("payload mismatch")
	}

	// 篡改 payload
	if _, err := OpenState("AAAA" + sealed[4:]); err == nil {
		t.Fatalf("tampered payload must fail")
	}

	// 篡改签名
	if _, err := OpenState(sealed[:len(sealed)-2] + "xx"); err == nil {
		t.Fatalf("tampered signature must fail")
	}

	// 未签名格式
	if _, err := OpenState("plainstate"); err == nil {
		t.Fatalf("unsigned value must fail")
	}

	// 换密钥后旧签名失效
	config.AppConfig.JWTSecret = "another-secret"
	if _, err := OpenState(sealed); err == nil {
		t.Fatalf("signature must not verify with different key")
	}
}

// 空密钥时拒绝签发，避免退化成「无签名」。
func TestSealStateRequiresSecret(t *testing.T) {
	prev := config.AppConfig
	config.AppConfig = &config.Config{JWTSecret: ""}
	t.Cleanup(func() { config.AppConfig = prev })
	if _, err := SealState([]byte("x")); err == nil {
		t.Fatalf("must reject empty secret")
	}
}
