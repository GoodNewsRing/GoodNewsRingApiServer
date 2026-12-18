package main

import (
	"path/filepath"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newBGTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "bg.db")+"?_busy_timeout=5000"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	return db
}

func TestMigrateBackgroundImageCreatesTable(t *testing.T) {
	db := newBGTestDB(t)

	if err := migrateBackgroundImage(db); err != nil {
		t.Fatalf("migrateBackgroundImage failed: %v", err)
	}
	if !db.Migrator().HasTable(&models.ProductDashboardUserSettings{}) {
		t.Fatal("table should be created")
	}

	// 新表由 AutoMigrate 创建，字段应已存在
	for _, col := range []string{"background_image_url", "background_image_enabled", "background_opacity"} {
		if !db.Migrator().HasColumn(&models.ProductDashboardUserSettings{}, col) {
			t.Errorf("column %s should exist after AutoMigrate", col)
		}
	}
}

func TestMigrateBackgroundImageAddsColumns(t *testing.T) {
	db := newBGTestDB(t)

	// 创建缺少背景字段的最小表结构
	if err := db.Exec(`CREATE TABLE product_dashboard_user_settings (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL,
		product_id INTEGER NOT NULL,
		voice_enabled BOOLEAN,
		voice_type TEXT,
		voice_speed REAL,
		voice_volume REAL,
		theme_id TEXT,
		favorite_themes TEXT,
		auto_refresh BOOLEAN,
		refresh_interval INTEGER,
		notification_enabled BOOLEAN,
		created_at DATETIME,
		updated_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("create table: %v", err)
	}

	if err := migrateBackgroundImage(db); err != nil {
		t.Fatalf("migrateBackgroundImage failed: %v", err)
	}

	for _, col := range []string{"background_image_url", "background_image_enabled", "background_opacity"} {
		if !db.Migrator().HasColumn(&models.ProductDashboardUserSettings{}, col) {
			t.Errorf("column %s should be added by migration", col)
		}
	}

	// 再次执行：走「字段已存在」分支，应保持幂等
	if err := migrateBackgroundImage(db); err != nil {
		t.Fatalf("second migrateBackgroundImage failed: %v", err)
	}
}
