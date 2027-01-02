package handlers

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// 以下用例覆盖 T4 的验收面：配了 secret 的产品必须验签名（缺/错 401 且零写入），
// 没配的产品保持老行为，且写入接口与读接口都不回显明文 secret。

func whSecretTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	return setupTestDBForH2(t)
}

func whSecretSignature(secret string, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func whSecretStarBody(stars int) string {
	return `{"action":"created","repository":{"stargazers_count":` + jsonNumber(stars) + `}}`
}

func jsonNumber(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// TestGitHubWebhook_SignatureRequiredWhenSecretConfigured 断言配了 secret 后，
// 缺签名与错签名都是 401，且一条 MetricReport / ScreenEvent 都不落。
func TestGitHubWebhook_SignatureRequiredWhenSecretConfigured(t *testing.T) {
	db := whSecretTestDB(t)
	owner := h2CreateUser(t, db, "wh-sig-owner", "wh-sig@example.com")
	product := h2CreateProduct(t, db, owner, "wh-sig-prod")
	if err := db.Model(&models.Product{}).Where("id = ?", product.ID).
		Update("webhook_secret", "top-secret-wh").Error; err != nil {
		t.Fatalf("set secret: %v", err)
	}
	h2CreateMetric(t, db, product.ID, "stars", "github_star", "")

	h := NewGitHubWebhookHandler()

	cases := []struct {
		name   string
		header string
	}{
		{"missing signature", ""},
		{"wrong signature", whSecretSignature("other-secret", whSecretStarBody(7))},
		{"malformed header", "sha256=zzz"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, w := h2NewBodyContext("POST", "/api/webhooks/github/"+product.WebhookToken,
				newReadCloser(whSecretStarBody(7)))
			h2SetParams(c, "token", product.WebhookToken)
			c.Request.Header.Set("X-GitHub-Event", "star")
			if tc.header != "" {
				c.Request.Header.Set("X-Hub-Signature-256", tc.header)
			}
			h.HandleWebhook(c)
			h2ExpectStatus(t, w, http.StatusUnauthorized)

			var reports, events int64
			db.Model(&models.MetricReport{}).Where("product_id = ?", product.ID).Count(&reports)
			db.Model(&models.ScreenEvent{}).Where("product_id = ?", product.ID).Count(&events)
			if reports != 0 || events != 0 {
				t.Fatalf("forged webhook wrote data: reports=%d events=%d", reports, events)
			}
		})
	}
}

// TestGitHubWebhook_ValidSignatureRecords 断言签名正确时照常落报告，且响应里
// signature_verified=true、secret_set=true、warning 为空。
func TestGitHubWebhook_ValidSignatureRecords(t *testing.T) {
	db := whSecretTestDB(t)
	owner := h2CreateUser(t, db, "wh-sig-ok", "wh-sig-ok@example.com")
	product := h2CreateProduct(t, db, owner, "wh-sig-ok-prod")
	if err := db.Model(&models.Product{}).Where("id = ?", product.ID).
		Update("webhook_secret", "top-secret-wh").Error; err != nil {
		t.Fatalf("set secret: %v", err)
	}
	h2CreateMetric(t, db, product.ID, "stars", "github_star", "")

	body := whSecretStarBody(11)
	c, w := h2NewBodyContext("POST", "/api/webhooks/github/"+product.WebhookToken, newReadCloser(body))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "star")
	// 签名必须基于**原始 body**：这里直接把同一串字节喂给 HMAC，模拟 GitHub 的行为。
	c.Request.Header.Set("X-Hub-Signature-256", whSecretSignature("top-secret-wh", body))

	h := NewGitHubWebhookHandler()
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusOK)

	var report models.MetricReport
	if err := db.Where("product_id = ?", product.ID).First(&report).Error; err != nil {
		t.Fatalf("expected a metric report, got error: %v", err)
	}
	if report.Value != 11 {
		t.Fatalf("report value = %v, want 11", report.Value)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp["signature_verified"] != true || resp["secret_set"] != true {
		t.Fatalf("response flags = %v", resp)
	}
	if warning, _ := resp["warning"].(string); warning != "" {
		t.Fatalf("warning should be empty when secret is set, got %q", warning)
	}
}

// TestGitHubWebhook_NoSecretKeepsLegacyPathAndWarns 断言未配置 secret 的老产品
// 依旧能直发（向后兼容），但响应明确提示「建议配置 secret」。
func TestGitHubWebhook_NoSecretKeepsLegacyPathAndWarns(t *testing.T) {
	db := whSecretTestDB(t)
	owner := h2CreateUser(t, db, "wh-nosec-owner", "wh-nosec@example.com")
	product := h2CreateProduct(t, db, owner, "wh-nosec-prod")
	h2CreateMetric(t, db, product.ID, "stars", "github_star", "")

	body := whSecretStarBody(3)
	c, w := h2NewBodyContext("POST", "/api/webhooks/github/"+product.WebhookToken, newReadCloser(body))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "star")

	h := NewGitHubWebhookHandler()
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusOK)

	var report models.MetricReport
	if err := db.Where("product_id = ?", product.ID).First(&report).Error; err != nil {
		t.Fatalf("legacy path should still record a report: %v", err)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp["secret_set"] != false || resp["signature_verified"] != false {
		t.Fatalf("flags = %v, want both false", resp)
	}
	warning, _ := resp["warning"].(string)
	if !strings.Contains(warning, "webhook_secret_not_configured") {
		t.Fatalf("expected a configure-secret warning, got %q", warning)
	}
}

// TestSetAndClearWebhookSecret_NeverEchoesOnRead 覆盖写入接口「明文只出现一次」
// 与读接口「只给布尔」两条约束。
func TestSetAndClearWebhookSecret_NeverEchoesOnRead(t *testing.T) {
	db := whSecretTestDB(t)
	owner := h2CreateUser(t, db, "wh-api-owner", "wh-api@example.com")
	product := h2CreateProduct(t, db, owner, "wh-api-prod")

	h := NewProductHandler()

	// 设置：留空 → 服务端生成，响应里给出一次明文。
	c, w := h2NewJSONContext("PUT", "/api/products/1/webhook-secret", `{}`)
	h2SetParams(c, "id", "1")
	h2SetUser(c, owner)
	h.SetWebhookSecret(c)
	h2ExpectStatus(t, w, http.StatusOK)
	var setResp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &setResp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	secret, _ := setResp["webhook_secret"].(string)
	if len(secret) < 8 {
		t.Fatalf("expected a generated secret in the set response, got %q", secret)
	}

	var stored models.Product
	if err := db.Where("id = ?", product.ID).First(&stored).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if stored.WebhookSecret != secret {
		t.Fatal("set response secret does not match what was persisted")
	}

	// 读：webhook-url 接口只给布尔，绝不带明文。
	c, w = h2NewContext("GET", "/api/products/1/webhook-url")
	h2SetParams(c, "id", "1")
	h2SetUser(c, owner)
	h.GetWebhookURL(c)
	h2ExpectStatus(t, w, http.StatusOK)
	if strings.Contains(w.Body.String(), secret) {
		t.Fatal("webhook-url response leaks the plaintext secret")
	}
	var urlResp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &urlResp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if urlResp["webhook_secret_set"] != true {
		t.Fatalf("webhook_secret_set = %v, want true", urlResp["webhook_secret_set"])
	}

	// 清除：回到未设置。
	c, w = h2NewContext("DELETE", "/api/products/1/webhook-secret")
	h2SetParams(c, "id", "1")
	h2SetUser(c, owner)
	h.ClearWebhookSecret(c)
	h2ExpectStatus(t, w, http.StatusOK)
	if err := db.Where("id = ?", product.ID).First(&stored).Error; err != nil {
		t.Fatalf("reload after clear: %v", err)
	}
	if stored.WebhookSecret != "" {
		t.Fatal("secret not cleared")
	}
}
