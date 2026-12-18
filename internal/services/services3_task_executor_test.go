package services

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// setupExecutorForService3 准备 TaskExecutor 依赖的表与配置。
// 使用允许访问本机地址的 HttpPullService 构造，便于用 httptest.Server 做端到端拉取测试。
func setupExecutorForService3(t *testing.T) (*TaskExecutorService, *gorm.DB) {
	t.Helper()
	db := setupTestDBForService3(t, models.GetAllModels()...)
	prev := config.AppConfig
	config.AppConfig = &config.Config{
		ServerPort:       58306,
		LogRetentionDays: 30,
	}
	t.Cleanup(func() { config.AppConfig = prev })
	return &TaskExecutorService{
		githubService:   NewGitHubService(""),
		httpPullService: newHttpPullServiceForTest(),
	}, db
}

func svc3CreateTask(t *testing.T, db *gorm.DB, taskType models.ScheduledTaskType, configJSON string) *models.ScheduledTask {
	t.Helper()
	task := &models.ScheduledTask{
		Name:     "task-" + string(taskType),
		Type:     taskType,
		CronExpr: "0 */5 * * * *",
		Status:   models.TaskStatusActive,
		Config:   configJSON,
	}
	svc3MustCreate(t, db, task)
	return task
}

func TestExecuteTaskUnsupportedType(t *testing.T) {
	svc, db := setupExecutorForService3(t)
	task := svc3CreateTask(t, db, "unknown", "{}")

	err := svc.ExecuteTask(task)
	if err == nil || !strings.Contains(err.Error(), "不支持的任务类型") {
		t.Fatalf("unexpected error: %v", err)
	}

	// 状态与日志仍应记录
	var got models.ScheduledTask
	db.First(&got, task.ID)
	if got.ErrorCount != 1 || got.RunCount != 1 || got.Status != models.TaskStatusError {
		t.Fatalf("unexpected task state: %+v", got)
	}
	var log models.ScheduledTaskLog
	db.Where("task_id = ?", task.ID).First(&log)
	if log.Status != "error" || !strings.Contains(log.Error, "不支持的任务类型") {
		t.Fatalf("unexpected log: %+v", log)
	}
}

func TestExecuteTaskLogCleanup(t *testing.T) {
	cases := []struct {
		name     string
		config   string
		setup    func(t *testing.T, db *gorm.DB)
		wantOut  string
		wantErr  bool
		contains string
	}{
		{
			name:    "invalid config json",
			config:  "not-json",
			wantErr: true, contains: "解析任务配置失败",
		},
		{
			name:    "nothing to clean",
			config:  `{}`,
			wantOut: "无需清理的日志",
		},
		{
			name:    "negative retention falls back to 30",
			config:  `{"retention_days":-5}`,
			wantOut: "无需清理的日志",
		},
		{
			name:   "cleanup deletes old logs",
			config: `{"retention_days":1}`,
			setup: func(t *testing.T, db *gorm.DB) {
				now := time.Now()
				fresh := &models.ScheduledTaskLog{TaskID: 1, Status: "success", StartTime: now, EndTime: now}
				svc3MustCreate(t, db, fresh)
				old := &models.ScheduledTaskLog{TaskID: 1, Status: "success", StartTime: now, EndTime: now}
				svc3MustCreate(t, db, old)
				if err := db.Model(&models.ScheduledTaskLog{}).Where("id = ?", old.ID).
					Update("created_at", now.AddDate(0, 0, -5)).Error; err != nil {
					t.Fatalf("age log: %v", err)
				}
			},
			wantOut: "成功清理 1 条过期日志",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, db := setupExecutorForService3(t)
			task := svc3CreateTask(t, db, models.TaskTypeLogCleanup, tc.config)
			if tc.setup != nil {
				tc.setup(t, db)
			}
			output, err := svc.executeLogCleanupTask(task)
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), tc.contains) {
					t.Fatalf("want %q got %v", tc.contains, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected: %v", err)
			}
			if !strings.Contains(output, tc.wantOut) {
				t.Fatalf("output %q missing %q", output, tc.wantOut)
			}
		})
	}
}

func TestExecuteLogCleanupTaskDBError(t *testing.T) {
	setupClosedDBForService3(t)
	task := &models.ScheduledTask{ID: 1, Type: models.TaskTypeLogCleanup, Config: `{}`}
	svc := NewTaskExecutorService()
	if _, err := svc.executeLogCleanupTask(task); err == nil {
		t.Fatalf("expected error")
	}
}

func TestExecuteGuestDataReset(t *testing.T) {
	svc, db := setupExecutorForService3(t)

	// 没有 Guest 用户
	task := &models.ScheduledTask{ID: 1, Type: models.TaskTypeGuestDataReset, Config: `{}`}
	_, err := svc.executeGuestDataResetTask(task)
	if err == nil || !strings.Contains(err.Error(), "未找到Guest用户") {
		t.Fatalf("unexpected: %v", err)
	}

	guest := &models.User{Username: "Guest", Email: "guest@x.com"}
	svc3MustCreateUser(t, db, guest)
	owner := &models.User{Username: "owner", Email: "owner@x.com"}
	svc3MustCreateUser(t, db, owner)
	other := &models.User{Username: "other", Email: "other@x.com"}
	svc3MustCreateUser(t, db, other)

	// Guest 作为 owner 的产品与关联数据
	guestProduct := &models.Product{Name: "guest-p", OwnerID: guest.ID}
	svc3MustCreateProduct(t, db, guestProduct)
	otherProduct := &models.Product{Name: "other-p", OwnerID: other.ID}
	svc3MustCreateProduct(t, db, otherProduct)

	metric := &models.Metric{ProductID: guestProduct.ID, Name: "m", Type: "custom"}
	svc3MustCreate(t, db, metric)
	otherMetric := &models.Metric{ProductID: otherProduct.ID, Name: "om", Type: "custom"}
	svc3MustCreate(t, db, otherMetric)

	svc3MustCreate(t, db, &models.ProductMember{ProductID: guestProduct.ID, UserID: owner.ID, Role: "member"})
	svc3MustCreate(t, db, &models.ProductMember{ProductID: otherProduct.ID, UserID: guest.ID, Role: "member"})
	svc3MustCreate(t, db, &models.MetricReport{MetricID: metric.ID, ProductID: guestProduct.ID, UserID: guest.ID, Value: 1})
	svc3MustCreate(t, db, &models.MetricReport{MetricID: otherMetric.ID, ProductID: otherProduct.ID, UserID: guest.ID, Value: 2})
	svc3MustCreate(t, db, &models.ProductNotification{ProductID: guestProduct.ID, Name: "n", Type: models.NotificationTypeWebHook})
	svc3MustCreate(t, db, &models.PinnedProduct{UserID: owner.ID, ProductID: guestProduct.ID})
	svc3MustCreate(t, db, &models.PinnedProduct{UserID: guest.ID, ProductID: otherProduct.ID})

	output, err := svc.executeGuestDataResetTask(task)
	if err != nil {
		t.Fatalf("executeGuestDataResetTask: %v", err)
	}
	if !strings.Contains(output, "删除产品 1 个") || !strings.Contains(output, "删除指标 1 个") {
		t.Fatalf("unexpected output: %s", output)
	}

	// 游客产品的上报随产品一起删除；但「真实用户产品上、被系统上报记在 guest 名下」
	// 的记录必须保留——否则每天零点都会把线上大屏的历史曲线删空
	//（2026-12-18 线上实际发生过：Guest 是 id=1，所有系统上报都落进它名下）。
	var reports int64
	db.Model(&models.MetricReport{}).Count(&reports)
	if reports != 1 {
		t.Fatalf("metric reports = %d want 1 (真实产品的上报不能被游客重置删掉)", reports)
	}
	var survivor models.MetricReport
	db.First(&survivor)
	if survivor.ProductID != otherProduct.ID {
		t.Fatalf("保留的上报应属于其他用户的产品，实际 product=%d", survivor.ProductID)
	}

	// 其他产品仍在
	var products int64
	db.Model(&models.Product{}).Count(&products)
	if products != 1 {
		t.Fatalf("products = %d want 1", products)
	}

	// guest 的最后登录时间被刷新
	var refreshed models.User
	db.First(&refreshed, guest.ID)
	if refreshed.LastLoginAt == nil {
		t.Fatalf("LastLoginAt not refreshed")
	}
}

func TestExecuteGuestDataResetDBError(t *testing.T) {
	setupClosedDBForService3(t)
	svc := NewTaskExecutorService()
	task := &models.ScheduledTask{ID: 1, Type: models.TaskTypeGuestDataReset, Config: `{}`}
	if _, err := svc.executeGuestDataResetTask(task); err == nil {
		t.Fatalf("expected error")
	}
}

func TestCleanupOldLogsAndPublic(t *testing.T) {
	svc, db := setupExecutorForService3(t)
	now := time.Now()
	fresh := &models.ScheduledTaskLog{TaskID: 1, Status: "success", StartTime: now, EndTime: now}
	svc3MustCreate(t, db, fresh)
	old := &models.ScheduledTaskLog{TaskID: 1, Status: "success", StartTime: now, EndTime: now}
	svc3MustCreate(t, db, old)
	if err := db.Model(&models.ScheduledTaskLog{}).Where("id = ?", old.ID).
		Update("created_at", now.AddDate(0, 0, -60)).Error; err != nil {
		t.Fatalf("age: %v", err)
	}

	svc.CleanupOldLogsPublic()
	var count int64
	db.Model(&models.ScheduledTaskLog{}).Count(&count)
	if count != 1 {
		t.Fatalf("remaining = %d want 1", count)
	}
}

func TestCleanupOldLogsDefaultRetention(t *testing.T) {
	svc, _ := setupExecutorForService3(t)
	prev := config.AppConfig
	config.AppConfig = &config.Config{LogRetentionDays: 0}
	t.Cleanup(func() { config.AppConfig = prev })

	svc.CleanupOldLogsPublic() // 不应 panic，使用默认 30 天
}

func TestCleanupOldLogsDBError(t *testing.T) {
	setupClosedDBForService3(t)
	NewTaskExecutorService().CleanupOldLogsPublic()
}

func TestRecordDetailedTaskLog(t *testing.T) {
	svc, db := setupExecutorForService3(t)
	start := time.Now()
	end := start.Add(2 * time.Second)
	svc.recordDetailedTaskLog(1, "success", "out", "", start, end)

	var log models.ScheduledTaskLog
	if err := db.First(&log).Error; err != nil {
		t.Fatalf("log not created: %v", err)
	}
	if log.Duration != 2000 || log.Status != "success" || log.Output != "out" {
		t.Fatalf("unexpected log: %+v", log)
	}

	// 关闭 DB：仅记录，不 panic
	setupClosedDBForService3(t)
	NewTaskExecutorService().recordDetailedTaskLog(1, "error", "o", "e", start, end)
}

func TestShouldPullMetric(t *testing.T) {
	svc := NewTaskExecutorService()
	now := time.Now()
	cases := []struct {
		name     string
		lastPull *time.Time
		interval time.Duration
		want     bool
	}{
		{"never pulled", nil, time.Hour, true},
		{"just pulled", &now, time.Hour, false},
		{"interval elapsed", timePtrB(now.Add(-2 * time.Hour)), time.Hour, true},
		{"exactly at boundary", timePtrB(now.Add(-time.Hour)), time.Hour, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := &models.Metric{LastPullAt: tc.lastPull}
			if got := svc.shouldPullMetric(m, tc.interval, now); got != tc.want {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}

func timePtrB(t time.Time) *time.Time { return &t }

func TestExecuteHttpPullBatchTaskNoMetrics(t *testing.T) {
	svc, db := setupExecutorForService3(t)
	task := svc3CreateTask(t, db, models.TaskTypeHttpPullBatch, `{}`)

	output, err := svc.executeHttpPullBatchTask(task)
	if err != nil {
		t.Fatalf("unexpected: %v", err)
	}
	if !strings.Contains(output, "无需处理的指标") {
		t.Fatalf("unexpected output: %s", output)
	}
}

func TestExecuteHttpPullBatchTaskInvalidConfig(t *testing.T) {
	svc, db := setupExecutorForService3(t)
	task := svc3CreateTask(t, db, models.TaskTypeHttpPullBatch, `not-json`)
	if _, err := svc.executeHttpPullBatchTask(task); err == nil ||
		!strings.Contains(err.Error(), "解析任务配置失败") {
		t.Fatalf("expected config error")
	}
}

func TestExecuteHttpPullBatchTaskFiltersAndPulls(t *testing.T) {
	svc, db := setupExecutorForService3(t)

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"value":42}}`))
	}))
	defer apiSrv.Close()

	product := &models.Product{Name: "p", OwnerID: 1}
	svc3MustCreateProduct(t, db, product)

	metricConfig, _ := json.Marshal(map[string]interface{}{
		"mode":              "pull",
		"apiUrl":            apiSrv.URL,
		"responseValuePath": "data.value",
		"pullInterval":      "5min",
	})
	pullMetric := &models.Metric{ProductID: product.ID, Name: "pull", Type: "http_api", Enabled: true, Config: string(metricConfig)}
	svc3MustCreate(t, db, pullMetric)

	// 非 pull 模式（GetHttpPullMetrics 会过滤掉）
	pushCfg, _ := json.Marshal(map[string]string{"mode": "push"})
	svc3MustCreate(t, db, &models.Metric{ProductID: product.ID, Name: "push", Type: "http_api", Enabled: true, Config: string(pushCfg)})
	// 无效 JSON 的指标（GetHttpPullMetrics 会跳过）
	svc3MustCreate(t, db, &models.Metric{ProductID: product.ID, Name: "bad", Type: "http_api", Enabled: true, Config: "bad"})
	// 间隔配置错误
	badIntervalCfg, _ := json.Marshal(map[string]string{"mode": "pull", "pullInterval": "xyz"})
	svc3MustCreate(t, db, &models.Metric{ProductID: product.ID, Name: "bad-interval", Type: "http_api", Enabled: true, Config: string(badIntervalCfg)})

	task := svc3CreateTask(t, db, models.TaskTypeHttpPullBatch, `{"max_concurrency":2}`)

	output, err := svc.executeHttpPullBatchTask(task)
	if err != nil {
		t.Fatalf("executeHttpPullBatchTask: %v", err)
	}
	if !strings.Contains(output, "处理 1 个指标") || !strings.Contains(output, "成功 1 个") {
		t.Fatalf("unexpected output: %s", output)
	}

	var reports []models.MetricReport
	db.Find(&reports)
	if len(reports) != 1 || reports[0].Value != 42 {
		t.Fatalf("unexpected reports: %+v", reports)
	}
	var updated models.Metric
	db.First(&updated, pullMetric.ID)
	if updated.LastPullAt == nil {
		t.Fatalf("LastPullAt not updated")
	}
}

func TestExecuteHttpPullBatchTaskPullFailure(t *testing.T) {
	svc, db := setupExecutorForService3(t)

	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failSrv.Close()

	product := &models.Product{Name: "p", OwnerID: 1}
	svc3MustCreateProduct(t, db, product)
	cfg, _ := json.Marshal(map[string]string{
		"mode":              "pull",
		"apiUrl":            failSrv.URL,
		"responseValuePath": "value",
		"pullInterval":      "5min",
	})
	for i := 0; i < 3; i++ {
		svc3MustCreate(t, db, &models.Metric{ProductID: product.ID, Name: "m", Type: "http_api", Enabled: true, Config: string(cfg)})
	}
	task := svc3CreateTask(t, db, models.TaskTypeHttpPullBatch, `{"max_concurrency":1}`)

	output, err := svc.executeHttpPullBatchTask(task)
	if err == nil || !strings.Contains(err.Error(), "部分HTTP拉取失败") {
		t.Fatalf("expected partial failure, got %v", err)
	}
	if !strings.Contains(output, "失败 3 个") {
		t.Fatalf("unexpected output: %s", output)
	}
}

func TestExecuteHttpPullBatchTaskMoreThanTenErrors(t *testing.T) {
	svc, db := setupExecutorForService3(t)

	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failSrv.Close()

	product := &models.Product{Name: "p", OwnerID: 1}
	svc3MustCreateProduct(t, db, product)
	cfg, _ := json.Marshal(map[string]string{
		"mode":              "pull",
		"apiUrl":            failSrv.URL,
		"responseValuePath": "value",
		"pullInterval":      "5min",
	})
	for i := 0; i < 12; i++ {
		svc3MustCreate(t, db, &models.Metric{ProductID: product.ID, Name: "m", Type: "http_api", Enabled: true, Config: string(cfg)})
	}
	task := svc3CreateTask(t, db, models.TaskTypeHttpPullBatch, `{"max_concurrency":3}`)

	output, err := svc.executeHttpPullBatchTask(task)
	if err == nil {
		t.Fatalf("expected error")
	}
	if !strings.Contains(output, "错误详情(前10个)") || !strings.Contains(output, "...还有 2 个错误") {
		t.Fatalf("error detail truncation missing: %s", output)
	}
}

func TestProcessPullMetricsConcurrentlyMaxConcurrency(t *testing.T) {
	svc, db := setupExecutorForService3(t)

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&svc3ConcurrentTracker, 1)
		time.Sleep(10 * time.Millisecond)
		_, _ = w.Write([]byte(`{"value":1}`))
	}))
	defer apiSrv.Close()

	product := &models.Product{Name: "p", OwnerID: 1}
	svc3MustCreateProduct(t, db, product)
	cfg, _ := json.Marshal(map[string]string{
		"mode":              "pull",
		"apiUrl":            apiSrv.URL,
		"responseValuePath": "value",
		"pullInterval":      "5min",
	})
	var metrics []models.Metric
	for i := 0; i < 4; i++ {
		m := models.Metric{ProductID: product.ID, Name: "m", Type: "http_api", Enabled: true, Config: string(cfg)}
		svc3MustCreate(t, db, &m)
		metrics = append(metrics, m)
	}

	output, err := svc.processPullMetricsConcurrently(metrics, 2, time.Now())
	if err != nil {
		t.Fatalf("unexpected: %v", err)
	}
	if !strings.Contains(output, "处理 4 个指标") || !strings.Contains(output, "成功 4 个") {
		t.Fatalf("unexpected output: %s", output)
	}
}

var svc3ConcurrentTracker int64

func TestExecuteGitHubSyncTaskConfigError(t *testing.T) {
	svc, db := setupExecutorForService3(t)
	task := svc3CreateTask(t, db, models.TaskTypeGitHubSync, `bad-json`)
	if _, err := svc.executeGitHubSyncTask(task); err == nil ||
		!strings.Contains(err.Error(), "解析任务配置失败") {
		t.Fatalf("expected config error")
	}
}

func TestExecuteGitHubSyncTaskNoMetrics(t *testing.T) {
	svc, db := setupExecutorForService3(t)
	task := svc3CreateTask(t, db, models.TaskTypeGitHubSync, `{}`)
	output, err := svc.executeGitHubSyncTask(task)
	if err != nil {
		t.Fatalf("unexpected: %v", err)
	}
	if !strings.Contains(output, "成功 0 个") {
		t.Fatalf("unexpected output: %s", output)
	}
}

func TestExecuteGitHubSyncTaskSkipsNonGithubMetrics(t *testing.T) {
	svc, db := setupExecutorForService3(t)
	product := &models.Product{Name: "p", OwnerID: 1}
	svc3MustCreateProduct(t, db, product)
	// github_% 以外的类型不会进入同步
	svc3MustCreate(t, db, &models.Metric{ProductID: product.ID, Name: "custom", Type: "custom", Enabled: true})
	// disabled 的 github 指标也不会进入
	svc3MustCreate(t, db, &models.Metric{ProductID: product.ID, Name: "gh-disabled", Type: "github_star", Enabled: false})
	task := svc3CreateTask(t, db, models.TaskTypeGitHubSync, `{}`)

	output, err := svc.executeGitHubSyncTask(task)
	if err != nil {
		t.Fatalf("unexpected: %v", err)
	}
	if !strings.Contains(output, "成功 0 个") {
		t.Fatalf("unexpected: %s", output)
	}
}

func TestExecuteGitHubSyncTaskProductMissing(t *testing.T) {
	svc, db := setupExecutorForService3(t)
	// 指标引用不存在的产品
	svc3MustCreate(t, db, &models.Metric{ProductID: 999, Name: "gh", Type: "github_star", Enabled: true})
	task := svc3CreateTask(t, db, models.TaskTypeGitHubSync, `{}`)

	output, err := svc.executeGitHubSyncTask(task)
	if err == nil || !strings.Contains(err.Error(), "部分GitHub同步失败") {
		t.Fatalf("expected partial failure, got %v", err)
	}
	if !strings.Contains(output, "获取产品 999 信息失败") {
		t.Fatalf("unexpected output: %s", output)
	}

	var errorLogs int64
	db.Model(&models.ScheduledTaskLog{}).Where("task_id = ? AND status = ?", task.ID, "error").Count(&errorLogs)
	if errorLogs != 1 {
		t.Fatalf("detail error logs = %d", errorLogs)
	}
}

func TestExecuteGitHubSyncTaskSkipsProductWithoutRepo(t *testing.T) {
	svc, db := setupExecutorForService3(t)
	product := &models.Product{Name: "no-repo", OwnerID: 1}
	svc3MustCreateProduct(t, db, product)
	svc3MustCreate(t, db, &models.Metric{ProductID: product.ID, Name: "gh", Type: "github_star", Enabled: true})
	task := svc3CreateTask(t, db, models.TaskTypeGitHubSync, `{}`)

	output, err := svc.executeGitHubSyncTask(task)
	if err != nil {
		t.Fatalf("unexpected: %v", err)
	}
	if !strings.Contains(output, "成功 0 个") {
		t.Fatalf("unexpected output: %s", output)
	}
	var skipLogs int64
	db.Model(&models.ScheduledTaskLog{}).Where("task_id = ? AND status = ?", task.ID, "success").Count(&skipLogs)
	if skipLogs != 1 {
		t.Fatalf("skip detail log = %d", skipLogs)
	}
}

func TestTaskExecutorConstructor(t *testing.T) {
	svc := NewTaskExecutorService()
	if svc == nil || svc.githubService == nil || svc.httpPullService == nil {
		t.Fatalf("bad constructor: %+v", svc)
	}
}

func TestCleanupOldLogsKeepsWhenConfigNil(t *testing.T) {
	svc, db := setupExecutorForService3(t)
	prev := config.AppConfig
	config.AppConfig = nil
	t.Cleanup(func() { config.AppConfig = prev })

	// 插入一条 100 天前的日志：默认保留 30 天，应被清理
	old := &models.ScheduledTaskLog{TaskID: 1, Status: "success", StartTime: time.Now(), EndTime: time.Now()}
	svc3MustCreate(t, db, old)
	if err := db.Model(&models.ScheduledTaskLog{}).Where("id = ?", old.ID).
		Update("created_at", time.Now().AddDate(0, 0, -100)).Error; err != nil {
		t.Fatalf("age: %v", err)
	}
	svc.CleanupOldLogsPublic()
	var n int64
	db.Model(&models.ScheduledTaskLog{}).Count(&n)
	if n != 0 {
		t.Fatalf("old log not cleaned with nil config: %d", n)
	}
}

func TestExecuteLogCleanupTaskWarningPath(t *testing.T) {
	svc, db := setupExecutorForService3(t)
	// 剩余 0 条日志时也应有「剩余日志」输出
	svc3MustCreate(t, db, &models.ScheduledTaskLog{TaskID: 1, Status: "success", StartTime: time.Now(), EndTime: time.Now()})
	old := &models.ScheduledTaskLog{TaskID: 1, Status: "success", StartTime: time.Now(), EndTime: time.Now()}
	svc3MustCreate(t, db, old)
	if err := db.Model(&models.ScheduledTaskLog{}).Where("id = ?", old.ID).
		Update("created_at", time.Now().AddDate(0, 0, -10)).Error; err != nil {
		t.Fatalf("age: %v", err)
	}
	task := svc3CreateTask(t, db, models.TaskTypeLogCleanup, `{"retention_days":5}`)
	out, err := svc.executeLogCleanupTask(task)
	if err != nil {
		t.Fatalf("unexpected: %v", err)
	}
	if !strings.Contains(out, "剩余日志") {
		t.Fatalf("missing remaining count: %s", out)
	}
}

func TestExecuteGuestDataResetMissingGuestAndBadConfig(t *testing.T) {
	svc, db := setupExecutorForService3(t)
	task := svc3CreateTask(t, db, models.TaskTypeGuestDataReset, `not-json`)
	// executeGuestDataResetTask 不解析 Config，只查找 Guest
	if _, err := svc.executeGuestDataResetTask(task); err == nil ||
		!strings.Contains(err.Error(), "未找到Guest用户") {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestExecuteGitHubSyncTaskReportMetricFailure(t *testing.T) {
	svc, db := setupExecutorForService3(t)

	now := time.Now()
	svc3MustCreate(t, db, &models.GitHubRepo{
		Owner: "octocat", Name: "Hello-World", FullName: "octocat/Hello-World",
		Stars: 1, LastFetchAt: now,
	})
	owner := &models.User{Username: "owner5", Email: "owner5@x.com"}
	svc3MustCreateUser(t, db, owner)
	product := &models.Product{Name: "p", OwnerID: owner.ID, GithubRepo: "octocat/Hello-World"}
	svc3MustCreateProduct(t, db, product)
	svc3MustCreate(t, db, &models.Metric{ProductID: product.ID, Name: "stars", Type: "github_star", Enabled: true})

	// 删除 metric_reports 表，使 ReportMetric 失败，走 repoErrorCount > 0 分支
	if err := db.Migrator().DropTable(&models.MetricReport{}); err != nil {
		t.Fatalf("drop metric_reports: %v", err)
	}

	task := svc3CreateTask(t, db, models.TaskTypeGitHubSync, `{}`)
	output, err := svc.executeGitHubSyncTask(task)
	if err == nil || !strings.Contains(err.Error(), "部分GitHub同步失败") {
		t.Fatalf("expected partial failure, got %v", err)
	}
	if !strings.Contains(output, "失败 1 个") {
		t.Fatalf("unexpected output: %s", output)
	}
	// 仓库级别日志为 error
	var errorLogs int64
	db.Model(&models.ScheduledTaskLog{}).Where("task_id = ? AND status = ?", task.ID, "error").Count(&errorLogs)
	if errorLogs != 1 {
		t.Fatalf("detail error logs = %d want 1", errorLogs)
	}
}

func TestExecuteHttpPullBatchTaskSkipsAlreadyPulled(t *testing.T) {
	svc, db := setupExecutorForService3(t)
	product := &models.Product{Name: "p", OwnerID: 1}
	svc3MustCreateProduct(t, db, product)

	lastPull := time.Now()
	cfg, _ := json.Marshal(map[string]string{
		"mode": "pull", "pullInterval": "1hour", "apiUrl": "http://127.0.0.1:1", "responseValuePath": "value",
	})
	svc3MustCreate(t, db, &models.Metric{
		ProductID: product.ID, Name: "recent", Type: "http_api", Enabled: true,
		Config: string(cfg), LastPullAt: &lastPull,
	})

	task := svc3CreateTask(t, db, models.TaskTypeHttpPullBatch, `{}`)
	out, err := svc.executeHttpPullBatchTask(task)
	if err != nil {
		t.Fatalf("unexpected: %v", err)
	}
	if !strings.Contains(out, "无需处理的指标") {
		t.Fatalf("expected skip, got %s", out)
	}
}

func TestCheckLogTableSizeDBError(t *testing.T) {
	setupClosedDBForService3(t)
	NewTaskExecutorService().checkLogTableSize()
}

func TestExecuteGuestDataResetRollbackPaths(t *testing.T) {
	// 删除 metric_reports 表：查询游客产品指标后删除时不会失败，
	// 但删除指标上报记录会失败 -> tx.Rollback 与错误返回
	svc, db := setupExecutorForService3(t)
	guest := &models.User{Username: "Guest", Email: "guest2@x.com"}
	svc3MustCreateUser(t, db, guest)
	svc3MustCreateProduct(t, db, &models.Product{Name: "gp", OwnerID: guest.ID})

	if err := db.Migrator().DropTable(&models.MetricReport{}); err != nil {
		t.Fatalf("drop: %v", err)
	}
	task := svc3CreateTask(t, db, models.TaskTypeGuestDataReset, `{}`)
	if _, err := svc.executeGuestDataResetTask(task); err == nil ||
		!strings.Contains(err.Error(), "删除产品指标上报记录失败") {
		t.Fatalf("expected rollback error, got %v", err)
	}

	// 产品仍在（事务已回滚）
	var products int64
	db.Model(&models.Product{}).Count(&products)
	if products != 1 {
		t.Fatalf("rollback failed, products=%d", products)
	}
}

func TestExecuteTaskDispatchAllTypes(t *testing.T) {
	// ExecuteTask 的分发 switch 每个任务类型各走一次
	cases := []models.ScheduledTaskType{
		models.TaskTypeGitHubSync,
		models.TaskTypeHttpPullBatch,
		models.TaskTypeLogCleanup,
		models.TaskTypeGuestDataReset,
	}
	for _, taskType := range cases {
		t.Run(string(taskType), func(t *testing.T) {
			svc, db := setupExecutorForService3(t)
			task := svc3CreateTask(t, db, taskType, `{}`)
			err := svc.ExecuteTask(task)
			// GuestDataReset 没有 Guest 用户会失败；其余类型按配置应成功
			if taskType == models.TaskTypeGuestDataReset {
				if err == nil {
					t.Fatalf("expected guest reset failure without Guest user")
				}
				return
			}
			if err != nil {
				t.Fatalf("ExecuteTask(%s): %v", taskType, err)
			}
			var got models.ScheduledTask
			db.First(&got, task.ID)
			if got.RunCount != 1 {
				t.Fatalf("RunCount = %d", got.RunCount)
			}
			var logs int64
			db.Model(&models.ScheduledTaskLog{}).Where("task_id = ?", task.ID).Count(&logs)
			if logs < 1 {
				t.Fatalf("no execution log")
			}
		})
	}
}

func TestExecuteGitHubSyncTaskMetricsQueryError(t *testing.T) {
	svc, db := setupExecutorForService3(t)
	task := svc3CreateTask(t, db, models.TaskTypeGitHubSync, `{}`)
	if err := db.Migrator().DropTable(&models.Metric{}); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if _, err := svc.executeGitHubSyncTask(task); err == nil ||
		!strings.Contains(err.Error(), "查询GitHub指标失败") {
		t.Fatalf("expected query error, got %v", err)
	}
}

func TestExecuteHttpPullBatchTaskMetricsQueryError(t *testing.T) {
	svc, db := setupExecutorForService3(t)
	task := svc3CreateTask(t, db, models.TaskTypeHttpPullBatch, `{}`)
	if err := db.Migrator().DropTable(&models.Metric{}); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if _, err := svc.executeHttpPullBatchTask(task); err == nil ||
		!strings.Contains(err.Error(), "获取HTTP Pull指标失败") {
		t.Fatalf("expected query error, got %v", err)
	}
}

func TestExecuteGuestDataResetQueryProductsFailure(t *testing.T) {
	svc, db := setupExecutorForService3(t)
	guest := &models.User{Username: "Guest", Email: "guest4@x.com"}
	svc3MustCreateUser(t, db, guest)
	svc3MustCreateProduct(t, db, &models.Product{Name: "gp", OwnerID: guest.ID})

	if err := db.Migrator().DropTable(&models.Product{}); err != nil {
		t.Fatalf("drop: %v", err)
	}
	task := svc3CreateTask(t, db, models.TaskTypeGuestDataReset, `{}`)
	if _, err := svc.executeGuestDataResetTask(task); err == nil ||
		!strings.Contains(err.Error(), "查询游客产品失败") {
		t.Fatalf("expected query failure, got %v", err)
	}
}

func TestExecuteGuestDataResetNotificationDeleteFailure(t *testing.T) {
	svc, db := setupExecutorForService3(t)
	guest := &models.User{Username: "Guest", Email: "guest5@x.com"}
	svc3MustCreateUser(t, db, guest)
	svc3MustCreateProduct(t, db, &models.Product{Name: "gp", OwnerID: guest.ID})

	if err := db.Migrator().DropTable(&models.ProductNotification{}); err != nil {
		t.Fatalf("drop: %v", err)
	}
	task := svc3CreateTask(t, db, models.TaskTypeGuestDataReset, `{}`)
	if _, err := svc.executeGuestDataResetTask(task); err == nil ||
		!strings.Contains(err.Error(), "删除产品通知记录失败") {
		t.Fatalf("expected notification delete failure, got %v", err)
	}
}
