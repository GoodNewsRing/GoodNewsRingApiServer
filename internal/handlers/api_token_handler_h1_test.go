package handlers

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

func h1CreateAPIToken(t *testing.T, db *gorm.DB, token *models.ApiToken) models.ApiToken {
	t.Helper()
	if err := db.Create(token).Error; err != nil {
		t.Fatalf("create api token: %v", err)
	}
	return *token
}

func h1UserToken(user models.User, name string) *models.ApiToken {
	return &models.ApiToken{
		Token:       "usertoken-" + strconv.FormatUint(uint64(user.ID), 10) + "-" + name,
		Type:        models.ApiTokenTypeUser,
		Name:        name,
		UserID:      user.ID,
		Permissions: `{"can_read":true}`,
		IsActive:    true,
	}
}

func h1ProductToken(user models.User, productID uint, name string) *models.ApiToken {
	return &models.ApiToken{
		Token:       "producttoken-" + name,
		Type:        models.ApiTokenTypeProduct,
		Name:        name,
		UserID:      user.ID,
		ProductID:   &productID,
		Permissions: `{"can_read":true}`,
		IsActive:    true,
	}
}

func h1MetricToken(user models.User, metricID uint, name string) *models.ApiToken {
	return &models.ApiToken{
		Token:       "metrictoken-" + name,
		Type:        models.ApiTokenTypeMetric,
		Name:        name,
		UserID:      user.ID,
		MetricID:    &metricID,
		Permissions: `{"can_report":true}`,
		IsActive:    true,
	}
}

// ---------- CreateUserToken ----------

func TestH1CreateUserToken(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "tokenuser", "tokenuser@example.com")

	handler := NewApiTokenHandler()
	c, w := h1NewJSONContext("POST", "/api/api-tokens/user", `{"name":"ci","permissions":{"can_read":true}}`)
	h1SetUser(c, user)
	handler.CreateUserToken(c)

	h1ExpectStatus(t, w, http.StatusCreated)
	body := h1Decode(t, w)
	tokenObj, _ := body["token"].(map[string]interface{})
	if tokenObj["type"] != string(models.ApiTokenTypeUser) {
		t.Fatalf("unexpected type: %v", tokenObj)
	}
	if tokenObj["name"] != "ci" {
		t.Fatalf("unexpected name: %v", tokenObj)
	}
}

func TestH1CreateUserTokenWithExpiry(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "expiryuser", "expiry@example.com")
	expiry := "2030-01-01T00:00:00Z"

	handler := NewApiTokenHandler()
	c, w := h1NewJSONContext("POST", "/api/api-tokens/user",
		`{"name":"timed","expires_at":"`+expiry+`"}`)
	h1SetUser(c, user)
	handler.CreateUserToken(c)
	h1ExpectStatus(t, w, http.StatusCreated)
}

func TestH1CreateUserTokenUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewApiTokenHandler()
	c, w := h1NewJSONContext("POST", "/api/api-tokens/user", `{"name":"ci"}`)
	handler.CreateUserToken(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1CreateUserTokenMissingName(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewApiTokenHandler()
	c, w := h1NewJSONContext("POST", "/api/api-tokens/user", `{}`)
	c.Set("user_id", uint(1))
	handler.CreateUserToken(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1CreateUserTokenBadJSON(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewApiTokenHandler()
	c, w := h1NewJSONContext("POST", "/api/api-tokens/user", `{`)
	c.Set("user_id", uint(1))
	handler.CreateUserToken(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1CreateUserTokenDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	h1DropTable(t, db, "api_tokens")
	handler := NewApiTokenHandler()
	c, w := h1NewJSONContext("POST", "/api/api-tokens/user", `{"name":"ci"}`)
	c.Set("user_id", uint(1))
	handler.CreateUserToken(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- CreateProductToken ----------

func TestH1CreateProductTokenOwner(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "ptowner", "ptowner@example.com")
	product := h1CreateProduct(t, db, owner, "ptprod")

	handler := NewApiTokenHandler()
	c, w := h1NewJSONContext("POST", "/api/api-tokens/product/1", `{"name":"prod-token"}`)
	h1SetParams(c, "product_id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.CreateProductToken(c)

	h1ExpectStatus(t, w, http.StatusCreated)
	body := h1Decode(t, w)
	tokenObj, _ := body["token"].(map[string]interface{})
	if tokenObj["type"] != string(models.ApiTokenTypeProduct) {
		t.Fatalf("unexpected type: %v", tokenObj)
	}
}

func TestH1CreateProductTokenMember(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "ptowner2", "ptowner2@example.com")
	member := h1CreateUser(t, db, "ptmember", "ptmember@example.com")
	product := h1CreateProduct(t, db, owner, "ptprod2")
	h1AddMember(t, db, product.ID, member.ID)

	handler := NewApiTokenHandler()
	c, w := h1NewJSONContext("POST", "/api/api-tokens/product/1", `{"name":"member-token"}`)
	h1SetParams(c, "product_id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, member)
	handler.CreateProductToken(c)
	h1ExpectStatus(t, w, http.StatusCreated)
}

func TestH1CreateProductTokenForbidden(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "ptowner3", "ptowner3@example.com")
	stranger := h1CreateUser(t, db, "ptstranger", "ptstranger@example.com")
	product := h1CreateProduct(t, db, owner, "ptprod3")

	handler := NewApiTokenHandler()
	c, w := h1NewJSONContext("POST", "/api/api-tokens/product/1", `{"name":"x"}`)
	h1SetParams(c, "product_id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, stranger)
	handler.CreateProductToken(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
	if body := h1Decode(t, w); body["error"] != "user does not have permission to create token for this product" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1CreateProductTokenUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewApiTokenHandler()
	c, w := h1NewJSONContext("POST", "/api/api-tokens/product/1", `{"name":"x"}`)
	h1SetParams(c, "product_id", "1")
	handler.CreateProductToken(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1CreateProductTokenBadID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewApiTokenHandler()
	c, w := h1NewJSONContext("POST", "/api/api-tokens/product/x", `{"name":"x"}`)
	h1SetParams(c, "product_id", "x")
	c.Set("user_id", uint(1))
	handler.CreateProductToken(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1CreateProductTokenBadJSON(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewApiTokenHandler()
	c, w := h1NewJSONContext("POST", "/api/api-tokens/product/1", `{`)
	h1SetParams(c, "product_id", "1")
	c.Set("user_id", uint(1))
	handler.CreateProductToken(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

// ---------- CreateMetricToken ----------

func TestH1CreateMetricTokenOwner(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "mtowner", "mtowner@example.com")
	product := h1CreateProduct(t, db, owner, "mtprod")
	metric := models.Metric{ProductID: product.ID, Name: "m1", Type: "custom"}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}

	handler := NewApiTokenHandler()
	c, w := h1NewJSONContext("POST", "/api/api-tokens/metric/1", `{"name":"metric-token"}`)
	h1SetParams(c, "metric_id", strconv.FormatUint(uint64(metric.ID), 10))
	h1SetUser(c, owner)
	handler.CreateMetricToken(c)

	h1ExpectStatus(t, w, http.StatusCreated)
	body := h1Decode(t, w)
	tokenObj, _ := body["token"].(map[string]interface{})
	if tokenObj["type"] != string(models.ApiTokenTypeMetric) {
		t.Fatalf("unexpected type: %v", tokenObj)
	}
}

func TestH1CreateMetricTokenForbidden(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "mtowner2", "mtowner2@example.com")
	stranger := h1CreateUser(t, db, "mtstranger", "mtstranger@example.com")
	product := h1CreateProduct(t, db, owner, "mtprod2")
	metric := models.Metric{ProductID: product.ID, Name: "m2", Type: "custom"}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}

	handler := NewApiTokenHandler()
	c, w := h1NewJSONContext("POST", "/api/api-tokens/metric/1", `{"name":"x"}`)
	h1SetParams(c, "metric_id", strconv.FormatUint(uint64(metric.ID), 10))
	h1SetUser(c, stranger)
	handler.CreateMetricToken(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH1CreateMetricTokenBadID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewApiTokenHandler()
	c, w := h1NewJSONContext("POST", "/api/api-tokens/metric/x", `{"name":"x"}`)
	h1SetParams(c, "metric_id", "x")
	c.Set("user_id", uint(1))
	handler.CreateMetricToken(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1CreateMetricTokenUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewApiTokenHandler()
	c, w := h1NewJSONContext("POST", "/api/api-tokens/metric/1", `{"name":"x"}`)
	h1SetParams(c, "metric_id", "1")
	handler.CreateMetricToken(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

// ---------- GetUserTokens ----------

func TestH1GetUserTokensSuccess(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "gutt", "gutt@example.com")
	tok := h1CreateAPIToken(t, db, h1UserToken(user, "longvalue"))
	// 保证 token 字符串足够长，触发截断分支
	if err := db.Model(&models.ApiToken{}).Where("id = ?", tok.ID).
		Update("token", strings.Repeat("a", 32)).Error; err != nil {
		t.Fatalf("update token: %v", err)
	}

	handler := NewApiTokenHandler()
	c, w := h1NewContext("GET", "/api/api-tokens", nil)
	h1SetUser(c, user)
	handler.GetUserTokens(c)

	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	tokens, _ := body["tokens"].([]interface{})
	if len(tokens) != 1 {
		t.Fatalf("expected 1 token, got %d", len(tokens))
	}
	tokMap, _ := tokens[0].(map[string]interface{})
	if !strings.HasSuffix(tokMap["token"].(string), "...") {
		t.Fatalf("expected truncated token, got %q", tokMap["token"])
	}
}

func TestH1GetUserTokensShortToken(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "gutshort", "gutshort@example.com")
	tok := h1CreateAPIToken(t, db, h1UserToken(user, "short"))
	if err := db.Model(&models.ApiToken{}).Where("id = ?", tok.ID).Update("token", "abc").Error; err != nil {
		t.Fatalf("update token: %v", err)
	}

	handler := NewApiTokenHandler()
	c, w := h1NewContext("GET", "/api/api-tokens", nil)
	h1SetUser(c, user)
	handler.GetUserTokens(c)
	h1ExpectStatus(t, w, http.StatusOK)

	body := h1Decode(t, w)
	tokens, _ := body["tokens"].([]interface{})
	tokMap, _ := tokens[0].(map[string]interface{})
	if tokMap["token"] != "abc" {
		t.Fatalf("expected raw short token, got %q", tokMap["token"])
	}
}

func TestH1GetUserTokensUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewApiTokenHandler()
	c, w := h1NewContext("GET", "/api/api-tokens", nil)
	handler.GetUserTokens(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1GetUserTokensDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	h1DropTable(t, db, "api_tokens")
	handler := NewApiTokenHandler()
	c, w := h1NewContext("GET", "/api/api-tokens", nil)
	c.Set("user_id", uint(1))
	handler.GetUserTokens(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- RenewToken ----------

func TestH1RenewTokenSuccess(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "renewtok", "renewtok@example.com")
	product := h1CreateProduct(t, db, user, "renewprod")
	tok := h1CreateAPIToken(t, db, h1ProductToken(user, product.ID, "p1"))
	if err := db.Model(&models.ApiToken{}).Where("id = ?", tok.ID).
		Update("last_used_at", time.Now()).Error; err != nil {
		t.Fatalf("update last used: %v", err)
	}

	handler := NewApiTokenHandler()
	c, w := h1NewContext("POST", "/api/api-tokens/x/renew", nil)
	h1SetParams(c, "token_id", strconv.FormatUint(uint64(tok.ID), 10))
	h1SetUser(c, user)
	handler.RenewToken(c)

	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	tokenObj, _ := body["token"].(map[string]interface{})
	if tokenObj["id"].(float64) != float64(tok.ID) {
		t.Fatalf("unexpected token: %v", tokenObj)
	}

	var updated models.ApiToken
	if err := db.First(&updated, tok.ID).Error; err != nil {
		t.Fatalf("query token: %v", err)
	}
	if updated.LastUsedAt != nil {
		t.Fatalf("expected last_used_at reset")
	}
}

func TestH1RenewTokenNotOwned(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "renowner", "renowner@example.com")
	other := h1CreateUser(t, db, "renother", "renother@example.com")
	tok := h1CreateAPIToken(t, db, h1UserToken(owner, "o1"))

	handler := NewApiTokenHandler()
	c, w := h1NewContext("POST", "/api/api-tokens/x/renew", nil)
	h1SetParams(c, "token_id", strconv.FormatUint(uint64(tok.ID), 10))
	h1SetUser(c, other)
	handler.RenewToken(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH1RenewTokenBadID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewApiTokenHandler()
	c, w := h1NewContext("POST", "/api/api-tokens/x/renew", nil)
	h1SetParams(c, "token_id", "x")
	c.Set("user_id", uint(1))
	handler.RenewToken(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1RenewTokenUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewApiTokenHandler()
	c, w := h1NewContext("POST", "/api/api-tokens/x/renew", nil)
	h1SetParams(c, "token_id", "1")
	handler.RenewToken(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

// ---------- DeactivateToken ----------

func TestH1DeactivateTokenSuccess(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "deact", "deact@example.com")
	tok := h1CreateAPIToken(t, db, h1UserToken(user, "d1"))

	handler := NewApiTokenHandler()
	c, w := h1NewContext("POST", "/api/api-tokens/x/deactivate", nil)
	h1SetParams(c, "token_id", strconv.FormatUint(uint64(tok.ID), 10))
	h1SetUser(c, user)
	handler.DeactivateToken(c)

	h1ExpectStatus(t, w, http.StatusOK)
	var updated models.ApiToken
	if err := db.First(&updated, tok.ID).Error; err != nil {
		t.Fatalf("query: %v", err)
	}
	if updated.IsActive {
		t.Fatalf("expected token deactivated")
	}
}

func TestH1DeactivateTokenBadID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewApiTokenHandler()
	c, w := h1NewContext("POST", "/api/api-tokens/x/deactivate", nil)
	h1SetParams(c, "token_id", "x")
	c.Set("user_id", uint(1))
	handler.DeactivateToken(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1DeactivateTokenUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewApiTokenHandler()
	c, w := h1NewContext("POST", "/api/api-tokens/x/deactivate", nil)
	h1SetParams(c, "token_id", "1")
	handler.DeactivateToken(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1DeactivateTokenDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	h1DropTable(t, db, "api_tokens")
	handler := NewApiTokenHandler()
	c, w := h1NewContext("POST", "/api/api-tokens/x/deactivate", nil)
	h1SetParams(c, "token_id", "1")
	c.Set("user_id", uint(1))
	handler.DeactivateToken(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- DeleteToken ----------

func TestH1DeleteTokenSuccess(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "deltok", "deltok@example.com")
	tok := h1CreateAPIToken(t, db, h1UserToken(user, "del1"))

	handler := NewApiTokenHandler()
	c, w := h1NewContext("DELETE", "/api/api-tokens/x", nil)
	h1SetParams(c, "token_id", strconv.FormatUint(uint64(tok.ID), 10))
	h1SetUser(c, user)
	handler.DeleteToken(c)
	h1ExpectStatus(t, w, http.StatusOK)

	var count int64
	if err := db.Model(&models.ApiToken{}).Where("id = ?", tok.ID).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected token deleted, still count=%d", count)
	}
}

func TestH1DeleteTokenBadID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewApiTokenHandler()
	c, w := h1NewContext("DELETE", "/api/api-tokens/x", nil)
	h1SetParams(c, "token_id", "x")
	c.Set("user_id", uint(1))
	handler.DeleteToken(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1DeleteTokenUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewApiTokenHandler()
	c, w := h1NewContext("DELETE", "/api/api-tokens/x", nil)
	h1SetParams(c, "token_id", "1")
	handler.DeleteToken(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1DeleteTokenDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	h1DropTable(t, db, "api_tokens")
	handler := NewApiTokenHandler()
	c, w := h1NewContext("DELETE", "/api/api-tokens/x", nil)
	h1SetParams(c, "token_id", "1")
	c.Set("user_id", uint(1))
	handler.DeleteToken(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH1CreateMetricTokenBadJSON(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewApiTokenHandler()
	c, w := h1NewJSONContext("POST", "/api/api-tokens/metric/1", `{`)
	h1SetParams(c, "metric_id", "1")
	c.Set("user_id", uint(1))
	handler.CreateMetricToken(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1CreateMetricTokenMember(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "mtmowner", "mtmowner@example.com")
	member := h1CreateUser(t, db, "mtmmember", "mtmmember@example.com")
	product := h1CreateProduct(t, db, owner, "mtmprod")
	h1AddMember(t, db, product.ID, member.ID)
	metric := models.Metric{ProductID: product.ID, Name: "m3", Type: "custom"}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}

	handler := NewApiTokenHandler()
	c, w := h1NewJSONContext("POST", "/api/api-tokens/metric/1", `{"name":"member-metric"}`)
	h1SetParams(c, "metric_id", strconv.FormatUint(uint64(metric.ID), 10))
	h1SetUser(c, member)
	handler.CreateMetricToken(c)
	h1ExpectStatus(t, w, http.StatusCreated)
}
