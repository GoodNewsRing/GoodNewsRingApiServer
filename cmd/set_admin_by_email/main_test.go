package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newAdminTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "admin.db")+"?_busy_timeout=5000"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.User{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	database.DB = db
	t.Cleanup(func() { database.DB = nil })
	return db
}

func TestPrintUsage(t *testing.T) {
	var b strings.Builder
	printUsage(&b)
	out := b.String()
	if !strings.Contains(out, "-email") {
		t.Error("usage should mention -email")
	}
	if !strings.Contains(out, "-create") {
		t.Error("usage should mention -create")
	}
}

func TestDeriveUsername(t *testing.T) {
	cases := []struct {
		email string
		want  string
	}{
		{"user@example.com", "user"},
		{"no-at-sign", "no-at-sign"},
		{"@leading", "@leading"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := deriveUsername(tc.email); got != tc.want {
			t.Errorf("deriveUsername(%q) = %q, want %q", tc.email, got, tc.want)
		}
	}
}

func TestGenerateApiToken(t *testing.T) {
	tok, err := generateApiToken()
	if err != nil {
		t.Fatalf("generateApiToken failed: %v", err)
	}
	if len(tok) != 64 {
		t.Errorf("expected 64 hex chars, got %d", len(tok))
	}
	if strings.Contains(tok, "goodnewsring-") {
		t.Errorf("cmd 版本 token 不带前缀，got %q", tok)
	}
}

func TestCreateUserIfNotExistsDerivesUsername(t *testing.T) {
	db := newAdminTestDB(t)

	if err := createUserIfNotExists("newuser@example.com", "", true); err != nil {
		t.Fatalf("createUserIfNotExists failed: %v", err)
	}

	var user models.User
	if err := db.Where("email = ?", "newuser@example.com").First(&user).Error; err != nil {
		t.Fatalf("user should be created: %v", err)
	}
	if user.Username != "newuser" {
		t.Errorf("expected derived username newuser, got %q", user.Username)
	}
	if !user.IsAdmin {
		t.Error("user should be admin")
	}
	if len(user.ApiToken) != 64 {
		t.Errorf("unexpected api token length %d", len(user.ApiToken))
	}
}

func TestCreateUserIfNotExistsExplicitUsername(t *testing.T) {
	db := newAdminTestDB(t)

	if err := createUserIfNotExists("explicit@example.com", "custom_name", false); err != nil {
		t.Fatalf("createUserIfNotExists failed: %v", err)
	}

	var user models.User
	if err := db.Where("email = ?", "explicit@example.com").First(&user).Error; err != nil {
		t.Fatalf("user should be created: %v", err)
	}
	if user.Username != "custom_name" {
		t.Errorf("expected username custom_name, got %q", user.Username)
	}
	if user.IsAdmin {
		t.Error("user should not be admin")
	}
}

func TestCreateUserIfNotExistsDuplicate(t *testing.T) {
	newAdminTestDB(t)

	if err := createUserIfNotExists("dup@example.com", "dup1", false); err != nil {
		t.Fatalf("first create failed: %v", err)
	}
	// 邮箱唯一索引冲突，应返回错误
	if err := createUserIfNotExists("dup@example.com", "dup2", false); err == nil {
		t.Error("duplicate email should return error")
	}
}

func TestVerifyUserAdminSuccess(t *testing.T) {
	db := newAdminTestDB(t)
	if err := db.Create(&models.User{Username: "v", Email: "v@example.com", IsAdmin: true, ApiToken: "tok-v"}).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	if err := verifyUserAdmin("v@example.com"); err != nil {
		t.Errorf("verifyUserAdmin should succeed: %v", err)
	}
}

func TestVerifyUserAdminNotFound(t *testing.T) {
	newAdminTestDB(t)
	if err := verifyUserAdmin("missing@example.com"); err == nil {
		t.Error("verifyUserAdmin should fail for missing user")
	}
}
