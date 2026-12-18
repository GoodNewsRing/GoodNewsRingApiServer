package handlers

import (
	"net/http"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// ===== ScheduledTaskHandler =====

// ---------- GetTaskList ----------

func TestH2GetTaskListEmpty(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("GET", "/api/scheduled-tasks")
	h.GetTaskList(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["success"] != true || body["data"] == nil {
		t.Fatalf("unexpected response: %v", body)
	}
}

func TestH2GetTaskListBadQuery(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScheduledTaskHandler()
	// page 非数字，ShouldBindQuery 失败。
	c, w := h2NewContext("GET", "/api/scheduled-tasks?page=not-a-number")
	h.GetTaskList(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetTaskListFiltered(t *testing.T) {
	db := setupTestDBForH2(t)
	h2CreateScheduledTask(t, db, "active", models.TaskTypeGitHubSync, models.TaskStatusActive)
	h2CreateScheduledTask(t, db, "inactive", models.TaskTypeLogCleanup, models.TaskStatusInactive)
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("GET", "/api/scheduled-tasks?status=active&type=github_sync")
	h.GetTaskList(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	data, _ := body["data"].(map[string]interface{})
	tasks, _ := data["tasks"].([]interface{})
	if len(tasks) != 1 {
		t.Fatalf("unexpected tasks: %v", data["tasks"])
	}
}

func TestH2GetTaskListDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "scheduled_tasks")
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("GET", "/api/scheduled-tasks")
	h.GetTaskList(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- GetTaskByID ----------

func TestH2GetTaskByIDBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("GET", "/api/scheduled-tasks/abc")
	h2SetParams(c, "task_id", "abc")
	h.GetTaskByID(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetTaskByIDNotFound(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("GET", "/api/scheduled-tasks/999")
	h2SetParams(c, "task_id", "999")
	h.GetTaskByID(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2GetTaskByIDSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	task := h2CreateScheduledTask(t, db, "t", models.TaskTypeGitHubSync, models.TaskStatusActive)
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("GET", "/api/scheduled-tasks/1")
	h2SetParams(c, "task_id", h2UintStr(task.ID))
	h.GetTaskByID(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

// ---------- GetTaskStats / GetGitHubTaskStats ----------

func TestH2GetTaskStatsSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	h2CreateScheduledTask(t, db, "active", models.TaskTypeGitHubSync, models.TaskStatusActive)
	h2CreateScheduledTask(t, db, "error", models.TaskTypeGitHubSync, models.TaskStatusError)
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("GET", "/api/scheduled-tasks/stats")
	h.GetTaskStats(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	data, _ := body["data"].(map[string]interface{})
	if data["total_tasks"] != float64(2) {
		t.Fatalf("unexpected stats: %v", data)
	}
}

func TestH2GetTaskStatsDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "scheduled_tasks")
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("GET", "/api/scheduled-tasks/stats")
	h.GetTaskStats(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2GetGitHubTaskStatsSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	task := h2CreateScheduledTask(t, db, "gh", models.TaskTypeGitHubSync, models.TaskStatusActive)
	h2CreateTaskLog(t, db, task.ID, "success")
	h2CreateTaskLog(t, db, task.ID, "error")
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("GET", "/api/scheduled-tasks/github/stats")
	h.GetGitHubTaskStats(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	data, _ := body["data"].(map[string]interface{})
	if data["total_executions"] != float64(2) {
		t.Fatalf("unexpected stats: %v", data)
	}
}

func TestH2GetGitHubTaskStatsDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "scheduled_task_logs")
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("GET", "/api/scheduled-tasks/github/stats")
	h.GetGitHubTaskStats(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- GetTaskLogs ----------

func TestH2GetTaskLogsBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("GET", "/api/scheduled-tasks/abc/logs")
	h2SetParams(c, "task_id", "abc")
	h.GetTaskLogs(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetTaskLogsBadLogID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("GET", "/api/scheduled-tasks/1/logs?log_id=abc")
	h2SetParams(c, "task_id", "1")
	h.GetTaskLogs(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetTaskLogsSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	task := h2CreateScheduledTask(t, db, "t", models.TaskTypeGitHubSync, models.TaskStatusActive)
	log := h2CreateTaskLog(t, db, task.ID, "success")
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("GET", "/api/scheduled-tasks/1/logs?page=0&page_size=0")
	h2SetParams(c, "task_id", h2UintStr(task.ID))
	h.GetTaskLogs(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	data, _ := body["data"].(map[string]interface{})
	if data["total"] != float64(1) || data["page"] != float64(1) || data["page_size"] != float64(20) {
		t.Fatalf("unexpected data: %v", data)
	}
	// 带 log_id 过滤。
	c2, w2 := h2NewContext("GET", "/api/scheduled-tasks/1/logs?log_id="+h2UintStr(log.ID))
	h2SetParams(c2, "task_id", h2UintStr(task.ID))
	h.GetTaskLogs(c2)
	h2ExpectStatus(t, w2, http.StatusOK)
}

func TestH2GetTaskLogsDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "scheduled_task_logs")
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("GET", "/api/scheduled-tasks/1/logs")
	h2SetParams(c, "task_id", "1")
	h.GetTaskLogs(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- GetGitHubTaskLogs ----------

func TestH2GetGitHubTaskLogsSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	ghTask := h2CreateScheduledTask(t, db, "gh", models.TaskTypeGitHubSync, models.TaskStatusActive)
	other := h2CreateScheduledTask(t, db, "other", models.TaskTypeLogCleanup, models.TaskStatusActive)
	h2CreateTaskLog(t, db, ghTask.ID, "success")
	h2CreateTaskLog(t, db, other.ID, "success")
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("GET", "/api/scheduled-tasks/github/logs?page=2&page_size=500")
	h.GetGitHubTaskLogs(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	data, _ := body["data"].(map[string]interface{})
	if data["total"] != float64(1) {
		t.Fatalf("expected only github logs, got %v", data)
	}
	if data["page_size"] != float64(100) {
		t.Fatalf("page_size not clamped: %v", data)
	}
}

func TestH2GetGitHubTaskLogsDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "scheduled_task_logs")
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("GET", "/api/scheduled-tasks/github/logs")
	h.GetGitHubTaskLogs(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- UpdateTaskCron ----------

func TestH2UpdateTaskCronBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScheduledTaskHandler()
	c, w := h2NewJSONContext("PUT", "/api/scheduled-tasks/abc", `{"cron_expr":"0 0 * * * *"}`)
	h2SetParams(c, "task_id", "abc")
	h.UpdateTaskCron(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UpdateTaskCronBadJSON(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScheduledTaskHandler()
	c, w := h2NewJSONContext("PUT", "/api/scheduled-tasks/1", `{`)
	h2SetParams(c, "task_id", "1")
	h.UpdateTaskCron(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UpdateTaskCronMissingField(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScheduledTaskHandler()
	c, w := h2NewJSONContext("PUT", "/api/scheduled-tasks/1", `{}`)
	h2SetParams(c, "task_id", "1")
	h.UpdateTaskCron(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UpdateTaskCronInvalidExpr(t *testing.T) {
	db := setupTestDBForH2(t)
	task := h2CreateScheduledTask(t, db, "t", models.TaskTypeGitHubSync, models.TaskStatusActive)
	h := NewScheduledTaskHandler()
	c, w := h2NewJSONContext("PUT", "/api/scheduled-tasks/1", `{"cron_expr":"bad"}`)
	h2SetParams(c, "task_id", h2UintStr(task.ID))
	h.UpdateTaskCron(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2UpdateTaskCronNotFound(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScheduledTaskHandler()
	c, w := h2NewJSONContext("PUT", "/api/scheduled-tasks/999", `{"cron_expr":"0 0 * * * *"}`)
	h2SetParams(c, "task_id", "999")
	h.UpdateTaskCron(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2UpdateTaskCronSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	task := h2CreateScheduledTask(t, db, "t", models.TaskTypeGitHubSync, models.TaskStatusActive)
	h := NewScheduledTaskHandler()
	c, w := h2NewJSONContext("PUT", "/api/scheduled-tasks/1", `{"cron_expr":"0 0 1 * * *"}`)
	h2SetParams(c, "task_id", h2UintStr(task.ID))
	h.UpdateTaskCron(c)
	h2ExpectStatus(t, w, http.StatusOK)
	// 验证 cron 已更新。
	var updated models.ScheduledTask
	if err := db.First(&updated, task.ID).Error; err != nil {
		t.Fatalf("reload task: %v", err)
	}
	if updated.CronExpr != "0 0 1 * * *" {
		t.Fatalf("cron not updated: %q", updated.CronExpr)
	}
}

// ---------- DeleteTask ----------

func TestH2DeleteTaskBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("DELETE", "/api/scheduled-tasks/abc")
	h2SetParams(c, "task_id", "abc")
	h.DeleteTask(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2DeleteTaskNotFound(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("DELETE", "/api/scheduled-tasks/999")
	h2SetParams(c, "task_id", "999")
	h.DeleteTask(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2DeleteTaskSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	task := h2CreateScheduledTask(t, db, "t", models.TaskTypeGitHubSync, models.TaskStatusActive)
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("DELETE", "/api/scheduled-tasks/1")
	h2SetParams(c, "task_id", h2UintStr(task.ID))
	h.DeleteTask(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

func TestH2DeleteTaskDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	task := h2CreateScheduledTask(t, db, "t", models.TaskTypeGitHubSync, models.TaskStatusActive)
	h2AbortTrigger(t, db, "scheduled_tasks", "UPDATE")
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("DELETE", "/api/scheduled-tasks/1")
	h2SetParams(c, "task_id", h2UintStr(task.ID))
	h.DeleteTask(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- ClearTaskLogs ----------

func TestH2ClearTaskLogsBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("DELETE", "/api/scheduled-tasks/abc/logs")
	h2SetParams(c, "task_id", "abc")
	h.ClearTaskLogs(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2ClearTaskLogsNotFound(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("DELETE", "/api/scheduled-tasks/999/logs")
	h2SetParams(c, "task_id", "999")
	h.ClearTaskLogs(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2ClearTaskLogsSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	task := h2CreateScheduledTask(t, db, "t", models.TaskTypeGitHubSync, models.TaskStatusActive)
	h2CreateTaskLog(t, db, task.ID, "success")
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("DELETE", "/api/scheduled-tasks/1/logs")
	h2SetParams(c, "task_id", h2UintStr(task.ID))
	h.ClearTaskLogs(c)
	h2ExpectStatus(t, w, http.StatusOK)
	var count int64
	if err := db.Model(&models.ScheduledTaskLog{}).Where("task_id = ?", task.ID).Count(&count).Error; err != nil {
		t.Fatalf("count logs: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected logs cleared, got %d", count)
	}
}

// ---------- ClearAllGitHubTaskLogs ----------

func TestH2ClearAllGitHubTaskLogsSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	gh := h2CreateScheduledTask(t, db, "gh", models.TaskTypeGitHubSync, models.TaskStatusActive)
	other := h2CreateScheduledTask(t, db, "o", models.TaskTypeLogCleanup, models.TaskStatusActive)
	h2CreateTaskLog(t, db, gh.ID, "success")
	h2CreateTaskLog(t, db, other.ID, "success")
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("DELETE", "/api/scheduled-tasks/github/logs")
	h.ClearAllGitHubTaskLogs(c)
	h2ExpectStatus(t, w, http.StatusOK)
	var ghLogs int64
	if err := db.Model(&models.ScheduledTaskLog{}).Where("task_id = ?", gh.ID).Count(&ghLogs).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if ghLogs != 0 {
		t.Fatalf("expected github logs cleared, got %d", ghLogs)
	}
	var otherLogs int64
	if err := db.Model(&models.ScheduledTaskLog{}).Where("task_id = ?", other.ID).Count(&otherLogs).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if otherLogs != 1 {
		t.Fatalf("non-github logs should remain, got %d", otherLogs)
	}
}

func TestH2ClearAllGitHubTaskLogsDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "scheduled_task_logs")
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("DELETE", "/api/scheduled-tasks/github/logs")
	h.ClearAllGitHubTaskLogs(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- CleanupOldTaskLogs ----------

func TestH2CleanupOldTaskLogsSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	task := h2CreateScheduledTask(t, db, "t", models.TaskTypeGitHubSync, models.TaskStatusActive)
	old := models.ScheduledTaskLog{
		TaskID:    task.ID,
		Status:    "success",
		StartTime: time.Now().AddDate(0, -2, 0),
		EndTime:   time.Now().AddDate(0, -2, 0),
	}
	if err := db.Create(&old).Error; err != nil {
		t.Fatalf("create old log: %v", err)
	}
	// GORM 会自动填 created_at，这里手动回拨到两个月前。
	if err := db.Model(&models.ScheduledTaskLog{}).Where("id = ?", old.ID).
		Update("created_at", time.Now().AddDate(0, -2, 0)).Error; err != nil {
		t.Fatalf("backdate log: %v", err)
	}
	h2CreateTaskLog(t, db, task.ID, "success")
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("DELETE", "/api/scheduled-tasks/cleanup")
	h.CleanupOldTaskLogs(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	data, _ := body["data"].(map[string]interface{})
	if data["deleted_count"] != float64(1) {
		t.Fatalf("unexpected cleanup result: %v", data)
	}
}

func TestH2CleanupOldTaskLogsDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "scheduled_task_logs")
	h := NewScheduledTaskHandler()
	c, w := h2NewContext("DELETE", "/api/scheduled-tasks/cleanup")
	h.CleanupOldTaskLogs(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}
