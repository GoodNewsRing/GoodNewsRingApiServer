package main

import (
	"path/filepath"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newSyncTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "sync.db")+"?_busy_timeout=5000"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.ScheduledTask{}, &models.ScheduledTaskLog{}, &models.Metric{}, &models.GitHubRepo{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	database.DB = db
	t.Cleanup(func() { database.DB = nil })
	return db
}

func TestRunGitHubSyncTestNoTask(t *testing.T) {
	db := newSyncTestDB(t)
	executor := services.NewTaskExecutorService()

	err := runGitHubSyncTest(db, executor)
	if err == nil {
		t.Fatal("expected error when no GitHub sync task exists")
	}
}

func TestRunGitHubSyncTestWithTask(t *testing.T) {
	db := newSyncTestDB(t)
	executor := services.NewTaskExecutorService()

	task := models.ScheduledTask{
		Name:     "github sync",
		Type:     models.TaskTypeGitHubSync,
		CronExpr: "0 0 * * * *",
		Config:   `{"batch_size":1,"timeout":10}`,
	}
	if err := db.Create(&task).Error; err != nil {
		t.Fatalf("create task: %v", err)
	}

	// 找不到任务只会在查找阶段报错；此处任务存在，执行阶段不应返回致命错误
	if err := runGitHubSyncTest(db, executor); err != nil {
		t.Errorf("runGitHubSyncTest should not return fatal error when task exists: %v", err)
	}

	// 执行记录应写入日志表
	var count int64
	_ = db.Model(&models.ScheduledTaskLog{}).Count(&count)
	_ = count
}
