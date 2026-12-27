package handlers

// 日报一键开启接口的验收测试：
//  1. 只认 JWT（API token 身份不能开，因为这是「用户自己产品的设置」）；
//  2. 只能开自己有权限的产品（他人产品 403）；
//  3. 开启范围是「该产品所有启用中的渠道」，停用的不碰；返回默认时刻。

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

func h1MigrateDigest(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.AutoMigrate(&models.ScreenEvent{}, &models.ProductNotification{},
		&models.NotificationRecord{}, &models.MetricReport{}, &models.MetricAlert{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
}

// 没有 JWT 会话 → 401。
func TestH1EnableDigestRequiresJWT(t *testing.T) {
	db := setupTestDBForH1(t)
	h1MigrateDigest(t, db)
	user := h1CreateUser(t, db, "digest-jwt", "digest-jwt@example.com")
	h1CreateProduct(t, db, user, "jwt产品")

	c, w := h1NewContext("POST", "/api/products/1/digest/enable", nil)
	c.Set("user_id", user.ID) // 只有 user_id，没有 auth_type=jwt
	h1SetParams(c, "id", "1")

	NewDigestHandler().EnableDigest(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

// 他人产品 → 403（归属校验复用通知列表，不能借一键开启去改别人的渠道）。
func TestH1EnableDigestForeignProductForbidden(t *testing.T) {
	db := setupTestDBForH1(t)
	h1MigrateDigest(t, db)
	owner := h1CreateUser(t, db, "digest-owner", "digest-owner@example.com")
	stranger := h1CreateUser(t, db, "digest-stranger", "digest-stranger@example.com")
	product := h1CreateProduct(t, db, owner, "owner产品")
	ch := models.ProductNotification{
		ProductID: product.ID, Name: "运营群", Type: models.NotificationTypeWebHook,
		Enabled: true, Config: "{}",
	}
	if err := db.Create(&ch).Error; err != nil {
		t.Fatalf("create channel: %v", err)
	}

	c, w := h1NewContext("POST", "/api/products/1/digest/enable", nil)
	h1SetUser(c, stranger)
	h1SetParams(c, "id", h1Itoa(product.ID))
	NewDigestHandler().EnableDigest(c)
	h1ExpectStatus(t, w, http.StatusForbidden)

	// 失败时不能有任何副作用：渠道仍是关着的。
	var refreshed models.ProductNotification
	db.First(&refreshed, ch.ID)
	if refreshed.DigestEnabled {
		t.Fatalf("403 之后渠道被开启了：%+v", refreshed)
	}
}

// 正常开启：只碰启用中的渠道，停用的不动；返回 09:00。
func TestH1EnableDigestOpensEnabledChannelsOnly(t *testing.T) {
	db := setupTestDBForH1(t)
	h1MigrateDigest(t, db)
	user := h1CreateUser(t, db, "digest-main", "digest-main@example.com")
	product := h1CreateProduct(t, db, user, "主产品")
	on := models.ProductNotification{ProductID: product.ID, Name: "运营群", Type: models.NotificationTypeWebHook, Enabled: true, Config: "{}"}
	if err := db.Create(&on).Error; err != nil {
		t.Fatalf("create on: %v", err)
	}
	// Enabled 带 gorm:"default:true"，Create 时零值 false 会被默认值覆盖成 true，
	// 所以「停用渠道」必须建完再显式 Update 成 false（与 metric_service_test.go 等既有用例一致）。
	off := models.ProductNotification{ProductID: product.ID, Name: "停用群", Type: models.NotificationTypeWebHook, Config: "{}"}
	if err := db.Create(&off).Error; err != nil {
		t.Fatalf("create off: %v", err)
	}
	if err := db.Model(&off).Update("enabled", false).Error; err != nil {
		t.Fatalf("disable off: %v", err)
	}

	c, w := h1NewContext("POST", "/api/products/1/digest/enable", nil)
	h1SetUser(c, user)
	h1SetParams(c, "id", h1Itoa(product.ID))
	NewDigestHandler().EnableDigest(c)
	h1ExpectStatus(t, w, http.StatusOK)

	var body struct {
		Digest struct {
			ProductID  uint   `json:"product_id"`
			Enabled    int    `json:"enabled"`
			AlreadyOn  int    `json:"already_on"`
			DigestTime string `json:"digest_time"`
		} `json:"digest"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", w.Body.String(), err)
	}
	if body.Digest.Enabled != 1 || body.Digest.AlreadyOn != 0 {
		t.Fatalf("启用数不对：%+v（停用渠道不该被开）", body.Digest)
	}
	if body.Digest.DigestTime != "09:00" {
		t.Fatalf("digest_time = %q, want 09:00", body.Digest.DigestTime)
	}

	var refreshed models.ProductNotification
	db.First(&refreshed, off.ID)
	if refreshed.DigestEnabled {
		t.Fatalf("停用渠道被开了日报：%+v", refreshed)
	}
}
