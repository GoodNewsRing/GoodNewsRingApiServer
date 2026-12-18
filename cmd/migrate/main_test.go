package main

import (
	"path/filepath"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newMigrateTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "migrate.db")+"?_busy_timeout=5000"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	return db
}

func TestRunMigrationsEmptyDB(t *testing.T) {
	db := newMigrateTestDB(t)

	runMigrations(db)

	// 所有模型都应被迁移
	for _, model := range models.GetAllModels() {
		if !db.Migrator().HasTable(model) {
			t.Errorf("table for %T should exist after migration", model)
		}
	}
	if !db.Migrator().HasTable(&models.MetricAlert{}) {
		t.Error("metric_alerts should exist")
	}
}

func TestRunMigrationsIdempotent(t *testing.T) {
	db := newMigrateTestDB(t)
	if err := db.AutoMigrate(&models.MetricAlert{}); err != nil {
		t.Fatalf("pre-migrate: %v", err)
	}

	// 第二次执行应走「表已存在」分支
	runMigrations(db)
	runMigrations(db)

	if !db.Migrator().HasTable(&models.MetricAlert{}) {
		t.Error("metric_alerts table should exist")
	}
}
