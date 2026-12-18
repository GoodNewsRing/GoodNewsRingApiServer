package services

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

func TestApiTokenService_CreateUserToken(t *testing.T) {
	db := newServices1DB(t)
	svc := NewApiTokenService()

	expires := time.Now().Add(24 * time.Hour)
	perms := models.ApiTokenPermissions{CanRead: true, CanReport: true}
	token, err := svc.CreateUserToken(7, "my token", perms, &expires)
	if err != nil {
		t.Fatalf("CreateUserToken: %v", err)
	}
	if token.ID == 0 || token.Token == "" {
		t.Fatalf("expected persisted token, got %+v", token)
	}
	if len(token.Token) != 64 {
		t.Errorf("expected 64-char hex token, got %d", len(token.Token))
	}
	if token.Type != models.ApiTokenTypeUser || token.UserID != 7 || !token.IsActive {
		t.Errorf("unexpected token fields: %+v", token)
	}
	if token.ExpiresAt == nil || !token.ExpiresAt.Equal(expires) {
		t.Errorf("expiresAt mismatch: %v", token.ExpiresAt)
	}

	var decoded models.ApiTokenPermissions
	if err := json.Unmarshal([]byte(token.Permissions), &decoded); err != nil {
		t.Fatalf("permissions not valid json: %v", err)
	}
	if !decoded.CanRead || !decoded.CanReport || decoded.CanWrite {
		t.Errorf("unexpected permissions: %+v", decoded)
	}

	var count int64
	db.Model(&models.ApiToken{}).Count(&count)
	if count != 1 {
		t.Errorf("expected 1 token row, got %d", count)
	}

	// nil expiresAt branch
	noExpiry, err := svc.CreateUserToken(7, "no expiry", models.ApiTokenPermissions{}, nil)
	if err != nil {
		t.Fatalf("CreateUserToken nil expiry: %v", err)
	}
	if noExpiry.ExpiresAt != nil {
		t.Errorf("expected nil expiry, got %v", noExpiry.ExpiresAt)
	}
}

func TestApiTokenService_CreateUserToken_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewApiTokenService()
	if _, err := svc.CreateUserToken(1, "t", models.ApiTokenPermissions{}, nil); err == nil {
		t.Fatal("expected error with closed database")
	}
}

func TestApiTokenService_CreateProductToken(t *testing.T) {
	db := newServices1DB(t)

	owner := models.User{Username: "owner", Email: "owner@x.com"}
	svc1MustCreateUser(t, db, &owner)
	product := models.Product{Name: "p", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)

	member := models.User{Username: "member", Email: "member@x.com"}
	svc1MustCreateUser(t, db, &member)
	svc1MustCreate(t, db, &models.ProductMember{ProductID: product.ID, UserID: member.ID, Role: "member"})

	svc := NewApiTokenService()

	// 没有权限
	if _, err := svc.CreateProductToken(member.ID+100, product.ID, "n", models.ApiTokenPermissions{}, nil); err == nil || !strings.Contains(err.Error(), "permission") {
		t.Fatalf("expected permission error, got %v", err)
	}

	// owner 可以创建
	token, err := svc.CreateProductToken(owner.ID, product.ID, "owner token", models.ApiTokenPermissions{CanWrite: true}, nil)
	if err != nil {
		t.Fatalf("owner CreateProductToken: %v", err)
	}
	if token.Type != models.ApiTokenTypeProduct || token.ProductID == nil || *token.ProductID != product.ID {
		t.Errorf("unexpected product token: %+v", token)
	}

	// 成员也可以创建
	memberToken, err := svc.CreateProductToken(member.ID, product.ID, "member token", models.ApiTokenPermissions{}, nil)
	if err != nil {
		t.Fatalf("member CreateProductToken: %v", err)
	}
	if memberToken.UserID != member.ID {
		t.Errorf("unexpected member token user: %d", memberToken.UserID)
	}
}

func TestApiTokenService_CreateProductToken_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewApiTokenService()
	// canUserAccessProduct 查询失败 -> count 为 0 -> 权限错误
	if _, err := svc.CreateProductToken(1, 1, "n", models.ApiTokenPermissions{}, nil); err == nil {
		t.Fatal("expected permission error from closed database")
	}
}

func TestApiTokenService_CreateMetricToken(t *testing.T) {
	db := newServices1DB(t)

	owner := models.User{Username: "owner", Email: "owner@x.com"}
	svc1MustCreateUser(t, db, &owner)
	product := models.Product{Name: "p", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "m", Type: "custom"}
	svc1MustCreate(t, db, &metric)

	member := models.User{Username: "member", Email: "member@x.com"}
	svc1MustCreateUser(t, db, &member)
	svc1MustCreate(t, db, &models.ProductMember{ProductID: product.ID, UserID: member.ID, Role: "member"})

	svc := NewApiTokenService()

	if _, err := svc.CreateMetricToken(member.ID+100, metric.ID, "n", models.ApiTokenPermissions{}, nil); err == nil || !strings.Contains(err.Error(), "permission") {
		t.Fatalf("expected permission error, got %v", err)
	}

	token, err := svc.CreateMetricToken(owner.ID, metric.ID, "metric token", models.ApiTokenPermissions{CanRead: true}, nil)
	if err != nil {
		t.Fatalf("owner CreateMetricToken: %v", err)
	}
	if token.Type != models.ApiTokenTypeMetric || token.MetricID == nil || *token.MetricID != metric.ID {
		t.Errorf("unexpected metric token: %+v", token)
	}

	if _, err := svc.CreateMetricToken(member.ID, metric.ID, "member metric token", models.ApiTokenPermissions{}, nil); err != nil {
		t.Fatalf("member CreateMetricToken: %v", err)
	}
}

func TestApiTokenService_CreateMetricToken_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewApiTokenService()
	if _, err := svc.CreateMetricToken(1, 1, "n", models.ApiTokenPermissions{}, nil); err == nil {
		t.Fatal("expected permission error from closed database")
	}
}

func TestApiTokenService_GetUserTokens(t *testing.T) {
	db := newServices1DB(t)

	user := models.User{Username: "u", Email: "u@x.com"}
	svc1MustCreateUser(t, db, &user)

	owned := models.Product{Name: "owned", OwnerID: user.ID}
	svc1MustCreate(t, db, &owned)
	metric := models.Metric{ProductID: owned.ID, Name: "m", Type: "custom"}
	svc1MustCreate(t, db, &metric)

	svc := NewApiTokenService()
	_, _ = svc.CreateUserToken(user.ID, "user token", models.ApiTokenPermissions{}, nil)
	productID := owned.ID
	_, _ = svc.CreateProductToken(user.ID, productID, "product token", models.ApiTokenPermissions{}, nil)
	metricID := metric.ID
	_, _ = svc.CreateMetricToken(user.ID, metricID, "metric token", models.ApiTokenPermissions{}, nil)

	// 其他用户的 token 不应返回
	_, _ = svc.CreateUserToken(user.ID+1, "other", models.ApiTokenPermissions{}, nil)

	tokens, err := svc.GetUserTokens(user.ID)
	if err != nil {
		t.Fatalf("GetUserTokens: %v", err)
	}
	if len(tokens) != 3 {
		t.Fatalf("expected 3 tokens, got %d", len(tokens))
	}
	for _, tok := range tokens {
		if tok.UserID != user.ID {
			t.Errorf("got token belonging to user %d", tok.UserID)
		}
	}
}

func TestApiTokenService_GetUserTokens_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewApiTokenService()
	if _, err := svc.GetUserTokens(1); err == nil {
		t.Fatal("expected error with closed database")
	}
}

func TestApiTokenService_GetTokenByValue(t *testing.T) {
	db := newServices1DB(t)

	user := models.User{Username: "u", Email: "u@x.com"}
	svc1MustCreateUser(t, db, &user)

	svc := NewApiTokenService()
	token, err := svc.CreateUserToken(user.ID, "t", models.ApiTokenPermissions{}, nil)
	if err != nil {
		t.Fatalf("create token: %v", err)
	}

	got, err := svc.GetTokenByValue(token.Token)
	if err != nil {
		t.Fatalf("GetTokenByValue: %v", err)
	}
	if got.ID != token.ID || got.LastUsedAt == nil {
		t.Errorf("expected token with last_used_at set, got %+v", got)
	}
	var persisted models.ApiToken
	if err := db.First(&persisted, token.ID).Error; err != nil {
		t.Fatalf("reload token: %v", err)
	}
	if persisted.LastUsedAt == nil {
		t.Error("expected last_used_at persisted")
	}

	// 不存在的 token
	if _, err := svc.GetTokenByValue("no-such-token"); err == nil {
		t.Fatal("expected error for unknown token")
	}

	// 停用后不可查询
	if err := svc.DeactivateToken(token.ID, user.ID); err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	if _, err := svc.GetTokenByValue(token.Token); err == nil {
		t.Fatal("expected error for inactive token")
	}
}

func TestApiTokenService_GetTokenByValue_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewApiTokenService()
	if _, err := svc.GetTokenByValue("x"); err == nil {
		t.Fatal("expected error with closed database")
	}
}

func TestApiTokenService_RenewToken(t *testing.T) {
	db := newServices1DB(t)
	user := models.User{Username: "u", Email: "u@x.com"}
	svc1MustCreateUser(t, db, &user)

	svc := NewApiTokenService()
	token, err := svc.CreateUserToken(user.ID, "t", models.ApiTokenPermissions{}, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// 先使用一次设置 last_used_at
	if _, err := svc.GetTokenByValue(token.Token); err != nil {
		t.Fatalf("use token: %v", err)
	}

	renewed, err := svc.RenewToken(token.ID, user.ID)
	if err != nil {
		t.Fatalf("RenewToken: %v", err)
	}
	if renewed.Token == token.Token {
		t.Error("expected token value to change")
	}
	if renewed.LastUsedAt != nil {
		t.Error("expected last used at reset")
	}

	// 换新值后旧值不可用
	if _, err := svc.GetTokenByValue(token.Token); err == nil {
		t.Fatal("old token value should no longer resolve")
	}
	if _, err := svc.GetTokenByValue(renewed.Token); err != nil {
		t.Fatalf("new token value should resolve: %v", err)
	}

	// 不属于该用户
	if _, err := svc.RenewToken(token.ID, user.ID+1); err == nil {
		t.Fatal("expected error renewing other user's token")
	}
}

func TestApiTokenService_RenewToken_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewApiTokenService()
	if _, err := svc.RenewToken(1, 1); err == nil {
		t.Fatal("expected error with closed database")
	}
}

func TestApiTokenService_DeactivateAndDeleteToken(t *testing.T) {
	db := newServices1DB(t)
	user := models.User{Username: "u", Email: "u@x.com"}
	svc1MustCreateUser(t, db, &user)
	other := models.User{Username: "o", Email: "o@x.com"}
	svc1MustCreateUser(t, db, &other)

	svc := NewApiTokenService()

	token, err := svc.CreateUserToken(user.ID, "t", models.ApiTokenPermissions{}, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := svc.DeactivateToken(token.ID, user.ID); err != nil {
		t.Fatalf("DeactivateToken: %v", err)
	}
	var persisted models.ApiToken
	if err := db.First(&persisted, token.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if persisted.IsActive {
		t.Error("expected token inactive")
	}

	// 无权限的停用不报错（影响 0 行）
	if err := svc.DeactivateToken(token.ID, other.ID); err != nil {
		t.Errorf("DeactivateToken other user: %v", err)
	}

	// 无权限的删除影响 0 行且不报错
	if err := svc.DeleteToken(token.ID, other.ID); err != nil {
		t.Errorf("DeleteToken other user: %v", err)
	}
	if err := svc.DeleteToken(token.ID, user.ID); err != nil {
		t.Fatalf("DeleteToken: %v", err)
	}
	var count int64
	db.Model(&models.ApiToken{}).Where("id = ?", token.ID).Count(&count)
	if count != 0 {
		t.Error("expected token deleted")
	}
}

func TestApiTokenService_DeactivateDelete_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewApiTokenService()
	if err := svc.DeactivateToken(1, 1); err == nil {
		t.Fatal("expected deactivate error with closed database")
	}
	if err := svc.DeleteToken(1, 1); err == nil {
		t.Fatal("expected delete error with closed database")
	}
}

func TestApiTokenService_LogTokenUsage(t *testing.T) {
	db := newServices1DB(t)
	svc := NewApiTokenService()
	if err := svc.LogTokenUsage(3, "127.0.0.1", "ua", "/x", "GET", 200); err != nil {
		t.Fatalf("LogTokenUsage: %v", err)
	}
	var log models.ApiTokenUsageLog
	if err := db.First(&log).Error; err != nil {
		t.Fatalf("load log: %v", err)
	}
	if log.TokenID != 3 || log.IPAddress != "127.0.0.1" || log.Status != 200 {
		t.Errorf("unexpected log: %+v", log)
	}
}

func TestApiTokenService_LogTokenUsage_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewApiTokenService()
	if err := svc.LogTokenUsage(1, "", "", "", "", 0); err == nil {
		t.Fatal("expected error with closed database")
	}
}

func TestGenerateSecureToken(t *testing.T) {
	tok, err := generateSecureToken()
	if err != nil {
		t.Fatalf("generateSecureToken: %v", err)
	}
	if len(tok) != 64 {
		t.Errorf("expected 64 hex chars, got %d", len(tok))
	}
	if strings.ContainsAny(tok, "ghijklmnopqrstuvwxyz") {
		t.Errorf("expected lowercase hex only, got %s", tok)
	}

	second, err := generateSecureToken()
	if err != nil {
		t.Fatalf("generateSecureToken: %v", err)
	}
	if tok == second {
		t.Error("expected two generated tokens to differ")
	}
}
