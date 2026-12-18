package main

import (
	"path/filepath"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newCmdTestDB(t *testing.T, modelsToMigrate ...interface{}) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "cmd.db")+"?_busy_timeout=5000"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if len(modelsToMigrate) > 0 {
		if err := db.AutoMigrate(modelsToMigrate...); err != nil {
			t.Fatalf("migrate: %v", err)
		}
	}
	return db
}

func TestEnsureDashboardTableCreates(t *testing.T) {
	db := newCmdTestDB(t)

	if err := ensureDashboardTable(db); err != nil {
		t.Fatalf("ensureDashboardTable failed: %v", err)
	}
	if !db.Migrator().HasTable(&models.ProductDashboardUserSettings{}) {
		t.Error("table should exist after ensureDashboardTable")
	}
}

func TestEnsureDashboardTableAlreadyExists(t *testing.T) {
	db := newCmdTestDB(t, &models.ProductDashboardUserSettings{})

	if err := ensureDashboardTable(db); err != nil {
		t.Fatalf("ensureDashboardTable failed: %v", err)
	}
	if !db.Migrator().HasTable(&models.ProductDashboardUserSettings{}) {
		t.Error("table should exist")
	}
}
