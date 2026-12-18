package services

import (
	"strings"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

func TestAdminService_NewAdminService(t *testing.T) {
	if NewAdminService() == nil {
		t.Fatal("expected non-nil service")
	}
}

func TestAdminService_GetUserList(t *testing.T) {
	db := newServices1DB(t)

	users := []models.User{
		{Username: "alice", Email: "alice@example.com"},
		{Username: "bob", Email: "bob@example.com", IsBanned: true},
		{Username: "carol", Email: "Carol@Example.com"},
	}
	for i := range users {
		svc1MustCreateUser(t, db, &users[i])
	}

	svc := NewAdminService()

	tests := []struct {
		name      string
		req       UserListRequest
		wantTotal int64
		wantPages int
		wantPage  int
		wantSize  int
	}{
		{
			name:      "defaults applied",
			req:       UserListRequest{},
			wantTotal: 3,
			wantPages: 1,
			wantPage:  1,
			wantSize:  20,
		},
		{
			name:      "page size capped at 100",
			req:       UserListRequest{Page: 1, PageSize: 500},
			wantTotal: 3,
			wantPages: 1,
			wantPage:  1,
			wantSize:  100,
		},
		{
			name:      "filter active",
			req:       UserListRequest{Status: "active"},
			wantTotal: 2,
			wantPages: 1,
			wantPage:  1,
			wantSize:  20,
		},
		{
			name:      "filter banned",
			req:       UserListRequest{Status: "banned"},
			wantTotal: 1,
			wantPages: 1,
			wantPage:  1,
			wantSize:  20,
		},
		{
			name:      "search case insensitive",
			req:       UserListRequest{Search: "CAROL"},
			wantTotal: 1,
			wantPages: 1,
			wantPage:  1,
			wantSize:  20,
		},
		{
			name:      "search no match",
			req:       UserListRequest{Search: "zzz"},
			wantTotal: 0,
			wantPages: 0,
			wantPage:  1,
			wantSize:  20,
		},
		{
			name:      "page size 1 paginates",
			req:       UserListRequest{Page: 2, PageSize: 1},
			wantTotal: 3,
			wantPages: 3,
			wantPage:  2,
			wantSize:  1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := svc.GetUserList(tt.req)
			if err != nil {
				t.Fatalf("GetUserList: %v", err)
			}
			if resp.Total != tt.wantTotal {
				t.Errorf("total = %d, want %d", resp.Total, tt.wantTotal)
			}
			if resp.TotalPages != tt.wantPages {
				t.Errorf("totalPages = %d, want %d", resp.TotalPages, tt.wantPages)
			}
			if resp.Page != tt.wantPage || resp.PageSize != tt.wantSize {
				t.Errorf("page/size = %d/%d, want %d/%d", resp.Page, resp.PageSize, tt.wantPage, tt.wantSize)
			}
			if tt.wantTotal > 0 && len(resp.Users) == 0 {
				t.Errorf("expected users for %s", tt.name)
			}
			if tt.wantTotal > 0 && len(resp.Users) > tt.wantSize {
				t.Errorf("got %d users, page size %d", len(resp.Users), tt.wantSize)
			}
		})
	}
}

func TestAdminService_GetUserList_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewAdminService()
	if _, err := svc.GetUserList(UserListRequest{}); err == nil || !strings.Contains(err.Error(), "获取用户总数失败") {
		t.Fatalf("expected count error, got %v", err)
	}
}

func TestAdminService_BanUser(t *testing.T) {
	db := newServices1DB(t)

	admin := models.User{Username: "admin", Email: "admin@x.com", IsAdmin: true}
	svc1MustCreateUser(t, db, &admin)
	normal := models.User{Username: "normal", Email: "normal@x.com"}
	svc1MustCreateUser(t, db, &normal)
	otherAdmin := models.User{Username: "admin2", Email: "admin2@x.com", IsAdmin: true}
	svc1MustCreateUser(t, db, &otherAdmin)

	svc := NewAdminService()

	tests := []struct {
		name    string
		userID  uint
		adminID uint
		wantErr string
	}{
		{"ban normal user", normal.ID, admin.ID, ""},
		{"ban admin", otherAdmin.ID, admin.ID, "不能封禁管理员用户"},
		{"ban self", admin.ID, admin.ID, "不能封禁管理员用户"},
		{"ban missing user", 9999, admin.ID, "用户不存在"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := svc.BanUser(tt.userID, tt.adminID)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				var u models.User
				if err := db.First(&u, tt.userID).Error; err != nil {
					t.Fatalf("reload: %v", err)
				}
				if !u.IsBanned {
					t.Error("expected user banned")
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want contains %q", err, tt.wantErr)
			}
		})
	}
}

func TestAdminService_BanUser_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewAdminService()
	if err := svc.BanUser(1, 2); err == nil || !strings.Contains(err.Error(), "查询用户失败") {
		t.Fatalf("expected lookup error, got %v", err)
	}
}

func TestAdminService_UnbanUser(t *testing.T) {
	db := newServices1DB(t)
	banned := models.User{Username: "b", Email: "b@x.com", IsBanned: true}
	svc1MustCreateUser(t, db, &banned)

	svc := NewAdminService()
	if err := svc.UnbanUser(banned.ID); err != nil {
		t.Fatalf("UnbanUser: %v", err)
	}
	var u models.User
	if err := db.First(&u, banned.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if u.IsBanned {
		t.Error("expected unbanned")
	}

	if err := svc.UnbanUser(4242); err == nil || !strings.Contains(err.Error(), "用户不存在") {
		t.Errorf("expected not found error, got %v", err)
	}
}

func TestAdminService_UnbanUser_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewAdminService()
	if err := svc.UnbanUser(1); err == nil || !strings.Contains(err.Error(), "查询用户失败") {
		t.Fatalf("expected lookup error, got %v", err)
	}
}

func TestAdminService_SetUserAdmin(t *testing.T) {
	db := newServices1DB(t)
	u := models.User{Username: "u", Email: "u@x.com"}
	svc1MustCreateUser(t, db, &u)

	svc := NewAdminService()
	if err := svc.SetUserAdmin(u.ID, true); err != nil {
		t.Fatalf("SetUserAdmin: %v", err)
	}
	var loaded models.User
	if err := db.First(&loaded, u.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !loaded.IsAdmin {
		t.Error("expected is_admin true")
	}
	if err := svc.SetUserAdmin(u.ID, false); err != nil {
		t.Fatalf("SetUserAdmin false: %v", err)
	}
	if err := db.First(&loaded, u.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if loaded.IsAdmin {
		t.Error("expected is_admin false")
	}

	if err := svc.SetUserAdmin(4242, true); err == nil || !strings.Contains(err.Error(), "用户不存在") {
		t.Errorf("expected not found error, got %v", err)
	}
}

func TestAdminService_SetUserAdmin_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewAdminService()
	if err := svc.SetUserAdmin(1, true); err == nil || !strings.Contains(err.Error(), "查询用户失败") {
		t.Fatalf("expected lookup error, got %v", err)
	}
}

func TestAdminService_SetUserAdminByEmail(t *testing.T) {
	db := newServices1DB(t)
	u := models.User{Username: "u", Email: "u@x.com"}
	svc1MustCreateUser(t, db, &u)

	svc := NewAdminService()
	if err := svc.SetUserAdminByEmail("u@x.com", true); err != nil {
		t.Fatalf("SetUserAdminByEmail: %v", err)
	}
	var loaded models.User
	if err := db.First(&loaded, u.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !loaded.IsAdmin {
		t.Error("expected is_admin true")
	}

	err := svc.SetUserAdminByEmail("missing@x.com", true)
	if err == nil || !strings.Contains(err.Error(), "missing@x.com") {
		t.Errorf("expected error naming email, got %v", err)
	}
}

func TestAdminService_SetUserAdminByEmail_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewAdminService()
	if err := svc.SetUserAdminByEmail("a@b.com", true); err == nil || !strings.Contains(err.Error(), "查询用户失败") {
		t.Fatalf("expected lookup error, got %v", err)
	}
}

func TestAdminService_GetUserStats(t *testing.T) {
	db := newServices1DB(t)
	u1 := models.User{Username: "a", Email: "a@x.com"}
	svc1MustCreateUser(t, db, &u1)
	u2 := models.User{Username: "b", Email: "b@x.com", IsBanned: true}
	svc1MustCreateUser(t, db, &u2)
	u3 := models.User{Username: "c", Email: "c@x.com", IsAdmin: true}
	svc1MustCreateUser(t, db, &u3)

	resp, err := NewAdminService().GetUserStats()
	if err != nil {
		t.Fatalf("GetUserStats: %v", err)
	}
	wants := map[string]int64{"total_users": 3, "active_users": 2, "banned_users": 1, "admin_users": 1}
	for key, want := range wants {
		got, ok := resp[key].(int64)
		if !ok {
			t.Errorf("%s: expected int64, got %T", key, resp[key])
			continue
		}
		if got != want {
			t.Errorf("%s = %d, want %d", key, got, want)
		}
	}
}

func TestAdminService_GetUserStats_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	_, err := NewAdminService().GetUserStats()
	if err == nil || !strings.Contains(err.Error(), "获取总用户数失败") {
		t.Fatalf("expected total count error, got %v", err)
	}
}

func TestAdminService_BanUser_SelfNonAdmin(t *testing.T) {
	db := newServices1DB(t)
	self := models.User{Username: "self", Email: "self@x.com"}
	svc1MustCreateUser(t, db, &self)

	svc := NewAdminService()
	err := svc.BanUser(self.ID, self.ID)
	if err == nil || !strings.Contains(err.Error(), "不能封禁自己") {
		t.Fatalf("err = %v, want contains 不能封禁自己", err)
	}
}
