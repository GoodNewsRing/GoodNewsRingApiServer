package services

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

func TestGitHubApiTokenService_New(t *testing.T) {
	svc := NewGitHubApiTokenService()
	if svc == nil || len(svc.encryptionKey) == 0 {
		t.Fatal("expected initialized service with encryption key")
	}
}

func TestGitHubApiTokenService_EncryptDecryptRoundTrip(t *testing.T) {
	svc := NewGitHubApiTokenService()

	enc, err := svc.encrypt("ghp_secret_value")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if enc == "" || strings.Contains(enc, "ghp_secret_value") {
		t.Errorf("expected opaque ciphertext, got %q", enc)
	}

	dec, err := svc.decrypt(enc)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if dec != "ghp_secret_value" {
		t.Errorf("round trip mismatch: %q", dec)
	}

	// 再次加密同一个值，因 nonce 随机应产生不同密文
	enc2, err := svc.encrypt("ghp_secret_value")
	if err != nil {
		t.Fatalf("encrypt 2: %v", err)
	}
	if enc == enc2 {
		t.Error("expected randomized ciphertext")
	}
}

func TestGitHubApiTokenService_DecryptErrors(t *testing.T) {
	svc := NewGitHubApiTokenService()

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"invalid base64", "!!!not-base64!!!", ""},
		{"too short", "YW55", "ciphertext too short"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := svc.decrypt(tt.input)
			if err == nil {
				t.Fatalf("expected error for %q", tt.input)
			}
			if tt.want != "" && !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want contains %q", err, tt.want)
			}
		})
	}

	// 密文长度够但不是有效 GCM 数据 -> Open 失败
	// 使用非 service key 加密的数据制造认证失败
	other := &GitHubApiTokenService{encryptionKey: []byte("0123456789abcdef0123456789abcdef")}
	enc, err := other.encrypt("x")
	if err != nil {
		t.Fatalf("other encrypt: %v", err)
	}
	if _, err := svc.decrypt(enc); err == nil {
		t.Fatal("expected authentication failure with foreign key")
	}
}

func TestGitHubApiTokenService_EncryptInvalidKey(t *testing.T) {
	svc := &GitHubApiTokenService{encryptionKey: []byte("short")}
	if _, err := svc.encrypt("x"); err == nil {
		t.Fatal("expected aes cipher error for invalid key length")
	}
}

func TestGitHubApiTokenService_MaskToken(t *testing.T) {
	svc := NewGitHubApiTokenService()

	tests := []struct {
		input string
		want  string
	}{
		{"", "****"},
		{"abc", "****"},
		{"1234567", "****"},
		{"12345678", "1234****5678"},
		{"abcdefghijklmnop", "abcd****mnop"},
	}
	for _, tt := range tests {
		if got := svc.maskToken(tt.input); got != tt.want {
			t.Errorf("maskToken(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestGitHubApiTokenService_CreateToken(t *testing.T) {
	db := newServices1DB(t)
	svc := NewGitHubApiTokenService()

	token, err := svc.CreateToken(1, "my gh token", "ghp_plain")
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	if token.ID == 0 {
		t.Fatal("expected persisted token")
	}
	if token.IsActive != true || token.TestStatus != "pending" {
		t.Errorf("unexpected token state: %+v", token)
	}

	var persisted models.GitHubApiToken
	if err := db.First(&persisted, token.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if persisted.Token == "ghp_plain" {
		t.Error("token should be encrypted at rest")
	}

	// 存储的密文应能解密回原文
	dec, err := svc.decrypt(persisted.Token)
	if err != nil || dec != "ghp_plain" {
		t.Errorf("stored ciphertext does not decrypt: %q, err=%v", dec, err)
	}
}

func TestGitHubApiTokenService_CreateToken_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewGitHubApiTokenService()
	if _, err := svc.CreateToken(1, "n", "t"); err == nil || !strings.Contains(err.Error(), "创建Token失败") {
		t.Fatalf("expected create error, got %v", err)
	}
}

func TestGitHubApiTokenService_GetUserTokens(t *testing.T) {
	db := newServices1DB(t)
	svc := NewGitHubApiTokenService()

	long := models.GitHubApiToken{UserID: 1, Name: "long", Token: "abcdefghijklmnop", IsActive: true, TestStatus: "success"}
	short := models.GitHubApiToken{UserID: 1, Name: "short", Token: "tiny", IsActive: true}
	other := models.GitHubApiToken{UserID: 2, Name: "other", Token: "zzzzzzzzzz", IsActive: true}
	for _, tok := range []*models.GitHubApiToken{&long, &short, &other} {
		svc1MustCreate(t, db, tok)
	}

	tokens, err := svc.GetUserTokens(1)
	if err != nil {
		t.Fatalf("GetUserTokens: %v", err)
	}
	if len(tokens) != 2 {
		t.Fatalf("expected 2 tokens for user 1, got %d", len(tokens))
	}
	for _, tok := range tokens {
		if tok.Token == "abcdefghijklmnop" || tok.Token == "tiny" {
			t.Error("token values should be masked")
		}
	}
	if tokens[0].Token != "abcd****mnop" && tokens[1].Token != "abcd****mnop" {
		t.Errorf("expected masked long token, got %v", []string{tokens[0].Token, tokens[1].Token})
	}
}

func TestGitHubApiTokenService_GetUserTokens_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewGitHubApiTokenService()
	if _, err := svc.GetUserTokens(1); err == nil || !strings.Contains(err.Error(), "获取用户Token失败") {
		t.Fatalf("expected error, got %v", err)
	}
}

func TestGitHubApiTokenService_UpdateToken(t *testing.T) {
	db := newServices1DB(t)
	svc := NewGitHubApiTokenService()

	tok := models.GitHubApiToken{UserID: 1, Name: "old", Token: "cipher", IsActive: true}
	svc1MustCreate(t, db, &tok)

	if err := svc.UpdateToken(tok.ID, 1, "new name", false); err != nil {
		t.Fatalf("UpdateToken: %v", err)
	}
	var loaded models.GitHubApiToken
	if err := db.First(&loaded, tok.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if loaded.Name != "new name" || loaded.IsActive {
		t.Errorf("update not applied: %+v", loaded)
	}

	// 无权限（其他用户）
	if err := svc.UpdateToken(tok.ID, 2, "x", true); err == nil || !strings.Contains(err.Error(), "Token不存在或无权限") {
		t.Errorf("expected permission error, got %v", err)
	}

	// 不存在的 token
	if err := svc.UpdateToken(4242, 1, "x", true); err == nil {
		t.Fatal("expected error for missing token")
	}
}

func TestGitHubApiTokenService_UpdateToken_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewGitHubApiTokenService()
	if err := svc.UpdateToken(1, 1, "n", true); err == nil || !strings.Contains(err.Error(), "更新Token失败") {
		t.Fatalf("expected update error, got %v", err)
	}
}

func TestGitHubApiTokenService_DeleteToken(t *testing.T) {
	db := newServices1DB(t)
	svc := NewGitHubApiTokenService()

	tok := models.GitHubApiToken{UserID: 1, Name: "t", Token: "cipher"}
	svc1MustCreate(t, db, &tok)

	if err := svc.DeleteToken(tok.ID, 2); err == nil || !strings.Contains(err.Error(), "Token不存在或无权限") {
		t.Errorf("expected permission error, got %v", err)
	}

	if err := svc.DeleteToken(tok.ID, 1); err != nil {
		t.Fatalf("DeleteToken: %v", err)
	}
	var count int64
	db.Model(&models.GitHubApiToken{}).Where("id = ?", tok.ID).Count(&count)
	if count != 0 {
		t.Error("expected token deleted")
	}

	if err := svc.DeleteToken(4242, 1); err == nil {
		t.Fatal("expected error for missing token")
	}
}

func TestGitHubApiTokenService_DeleteToken_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewGitHubApiTokenService()
	if err := svc.DeleteToken(1, 1); err == nil || !strings.Contains(err.Error(), "删除Token失败") {
		t.Fatalf("expected delete error, got %v", err)
	}
}

func TestGitHubApiTokenService_TestToken_NotFound(t *testing.T) {
	db := newServices1DB(t)
	svc := NewGitHubApiTokenService()

	other := models.GitHubApiToken{UserID: 2, Name: "x", Token: "cipher"}
	svc1MustCreate(t, db, &other)

	if _, err := svc.TestToken(other.ID, 1); err == nil || !strings.Contains(err.Error(), "Token不存在") {
		t.Fatalf("expected not-found error, got %v", err)
	}
}

func TestGitHubApiTokenService_TestToken_DecryptError(t *testing.T) {
	db := newServices1DB(t)
	svc := NewGitHubApiTokenService()

	bad := models.GitHubApiToken{UserID: 1, Name: "bad", Token: "!!!invalid-base64!!!"}
	svc1MustCreate(t, db, &bad)

	_, err := svc.TestToken(bad.ID, 1)
	if err == nil || !strings.Contains(err.Error(), "解密Token失败") {
		t.Fatalf("expected decrypt error, got %v", err)
	}
}

// withFakeGitHubBaseURL 在测试期间把 GitHub 客户端指向 mock 服务。
func withFakeGitHubBaseURL(t *testing.T, baseURL string) {
	t.Helper()
	prev := githubAPIBaseURLForTest
	githubAPIBaseURLForTest = baseURL
	t.Cleanup(func() { githubAPIBaseURLForTest = prev })
}

func TestGitHubApiTokenService_TestToken_Success(t *testing.T) {
	db := newServices1DB(t)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Limit", "5000")
		w.Header().Set("X-RateLimit-Remaining", "4999")
		w.Header().Set("X-RateLimit-Reset", "0")
		w.Header().Set("X-RateLimit-Used", "1")
		_, _ = w.Write([]byte(`{"full_name":"octocat/Hello-World"}`))
	}))
	defer ts.Close()
	withFakeGitHubBaseURL(t, ts.URL)

	svc := NewGitHubApiTokenService()
	enc, err := svc.encrypt("ghp_plain")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	tok := models.GitHubApiToken{UserID: 1, Name: "ok", Token: enc, IsActive: true}
	svc1MustCreate(t, db, &tok)

	res, err := svc.TestToken(tok.ID, 1)
	if err != nil {
		t.Fatalf("TestToken: %v", err)
	}
	if res.TestStatus != "success" || res.RateLimit != 5000 || res.RateUsed != 1 {
		t.Errorf("expected success with rate limit, got %+v", res)
	}
	var loaded models.GitHubApiToken
	if err := db.First(&loaded, tok.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if loaded.TestStatus != "success" || loaded.LastTestAt == nil {
		t.Errorf("expected success persisted, got %+v", loaded)
	}
	var usage models.GitHubApiTokenUsageLog
	if err := db.Where("token_id = ?", tok.ID).First(&usage).Error; err != nil {
		t.Fatalf("expected usage log: %v", err)
	}
	if usage.Action != "test_token" || !usage.Success || usage.RateLimit != 5000 {
		t.Errorf("unexpected usage log: %+v", usage)
	}
}

func TestGitHubApiTokenService_TestToken_APIError(t *testing.T) {
	db := newServices1DB(t)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
	}))
	defer ts.Close()
	withFakeGitHubBaseURL(t, ts.URL)

	svc := NewGitHubApiTokenService()
	enc, err := svc.encrypt("ghp_plain")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	tok := models.GitHubApiToken{UserID: 1, Name: "bad", Token: enc, IsActive: true}
	svc1MustCreate(t, db, &tok)

	res, err := svc.TestToken(tok.ID, 1)
	if err == nil || !strings.Contains(err.Error(), "Token测试失败") {
		t.Fatalf("expected test failure, got %v", err)
	}
	if res == nil || res.TestStatus != "failed" || res.TestMessage == "" {
		t.Errorf("expected failed state returned, got %+v", res)
	}
	var loaded models.GitHubApiToken
	if err := db.First(&loaded, tok.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if loaded.TestStatus != "failed" {
		t.Errorf("expected failed persisted, got %+v", loaded)
	}
}

func TestGitHubApiTokenService_TestToken_NetworkFailure(t *testing.T) {
	db := newServices1DB(t)
	// 指向一个已关闭的本地端口，保证网络请求失败，从而命中测试失败分支。
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := ts.URL
	ts.Close()
	withFakeGitHubBaseURL(t, closedURL)

	svc := NewGitHubApiTokenService()
	enc, err := svc.encrypt("ghp_plain")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	tok := models.GitHubApiToken{UserID: 1, Name: "net", Token: enc, IsActive: true}
	svc1MustCreate(t, db, &tok)

	res, err := svc.TestToken(tok.ID, 1)
	if err == nil || !strings.Contains(err.Error(), "Token测试失败") {
		t.Fatalf("expected network test failure, got %v", err)
	}
	if res == nil || res.TestStatus != "failed" {
		t.Errorf("expected failed state returned, got %+v", res)
	}
	var loaded models.GitHubApiToken
	if err := db.First(&loaded, tok.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if loaded.TestStatus != "failed" || loaded.TestMessage == "" {
		t.Errorf("expected failure persisted, got %+v", loaded)
	}
}

func TestGitHubApiTokenService_GetActiveTokensAndRandom(t *testing.T) {
	db := newServices1DB(t)
	svc := NewGitHubApiTokenService()

	active := models.GitHubApiToken{UserID: 1, Name: "active", Token: "abcdwxyz", IsActive: true, TestStatus: "success"}
	failed := models.GitHubApiToken{UserID: 1, Name: "failed", Token: "abcdwxyz2", IsActive: true, TestStatus: "failed"}
	// IsActive:false 显式排除，避免 gorm 默认值 true 覆盖
	inactive := models.GitHubApiToken{UserID: 1, Name: "inactive", Token: "abcdwxyz3", IsActive: false, TestStatus: "success"}
	if err := db.Create(&active).Error; err != nil {
		t.Fatalf("create active: %v", err)
	}
	if err := db.Create(&failed).Error; err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if err := db.Create(&inactive).Error; err != nil {
		t.Fatalf("create inactive: %v", err)
	}
	if err := db.Model(&inactive).Update("is_active", false).Error; err != nil {
		t.Fatalf("set inactive: %v", err)
	}

	tokens, err := svc.GetActiveTokensForUser(1)
	if err != nil {
		t.Fatalf("GetActiveTokensForUser: %v", err)
	}
	if len(tokens) != 1 || tokens[0].Name != "active" {
		t.Errorf("unexpected active tokens: %+v", tokens)
	}

	random, err := svc.GetRandomActiveToken(1)
	if err != nil {
		t.Fatalf("GetRandomActiveToken: %v", err)
	}
	if random.ID != active.ID {
		t.Errorf("expected active token, got %+v", random)
	}

	// 无 token
	if _, err := svc.GetRandomActiveToken(2); err == nil || !strings.Contains(err.Error(), "没有有效的GitHub API Token") {
		t.Fatalf("expected no-token error, got %v", err)
	}
}

func TestGitHubApiTokenService_GetRandomActiveToken_RateLimited(t *testing.T) {
	db := newServices1DB(t)
	svc := NewGitHubApiTokenService()

	reset := time.Now().Add(time.Hour)
	limited := models.GitHubApiToken{
		UserID: 1, Name: "limited", Token: "abcdwxyz", IsActive: true, TestStatus: "success",
		RateLimit: 10, RateUsed: 10, RateReset: &reset,
	}
	svc1MustCreate(t, db, &limited)

	if _, err := svc.GetRandomActiveToken(1); err == nil || !strings.Contains(err.Error(), "速率限制") {
		t.Fatalf("expected rate-limit error, got %v", err)
	}

	// 重置时间已过 -> 可用
	past := time.Now().Add(-time.Hour)
	limited.RateReset = &past
	if err := db.Save(&limited).Error; err != nil {
		t.Fatalf("save: %v", err)
	}
	if _, err := svc.GetRandomActiveToken(1); err != nil {
		t.Fatalf("expected available token after reset, got %v", err)
	}
}

func TestGitHubApiTokenService_GetActiveTokens_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewGitHubApiTokenService()
	if _, err := svc.GetActiveTokensForUser(1); err == nil || !strings.Contains(err.Error(), "获取有效Token失败") {
		t.Fatalf("expected error, got %v", err)
	}
	if _, err := svc.GetRandomActiveToken(1); err == nil {
		t.Fatal("expected error via GetRandomActiveToken")
	}
}

func TestGitHubApiTokenService_GetDecryptedToken(t *testing.T) {
	db := newServices1DB(t)
	svc := NewGitHubApiTokenService()

	enc, err := svc.encrypt("ghp_plain")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	tok := models.GitHubApiToken{UserID: 1, Name: "t", Token: enc}
	svc1MustCreate(t, db, &tok)

	dec, err := svc.GetDecryptedToken(tok.ID)
	if err != nil || dec != "ghp_plain" {
		t.Fatalf("GetDecryptedToken = %q, %v", dec, err)
	}

	if _, err := svc.GetDecryptedToken(4242); err == nil || !strings.Contains(err.Error(), "Token不存在") {
		t.Fatalf("expected not found, got %v", err)
	}

	bad := models.GitHubApiToken{UserID: 1, Name: "bad", Token: "not-base64"}
	svc1MustCreate(t, db, &bad)
	if _, err := svc.GetDecryptedToken(bad.ID); err == nil {
		t.Fatal("expected decrypt error")
	}
}

func TestGitHubApiTokenService_GetDecryptedToken_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewGitHubApiTokenService()
	if _, err := svc.GetDecryptedToken(1); err == nil || !strings.Contains(err.Error(), "Token不存在") {
		t.Fatalf("expected error, got %v", err)
	}
}

func TestGitHubApiTokenService_LogTokenUsage(t *testing.T) {
	db := newServices1DB(t)
	svc := NewGitHubApiTokenService()

	svc.logTokenUsage(1, 2, "test_token", "repo", true, "", 100, 50, 12)

	var log models.GitHubApiTokenUsageLog
	if err := db.First(&log).Error; err != nil {
		t.Fatalf("load usage log: %v", err)
	}
	if log.TokenID != 1 || log.UserID != 2 || log.Action != "test_token" || !log.Success || log.ResponseMs != 12 {
		t.Errorf("unexpected usage log: %+v", log)
	}
}

func TestGitHubApiTokenService_LogTokenUsage_DBErrorDoesNotPanic(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewGitHubApiTokenService()
	// 错误仅记录日志，不应 panic
	svc.logTokenUsage(1, 2, "x", "", false, "err", 0, 0, 0)
}

func TestGitHubApiTokenService_MarkTokenUsed(t *testing.T) {
	db := newServices1DB(t)
	svc := NewGitHubApiTokenService()

	tok := models.GitHubApiToken{UserID: 1, Name: "t", Token: "cipher", RateLimit: 100, RateUsed: 10}
	svc1MustCreate(t, db, &tok)

	reset := time.Now().Add(time.Hour)
	if err := svc.MarkTokenUsed(tok.ID, 5000, 20, &reset); err != nil {
		t.Fatalf("MarkTokenUsed: %v", err)
	}
	var loaded models.GitHubApiToken
	if err := db.First(&loaded, tok.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if loaded.LastUsedAt == nil || loaded.RateLimit != 5000 || loaded.RateUsed != 20 || loaded.RateReset == nil {
		t.Errorf("update not applied: %+v", loaded)
	}

	// nil reset 不应覆盖
	if err := svc.MarkTokenUsed(tok.ID, 1, 1, nil); err != nil {
		t.Fatalf("MarkTokenUsed nil reset: %v", err)
	}
}

func TestGitHubApiTokenService_MarkTokenUsed_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewGitHubApiTokenService()
	if err := svc.MarkTokenUsed(1, 1, 1, nil); err == nil {
		t.Fatal("expected error with closed database")
	}
}

func TestGitHubApiTokenService_TestTokenAsync(t *testing.T) {
	db := newServices1DB(t)
	svc := NewGitHubApiTokenService()

	bad := models.GitHubApiToken{UserID: 1, Name: "bad", Token: "not-base64"}
	svc1MustCreate(t, db, &bad)

	// 不存在的 token：记录日志后返回，不应 panic
	svc.testTokenAsync(4242)
	// 解密失败的 token：记录日志后返回，不应 panic
	svc.testTokenAsync(bad.ID)
}
