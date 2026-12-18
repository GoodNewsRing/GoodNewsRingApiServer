package database

import (
	"encoding/hex"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newTestDB 创建一个内存 SQLite 数据库，作为 MySQL 的替身用于测试
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	return db
}

func TestGenerateApiToken(t *testing.T) {
	tok, err := generateApiToken()
	if err != nil {
		t.Fatalf("generateApiToken failed: %v", err)
	}
	if !strings.HasPrefix(tok, "goodnewsring-") {
		t.Errorf("token should have goodnewsring- prefix, got %q", tok)
	}
	// 前缀 + 32 字节的十六进制编码（64 字符）
	if len(tok) != len("goodnewsring-")+64 {
		t.Errorf("unexpected token length %d", len(tok))
	}
	if _, err := hex.DecodeString(tok[len("goodnewsring-"):]); err != nil {
		t.Errorf("token payload should be hex: %v", err)
	}

	seen := make(map[string]bool)
	for i := 0; i < 100; i++ {
		tok, err := generateApiToken()
		if err != nil {
			t.Fatalf("generateApiToken failed: %v", err)
		}
		if seen[tok] {
			t.Fatalf("duplicate token generated: %s", tok)
		}
		seen[tok] = true
	}
}

func TestGetDBReturnsGlobal(t *testing.T) {
	original := DB
	defer func() { DB = original }()

	testDB := newTestDB(t)
	DB = testDB
	if GetDB() != testDB {
		t.Error("GetDB should return the global DB")
	}
}

func TestGetAllModelsMigratable(t *testing.T) {
	// 验证 GetAllModels 返回的模型可以完整迁移（模型定义一致性）
	db := newTestDB(t)
	if err := db.AutoMigrate(models.GetAllModels()...); err != nil {
		t.Fatalf("AutoMigrate all models failed: %v", err)
	}

	// 迁移后每张表都应存在
	for _, model := range models.GetAllModels() {
		if !db.Migrator().HasTable(model) {
			t.Errorf("table for %T should exist after migration", model)
		}
	}
}

func TestInitGuestUserExistingUser(t *testing.T) {
	original := DB
	defer func() { DB = original }()

	db := newTestDB(t)
	if err := db.AutoMigrate(&models.User{}); err != nil {
		t.Fatalf("migrate user failed: %v", err)
	}
	DB = db

	guest := models.User{Username: "Guest", Email: "guest@goodnewsring.local"}
	if err := db.Create(&guest).Error; err != nil {
		t.Fatalf("create guest failed: %v", err)
	}

	initGuestUser()

	var count int64
	db.Model(&models.User{}).Where("username = ?", "Guest").Count(&count)
	if count != 1 {
		t.Errorf("expected exactly 1 Guest user, got %d", count)
	}
}

func TestInitGuestUserCreatesUser(t *testing.T) {
	original := DB
	defer func() { DB = original }()

	db := newTestDB(t)
	if err := db.AutoMigrate(&models.User{}); err != nil {
		t.Fatalf("migrate user failed: %v", err)
	}
	DB = db

	initGuestUser()

	var guest models.User
	if err := db.Where("username = ?", "Guest").First(&guest).Error; err != nil {
		t.Fatalf("Guest user should be created: %v", err)
	}
	if guest.Email != "guest@goodnewsring.local" {
		t.Errorf("unexpected email %q", guest.Email)
	}
	if !strings.HasPrefix(guest.ApiToken, "goodnewsring-") {
		t.Errorf("Guest user should have api token, got %q", guest.ApiToken)
	}
	if guest.IsAdmin || guest.IsBanned {
		t.Error("Guest user should not be admin or banned")
	}
	if guest.LastLoginAt == nil {
		t.Error("Guest user should have LastLoginAt set")
	}
}

func TestInitGuestUserCreateFailure(t *testing.T) {
	original := DB
	defer func() { DB = original }()

	// 不迁移表，Create 会失败，函数应记录日志并正常返回
	DB = newTestDB(t)
	initGuestUser()
}

// TestInitDBAgainstRealMySQL 覆盖 InitDB 的成功路径（建库、AutoMigrate、强制建表、
// Guest 用户初始化）。InitDB 在连接失败时调用 log.Fatal（os.Exit），但只要 MySQL
// 可达、走到成功分支就不会退出，因此可以直接同进程调用；未提供可达 MySQL 时跳过。
func TestInitDBAgainstRealMySQL(t *testing.T) {
	if os.Getenv("GNR_TEST_MYSQL_HOST") == "" {
		t.Skip("set GNR_TEST_MYSQL_HOST/PORT/USER/DB to a reachable MySQL to run InitDB integration test")
	}
	prev := DB
	t.Cleanup(func() { DB = prev })

	applyMysqlEnvToConfig()
	InitDB()
	first := DB
	if first == nil {
		t.Fatal("InitDB did not set DB")
	}
	for _, table := range []string{"users", "github_api_tokens", "product_notifications"} {
		if !first.Migrator().HasTable(table) {
			t.Errorf("expected table %q to exist after InitDB", table)
		}
	}

	// 再跑一次：表已存在，覆盖「已建表则跳过」的分支。
	InitDB()
	if DB == nil {
		t.Fatal("second InitDB cleared DB")
	}
}

// applyMysqlEnvToConfig 用 GNR_TEST_MYSQL_* 覆盖全局配置，仅测试用。
func applyMysqlEnvToConfig() {
	if config.AppConfig == nil {
		config.AppConfig = &config.Config{}
	}
	config.AppConfig.DBHost = os.Getenv("GNR_TEST_MYSQL_HOST")
	if p := os.Getenv("GNR_TEST_MYSQL_PORT"); p != "" {
		if n, err := strconv.Atoi(p); err == nil {
			config.AppConfig.DBPort = n
		}
	}
	config.AppConfig.DBUser = os.Getenv("GNR_TEST_MYSQL_USER")
	config.AppConfig.DBPassword = os.Getenv("GNR_TEST_MYSQL_PASSWORD")
	config.AppConfig.DBName = os.Getenv("GNR_TEST_MYSQL_DB")
	config.AppConfig.GuestModeEnabled = true
}
