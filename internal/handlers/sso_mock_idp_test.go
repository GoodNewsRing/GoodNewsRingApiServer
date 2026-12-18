package handlers

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// h2MockOIDC 是 handler 测试用的最小 OIDC 提供方。
type h2MockOIDC struct {
	*httptest.Server
	key    *rsa.PrivateKey
	client string

	mu    sync.Mutex
	codes map[string]h2MockCode
}

type h2MockCode struct {
	nonce    string
	verifier string
}

func newH2MockOIDC(t *testing.T, clientID string) *h2MockOIDC {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	idp := &h2MockOIDC{key: key, client: clientID, codes: map[string]h2MockCode{}}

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
			"keys": []map[string]any{{"kty": "RSA", "kid": "k1", "use": "sig", "alg": "RS256", "n": n, "e": e}},
		})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		code := r.Form.Get("code")
		idp.mu.Lock()
		meta, ok := idp.codes[code]
		idp.mu.Unlock()
		if !ok || r.Form.Get("code_verifier") != meta.verifier {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]any{"error": "invalid_grant"})
			return
		}
		claims := map[string]any{
			"iss": idp.URL, "aud": idp.client, "sub": "u-1",
			"email": "alice@corp.example", "email_verified": true,
			"name": "Alice Zhang", "preferred_username": "alice",
			"groups": []string{"gnr-admins", "dev"},
			"nonce":  meta.nonce,
			"iat":    time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
		}
		h := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","kid":"k1","typ":"JWT"}`))
		payload, _ := json.Marshal(claims)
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

func (idp *h2MockOIDC) IssueCode(nonce, verifier string) string {
	code := "c-" + base64.RawURLEncoding.EncodeToString([]byte(nonce+verifier))[:16]
	idp.mu.Lock()
	idp.codes[code] = h2MockCode{nonce: nonce, verifier: verifier}
	idp.mu.Unlock()
	return code
}
