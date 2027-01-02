package services

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"path/filepath"
)

func TestGenerateWebhookSecret_IsRandomHex(t *testing.T) {
	a, err := GenerateWebhookSecret()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	b, err := GenerateWebhookSecret()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if a == b {
		t.Fatal("two generated secrets are identical")
	}
	if len(a) != 64 {
		t.Fatalf("len = %d, want 64 hex chars", len(a))
	}
	for _, ch := range a {
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f')) {
			t.Fatalf("non-hex char %q in %s", ch, a)
		}
	}
}

func TestVerifyGitHubWebhookSignature(t *testing.T) {
	secret := "s3cr3t-for-tests"
	body := []byte(`{"action":"created","repository":{"stargazers_count":42}}`)

	if !VerifyGitHubWebhookSignature(secret, body, sigForTest(secret, body)) {
		t.Fatal("valid signature rejected")
	}
	// 与 GitHub 一致：签名算在原始字节上，body 改一个字节就该失败。
	if VerifyGitHubWebhookSignature(secret, []byte(`{"action":"created"}`), sigForTest(secret, body)) {
		t.Fatal("signature for a different body accepted")
	}
	if VerifyGitHubWebhookSignature("wrong-secret", body, sigForTest(secret, body)) {
		t.Fatal("signature from a different secret accepted")
	}
	for _, header := range []string{"", "sha256=", "sha1=deadbeef", "deadbeef", "sha256=zzzz"} {
		if VerifyGitHubWebhookSignature(secret, body, header) {
			t.Fatalf("header %q accepted", header)
		}
	}
	if VerifyGitHubWebhookSignature("", body, sigForTest(secret, body)) {
		t.Fatal("empty secret must never verify")
	}
}

func TestProductWebhookSecret_SetStateClear(t *testing.T) {
	db := setupWebhookSecretTestDB(t)
	owner := &models.User{Username: "wh-secret-owner", Email: "wh-secret-owner@example.com", ApiToken: "api-wh-secret-owner"}
	if err := db.Create(owner).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	product := &models.Product{Name: "p", OwnerID: owner.ID, WebhookToken: "wh-secret-1"}
	if err := db.Create(product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}

	svc := NewProductService()

	// 显式给值：保存后状态为已设置，且时间戳非空。
	got, err := svc.SetProductWebhookSecret(product.ID, "手动指定的-secret")
	if err != nil {
		t.Fatalf("set: %v", err)
	}
	if got != "手动指定的-secret" {
		t.Fatalf("returned %q, want the provided value", got)
	}
	set, updatedAt, err := svc.ProductWebhookSecretState(product.ID)
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if !set {
		t.Fatal("secret_set = false after Set")
	}
	if updatedAt == nil {
		t.Fatal("updated_at is nil after Set")
	}

	// 空值 = 服务端生成，且返回的就是落库的那个。
	generated, err := svc.SetProductWebhookSecret(product.ID, "")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	var stored models.Product
	if err := db.First(&stored, product.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if stored.WebhookSecret != generated {
		t.Fatal("generated secret was not persisted")
	}

	// 太短拒绝。
	if _, err := svc.SetProductWebhookSecret(product.ID, "1234"); err != ErrWebhookSecretTooShort {
		t.Fatalf("short secret err = %v, want ErrWebhookSecretTooShort", err)
	}

	// 清除后回到未设置。
	if err := svc.ClearProductWebhookSecret(product.ID); err != nil {
		t.Fatalf("clear: %v", err)
	}
	set, updatedAt, err = svc.ProductWebhookSecretState(product.ID)
	if err != nil {
		t.Fatalf("state after clear: %v", err)
	}
	if set || updatedAt != nil {
		t.Fatalf("after clear: set = %v, updated_at = %v", set, updatedAt)
	}
}

// setupWebhookSecretTestDB 为本文件单独建一个 sqlite 库，避免与其它 services 测试
// 共用 helper 时的既有约束（例如产品唯一 webhook_token 的处理方式）耦合。
func setupWebhookSecretTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "wh-secret.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("connect sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.User{}, &models.Product{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	prev := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = prev })
	return db
}

// sigForTest 按 GitHub 的 X-Hub-Signature-256 格式生成签名头。
func sigForTest(secret string, body []byte) string {
	return "sha256=" + hexHmacSHA256(secret, body)
}

func hexHmacSHA256(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}
