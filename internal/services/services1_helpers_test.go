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

// svc1DBSeq 用于为每个测试生成独立的 SQLite 内存数据库名称
var svc1DBSeq int64

// newServices1DB 创建一个独立的 SQLite 内存数据库，迁移指定模型（默认迁移全部模型），
// 并把 database.DB 指向它；测试结束自动恢复原来的 database.DB。
func newServices1DB(t *testing.T, migrate ...interface{}) *gorm.DB {
	t.Helper()

	dsn := fmt.Sprintf("file:svc1_%d?mode=memory&cache=shared", atomic.AddInt64(&svc1DBSeq, 1))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get sql.DB: %v", err)
	}
	// 单连接避免共享内存库出现锁竞争/事务连接漂移
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})

	if len(migrate) == 0 {
		migrate = models.GetAllModels()
	}
	if err := db.AutoMigrate(migrate...); err != nil {
		t.Fatalf("failed to migrate models: %v", err)
	}

	prev := database.DB
	database.DB = db
	t.Cleanup(func() {
		// 不把 database.DB 还原为 nil：生产代码（如 GitHubApiTokenService.CreateToken）
		// 会启动异步 goroutine 读取 database.DB，nil 会导致 panic。保留已关闭的 db，
		// 异步调用只会得到 "database is closed" 错误。
		if prev != nil {
			database.DB = prev
		}
	})

	return db
}

// newServices1ClosedDB 返回一个底层连接已关闭的数据库，用于触发 "database is closed" 错误分支。
func newServices1ClosedDB(t *testing.T) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get sql.DB: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("failed to close sql.DB: %v", err)
	}

	prev := database.DB
	database.DB = db
	t.Cleanup(func() {
		database.DB = prev
	})

	return db
}

// svc1MustCreate 创建记录，失败时终止测试。
func svc1MustCreate(t *testing.T, db *gorm.DB, value interface{}) {
	t.Helper()
	if err := db.Create(value).Error; err != nil {
		t.Fatalf("failed to create %T: %v", value, err)
	}
}

// svc1MustCreateProduct 创建产品并补全唯一 webhook_token（SQLite 唯一索引把空串视为重复）。
func svc1MustCreateProduct(t *testing.T, db *gorm.DB, product *models.Product) {
	t.Helper()
	if product.WebhookToken == "" {
		if err := db.Create(product).Error; err != nil {
			t.Fatalf("failed to create product %q: %v", product.Name, err)
		}
		product.WebhookToken = fmt.Sprintf("wh-%d", product.ID)
		if err := db.Model(product).Update("webhook_token", product.WebhookToken).Error; err != nil {
			t.Fatalf("failed to set webhook token for product %q: %v", product.Name, err)
		}
		return
	}
	svc1MustCreate(t, db, product)
}

// svc1MustCreateUser 创建用户并显式设置唯一的 github_id/api_token，
// 因为 SQLite 对唯一索引中的空字符串同样视为重复值。
func svc1MustCreateUser(t *testing.T, db *gorm.DB, user *models.User) {
	t.Helper()
	svc1MustCreate(t, db, user)
	if user.ID == 0 {
		t.Fatalf("user %q was not assigned an ID", user.Username)
	}
	if user.GithubID == "" {
		user.GithubID = fmt.Sprintf("gh-%d", user.ID)
	}
	if user.ApiToken == "" {
		user.ApiToken = fmt.Sprintf("api-%d", user.ID)
	}
	if err := db.Model(user).Updates(map[string]interface{}{
		"github_id": user.GithubID,
		"api_token": user.ApiToken,
	}).Error; err != nil {
		t.Fatalf("failed to set unique fields for user %q: %v", user.Username, err)
	}
}
