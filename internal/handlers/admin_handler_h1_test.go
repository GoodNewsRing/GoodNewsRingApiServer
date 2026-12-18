package handlers

import (
	"net/http"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// ---------- GetUserList ----------

func TestH1GetUserListSuccess(t *testing.T) {
	db := setupTestDBForH1(t)
	h1CreateUser(t, db, "alice", "alice@example.com")
	banned := h1CreateUser(t, db, "bob", "bob@example.com")
	if err := db.Model(&models.User{}).Where("id = ?", banned.ID).Update("is_banned", true).Error; err != nil {
		t.Fatalf("ban: %v", err)
	}

	handler := NewAdminHandler()

	// 全部
	c, w := h1NewContext("GET", "/api/admin/users?page=1&page_size=10", nil)
	handler.GetUserList(c)
	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	if body["success"] != true {
		t.Fatalf("unexpected: %v", body)
	}

	// 搜索
	c, w = h1NewContext("GET", "/api/admin/users?search=ali", nil)
	handler.GetUserList(c)
	h1ExpectStatus(t, w, http.StatusOK)
	data, _ := h1Decode(t, w)["data"].(map[string]interface{})
	users, _ := data["users"].([]interface{})
	if len(users) != 1 {
		t.Fatalf("expected 1 user, got %d", len(users))
	}

	// 状态过滤 banned
	c, w = h1NewContext("GET", "/api/admin/users?status=banned", nil)
	handler.GetUserList(c)
	h1ExpectStatus(t, w, http.StatusOK)
	data, _ = h1Decode(t, w)["data"].(map[string]interface{})
	if data["total"].(float64) != 1 {
		t.Fatalf("expected total 1, got %v", data["total"])
	}

	// 状态过滤 active
	c, w = h1NewContext("GET", "/api/admin/users?status=active", nil)
	handler.GetUserList(c)
	h1ExpectStatus(t, w, http.StatusOK)
}

func TestH1GetUserListBadQuery(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewAdminHandler()
	c, w := h1NewContext("GET", "/api/admin/users?page=abc", nil)
	handler.GetUserList(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1GetUserListDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	h1DropTable(t, db, "users")
	handler := NewAdminHandler()
	c, w := h1NewContext("GET", "/api/admin/users", nil)
	handler.GetUserList(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- BanUser ----------

func TestH1BanUserSuccess(t *testing.T) {
	db := setupTestDBForH1(t)
	admin := h1CreateUser(t, db, "adminuser", "admin@example.com")
	target := h1CreateUser(t, db, "victim", "victim@example.com")

	handler := NewAdminHandler()
	c, w := h1NewContext("POST", "/api/admin/users/2/ban", nil)
	h1SetParams(c, "user_id", h1Itoa(target.ID))
	h1SetUser(c, admin)
	handler.BanUser(c)
	h1ExpectStatus(t, w, http.StatusOK)

	var refreshed models.User
	_ = db.First(&refreshed, target.ID).Error
	if !refreshed.IsBanned {
		t.Fatalf("expected user banned")
	}
}

func TestH1BanUserInvalidID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewAdminHandler()
	c, w := h1NewContext("POST", "/api/admin/users/x/ban", nil)
	h1SetParams(c, "user_id", "x")
	handler.BanUser(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1BanUserNotFound(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewAdminHandler()
	c, w := h1NewContext("POST", "/api/admin/users/999/ban", nil)
	h1SetParams(c, "user_id", "999")
	c.Set("user", models.User{ID: 1})
	handler.BanUser(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
	body := h1Decode(t, w)
	if body["error"] != "用户不存在" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1BanUserCannotBanAdmin(t *testing.T) {
	db := setupTestDBForH1(t)
	admin := h1CreateUser(t, db, "adminA", "admina@example.com")
	otherAdmin := h1CreateUser(t, db, "adminB", "adminb@example.com")
	if err := db.Model(&models.User{}).Where("id = ?", otherAdmin.ID).Update("is_admin", true).Error; err != nil {
		t.Fatalf("set admin: %v", err)
	}

	handler := NewAdminHandler()
	c, w := h1NewContext("POST", "/api/admin/users/x/ban", nil)
	h1SetParams(c, "user_id", h1Itoa(otherAdmin.ID))
	h1SetUser(c, admin)
	handler.BanUser(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
	if body := h1Decode(t, w); body["error"] != "不能封禁管理员用户" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1BanUserCannotBanSelf(t *testing.T) {
	db := setupTestDBForH1(t)
	admin := h1CreateUser(t, db, "selfban", "selfban@example.com")

	handler := NewAdminHandler()
	c, w := h1NewContext("POST", "/api/admin/users/x/ban", nil)
	h1SetParams(c, "user_id", h1Itoa(admin.ID))
	h1SetUser(c, admin)
	handler.BanUser(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
	if body := h1Decode(t, w); body["error"] != "不能封禁自己" {
		t.Fatalf("unexpected: %v", body)
	}
}

// 真实缺陷复现：BanUser 中 `adminUser.(models.User)` 断言无保护，
// 认证上下文缺失 user 时会 panic（应返回 401）。
func TestH1BanUserMissingUserContext(t *testing.T) {
	db := setupTestDBForH1(t)
	target := h1CreateUser(t, db, "panicvictim", "panic@example.com")

	handler := NewAdminHandler()
	c, w := h1NewContext("POST", "/api/admin/users/x/ban", nil)
	h1SetParams(c, "user_id", h1Itoa(target.ID))
	// 故意不设置 "user"。修复后应优雅返回 401，而不是对 nil 做类型断言 panic。
	handler.BanUser(c)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for missing user context, got %d", w.Code)
	}
}

// ---------- UnbanUser ----------

func TestH1UnbanUserSuccess(t *testing.T) {
	db := setupTestDBForH1(t)
	target := h1CreateUser(t, db, "unbanme", "unbanme@example.com")
	if err := db.Model(&models.User{}).Where("id = ?", target.ID).Update("is_banned", true).Error; err != nil {
		t.Fatalf("ban: %v", err)
	}

	handler := NewAdminHandler()
	c, w := h1NewContext("POST", "/api/admin/users/x/unban", nil)
	h1SetParams(c, "user_id", h1Itoa(target.ID))
	handler.UnbanUser(c)
	h1ExpectStatus(t, w, http.StatusOK)

	var refreshed models.User
	_ = db.First(&refreshed, target.ID).Error
	if refreshed.IsBanned {
		t.Fatalf("expected user unbanned")
	}
}

func TestH1UnbanUserInvalidID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewAdminHandler()
	c, w := h1NewContext("POST", "/api/admin/users/x/unban", nil)
	h1SetParams(c, "user_id", "x")
	handler.UnbanUser(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1UnbanUserNotFound(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewAdminHandler()
	c, w := h1NewContext("POST", "/api/admin/users/x/unban", nil)
	h1SetParams(c, "user_id", "999")
	handler.UnbanUser(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

// ---------- SetUserAdmin ----------

func TestH1SetUserAdminSuccess(t *testing.T) {
	db := setupTestDBForH1(t)
	target := h1CreateUser(t, db, "promote", "promote@example.com")

	handler := NewAdminHandler()
	c, w := h1NewJSONContext("POST", "/api/admin/users/x/set-admin", `{"is_admin":true}`)
	h1SetParams(c, "user_id", h1Itoa(target.ID))
	handler.SetUserAdmin(c)
	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	if body["message"] != "用户已设置为管理员" {
		t.Fatalf("unexpected: %v", body)
	}

	var refreshed models.User
	_ = db.First(&refreshed, target.ID).Error
	if !refreshed.IsAdmin {
		t.Fatalf("expected user admin")
	}
}

func TestH1SetUserAdminRevoke(t *testing.T) {
	db := setupTestDBForH1(t)
	target := h1CreateUser(t, db, "demote", "demote@example.com")
	if err := db.Model(&models.User{}).Where("id = ?", target.ID).Update("is_admin", true).Error; err != nil {
		t.Fatalf("set admin: %v", err)
	}

	handler := NewAdminHandler()
	c, w := h1NewJSONContext("POST", "/api/admin/users/x/set-admin", `{"is_admin":false}`)
	h1SetParams(c, "user_id", h1Itoa(target.ID))
	handler.SetUserAdmin(c)
	h1ExpectStatus(t, w, http.StatusOK)
	if body := h1Decode(t, w); body["message"] != "用户管理员权限已取消" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1SetUserAdminInvalidID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewAdminHandler()
	c, w := h1NewJSONContext("POST", "/api/admin/users/x/set-admin", `{"is_admin":true}`)
	h1SetParams(c, "user_id", "notanumber")
	handler.SetUserAdmin(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1SetUserAdminBadJSON(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewAdminHandler()
	c, w := h1NewJSONContext("POST", "/api/admin/users/x/set-admin", `{"is_admin":`)
	h1SetParams(c, "user_id", "1")
	handler.SetUserAdmin(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1SetUserAdminNotFound(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewAdminHandler()
	c, w := h1NewJSONContext("POST", "/api/admin/users/x/set-admin", `{"is_admin":true}`)
	h1SetParams(c, "user_id", "999")
	handler.SetUserAdmin(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

// ---------- GetUserStats ----------

func TestH1GetUserStats(t *testing.T) {
	db := setupTestDBForH1(t)
	h1CreateUser(t, db, "stats1", "stats1@example.com")
	banned := h1CreateUser(t, db, "stats2", "stats2@example.com")
	if err := db.Model(&models.User{}).Where("id = ?", banned.ID).Update("is_banned", true).Error; err != nil {
		t.Fatalf("ban: %v", err)
	}

	handler := NewAdminHandler()
	c, w := h1NewContext("GET", "/api/admin/users/stats", nil)
	handler.GetUserStats(c)
	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	data, _ := body["data"].(map[string]interface{})
	if data["total_users"].(float64) != 2 || data["banned_users"].(float64) != 1 {
		t.Fatalf("unexpected stats: %v", data)
	}
}

func TestH1GetUserStatsDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	h1DropTable(t, db, "users")
	handler := NewAdminHandler()
	c, w := h1NewContext("GET", "/api/admin/users/stats", nil)
	handler.GetUserStats(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}
