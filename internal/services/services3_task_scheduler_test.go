package services

import (
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

func svc3SetupScheduler(t *testing.T) (*TaskSchedulerService, *gorm.DB) {
	t.Helper()
	db := setupTestDBForService3(t, models.GetAllModels()...)
	s := NewTaskSchedulerService()
	// 保证测试结束调度器已停止，避免后台 goroutine 残留
	t.Cleanup(s.Stop)
	return s, db
}

func TestNewTaskSchedulerService(t *testing.T) {
	s, _ := svc3SetupScheduler(t)
	if s.cron == nil || s.executor == nil {
		t.Fatalf("scheduler not initialized: %+v", s)
	}
	if s.IsRunning() {
		t.Fatalf("new scheduler should not be running")
	}
	if got := s.GetRunningTasks(); got != nil {
		t.Fatalf("GetRunningTasks before start should be nil, got %v", got)
	}
}

func TestSchedulerStartStop(t *testing.T) {
	s, db := svc3SetupScheduler(t)
	task := &models.ScheduledTask{Name: "visible", Type: models.TaskTypeLogCleanup, CronExpr: "0 0 20 * * *", Status: models.TaskStatusActive}
	svc3MustCreate(t, db, task)

	if err := s.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !s.IsRunning() {
		t.Fatalf("scheduler should be running")
	}
	if entries := s.GetRunningTasks(); len(entries) != 1 {
		t.Fatalf("entries = %d want 1", len(entries))
	}

	// 重复 Start 不报错也不重复加载
	if err := s.Start(); err != nil {
		t.Fatalf("second Start: %v", err)
	}
	s.Stop()
	if s.IsRunning() {
		t.Fatalf("scheduler should be stopped")
	}
	// 重复 Stop 不报错
	s.Stop()
}

func TestSchedulerStartDBError(t *testing.T) {
	// loadActiveTasks 失败时 Start 返回错误（这里用关闭的 DB 模拟）
	setupClosedDBForService3(t)
	s := NewTaskSchedulerService()
	if err := s.Start(); err == nil {
		t.Fatalf("expected Start error with closed db")
	}
	if s.IsRunning() {
		t.Fatalf("should not be running after failed start")
	}
}

func TestLoadActiveTasksSkipsInvalidCron(t *testing.T) {
	s, db := svc3SetupScheduler(t)
	svc3MustCreate(t, db, &models.ScheduledTask{Name: "ok", Type: models.TaskTypeLogCleanup, CronExpr: "0 0 2 * * *", Status: models.TaskStatusActive})
	svc3MustCreate(t, db, &models.ScheduledTask{Name: "bad", Type: models.TaskTypeLogCleanup, CronExpr: "not-cron", Status: models.TaskStatusActive})
	svc3MustCreate(t, db, &models.ScheduledTask{Name: "inactive", Type: models.TaskTypeLogCleanup, CronExpr: "0 0 2 * * *", Status: models.TaskStatusInactive})

	if err := s.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if entries := s.GetRunningTasks(); len(entries) != 1 {
		t.Fatalf("entries = %d want 1 (only valid active task)", len(entries))
	}
}

func TestAddTaskToCronSetsNextRunAt(t *testing.T) {
	s, db := svc3SetupScheduler(t)
	task := &models.ScheduledTask{Name: "n", Type: models.TaskTypeLogCleanup, CronExpr: "0 0 3 * * *", Status: models.TaskStatusActive}
	svc3MustCreate(t, db, task)

	if err := s.addTaskToCron(*task); err != nil {
		t.Fatalf("addTaskToCron: %v", err)
	}
	// addTaskToCron 接收值拷贝，但会把 NextRunAt 落库到同 ID 记录
	var got models.ScheduledTask
	db.First(&got, task.ID)
	if got.NextRunAt == nil {
		t.Fatalf("NextRunAt not saved")
	}

	bad := models.ScheduledTask{ID: 2, Name: "bad", CronExpr: "bad", Status: models.TaskStatusActive}
	if err := s.addTaskToCron(bad); err == nil {
		t.Fatalf("expected error for invalid cron")
	}
}

func TestExecuteTaskSafelyInactiveTask(t *testing.T) {
	s, db := svc3SetupScheduler(t)
	task := &models.ScheduledTask{Name: "inactive", Type: models.TaskTypeLogCleanup, CronExpr: "0 0 2 * * *", Status: models.TaskStatusInactive}
	svc3MustCreate(t, db, task)

	s.executeTaskSafely(*task)
	// 非活跃任务不执行：没有日志、没有 RunCount 增加
	var logs int64
	db.Model(&models.ScheduledTaskLog{}).Where("task_id = ?", task.ID).Count(&logs)
	if logs != 0 {
		t.Fatalf("inactive task executed, logs=%d", logs)
	}
	var got models.ScheduledTask
	db.First(&got, task.ID)
	if got.RunCount != 0 {
		t.Fatalf("inactive task run count = %d", got.RunCount)
	}
}

func TestExecuteTaskSafelyMissingTask(t *testing.T) {
	s, _ := svc3SetupScheduler(t)
	task := models.ScheduledTask{ID: 9999, Name: "missing", Type: models.TaskTypeLogCleanup, CronExpr: "0 0 2 * * *", Status: models.TaskStatusActive}
	s.executeTaskSafely(task) // 不 panic、不执行
}

func TestExecuteTaskSafelyActiveTask(t *testing.T) {
	s, db := svc3SetupScheduler(t)
	task := &models.ScheduledTask{Name: "active", Type: models.TaskTypeLogCleanup, CronExpr: "0 0 2 * * *", Status: models.TaskStatusActive, Config: `{}`}
	svc3MustCreate(t, db, task)

	s.executeTaskSafely(*task)

	var got models.ScheduledTask
	db.First(&got, task.ID)
	if got.RunCount != 1 {
		t.Fatalf("run count = %d", got.RunCount)
	}
	if got.NextRunAt == nil {
		t.Fatalf("NextRunAt not updated after execution")
	}
	var logs int64
	db.Model(&models.ScheduledTaskLog{}).Where("task_id = ?", task.ID).Count(&logs)
	if logs != 1 {
		t.Fatalf("logs = %d want 1", logs)
	}
}

func TestExecuteTaskSafelyInvalidCronAfterRun(t *testing.T) {
	s, db := svc3SetupScheduler(t)
	task := &models.ScheduledTask{Name: "bad-cron", Type: models.TaskTypeLogCleanup, CronExpr: "bad", Status: models.TaskStatusActive, Config: `{}`}
	svc3MustCreate(t, db, task)

	// 任务执行后解析 cron 失败只记录日志，不应 panic
	s.executeTaskSafely(*task)

	var got models.ScheduledTask
	db.First(&got, task.ID)
	if got.RunCount != 1 {
		t.Fatalf("run count = %d", got.RunCount)
	}
	if got.NextRunAt != nil {
		t.Fatalf("NextRunAt should remain nil for invalid cron")
	}
}

func TestReloadTasksNotRunning(t *testing.T) {
	s, db := svc3SetupScheduler(t)
	svc3MustCreate(t, db, &models.ScheduledTask{Name: "ok", Type: models.TaskTypeLogCleanup, CronExpr: "0 0 2 * * *", Status: models.TaskStatusActive})

	// 未运行时 ReloadTasks 直接返回 nil，不加载任务
	if err := s.ReloadTasks(); err != nil {
		t.Fatalf("ReloadTasks (not running): %v", err)
	}
	if s.IsRunning() {
		t.Fatalf("should stay stopped")
	}
}

func TestReloadTasksRunning(t *testing.T) {
	s, db := svc3SetupScheduler(t)
	svc3MustCreate(t, db, &models.ScheduledTask{Name: "a", Type: models.TaskTypeLogCleanup, CronExpr: "0 0 2 * * *", Status: models.TaskStatusActive})
	if err := s.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if entries := s.GetRunningTasks(); len(entries) != 1 {
		t.Fatalf("entries = %d", len(entries))
	}

	// 新增一个活跃任务后 Reload
	svc3MustCreate(t, db, &models.ScheduledTask{Name: "b", Type: models.TaskTypeLogCleanup, CronExpr: "0 0 3 * * *", Status: models.TaskStatusActive})
	if err := s.ReloadTasks(); err != nil {
		t.Fatalf("ReloadTasks: %v", err)
	}
	if entries := s.GetRunningTasks(); len(entries) != 2 {
		t.Fatalf("entries after reload = %d want 2", len(entries))
	}
}

func TestGlobalSchedulerAccessors(t *testing.T) {
	prev := GetGlobalScheduler()
	t.Cleanup(func() { SetGlobalScheduler(prev) })

	s := NewTaskSchedulerService()
	SetGlobalScheduler(s)
	if got := GetGlobalScheduler(); got != s {
		t.Fatalf("after set: unexpected global scheduler %p want %p", got, s)
	}

	SetGlobalScheduler(nil)
	if got := GetGlobalScheduler(); got != nil {
		t.Fatalf("after reset: expected nil, got %p", got)
	}
}

func TestSchedulerRunningStateThreadSafe(t *testing.T) {
	s, _ := svc3SetupScheduler(t)
	if err := s.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	done := make(chan struct{})
	go func() {
		for i := 0; i < 100; i++ {
			_ = s.IsRunning()
			_ = len(s.GetRunningTasks())
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("并发读取超时")
	}
}

// 回归：上一次执行失败（status=error）的任务必须继续被调度。
// 线上「HTTP Pull 批量任务」在一次瞬时拉取失败后状态变 error，调度器用
// IsActive 作闸门，从此每轮都跳过它，所有拉取指标再也没更新过。
func TestExecuteTaskSafelyErrorTaskStillRuns(t *testing.T) {
	s, db := svc3SetupScheduler(t)
	task := &models.ScheduledTask{
		Name: "errored", Type: models.TaskTypeLogCleanup, CronExpr: "0 0 2 * * *",
		Status: models.TaskStatusError, Config: `{}`,
	}
	svc3MustCreate(t, db, task)

	s.executeTaskSafely(*task)

	var got models.ScheduledTask
	db.First(&got, task.ID)
	if got.RunCount != 1 {
		t.Fatalf("error-status task must still run, run count = %d", got.RunCount)
	}
}

// 回归：服务重启时 loadActiveTasks 必须把 error 状态的任务也加回调度器。
func TestLoadActiveTasksIncludesErrorStatus(t *testing.T) {
	s, db := svc3SetupScheduler(t)
	active := &models.ScheduledTask{Name: "a", Type: models.TaskTypeLogCleanup, CronExpr: "0 0 2 * * *", Status: models.TaskStatusActive}
	errored := &models.ScheduledTask{Name: "e", Type: models.TaskTypeLogCleanup, CronExpr: "0 0 2 * * *", Status: models.TaskStatusError}
	inactive := &models.ScheduledTask{Name: "i", Type: models.TaskTypeLogCleanup, CronExpr: "0 0 2 * * *", Status: models.TaskStatusInactive}
	svc3MustCreate(t, db, active)
	svc3MustCreate(t, db, errored)
	svc3MustCreate(t, db, inactive)

	if err := s.loadActiveTasks(); err != nil {
		t.Fatalf("loadActiveTasks: %v", err)
	}
	entries := s.cron.Entries()
	if len(entries) != 2 {
		t.Fatalf("want 2 scheduled entries (active + error), got %d", len(entries))
	}
}
