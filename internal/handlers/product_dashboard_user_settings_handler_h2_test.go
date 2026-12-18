package handlers

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// ===== ProductDashboardUserSettingsHandler =====

// ---------- GetUserSettings ----------

func TestH2GetDashboardSettingsUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("GET", "/api/products/1/dashboard/settings")
	h2SetParams(c, "id", "1")
	h.GetUserSettings(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2GetDashboardSettingsBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "gds-user", "gds@example.com")
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("GET", "/api/products/abc/dashboard/settings")
	h2SetParams(c, "id", "abc")
	h2SetUser(c, user)
	h.GetUserSettings(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetDashboardSettingsForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gds-owner", "gdsown@example.com")
	outsider := h2CreateUser(t, db, "gds-out", "gdsout@example.com")
	product := h2CreateProduct(t, db, owner, "gds-prod")
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("GET", "/api/products/1/dashboard/settings")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, outsider)
	h.GetUserSettings(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2GetDashboardSettingsDefaultCreates(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gds-owner2", "gdsown2@example.com")
	product := h2CreateProduct(t, db, owner, "gds-prod2")
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("GET", "/api/products/1/dashboard/settings")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.GetUserSettings(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["theme_id"] != "tech-blue" || body["refresh_interval"] != float64(30) {
		t.Fatalf("unexpected default settings: %v", body)
	}
}

func TestH2GetDashboardSettingsExisting(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gds-owner3", "gdsown3@example.com")
	product := h2CreateProduct(t, db, owner, "gds-prod3")
	settings := models.ProductDashboardUserSettings{
		UserID: owner.ID, ProductID: product.ID,
		VoiceEnabled: true, VoiceType: "zh-CN-YunxiNeural", VoiceSpeed: 1, VoiceVolume: 1,
		ThemeID: "dark", FavoriteThemes: `["dark"]`, AutoRefresh: true, RefreshInterval: 10,
		NotificationEnabled: true, BackgroundOpacity: 0.3,
	}
	if err := db.Create(&settings).Error; err != nil {
		t.Fatalf("create settings: %v", err)
	}
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("GET", "/api/products/1/dashboard/settings")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.GetUserSettings(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["theme_id"] != "dark" {
		t.Fatalf("unexpected settings: %v", body)
	}
}

// ---------- UpdateUserSettings ----------

func TestH2UpdateDashboardSettingsUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewJSONContext("PUT", "/api/products/1/dashboard/settings", `{"theme_id":"x"}`)
	h2SetParams(c, "id", "1")
	h.UpdateUserSettings(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2UpdateDashboardSettingsBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "uds-user", "uds@example.com")
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewJSONContext("PUT", "/api/products/abc/dashboard/settings", `{"theme_id":"x"}`)
	h2SetParams(c, "id", "abc")
	h2SetUser(c, user)
	h.UpdateUserSettings(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UpdateDashboardSettingsForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "uds-owner", "udsown@example.com")
	outsider := h2CreateUser(t, db, "uds-out", "udsout@example.com")
	product := h2CreateProduct(t, db, owner, "uds-prod")
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewJSONContext("PUT", "/api/products/1/dashboard/settings", `{"theme_id":"dark"}`)
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, outsider)
	h.UpdateUserSettings(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2UpdateDashboardSettingsBadJSON(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "uds-owner2", "udsown2@example.com")
	product := h2CreateProduct(t, db, owner, "uds-prod2")
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewJSONContext("PUT", "/api/products/1/dashboard/settings", `{`)
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.UpdateUserSettings(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UpdateDashboardSettingsSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "uds-owner3", "udsown3@example.com")
	product := h2CreateProduct(t, db, owner, "uds-prod3")
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewJSONContext("PUT", "/api/products/1/dashboard/settings",
		`{"theme_id":"dark","favorite_themes":["dark","light"],"refresh_interval":15,"background_opacity":0.5}`)
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.UpdateUserSettings(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["theme_id"] != "dark" || body["refresh_interval"] != float64(15) {
		t.Fatalf("unexpected settings: %v", body)
	}
	favorites, _ := body["favorite_themes"].([]interface{})
	if len(favorites) != 2 {
		t.Fatalf("unexpected favorites: %v", body["favorite_themes"])
	}
}

// ---------- ResetUserSettings ----------

func TestH2ResetDashboardSettingsUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("POST", "/api/products/1/dashboard/settings/reset")
	h2SetParams(c, "id", "1")
	h.ResetUserSettings(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2ResetDashboardSettingsBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "rds-user", "rds@example.com")
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("POST", "/api/products/abc/dashboard/settings/reset")
	h2SetParams(c, "id", "abc")
	h2SetUser(c, user)
	h.ResetUserSettings(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2ResetDashboardSettingsForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "rds-owner", "rdsown@example.com")
	outsider := h2CreateUser(t, db, "rds-out", "rdsout@example.com")
	product := h2CreateProduct(t, db, owner, "rds-prod")
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("POST", "/api/products/1/dashboard/settings/reset")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, outsider)
	h.ResetUserSettings(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2ResetDashboardSettingsSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "rds-owner2", "rdsown2@example.com")
	product := h2CreateProduct(t, db, owner, "rds-prod2")
	// 先改成非默认值，重置后应恢复。
	settings := models.ProductDashboardUserSettings{
		UserID: owner.ID, ProductID: product.ID, ThemeID: "dark", RefreshInterval: 5,
		FavoriteThemes: "[]", BackgroundOpacity: 0.3,
	}
	if err := db.Create(&settings).Error; err != nil {
		t.Fatalf("create settings: %v", err)
	}
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("POST", "/api/products/1/dashboard/settings/reset")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.ResetUserSettings(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["theme_id"] != "tech-blue" || body["refresh_interval"] != float64(30) {
		t.Fatalf("reset did not restore defaults: %v", body)
	}
}

// ---------- UploadBackgroundImage ----------

func TestH2UploadBackgroundUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("POST", "/api/products/1/dashboard/background-image")
	h2SetParams(c, "id", "1")
	h.UploadBackgroundImage(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2UploadBackgroundBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ubi-user", "ubi@example.com")
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("POST", "/api/products/abc/dashboard/background-image")
	h2SetParams(c, "id", "abc")
	h2SetUser(c, user)
	h.UploadBackgroundImage(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UploadBackgroundForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ubi-owner", "ubiown@example.com")
	outsider := h2CreateUser(t, db, "ubi-out", "ubiout@example.com")
	product := h2CreateProduct(t, db, owner, "ubi-prod")
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("POST", "/api/products/1/dashboard/background-image")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, outsider)
	h.UploadBackgroundImage(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2UploadBackgroundNoFile(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ubi-owner2", "ubiown2@example.com")
	product := h2CreateProduct(t, db, owner, "ubi-prod2")
	h2ChdirTemp(t)
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("POST", "/api/products/1/dashboard/background-image")
	c.Request.Header.Set("Content-Type", "multipart/form-data; boundary=xxx")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.UploadBackgroundImage(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UploadBackgroundBadExtension(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ubi-owner3", "ubiown3@example.com")
	product := h2CreateProduct(t, db, owner, "ubi-prod3")
	h2ChdirTemp(t)
	h := NewProductDashboardUserSettingsHandler()

	bodyReader, contentType := h2MultipartFile(t, "image", "evil.txt", []byte("not an image"))
	c, w := h2NewBodyContext("POST", "/api/products/1/dashboard/background-image", bodyReader)
	c.Request.Header.Set("Content-Type", contentType)
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.UploadBackgroundImage(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UploadBackgroundInvalidMime(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ubi-owner4", "ubiown4@example.com")
	product := h2CreateProduct(t, db, owner, "ubi-prod4")
	h2ChdirTemp(t)
	h := NewProductDashboardUserSettingsHandler()

	// .png 扩展名但内容是纯文本，MIME 检测失败。
	bodyReader, contentType := h2MultipartFile(t, "image", "fake.png", []byte("just some text"))
	c, w := h2NewBodyContext("POST", "/api/products/1/dashboard/background-image", bodyReader)
	c.Request.Header.Set("Content-Type", contentType)
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.UploadBackgroundImage(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UploadBackgroundMkdirError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ubi-owner5", "ubiown5@example.com")
	product := h2CreateProduct(t, db, owner, "ubi-prod5")
	dir := h2ChdirTemp(t)
	// uploads 为普通文件 -> MkdirAll("uploads/dashboard-backgrounds") 失败。
	if err := os.WriteFile(filepath.Join(dir, "uploads"), []byte("blocked"), 0o644); err != nil {
		t.Fatalf("block uploads: %v", err)
	}
	h := NewProductDashboardUserSettingsHandler()

	png := h2PNGBytes()
	bodyReader, contentType := h2MultipartFile(t, "image", "ok.png", png)
	c, w := h2NewBodyContext("POST", "/api/products/1/dashboard/background-image", bodyReader)
	c.Request.Header.Set("Content-Type", contentType)
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.UploadBackgroundImage(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2UploadBackgroundSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ubi-owner6", "ubiown6@example.com")
	product := h2CreateProduct(t, db, owner, "ubi-prod6")
	h2ChdirTemp(t)
	h := NewProductDashboardUserSettingsHandler()

	png := h2PNGBytes()
	bodyReader, contentType := h2MultipartFile(t, "image", "ok.png", png)
	c, w := h2NewBodyContext("POST", "/api/products/1/dashboard/background-image", bodyReader)
	c.Request.Header.Set("Content-Type", contentType)
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.UploadBackgroundImage(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	url, _ := body["url"].(string)
	if url == "" {
		t.Fatalf("expected url, got %v", body)
	}
	if body["settings"] == nil {
		t.Fatalf("expected settings, got %v", body)
	}
}

// ---------- DeleteBackgroundImage ----------

func TestH2DeleteBackgroundUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("DELETE", "/api/products/1/dashboard/background-image")
	h2SetParams(c, "id", "1")
	h.DeleteBackgroundImage(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2DeleteBackgroundBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "dbi-user", "dbi@example.com")
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("DELETE", "/api/products/abc/dashboard/background-image")
	h2SetParams(c, "id", "abc")
	h2SetUser(c, user)
	h.DeleteBackgroundImage(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2DeleteBackgroundForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "dbi-owner", "dbio@example.com")
	outsider := h2CreateUser(t, db, "dbi-out", "dbioout@example.com")
	product := h2CreateProduct(t, db, owner, "dbi-prod")
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("DELETE", "/api/products/1/dashboard/background-image")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, outsider)
	h.DeleteBackgroundImage(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2DeleteBackgroundSuccessNoImage(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "dbi-owner2", "dbio2@example.com")
	product := h2CreateProduct(t, db, owner, "dbi-prod2")
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("DELETE", "/api/products/1/dashboard/background-image")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.DeleteBackgroundImage(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["message"] != "背景图片已删除" {
		t.Fatalf("unexpected response: %v", body)
	}
}

func TestH2DeleteBackgroundSuccessWithLocalFile(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "dbi-owner3", "dbio3@example.com")
	product := h2CreateProduct(t, db, owner, "dbi-prod3")
	dir := h2ChdirTemp(t)
	// 在 cwd 下创建一个本地文件，设置中记录其路径（/uploads/...）。
	if err := os.MkdirAll(filepath.Join(dir, "uploads"), 0o755); err != nil {
		t.Fatalf("mkdir uploads: %v", err)
	}
	local := filepath.Join(dir, "uploads", "bg.png")
	if err := os.WriteFile(local, []byte("x"), 0o644); err != nil {
		t.Fatalf("write local file: %v", err)
	}
	settings := models.ProductDashboardUserSettings{
		UserID: owner.ID, ProductID: product.ID,
		BackgroundImageURL: "/uploads/bg.png", BackgroundImageEnabled: true,
		FavoriteThemes: "[]", BackgroundOpacity: 0.3,
	}
	if err := db.Create(&settings).Error; err != nil {
		t.Fatalf("create settings: %v", err)
	}

	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("DELETE", "/api/products/1/dashboard/background-image")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.DeleteBackgroundImage(c)
	h2ExpectStatus(t, w, http.StatusOK)
	if _, err := os.Stat(local); !os.IsNotExist(err) {
		t.Fatalf("expected local file removed, stat err = %v", err)
	}
}

// TestH2UploadBackgroundSettingsUpdateError 覆盖文件保存成功但更新设置失败的分支。
func TestH2UploadBackgroundSettingsUpdateError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ubi-owner7", "ubiown7@example.com")
	product := h2CreateProduct(t, db, owner, "ubi-prod7")
	h2ChdirTemp(t)
	// 让 product_dashboard_user_settings 写入失败（UPDATE/INSERT 触发器）。
	h2AbortTrigger(t, db, "product_dashboard_user_settings", "UPDATE")
	h2AbortTrigger(t, db, "product_dashboard_user_settings", "INSERT")
	h := NewProductDashboardUserSettingsHandler()

	png := h2PNGBytes()
	bodyReader, contentType := h2MultipartFile(t, "image", "ok.png", png)
	c, w := h2NewBodyContext("POST", "/api/products/1/dashboard/background-image", bodyReader)
	c.Request.Header.Set("Content-Type", contentType)
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.UploadBackgroundImage(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// TestH2DeleteBackgroundSettingsUpdateError 覆盖删除时更新设置失败的分支。
func TestH2DeleteBackgroundSettingsUpdateError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "dbi-owner4", "dbio4@example.com")
	product := h2CreateProduct(t, db, owner, "dbi-prod4")
	h2AbortTrigger(t, db, "product_dashboard_user_settings", "UPDATE")
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("DELETE", "/api/products/1/dashboard/background-image")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.DeleteBackgroundImage(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// TestH2GetDashboardSettingsDBError 覆盖读取设置失败的分支。
func TestH2GetDashboardSettingsDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gds-db", "gdsdb@example.com")
	product := h2CreateProduct(t, db, owner, "gds-db-prod")
	h2DropTable(t, db, "product_dashboard_user_settings")
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("GET", "/api/products/1/dashboard/settings")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.GetUserSettings(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// TestH2UpdateDashboardSettingsDBError 覆盖更新设置失败的分支。
func TestH2UpdateDashboardSettingsDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "uds-db", "udsdb@example.com")
	product := h2CreateProduct(t, db, owner, "uds-db-prod")
	h2AbortTrigger(t, db, "product_dashboard_user_settings", "INSERT")
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewJSONContext("PUT", "/api/products/1/dashboard/settings", `{"theme_id":"dark"}`)
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.UpdateUserSettings(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// TestH2ResetDashboardSettingsDBError 覆盖重置设置失败的分支。
func TestH2ResetDashboardSettingsDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "rds-db", "rdsdb@example.com")
	product := h2CreateProduct(t, db, owner, "rds-db-prod")
	h2AbortTrigger(t, db, "product_dashboard_user_settings", "INSERT")
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("POST", "/api/products/1/dashboard/settings/reset")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.ResetUserSettings(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// TestH2DeleteBackgroundGetSettingsError 覆盖读取当前设置失败的分支。
func TestH2DeleteBackgroundGetSettingsError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "dbi-get-err", "dbig@example.com")
	product := h2CreateProduct(t, db, owner, "dbi-get-err-prod")
	// GetUserSettings 在无记录时会尝试创建默认设置；删表后创建失败 -> 500。
	h2DropTable(t, db, "product_dashboard_user_settings")
	h := NewProductDashboardUserSettingsHandler()
	c, w := h2NewContext("DELETE", "/api/products/1/dashboard/background-image")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.DeleteBackgroundImage(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// TestH2UploadBackgroundCreateFileError 覆盖目录创建成功但 os.Create 失败的分支。
func TestH2UploadBackgroundCreateFileError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: read-only dir does not block writes")
	}
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ubi-create-err", "ubic@example.com")
	product := h2CreateProduct(t, db, owner, "ubi-create-err-prod")
	dir := h2ChdirTemp(t)
	targetDir := filepath.Join(dir, "uploads", "dashboard-backgrounds")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.Chmod(targetDir, 0o555); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(targetDir, 0o755) })
	h := NewProductDashboardUserSettingsHandler()
	png := h2PNGBytes()
	bodyReader, contentType := h2MultipartFile(t, "image", "ok.png", png)
	c, w := h2NewBodyContext("POST", "/api/products/1/dashboard/background-image", bodyReader)
	c.Request.Header.Set("Content-Type", contentType)
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.UploadBackgroundImage(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}
