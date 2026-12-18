package services

import (
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 本文件提供 services-3 片测试共用 helper，全部使用 setupTestDBForService3 等前缀避免重名。

var svc3DBCounter int64

// setupTestDBForService3 创建一个独立命名的内存 SQLite 数据库（shared cache + 单连接），
// 迁移指定模型（默认迁移全部模型），并把包级 database.DB 指向它。
func setupTestDBForService3(t *testing.T, entities ...interface{}) *gorm.DB {
	t.Helper()

	name := fmt.Sprintf("file:svc3-%d?mode=memory&cache=shared", atomic.AddInt64(&svc3DBCounter, 1))
	db, err := gorm.Open(sqlite.Open(name), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("svc3: failed to open in-memory sqlite: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("svc3: failed to get underlying sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})

	if len(entities) == 0 {
		entities = models.GetAllModels()
	}
	if err := db.AutoMigrate(entities...); err != nil {
		t.Fatalf("svc3: failed to migrate: %v", err)
	}

	prev := database.DB
	database.DB = db
	t.Cleanup(func() {
		database.DB = prev
	})

	return db
}

// setupClosedDBForService3 返回一个底层连接已关闭的数据库，用于触发 "database is closed" 错误分支。
func setupClosedDBForService3(t *testing.T) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("svc3: failed to open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("svc3: failed to get sql.DB: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("svc3: failed to close sql.DB: %v", err)
	}

	prev := database.DB
	database.DB = db
	t.Cleanup(func() {
		database.DB = prev
	})

	return db
}

// svc3MustCreate 创建记录，失败终止测试。
func svc3MustCreate(t *testing.T, db *gorm.DB, value interface{}) {
	t.Helper()
	if err := db.Create(value).Error; err != nil {
		t.Fatalf("svc3: failed to create %T: %v", value, err)
	}
}

// svc3MustCreateUser 创建用户并补齐唯一索引字段（SQLite 把空字符串也视为重复）。
func svc3MustCreateUser(t *testing.T, db *gorm.DB, user *models.User) {
	t.Helper()
	svc3MustCreate(t, db, user)
	if user.ID == 0 {
		t.Fatalf("svc3: user %q was not assigned an ID", user.Username)
	}
	if user.GithubID == "" {
		user.GithubID = fmt.Sprintf("gh-svc3-%d", user.ID)
	}
	if user.ApiToken == "" {
		user.ApiToken = fmt.Sprintf("api-svc3-%d", user.ID)
	}
	if err := db.Model(user).Updates(map[string]interface{}{
		"github_id": user.GithubID,
		"api_token": user.ApiToken,
	}).Error; err != nil {
		t.Fatalf("svc3: failed to set unique fields for user %q: %v", user.Username, err)
	}
}

// svc3MustCreateProduct 创建产品并补齐唯一索引字段 webhook_token（SQLite 把空字符串也视为重复）。
func svc3MustCreateProduct(t *testing.T, db *gorm.DB, product *models.Product) {
	t.Helper()
	if product.WebhookToken == "" {
		product.WebhookToken = fmt.Sprintf("wh-svc3-%d", atomic.AddInt64(&svc3DBCounter, 1))
	}
	svc3MustCreate(t, db, product)
}

// withFakeTelegramAPI 把 telegramAPIBaseURL 指向 httptest server，测试结束恢复。
func withFakeTelegramAPI(t *testing.T, baseURL string) {
	t.Helper()
	prev := telegramAPIBaseURL
	telegramAPIBaseURL = baseURL
	t.Cleanup(func() {
		telegramAPIBaseURL = prev
	})
}
