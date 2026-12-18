package handlers

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
)

// timePtr 返回当前时间指针，用于可空的 *time.Time 字段。
func timePtr() *time.Time {
	t := time.Now()
	return &t
}

// ===== GitHubApiTokenHandler =====

// ---------- CreateToken ----------

func TestH2CreateGitHubTokenUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewGitHubApiTokenHandler()
	c, w := h2NewJSONContext("POST", "/api/github/tokens", `{"name":"n","token":"t"}`)
	h.CreateToken(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2CreateGitHubTokenBadJSON(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "cgt-user", "cgt@example.com")
	h := NewGitHubApiTokenHandler()
	c, w := h2NewJSONContext("POST", "/api/github/tokens", `{`)
	h2SetUser(c, user)
	h.CreateToken(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2CreateGitHubTokenMissingFields(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "cgt-user2", "cgt2@example.com")
	h := NewGitHubApiTokenHandler()
	c, w := h2NewJSONContext("POST", "/api/github/tokens", `{"name":"n"}`)
	h2SetUser(c, user)
	h.CreateToken(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2CreateGitHubTokenDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "cgt-user3", "cgt3@example.com")
	h2AbortTrigger(t, db, "github_api_tokens", "INSERT")
	h := NewGitHubApiTokenHandler()
	c, w := h2NewJSONContext("POST", "/api/github/tokens", `{"name":"n","token":"ghp_x"}`)
	h2SetUser(c, user)
	h.CreateToken(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2CreateGitHubTokenSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "cgt-user4", "cgt4@example.com")
	// 拦截 CreateToken 内部启动的异步 TestToken 外呼，避免真实网络。
	h2OverrideTransport(t, h2GitHubAPITransport(0, 0, 0, 0, 0))
	h := NewGitHubApiTokenHandler()
	c, w := h2NewJSONContext("POST", "/api/github/tokens", `{"name":"n","token":"ghp_secret"}`)
	h2SetUser(c, user)
	h.CreateToken(c)
	h2ExpectStatus(t, w, http.StatusCreated)
	body := h2Decode(t, w)
	token, _ := body["token"].(map[string]interface{})
	if token == nil || token["name"] != "n" {
		t.Fatalf("unexpected token: %v", token)
	}
	// 存储的应是密文而非明文。
	var stored models.GitHubApiToken
	if err := db.Where("id = ?", token["id"]).First(&stored).Error; err == nil {
		if stored.Token == "ghp_secret" {
			t.Fatalf("token stored in plaintext")
		}
	}
	// 等待异步测试 goroutine 完成，避免它在下一个测试清理后访问已关闭的 DB。
	time.Sleep(200 * time.Millisecond)
}

// ---------- GetTokens ----------

func TestH2GetGitHubTokensUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewGitHubApiTokenHandler()
	c, w := h2NewContext("GET", "/api/github/tokens")
	h.GetTokens(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2GetGitHubTokensEmpty(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ggt-user", "ggt@example.com")
	h := NewGitHubApiTokenHandler()
	c, w := h2NewContext("GET", "/api/github/tokens")
	h2SetUser(c, user)
	h.GetTokens(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	tokens, _ := body["tokens"].([]interface{})
	if len(tokens) != 0 {
		t.Fatalf("expected empty tokens, got %v", body["tokens"])
	}
}

func TestH2GetGitHubTokensMasked(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ggt-user2", "ggt2@example.com")
	tok := models.GitHubApiToken{UserID: user.ID, Name: "n", Token: "abcdefghijklmno", IsActive: true}
	if err := db.Create(&tok).Error; err != nil {
		t.Fatalf("create token: %v", err)
	}
	h := NewGitHubApiTokenHandler()
	c, w := h2NewContext("GET", "/api/github/tokens")
	h2SetUser(c, user)
	h.GetTokens(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	tokens, _ := body["tokens"].([]interface{})
	if len(tokens) != 1 {
		t.Fatalf("expected 1 token, got %v", body["tokens"])
	}
	m := tokens[0].(map[string]interface{})
	if m["token"] == "abcdefghijklmno" {
		t.Fatalf("token not masked: %v", m)
	}
}

func TestH2GetGitHubTokensDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ggt-user3", "ggt3@example.com")
	h := NewGitHubApiTokenHandler()
	h2DropTable(t, db, "github_api_tokens")
	c, w := h2NewContext("GET", "/api/github/tokens")
	h2SetUser(c, user)
	h.GetTokens(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- UpdateToken ----------

func TestH2UpdateGitHubTokenUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewGitHubApiTokenHandler()
	c, w := h2NewJSONContext("PUT", "/api/github/tokens/1", `{"name":"n"}`)
	h2SetParams(c, "id", "1")
	h.UpdateToken(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2UpdateGitHubTokenBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ugt-user", "ugt@example.com")
	h := NewGitHubApiTokenHandler()
	c, w := h2NewJSONContext("PUT", "/api/github/tokens/abc", `{"name":"n"}`)
	h2SetParams(c, "id", "abc")
	h2SetUser(c, user)
	h.UpdateToken(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UpdateGitHubTokenBadJSON(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ugt-user2", "ugt2@example.com")
	h := NewGitHubApiTokenHandler()
	c, w := h2NewJSONContext("PUT", "/api/github/tokens/1", `{`)
	h2SetParams(c, "id", "1")
	h2SetUser(c, user)
	h.UpdateToken(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UpdateGitHubTokenMissingName(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ugt-user3", "ugt3@example.com")
	h := NewGitHubApiTokenHandler()
	c, w := h2NewJSONContext("PUT", "/api/github/tokens/1", `{}`)
	h2SetParams(c, "id", "1")
	h2SetUser(c, user)
	h.UpdateToken(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UpdateGitHubTokenNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ugt-user4", "ugt4@example.com")
	h := NewGitHubApiTokenHandler()
	c, w := h2NewJSONContext("PUT", "/api/github/tokens/999", `{"name":"n"}`)
	h2SetParams(c, "id", "999")
	h2SetUser(c, user)
	h.UpdateToken(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2UpdateGitHubTokenSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ugt-user5", "ugt5@example.com")
	tok := models.GitHubApiToken{UserID: user.ID, Name: "old", Token: "cipher", IsActive: true}
	if err := db.Create(&tok).Error; err != nil {
		t.Fatalf("create token: %v", err)
	}
	h := NewGitHubApiTokenHandler()
	c, w := h2NewJSONContext("PUT", "/api/github/tokens/1", `{"name":"new","is_active":false}`)
	h2SetParams(c, "id", h2UintStr(tok.ID))
	h2SetUser(c, user)
	h.UpdateToken(c)
	h2ExpectStatus(t, w, http.StatusOK)
	var updated models.GitHubApiToken
	if err := db.First(&updated, tok.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if updated.Name != "new" || updated.IsActive {
		t.Fatalf("token not updated: %+v", updated)
	}
}

// ---------- DeleteToken ----------

func TestH2DeleteGitHubTokenUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewGitHubApiTokenHandler()
	c, w := h2NewContext("DELETE", "/api/github/tokens/1")
	h2SetParams(c, "id", "1")
	h.DeleteToken(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2DeleteGitHubTokenBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "dgt-user", "dgt@example.com")
	h := NewGitHubApiTokenHandler()
	c, w := h2NewContext("DELETE", "/api/github/tokens/abc")
	h2SetParams(c, "id", "abc")
	h2SetUser(c, user)
	h.DeleteToken(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2DeleteGitHubTokenNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "dgt-user2", "dgt2@example.com")
	h := NewGitHubApiTokenHandler()
	c, w := h2NewContext("DELETE", "/api/github/tokens/999")
	h2SetParams(c, "id", "999")
	h2SetUser(c, user)
	h.DeleteToken(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2DeleteGitHubTokenSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "dgt-user3", "dgt3@example.com")
	tok := models.GitHubApiToken{UserID: user.ID, Name: "n", Token: "cipher", IsActive: true}
	if err := db.Create(&tok).Error; err != nil {
		t.Fatalf("create token: %v", err)
	}
	h := NewGitHubApiTokenHandler()
	c, w := h2NewContext("DELETE", "/api/github/tokens/1")
	h2SetParams(c, "id", h2UintStr(tok.ID))
	h2SetUser(c, user)
	h.DeleteToken(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

// ---------- TestToken ----------

func TestH2TestGitHubTokenUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewGitHubApiTokenHandler()
	c, w := h2NewContext("POST", "/api/github/tokens/1/test")
	h2SetParams(c, "id", "1")
	h.TestToken(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2TestGitHubTokenBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "tt-user", "tt@example.com")
	h := NewGitHubApiTokenHandler()
	c, w := h2NewContext("POST", "/api/github/tokens/abc/test")
	h2SetParams(c, "id", "abc")
	h2SetUser(c, user)
	h.TestToken(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2TestGitHubTokenNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "tt-user2", "tt2@example.com")
	h := NewGitHubApiTokenHandler()
	c, w := h2NewContext("POST", "/api/github/tokens/999/test")
	h2SetParams(c, "id", "999")
	h2SetUser(c, user)
	h.TestToken(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2TestGitHubTokenDecryptError(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "tt-user3", "tt3@example.com")
	tok := models.GitHubApiToken{UserID: user.ID, Name: "bad", Token: "!!!not-base64!!!", IsActive: true}
	if err := db.Create(&tok).Error; err != nil {
		t.Fatalf("create token: %v", err)
	}
	h := NewGitHubApiTokenHandler()
	c, w := h2NewContext("POST", "/api/github/tokens/1/test")
	h2SetParams(c, "id", h2UintStr(tok.ID))
	h2SetUser(c, user)
	h.TestToken(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2TestGitHubTokenExternalFailure(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "tt-user4", "tt4@example.com")
	// 用 service 创建（加密存储），随后 TestToken 会外呼 GitHub；拦截 transport 返回 404。
	h2OverrideTransport(t, h2RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusNotFound,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"message":"not found"}`)),
		}, nil
	}))
	tokenService := services.NewGitHubApiTokenService()
	tok, err := tokenService.CreateToken(user.ID, "ext", "ghp_plain")
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	// 等待 CreateToken 启动的异步测试 goroutine 完成，避免其访问已关闭的 DB 或与
	// 本测试的外呼相互干扰。
	time.Sleep(200 * time.Millisecond)
	h := NewGitHubApiTokenHandler()
	c, w := h2NewContext("POST", "/api/github/tokens/1/test")
	h2SetParams(c, "id", h2UintStr(tok.ID))
	h2SetUser(c, user)
	h.TestToken(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2TestGitHubTokenSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "tt-user5", "tt5@example.com")
	h2OverrideTransport(t, h2GitHubAPITransport(0, 0, 0, 0, 0))
	tokenService := services.NewGitHubApiTokenService()
	tok, err := tokenService.CreateToken(user.ID, "good", "ghp_good")
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	h := NewGitHubApiTokenHandler()
	c, w := h2NewContext("POST", "/api/github/tokens/1/test")
	h2SetParams(c, "id", h2UintStr(tok.ID))
	h2SetUser(c, user)
	h.TestToken(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["token"] == nil {
		t.Fatalf("missing token: %v", body)
	}
}

// ---------- GetTokenUsageLogs ----------

func TestH2GetTokenUsageLogsUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewGitHubApiTokenHandler()
	c, w := h2NewContext("GET", "/api/github/tokens/1/logs")
	h2SetParams(c, "id", "1")
	h.GetTokenUsageLogs(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2GetTokenUsageLogsBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "gul-user", "gul@example.com")
	h := NewGitHubApiTokenHandler()
	c, w := h2NewContext("GET", "/api/github/tokens/abc/logs")
	h2SetParams(c, "id", "abc")
	h2SetUser(c, user)
	h.GetTokenUsageLogs(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetTokenUsageLogsSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "gul-user2", "gul2@example.com")
	h := NewGitHubApiTokenHandler()
	c, w := h2NewContext("GET", "/api/github/tokens/1/logs?page=bad&limit=999")
	h2SetParams(c, "id", "1")
	h2SetUser(c, user)
	h.GetTokenUsageLogs(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["page"] != float64(1) || body["limit"] != float64(20) {
		t.Fatalf("pagination not clamped: %v", body)
	}
}

// ---------- GetActiveTokens ----------

func TestH2GetActiveTokensUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewGitHubApiTokenHandler()
	c, w := h2NewContext("GET", "/api/github/tokens/active")
	h.GetActiveTokens(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2GetActiveTokensSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "gat-user", "gat@example.com")
	tok := models.GitHubApiToken{
		UserID: user.ID, Name: "n", Token: "cipher", IsActive: true,
		TestStatus: "success", LastUsedAt: timePtr(),
	}
	if err := db.Create(&tok).Error; err != nil {
		t.Fatalf("create token: %v", err)
	}
	h := NewGitHubApiTokenHandler()
	c, w := h2NewContext("GET", "/api/github/tokens/active")
	h2SetUser(c, user)
	h.GetActiveTokens(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	tokens, _ := body["tokens"].([]interface{})
	if len(tokens) != 1 || body["count"] != float64(1) {
		t.Fatalf("unexpected response: %v", body)
	}
	// handler 应清空 Token 字段。
	m := tokens[0].(map[string]interface{})
	if m["token"] != "" {
		t.Fatalf("token not cleared: %v", m)
	}
}

func TestH2GetActiveTokensDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "gat-user2", "gat2@example.com")
	h2DropTable(t, db, "github_api_tokens")
	h := NewGitHubApiTokenHandler()
	c, w := h2NewContext("GET", "/api/github/tokens/active")
	h2SetUser(c, user)
	h.GetActiveTokens(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}
