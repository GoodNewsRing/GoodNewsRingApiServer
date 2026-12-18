package services

import (
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

func svc3SetupTasks(t *testing.T) (*ScheduledTaskService, *gorm.DB) {
	t.Helper()
	db := setupTestDBForService3(t,
		&models.ScheduledTask{},
		&models.ScheduledTaskLog{},
		&models.Metric{},
	)
	return NewScheduledTaskService(), db
}

func svc3SeedTasks(t *testing.T, db *gorm.DB) {
	t.Helper()
	tasks := []models.ScheduledTask{
		{Name: "gh-1", Type: models.TaskTypeGitHubSync, CronExpr: "0 */5 * * * *", Status: models.TaskStatusActive},
		{Name: "gh-2", Type: models.TaskTypeGitHubSync, CronExpr: "0 */5 * * * *", Status: models.TaskStatusError},
		{Name: "http", Type: models.TaskTypeHttpPullBatch, CronExpr: "0 */5 * * * *", Status: models.TaskStatusActive},
		{Name: "log", Type: models.TaskTypeLogCleanup, CronExpr: "0 0 2 * * *", Status: models.TaskStatusInactive},
	}
	for i := range tasks {
		svc3MustCreate(t, db, &tasks[i])
	}
}

func TestGetTaskListDefaultsAndFilters(t *testing.T) {
	svc, db := svc3SetupTasks(t)
	svc3SeedTasks(t, db)

	cases := []struct {
		name      string
		req       TaskListRequest
		wantTotal int64
		wantPage  int
		wantSize  int
	}{
		{"defaults", TaskListRequest{}, 4, 1, 20},
		{"negative page", TaskListRequest{Page: -1, PageSize: -5}, 4, 1, 20},
		{"page size capped", TaskListRequest{PageSize: 1000}, 4, 1, 100},
		{"status filter active", TaskListRequest{Status: models.TaskStatusActive}, 2, 1, 20},
		{"type filter", TaskListRequest{Type: models.TaskTypeGitHubSync}, 2, 1, 20},
		{"status+type", TaskListRequest{Status: models.TaskStatusError, Type: models.TaskTypeGitHubSync}, 1, 1, 20},
		{"page 2", TaskListRequest{Page: 2, PageSize: 2}, 4, 2, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := svc.GetTaskList(tc.req)
			if err != nil {
				t.Fatalf("GetTaskList: %v", err)
			}
			if resp.Total != tc.wantTotal || resp.Page != tc.wantPage || resp.PageSize != tc.wantSize {
				t.Fatalf("unexpected resp: total=%d page=%d size=%d", resp.Total, resp.Page, resp.PageSize)
			}
			wantPages := int((tc.wantTotal + int64(tc.wantSize) - 1) / int64(tc.wantSize))
			if resp.TotalPages != wantPages {
				t.Fatalf("total pages = %d want %d", resp.TotalPages, wantPages)
			}
			if resp.Tasks == nil {
				t.Fatalf("tasks should not be nil")
			}
		})
	}
}

func TestGetTaskListDBError(t *testing.T) {
	setupClosedDBForService3(t)
	_, err := NewScheduledTaskService().GetTaskList(TaskListRequest{})
	if err == nil {
		t.Fatalf("expected error with closed DB")
	}
}

func TestGetTaskStats(t *testing.T) {
	svc, db := svc3SetupTasks(t)
	svc3SeedTasks(t, db)

	now := time.Now()
	logs := []models.ScheduledTaskLog{
		{TaskID: 1, Status: "success", StartTime: now, EndTime: now},
		{TaskID: 1, Status: "error", StartTime: now, EndTime: now},
		{TaskID: 2, Status: "success", StartTime: now.AddDate(0, 0, -10), EndTime: now},
	}
	for i := range logs {
		svc3MustCreate(t, db, &logs[i])
	}
	// 今日统计基于 created_at，把过期日志的创建时间调到 10 天前
	if err := db.Model(&models.ScheduledTaskLog{}).Where("id = ?", logs[2].ID).
		Update("created_at", now.AddDate(0, 0, -10)).Error; err != nil {
		t.Fatalf("failed to age log: %v", err)
	}

	stats, err := svc.GetTaskStats()
	if err != nil {
		t.Fatalf("GetTaskStats: %v", err)
	}
	if stats["total_tasks"].(int64) != 4 {
		t.Fatalf("total_tasks=%v", stats["total_tasks"])
	}
	if stats["active_tasks"].(int64) != 2 {
		t.Fatalf("active_tasks=%v", stats["active_tasks"])
	}
	if stats["error_tasks"].(int64) != 1 {
		t.Fatalf("error_tasks=%v", stats["error_tasks"])
	}
	if stats["today_executions"].(int64) != 2 {
		t.Fatalf("today_executions=%v want 2", stats["today_executions"])
	}
	if stats["today_successes"].(int64) != 1 {
		t.Fatalf("today_successes=%v want 1", stats["today_successes"])
	}
}

func TestGetTaskStatsDBError(t *testing.T) {
	setupClosedDBForService3(t)
	if _, err := NewScheduledTaskService().GetTaskStats(); err == nil {
		t.Fatalf("expected error with closed DB")
	}
}

func TestStartOfLocalDay(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	in := time.Date(2026, 12, 1, 3, 30, 0, 0, loc)
	got := startOfLocalDay(in)
	want := time.Date(2026, 12, 1, 0, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("startOfLocalDay = %v want %v", got, want)
	}
}

func TestGetGitHubTaskStats(t *testing.T) {
	svc, db := svc3SetupTasks(t)
	g1 := models.ScheduledTask{Name: "gh-1", Type: models.TaskTypeGitHubSync, CronExpr: "0 */5 * * * *", Status: models.TaskStatusActive}
	g2 := models.ScheduledTask{Name: "http", Type: models.TaskTypeHttpPullBatch, CronExpr: "0 */5 * * * *", Status: models.TaskStatusActive}
	svc3MustCreate(t, db, &g1)
	svc3MustCreate(t, db, &g2)

	now := time.Now()
	for _, l := range []models.ScheduledTaskLog{
		{TaskID: g1.ID, Status: "success", StartTime: now, EndTime: now},
		{TaskID: g1.ID, Status: "error", StartTime: now, EndTime: now},
		{TaskID: g2.ID, Status: "success", StartTime: now, EndTime: now},
	} {
		l := l
		svc3MustCreate(t, db, &l)
	}

	stats, err := svc.GetGitHubTaskStats()
	if err != nil {
		t.Fatalf("GetGitHubTaskStats: %v", err)
	}
	if stats["total_executions"].(int64) != 2 || stats["success_count"].(int64) != 1 || stats["error_count"].(int64) != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestGetGitHubTaskStatsDBError(t *testing.T) {
	setupClosedDBForService3(t)
	if _, err := NewScheduledTaskService().GetGitHubTaskStats(); err == nil {
		t.Fatalf("expected error")
	}
}

func TestGetTaskByID(t *testing.T) {
	svc, db := svc3SetupTasks(t)
	svc3SeedTasks(t, db)

	task, err := svc.GetTaskByID(1)
	if err != nil {
		t.Fatalf("GetTaskByID: %v", err)
	}
	if task.Name != "gh-1" {
		t.Fatalf("unexpected task: %+v", task)
	}
	if _, err := svc.GetTaskByID(9999); err == nil {
		t.Fatalf("expected not found error")
	}
}

func TestGetTaskLogs(t *testing.T) {
	svc, db := svc3SetupTasks(t)
	svc3SeedTasks(t, db)
	now := time.Now()
	for i := 0; i < 5; i++ {
		svc3MustCreate(t, db, &models.ScheduledTaskLog{
			TaskID: 1, Status: "success",
			StartTime: now.Add(time.Duration(i) * time.Minute), EndTime: now,
		})
	}

	// 默认分页
	res, err := svc.GetTaskLogs(1, 0, 0, nil)
	if err != nil {
		t.Fatalf("GetTaskLogs: %v", err)
	}
	if res["total"].(int64) != 5 || res["page"].(int) != 1 || res["page_size"].(int) != 20 {
		t.Fatalf("unexpected: %+v", res)
	}

	// pageSize 上限
	res, err = svc.GetTaskLogs(1, 1, 1000, nil)
	if err != nil {
		t.Fatalf("GetTaskLogs: %v", err)
	}
	if res["page_size"].(int) != 100 {
		t.Fatalf("page_size not capped: %v", res["page_size"])
	}

	// logID 过滤
	var firstLog models.ScheduledTaskLog
	db.Where("task_id = ?", 1).Order("id ASC").First(&firstLog)
	id := firstLog.ID
	res, err = svc.GetTaskLogs(1, 1, 20, &id)
	if err != nil {
		t.Fatalf("GetTaskLogs: %v", err)
	}
	if res["total"].(int64) != 1 {
		t.Fatalf("logID filter total=%v", res["total"])
	}

	// 第二页
	res, err = svc.GetTaskLogs(1, 2, 2, nil)
	if err != nil {
		t.Fatalf("GetTaskLogs: %v", err)
	}
	if res["total_pages"].(int) != 3 {
		t.Fatalf("total_pages=%v", res["total_pages"])
	}
}

func TestGetTaskLogsDBError(t *testing.T) {
	setupClosedDBForService3(t)
	if _, err := NewScheduledTaskService().GetTaskLogs(1, 0, 0, nil); err == nil {
		t.Fatalf("expected error")
	}
}

func TestGetGitHubTaskLogs(t *testing.T) {
	svc, db := svc3SetupTasks(t)
	gh := models.ScheduledTask{Name: "gh", Type: models.TaskTypeGitHubSync, CronExpr: "0 */5 * * * *", Status: models.TaskStatusActive}
	other := models.ScheduledTask{Name: "http", Type: models.TaskTypeHttpPullBatch, CronExpr: "0 */5 * * * *", Status: models.TaskStatusActive}
	svc3MustCreate(t, db, &gh)
	svc3MustCreate(t, db, &other)
	now := time.Now()
	for i := 0; i < 3; i++ {
		svc3MustCreate(t, db, &models.ScheduledTaskLog{TaskID: gh.ID, Status: "success", StartTime: now, EndTime: now})
	}
	svc3MustCreate(t, db, &models.ScheduledTaskLog{TaskID: other.ID, Status: "success", StartTime: now, EndTime: now})

	res, err := svc.GetGitHubTaskLogs(0, 0)
	if err != nil {
		t.Fatalf("GetGitHubTaskLogs: %v", err)
	}
	if res["total"].(int64) != 3 {
		t.Fatalf("total=%v want 3", res["total"])
	}
	if res["page"].(int) != 1 || res["page_size"].(int) != 20 {
		t.Fatalf("defaults wrong: %+v", res)
	}

	res, err = svc.GetGitHubTaskLogs(1, 1000)
	if err != nil {
		t.Fatalf("GetGitHubTaskLogs: %v", err)
	}
	if res["page_size"].(int) != 100 {
		t.Fatalf("cap wrong: %v", res["page_size"])
	}
}

func TestGetGitHubTaskLogsDBError(t *testing.T) {
	setupClosedDBForService3(t)
	if _, err := NewScheduledTaskService().GetGitHubTaskLogs(1, 20); err == nil {
		t.Fatalf("expected error")
	}
}

func TestInitializeDefaultTasksIdempotent(t *testing.T) {
	svc, db := svc3SetupTasks(t)

	// 插入一条旧任务用于验证清理
	old := models.ScheduledTask{Name: "legacy-single", Type: "http_pull", CronExpr: "* * * * * *", Status: models.TaskStatusActive}
	svc3MustCreate(t, db, &old)

	if err := svc.InitializeDefaultTasks(); err != nil {
		t.Fatalf("InitializeDefaultTasks: %v", err)
	}

	var count int64
	db.Model(&models.ScheduledTask{}).Count(&count)
	// 4 个系统默认（GitHub 同步 / 日志清理 / 每日摘要 / 游客重置）+ 1 个 HTTP 批量。
	// 只断言「幂等」（重复初始化不产生重复任务），具体数量随新增任务类型变化。
	if count != 5 {
		t.Fatalf("task count = %d want 5", count)
	}

	var oldCount int64
	db.Model(&models.ScheduledTask{}).Where("name = ?", "legacy-single").Count(&oldCount)
	if oldCount != 0 {
		t.Fatalf("legacy task not deleted (visible via default scope)")
	}
	var legacy models.ScheduledTask
	if err := db.Unscoped().Where("name = ?", "legacy-single").First(&legacy).Error; err != nil {
		t.Fatalf("legacy row should remain soft-deleted: %v", err)
	}
	if !legacy.DeletedAt.Valid {
		t.Fatalf("legacy task should be soft-deleted")
	}

	// 幂等：再次调用不新增
	if err := svc.InitializeDefaultTasks(); err != nil {
		t.Fatalf("second InitializeDefaultTasks: %v", err)
	}
	db.Model(&models.ScheduledTask{}).Count(&count)
	if count != 5 {
		t.Fatalf("task count after second call = %d", count)
	}
}

func TestInitializeDefaultTasksDBError(t *testing.T) {
	setupClosedDBForService3(t)
	if err := NewScheduledTaskService().InitializeDefaultTasks(); err == nil {
		t.Fatalf("expected error")
	}
}

func TestGenerateCronFromInterval(t *testing.T) {
	svc := NewScheduledTaskService()
	cases := []struct {
		in   time.Duration
		want string
	}{
		{30 * time.Second, "*/30 * * * * *"},
		{59 * time.Second, "*/59 * * * * *"},
		{time.Minute, "0 */1 * * * *"},
		{30 * time.Minute, "0 */30 * * * *"},
		{time.Hour, "0 0 */1 * * *"},
		{5 * time.Hour, "0 0 */5 * * *"},
	}
	for _, tc := range cases {
		if got := svc.generateCronFromInterval(tc.in); got != tc.want {
			t.Fatalf("generateCronFromInterval(%v) = %q want %q", tc.in, got, tc.want)
		}
	}
}

func TestValidateCronExpression(t *testing.T) {
	svc := NewScheduledTaskService()
	cases := []struct {
		name    string
		expr    string
		wantErr bool
	}{
		{"valid 6 fields", "0 */5 * * * *", false},
		{"valid seconds", "*/10 * * * * *", false},
		{"5 fields rejected", "*/5 * * * *", true},
		{"7 fields rejected", "0 0 0 * * * *", true},
		{"empty", "", true},
		{"bad field", "0 0 0 0 0 abc", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := svc.validateCronExpression(tc.expr)
			if (err != nil) != tc.wantErr {
				t.Fatalf("validateCronExpression(%q) err=%v wantErr=%v", tc.expr, err, tc.wantErr)
			}
		})
	}
}

func TestUpdateTaskCron(t *testing.T) {
	svc, db := svc3SetupTasks(t)
	svc3SeedTasks(t, db)

	if err := svc.UpdateTaskCron(1, "0 0 3 * * *"); err != nil {
		t.Fatalf("UpdateTaskCron: %v", err)
	}
	var task models.ScheduledTask
	db.First(&task, 1)
	if task.CronExpr != "0 0 3 * * *" {
		t.Fatalf("cron not updated: %s", task.CronExpr)
	}
	if task.NextRunAt == nil {
		t.Fatalf("NextRunAt not set")
	}

	if err := svc.UpdateTaskCron(1, "bad cron"); err == nil {
		t.Fatalf("expected cron validation error")
	}
	if err := svc.UpdateTaskCron(9999, "0 0 3 * * *"); err == nil {
		t.Fatalf("expected not found error")
	}
}

func TestDeleteTask(t *testing.T) {
	svc, db := svc3SetupTasks(t)
	svc3SeedTasks(t, db)

	if err := svc.DeleteTask(1); err != nil {
		t.Fatalf("DeleteTask: %v", err)
	}
	var count int64
	db.Model(&models.ScheduledTask{}).Where("id = ?", 1).Count(&count)
	if count != 0 {
		t.Fatalf("task still visible after delete")
	}
	// DeleteTask 是软删除
	var softDeleted models.ScheduledTask
	if err := db.Unscoped().First(&softDeleted, 1).Error; err != nil {
		t.Fatalf("expected soft-deleted row: %v", err)
	}
	if !softDeleted.DeletedAt.Valid {
		t.Fatalf("task should be soft-deleted")
	}

	if err := svc.DeleteTask(9999); err == nil {
		t.Fatalf("expected error for missing task")
	}
}

func TestReloadSchedulerWithoutGlobal(t *testing.T) {
	svc, _ := svc3SetupTasks(t)
	SetGlobalScheduler(nil)
	if err := svc.reloadScheduler(); err != nil {
		t.Fatalf("reloadScheduler should be nil when no scheduler: %v", err)
	}
}

func TestClearTaskLogs(t *testing.T) {
	svc, db := svc3SetupTasks(t)
	svc3SeedTasks(t, db)
	now := time.Now()
	for i := 0; i < 3; i++ {
		svc3MustCreate(t, db, &models.ScheduledTaskLog{TaskID: 1, Status: "success", StartTime: now, EndTime: now})
	}
	svc3MustCreate(t, db, &models.ScheduledTaskLog{TaskID: 2, Status: "success", StartTime: now, EndTime: now})

	if err := svc.ClearTaskLogs(1); err != nil {
		t.Fatalf("ClearTaskLogs: %v", err)
	}
	var count int64
	db.Model(&models.ScheduledTaskLog{}).Where("task_id = ?", 1).Count(&count)
	if count != 0 {
		t.Fatalf("task 1 logs remain: %d", count)
	}
	db.Model(&models.ScheduledTaskLog{}).Where("task_id = ?", 2).Count(&count)
	if count != 1 {
		t.Fatalf("task 2 logs deleted unexpectedly")
	}
	if err := svc.ClearTaskLogs(9999); err == nil {
		t.Fatalf("expected error")
	}

	// 关闭 DB 触发删除错误
	setupClosedDBForService3(t)
	if err := NewScheduledTaskService().ClearTaskLogs(1); err == nil {
		t.Fatalf("expected error with closed db")
	}
}

func TestClearAllGitHubTaskLogs(t *testing.T) {
	svc, db := svc3SetupTasks(t)
	svc3SeedTasks(t, db)
	now := time.Now()
	for _, taskID := range []uint{1, 2, 3} {
		svc3MustCreate(t, db, &models.ScheduledTaskLog{TaskID: taskID, Status: "success", StartTime: now, EndTime: now})
	}

	if err := svc.ClearAllGitHubTaskLogs(); err != nil {
		t.Fatalf("ClearAllGitHubTaskLogs: %v", err)
	}
	var count int64
	db.Model(&models.ScheduledTaskLog{}).Count(&count)
	if count != 1 {
		t.Fatalf("remaining logs = %d want 1 (http task)", count)
	}
	db.Model(&models.ScheduledTaskLog{}).Where("task_id = ?", 3).Count(&count)
	if count != 1 {
		t.Fatalf("non-github logs deleted")
	}
}

func TestClearAllGitHubTaskLogsDBError(t *testing.T) {
	setupClosedDBForService3(t)
	if err := NewScheduledTaskService().ClearAllGitHubTaskLogs(); err == nil {
		t.Fatalf("expected error")
	}
}

func TestCleanupOldTaskLogs(t *testing.T) {
	svc, db := svc3SetupTasks(t)
	now := time.Now()
	svc3MustCreate(t, db, &models.ScheduledTaskLog{TaskID: 1, Status: "success", StartTime: now, EndTime: now})
	oldLog := models.ScheduledTaskLog{TaskID: 1, Status: "success", StartTime: now, EndTime: now}
	svc3MustCreate(t, db, &oldLog)
	if err := db.Model(&models.ScheduledTaskLog{}).Where("id = ?", oldLog.ID).
		Update("created_at", now.AddDate(0, -2, 0)).Error; err != nil {
		t.Fatalf("failed to age log: %v", err)
	}

	deleted, err := svc.CleanupOldTaskLogs()
	if err != nil {
		t.Fatalf("CleanupOldTaskLogs: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted = %d want 1", deleted)
	}
	var count int64
	db.Model(&models.ScheduledTaskLog{}).Count(&count)
	if count != 1 {
		t.Fatalf("remaining = %d", count)
	}
}

func TestCleanupOldTaskLogsDBError(t *testing.T) {
	setupClosedDBForService3(t)
	if _, err := NewScheduledTaskService().CleanupOldTaskLogs(); err == nil {
		t.Fatalf("expected error")
	}
}

func TestScheduledTaskServiceConstructor(t *testing.T) {
	if NewScheduledTaskService() == nil {
		t.Fatalf("nil service")
	}
}

func TestReloadSchedulerErrorPath(t *testing.T) {
	svc, _ := svc3SetupTasks(t)
	// 运行中的调度器 + 关闭的 DB：ReloadTasks 内 loadActiveTasks 失败
	sched := NewTaskSchedulerService()
	if err := sched.Start(); err != nil {
		// 关闭前先启动
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(sched.Stop)
	SetGlobalScheduler(sched)
	t.Cleanup(func() { SetGlobalScheduler(nil) })

	setupClosedDBForService3(t)
	if err := svc.reloadScheduler(); err == nil {
		t.Fatalf("expected reload error with closed db")
	}
}

func TestCreateDefaultTasksFailure(t *testing.T) {
	svc, db := svc3SetupTasks(t)
	// 删除 scheduled_tasks 表后写入默认任务失败
	if err := db.Migrator().DropTable(&models.ScheduledTask{}); err != nil {
		t.Fatalf("drop table: %v", err)
	}
	if err := svc.InitializeDefaultTasks(); err == nil {
		t.Fatalf("expected error when tasks table is missing")
	}
}

func TestUpdateTaskCronSaveError(t *testing.T) {
	svc, db := svc3SetupTasks(t)
	svc3SeedTasks(t, db)
	// 删除 UpdatedAt 列不影响；用关闭 DB 触发 Save 错误
	setupClosedDBForService3(t)
	if err := svc.UpdateTaskCron(1, "0 0 3 * * *"); err == nil {
		t.Fatalf("expected save error")
	}
}

func TestDeleteTaskDeleteError(t *testing.T) {
	svc, db := svc3SetupTasks(t)
	svc3SeedTasks(t, db)
	// 软删除使用 UPDATE，关闭 DB 后触发删除错误
	setupClosedDBForService3(t)
	if err := svc.DeleteTask(1); err == nil {
		t.Fatalf("expected delete error")
	}
}

// TestInitializeDefaultTasksDoesNotGrowRows 每次启动不能新增任务行。
//
// 历史缺陷：cleanupLegacyHttpPullTasks 删除「所有非批量任务」，导致每次重启
// 都把系统任务软删再重建，任务表每次启动增长数行（实测演示库积累到 5 条
// daily_digest）。这里连跑三次初始化，断言未软删行数不变。
func TestInitializeDefaultTasksDoesNotGrowRows(t *testing.T) {
	db := newServices1DB(t)
	svc := NewScheduledTaskService()

	if err := svc.InitializeDefaultTasks(); err != nil {
		t.Fatalf("init: %v", err)
	}
	var live1, total1 int64
	db.Model(&models.ScheduledTask{}).Count(&live1)
	db.Unscoped().Model(&models.ScheduledTask{}).Count(&total1)

	for i := 0; i < 2; i++ {
		if err := svc.InitializeDefaultTasks(); err != nil {
			t.Fatalf("re-init: %v", err)
		}
	}
	var live2, total2 int64
	db.Model(&models.ScheduledTask{}).Count(&live2)
	db.Unscoped().Model(&models.ScheduledTask{}).Count(&total2)

	if live1 != live2 {
		t.Fatalf("live task rows changed: %d -> %d", live1, live2)
	}
	if total1 != total2 {
		t.Fatalf("task rows grew on restart: %d -> %d (soft-deleted rows pile up)", total1, total2)
	}
}
