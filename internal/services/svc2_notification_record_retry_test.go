package services

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

func TestNewNotificationRecordService_UsesGlobalDB(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	s := NewNotificationRecordService()
	if s.db != db {
		t.Fatal("expected service to use database.DB")
	}
}

func TestNotificationRecordService_UpdateRecord(t *testing.T) {
	db := svc2SetupDB(t)
	s := NewNotificationRecordServiceWithDB(db)

	record := &models.NotificationRecord{
		NotificationConfigID: 1, MetricID: 1, Status: models.NotificationStatusPending,
	}
	if err := s.CreateRecord(record); err != nil {
		t.Fatalf("CreateRecord: %v", err)
	}

	if err := s.UpdateRecord(record.ID, map[string]interface{}{"error_message": "boom"}); err != nil {
		t.Fatalf("UpdateRecord: %v", err)
	}

	var got models.NotificationRecord
	db.First(&got, record.ID)
	if got.ErrorMessage != "boom" {
		t.Fatalf("error message = %q, want boom", got.ErrorMessage)
	}
}

func TestNotificationRecordService_GetRecordByID(t *testing.T) {
	db := svc2SetupDB(t)
	s := NewNotificationRecordServiceWithDB(db)

	record := &models.NotificationRecord{NotificationConfigID: 1, MetricID: 1, Status: models.NotificationStatusPending}
	if err := s.CreateRecord(record); err != nil {
		t.Fatalf("CreateRecord: %v", err)
	}

	got, err := s.GetRecordByID(record.ID)
	if err != nil {
		t.Fatalf("GetRecordByID: %v", err)
	}
	if got.ID != record.ID || got.Status != record.Status {
		t.Fatalf("got %+v", got)
	}

	if _, err := s.GetRecordByID(9999); err == nil {
		t.Fatal("expected not found error")
	}
}

func TestNotificationRecordService_GetRecordsByConfigID_TimeFilters(t *testing.T) {
	db := svc2SetupDB(t)
	s := NewNotificationRecordServiceWithDB(db)

	configID := uint(10)
	now := time.Now()
	old := now.Add(-48 * time.Hour)
	mid := now.Add(-24 * time.Hour)

	for _, ct := range []time.Time{old, mid} {
		r := &models.NotificationRecord{
			NotificationConfigID: configID, MetricID: 1,
			Status: models.NotificationStatusSuccess, CreatedAt: ct,
		}
		if err := s.CreateRecord(r); err != nil {
			t.Fatalf("CreateRecord: %v", err)
		}
	}

	start := now.Add(-36 * time.Hour)
	records, total, err := s.GetRecordsByConfigID(configID, 1, 10, &RecordFilter{StartTime: &start})
	if err != nil {
		t.Fatalf("GetRecordsByConfigID: %v", err)
	}
	if total != 1 || len(records) != 1 {
		t.Fatalf("expected only the middle record, total=%d len=%d", total, len(records))
	}

	end := now.Add(-36 * time.Hour)
	records, total, err = s.GetRecordsByConfigID(configID, 1, 10, &RecordFilter{EndTime: &end})
	if err != nil {
		t.Fatalf("GetRecordsByConfigID: %v", err)
	}
	if total != 1 || len(records) != 1 {
		t.Fatalf("expected only the old record, total=%d len=%d", total, len(records))
	}
}

func TestNotificationRecordService_MarkAsRetrying(t *testing.T) {
	db := svc2SetupDB(t)
	s := NewNotificationRecordServiceWithDB(db)

	record := &models.NotificationRecord{
		NotificationConfigID: 1, MetricID: 1, Status: models.NotificationStatusPending, RetryCount: 2,
	}
	if err := s.CreateRecord(record); err != nil {
		t.Fatalf("CreateRecord: %v", err)
	}

	next := time.Now().Add(30 * time.Second)
	if err := s.MarkAsRetrying(record.ID, next); err != nil {
		t.Fatalf("MarkAsRetrying: %v", err)
	}

	var got models.NotificationRecord
	db.First(&got, record.ID)
	if got.Status != models.NotificationStatusRetrying {
		t.Fatalf("status = %s", got.Status)
	}
	if got.RetryCount != 3 {
		t.Fatalf("retry count = %d, want 3 (incremented)", got.RetryCount)
	}
	if got.NextRetryAt == nil {
		t.Fatal("expected next retry set")
	}
}

func TestNotificationRecordService_MarkAsFailedClearsRetry(t *testing.T) {
	db := svc2SetupDB(t)
	s := NewNotificationRecordServiceWithDB(db)

	future := time.Now().Add(time.Hour)
	record := &models.NotificationRecord{
		NotificationConfigID: 1, MetricID: 1, Status: models.NotificationStatusRetrying,
		NextRetryAt: &future,
	}
	if err := s.CreateRecord(record); err != nil {
		t.Fatalf("CreateRecord: %v", err)
	}

	if err := s.MarkAsFailed(record.ID, "permanent"); err != nil {
		t.Fatalf("MarkAsFailed: %v", err)
	}
	var got models.NotificationRecord
	db.First(&got, record.ID)
	if got.Status != models.NotificationStatusFailed || got.NextRetryAt != nil {
		t.Fatalf("got %+v", got)
	}
}

func TestNotificationRecordService_GetPendingRetries(t *testing.T) {
	db := svc2SetupDB(t)
	s := NewNotificationRecordServiceWithDB(db)

	past := time.Now().Add(-time.Minute)
	future := time.Now().Add(time.Hour)

	dueRecord := &models.NotificationRecord{
		NotificationConfigID: 1, MetricID: 1, Status: models.NotificationStatusRetrying, NextRetryAt: &past,
	}
	notDueRecord := &models.NotificationRecord{
		NotificationConfigID: 1, MetricID: 2, Status: models.NotificationStatusRetrying, NextRetryAt: &future,
	}
	s.CreateRecord(dueRecord)
	s.CreateRecord(notDueRecord)
	s.CreateRecord(&models.NotificationRecord{
		NotificationConfigID: 1, MetricID: 3, Status: models.NotificationStatusSuccess, NextRetryAt: &past,
	})

	// 卡住的 pending（首次发送中途崩溃/超时）超过宽限期后进入重试，
	// 否则这条通知会被永久静默丢弃。
	stalePending := &models.NotificationRecord{
		NotificationConfigID: 1, MetricID: 4, Status: models.NotificationStatusPending,
	}
	s.CreateRecord(stalePending)
	db.Model(&models.NotificationRecord{}).Where("id = ?", stalePending.ID).
		Update("created_at", time.Now().Add(-time.Hour))
	// 刚创建、可能正在发送的 pending 不应被抢跑
	freshPending := &models.NotificationRecord{
		NotificationConfigID: 1, MetricID: 5, Status: models.NotificationStatusPending,
	}
	s.CreateRecord(freshPending)

	records, err := s.GetPendingRetries()
	if err != nil {
		t.Fatalf("GetPendingRetries: %v", err)
	}
	if len(records) != 2 || records[0].ID != dueRecord.ID {
		t.Fatalf("expected due + stale pending, got %+v", records)
	}
	for _, r := range records {
		if r.ID == freshPending.ID {
			t.Fatalf("fresh pending must not be picked up: %+v", r)
		}
	}
}

func TestNotificationRecordService_GetLastNotificationTime(t *testing.T) {
	db := svc2SetupDB(t)
	s := NewNotificationRecordServiceWithDB(db)

	// 无记录
	ts, err := s.GetLastNotificationTime(1, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ts != nil {
		t.Fatalf("expected nil time, got %v", ts)
	}

	// 成功记录：静默期以「真正送达」的 updated_at 为准（created_at 是首次尝试时刻）
	created := time.Now().Add(-time.Hour).Truncate(time.Second)
	sent := time.Now().Add(-time.Minute).Truncate(time.Second)
	if err := db.Create(&models.NotificationRecord{
		NotificationConfigID: 1, MetricID: 1, Status: models.NotificationStatusSuccess, CreatedAt: created,
	}).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := db.Model(&models.NotificationRecord{}).
		Where("notification_config_id = ? AND metric_id = ?", 1, 1).
		Update("updated_at", sent).Error; err != nil {
		t.Fatalf("set updated_at: %v", err)
	}
	ts, err = s.GetLastNotificationTime(1, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ts == nil || !ts.Truncate(time.Second).Equal(sent) {
		t.Fatalf("expected sent time %v, got %v", sent, ts)
	}

	// 非成功记录不计入
	db.Create(&models.NotificationRecord{
		NotificationConfigID: 2, MetricID: 2, Status: models.NotificationStatusFailed, CreatedAt: time.Now(),
	})
	if ts, err := s.GetLastNotificationTime(2, 2); err != nil || ts != nil {
		t.Fatalf("failed record should be ignored, ts=%v err=%v", ts, err)
	}
}

func TestNotificationRecordService_CleanupOldRecords(t *testing.T) {
	db := svc2SetupDB(t)
	s := NewNotificationRecordServiceWithDB(db)

	db.Create(&models.NotificationRecord{
		NotificationConfigID: 1, MetricID: 1, Status: models.NotificationStatusSuccess,
		CreatedAt: time.Now().AddDate(0, 0, -30),
	})
	fresh := &models.NotificationRecord{NotificationConfigID: 1, MetricID: 1, Status: models.NotificationStatusSuccess}
	db.Create(fresh)

	deleted, err := s.CleanupOldRecords(7)
	if err != nil {
		t.Fatalf("CleanupOldRecords: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted = %d, want 1", deleted)
	}

	var count int64
	db.Model(&models.NotificationRecord{}).Count(&count)
	if count != 1 {
		t.Fatalf("fresh record should remain, count=%d", count)
	}
}

func TestNotificationRecordService_GetConfigStatsLastSentAt(t *testing.T) {
	db := svc2SetupDB(t)
	s := NewNotificationRecordServiceWithDB(db)

	db.Create(&models.NotificationRecord{
		NotificationConfigID: 5, MetricID: 1, Status: models.NotificationStatusSuccess,
	})
	stats, err := s.GetConfigStats(5)
	if err != nil {
		t.Fatalf("GetConfigStats: %v", err)
	}
	if stats.LastSentAt == nil {
		t.Fatal("expected LastSentAt set")
	}
	if stats.RetryingCount != 0 {
		t.Fatalf("retrying count = %d", stats.RetryingCount)
	}
}

// 覆盖 DB 异常路径：关闭底层连接后查询报错
func TestNotificationRecordService_DBErrors(t *testing.T) {
	db := svc2SetupDB(t)
	s := NewNotificationRecordServiceWithDB(db)

	sqlDB, _ := db.DB()
	_ = sqlDB.Close()

	if err := s.CreateRecord(&models.NotificationRecord{NotificationConfigID: 1}); err == nil {
		t.Fatal("expected CreateRecord error on closed db")
	}
	if err := s.UpdateRecord(1, map[string]interface{}{"a": 1}); err == nil {
		t.Fatal("expected UpdateRecord error on closed db")
	}
	if _, _, err := s.GetRecordsByConfigID(1, 1, 10, nil); err == nil {
		t.Fatal("expected GetRecordsByConfigID error on closed db")
	}
	if _, err := s.GetConfigStats(1); err == nil {
		t.Fatal("expected GetConfigStats error on closed db")
	}
	if _, err := s.GetPendingRetries(); err == nil {
		t.Fatal("expected GetPendingRetries error on closed db")
	}
	if err := s.MarkAsRetrying(1, time.Now()); err == nil {
		t.Fatal("expected MarkAsRetrying error on closed db")
	}
	if err := s.MarkAsSuccess(1, "x"); err == nil {
		t.Fatal("expected MarkAsSuccess error on closed db")
	}
	if err := s.MarkAsFailed(1, "x"); err == nil {
		t.Fatal("expected MarkAsFailed error on closed db")
	}
	if _, err := s.GetLastNotificationTime(1, 1); err == nil {
		t.Fatal("expected GetLastNotificationTime error on closed db")
	}
	if _, err := s.CleanupOldRecords(7); err == nil {
		t.Fatal("expected CleanupOldRecords error on closed db")
	}
}

var _ = gorm.ErrRecordNotFound

func TestRetryWorker_ProcessRetriesSuccessAndFailure(t *testing.T) {
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer okSrv.Close()

	db := svc2SetupDB(t)
	worker := NewRetryWorkerWithDB(db)

	past := time.Now().Add(-time.Minute)

	// 成功路径
	okNotif := &models.ProductNotification{
		ProductID: 1, Name: "ok", Type: models.NotificationTypeWebHook, Enabled: true,
		Config:     svc2NotificationJSON(WebHookConfig{URL: okSrv.URL}),
		MaxRetries: 3, RetryInterval: 30,
	}
	db.Create(okNotif)
	okRecord := &models.NotificationRecord{
		NotificationConfigID: okNotif.ID, MetricID: 1, Status: models.NotificationStatusRetrying,
		RetryCount: 0, RequestPayload: `{"title":"t","content":"c"}`, NextRetryAt: &past,
	}
	db.Create(okRecord)

	// 可重试失败路径（连接被拒绝）
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	badURL := badSrv.URL
	badSrv.Close()
	badNotif := &models.ProductNotification{
		ProductID: 1, Name: "bad", Type: models.NotificationTypeWebHook, Enabled: true,
		Config:     svc2NotificationJSON(WebHookConfig{URL: badURL}),
		MaxRetries: 5, RetryInterval: 30,
	}
	db.Create(badNotif)
	badRecord := &models.NotificationRecord{
		NotificationConfigID: badNotif.ID, MetricID: 2, Status: models.NotificationStatusRetrying,
		RetryCount: 0, RequestPayload: `{"title":"t","content":"c"}`, NextRetryAt: &past,
	}
	db.Create(badRecord)

	worker.ProcessRetries()

	var okGot models.NotificationRecord
	db.First(&okGot, okRecord.ID)
	if okGot.Status != models.NotificationStatusSuccess {
		t.Fatalf("success record status = %s", okGot.Status)
	}

	var badGot models.NotificationRecord
	db.First(&badGot, badRecord.ID)
	if badGot.Status != models.NotificationStatusRetrying {
		t.Fatalf("retryable failure should stay retrying, got %s", badGot.Status)
	}
	if badGot.RetryCount != 1 {
		t.Fatalf("retry count = %d, want 1", badGot.RetryCount)
	}
	if badGot.NextRetryAt == nil {
		t.Fatal("expected next retry scheduled")
	}
}

func TestRetryWorker_ProcessRetriesNonRetryableAndExhausted(t *testing.T) {
	db := svc2SetupDB(t)
	worker := NewRetryWorkerWithDB(db)
	past := time.Now().Add(-time.Minute)

	// 非可重试：配置解析失败
	notif := &models.ProductNotification{
		ProductID: 1, Name: "bad-config", Type: models.NotificationTypeDingTalk, Enabled: true,
		Config: "{not-json", MaxRetries: 3,
	}
	db.Create(notif)
	db.Create(&models.NotificationRecord{
		NotificationConfigID: notif.ID, MetricID: 1, Status: models.NotificationStatusRetrying,
		RetryCount: 0, RequestPayload: `{"title":"t","content":"c"}`, NextRetryAt: &past,
	})

	// 已达最大重试次数（外部渠道，这里用 Telegram 只是为了避开网络请求；
	// 本地执行型渠道的同类场景见 TestRetryWorkerOnLocalExecChannelStaysNeutral）
	maxNotif := &models.ProductNotification{
		ProductID: 1, Name: "max", Type: models.NotificationTypeTelegram, Enabled: true, MaxRetries: 2,
	}
	db.Create(maxNotif)
	db.Create(&models.NotificationRecord{
		NotificationConfigID: maxNotif.ID, MetricID: 2, Status: models.NotificationStatusRetrying,
		RetryCount: 2, RequestPayload: `{"title":"t","content":"c"}`, NextRetryAt: &past,
	})

	worker.ProcessRetries()

	var failed int64
	db.Model(&models.NotificationRecord{}).Where("status = ?", models.NotificationStatusFailed).Count(&failed)
	if failed != 2 {
		t.Fatalf("expected both records failed, got %d", failed)
	}
}

func TestRetryWorker_ProcessRetry_BadPayload(t *testing.T) {
	db := svc2SetupDB(t)
	worker := NewRetryWorkerWithDB(db)

	notif := &models.ProductNotification{
		ProductID: 1, Name: "x", Type: models.NotificationTypeSlack, Enabled: true, MaxRetries: 3,
	}
	db.Create(notif)
	record := &models.NotificationRecord{
		NotificationConfigID: notif.ID, MetricID: 1, Status: models.NotificationStatusRetrying,
		RetryCount: 0, RequestPayload: "{not-json}",
	}
	db.Create(record)

	worker.processRetry(record)

	var got models.NotificationRecord
	db.First(&got, record.ID)
	if got.Status != models.NotificationStatusFailed || got.ErrorMessage != "请求内容格式错误" {
		t.Fatalf("got %+v", got)
	}
}

func TestRetryWorker_RetryableFailureExhaustsLastChance(t *testing.T) {
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	badURL := badSrv.URL
	badSrv.Close()

	db := svc2SetupDB(t)
	worker := NewRetryWorkerWithDB(db)

	notif := &models.ProductNotification{
		ProductID: 1, Name: "bad", Type: models.NotificationTypeWebHook, Enabled: true,
		Config: svc2NotificationJSON(WebHookConfig{URL: badURL}), MaxRetries: 2, RetryInterval: 30,
	}
	db.Create(notif)
	// RetryCount=1，最大 2：本次失败后 1+1 >= 2，应直接永久失败
	record := &models.NotificationRecord{
		NotificationConfigID: notif.ID, MetricID: 1, Status: models.NotificationStatusRetrying,
		RetryCount: 1, RequestPayload: `{"title":"t","content":"c"}`,
	}
	db.Create(record)

	worker.processRetry(record)

	var got models.NotificationRecord
	db.First(&got, record.ID)
	if got.Status != models.NotificationStatusFailed {
		t.Fatalf("expected failed on last chance, got %s", got.Status)
	}
}

func TestRetryWorker_GlobalLifecycle(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	worker := GetRetryWorker()
	if worker == nil {
		t.Fatal("GetRetryWorker returned nil")
	}
	// 再次调用应返回同一个实例
	if again := GetRetryWorker(); again != worker {
		t.Fatal("GetRetryWorker should be a singleton")
	}

	StartRetryWorker()
	if !worker.IsRunning() {
		t.Fatal("expected running after StartRetryWorker")
	}
	StopRetryWorker()
	if worker.IsRunning() {
		t.Fatal("expected stopped after StopRetryWorker")
	}
	// 再次 Stop 应安全无副作用
	StopRetryWorker()
}

func TestNewRetryWorker_UsesGlobalDB(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	w := NewRetryWorker()
	if w.db != db || w.recordService == nil || w.notificationService == nil || w.templateRenderer == nil || w.stopChan == nil {
		t.Fatalf("worker not wired correctly: %+v", w)
	}
}
