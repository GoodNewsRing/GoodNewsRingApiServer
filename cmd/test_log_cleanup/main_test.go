package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newCleanupTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "cleanup.db")+"?_busy_timeout=5000"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.ScheduledTaskLog{}, &models.ScheduledTask{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	database.DB = db
	config.AppConfig = &config.Config{LogRetentionDays: 30}
	t.Cleanup(func() { database.DB = nil })
	return db
}

func TestRunLogCleanupTestDeletesOldLogs(t *testing.T) {
	db := newCleanupTestDB(t)
	executor := services.NewTaskExecutorService()

	now := time.Now()
	// 过期日志
	oldLog := models.ScheduledTaskLog{
		TaskID:    1,
		Status:    "success",
		StartTime: now.AddDate(0, 0, -60),
		EndTime:   now.AddDate(0, 0, -60),
		CreatedAt: now.AddDate(0, 0, -60),
	}
	// 新鲜日志
	freshLog := models.ScheduledTaskLog{
		TaskID:    2,
		Status:    "success",
		StartTime: now,
		EndTime:   now,
		CreatedAt: now,
	}
	if err := db.Create(&oldLog).Error; err != nil {
		t.Fatalf("create old log: %v", err)
	}
	if err := db.Create(&freshLog).Error; err != nil {
		t.Fatalf("create fresh log: %v", err)
	}

	runLogCleanupTest(executor)

	var count int64
	db.Model(&models.ScheduledTaskLog{}).Count(&count)
	if count != 1 {
		t.Errorf("expected only fresh log to remain, got %d logs", count)
	}

	var remaining models.ScheduledTaskLog
	if err := db.First(&remaining).Error; err != nil {
		t.Fatalf("query remaining: %v", err)
	}
	if remaining.TaskID != 2 {
		t.Errorf("fresh log should remain, got task id %d", remaining.TaskID)
	}
}

func TestRunLogCleanupTestNoLogs(t *testing.T) {
	// 没有任何日志应走 count==0 分支
	_ = newCleanupTestDB(t)
	runLogCleanupTest(services.NewTaskExecutorService())
}
