package services

import (
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 本文件提供 services-2 片测试共用的隔离数据库 helper。
// 所有 helper 使用 svc2 前缀，避免与同目录其他 agent 的测试 helper 重名。
//
// 使用临时文件 SQLite（而非 :memory:）的原因：
// 生产代码中存在「开启事务后，事务内又通过包级 database.DB 读权限」的写法
// （例如 CancelInvitation 里调用 IsUserProductOwner）。若限制为单连接会自锁，
// 因此这里保留多连接能力，WAL 模式降低写锁竞争。

var svc2DBCounter int64

// svc2SetupDB 创建一个独立的临时文件 SQLite 数据库并按需迁移表结构。
func svc2SetupDB(t *testing.T, entities ...interface{}) *gorm.DB {
	t.Helper()

	dir := t.TempDir()
	dsn := filepath.Join(dir, fmt.Sprintf("svc2-%d.db", atomic.AddInt64(&svc2DBCounter, 1)))
	dsn += "?_busy_timeout=5000&_journal_mode=WAL&_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("svc2: failed to open sqlite: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("svc2: failed to get underlying sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})

	if len(entities) == 0 {
		entities = models.GetAllModels()
	}
	if err := db.AutoMigrate(entities...); err != nil {
		t.Fatalf("svc2: failed to migrate: %v", err)
	}

	return db
}

// svc2UseGlobalDB 将包级 database.DB 指向测试库，并在测试结束后恢复原值。
// 恢复到 nil 会让其他代码中遗留的异步 goroutine（例如 CreateToken 触发
// testTokenAsync）发生 nil 指针 panic，因此 prev 为 nil 时保留（即将关闭的）测试库。
func svc2UseGlobalDB(t *testing.T, db *gorm.DB) {
	t.Helper()
	prev := database.DB
	database.DB = db
	t.Cleanup(func() {
		if prev != nil {
			database.DB = prev
		} else {
			// 保留非 nil 的测试库：其底层连接随后被 svc2SetupDB 的 cleanup 关闭，
			// 遗留 goroutine 只会得到 "database is closed" 错误而非 panic。
			database.DB = db
		}
	})
}

func svc2StrPtr(s string) *string   { return &s }
func svc2BoolPtr(b bool) *bool      { return &b }
func svc2IntPtr(i int) *int         { return &i }
func svc2F32Ptr(f float32) *float32 { return &f }

// svc2GetDB 返回当前包级 database.DB（通常已由 svc2UseGlobalDB 指向测试库）。
func svc2GetDB(t *testing.T) *gorm.DB {
	t.Helper()
	if database.DB == nil {
		t.Fatal("svc2: database.DB is nil; call svc2UseGlobalDB first")
	}
	return database.DB
}
