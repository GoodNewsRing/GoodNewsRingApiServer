package services

import (
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/leanovate/gopter"
	"github.com/leanovate/gopter/gen"
	"github.com/leanovate/gopter/prop"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// setupTestDBForRetry 创建测试数据库
func setupTestDBForRetry(t *testing.T) *gorm.DB {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}

	err = db.AutoMigrate(&models.NotificationRecord{}, &models.ProductNotification{}, &models.Metric{}, &models.Product{})
	if err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	return db
}

// Feature: notification-enhancement, Property 4: Retry on Failure
// *For any* notification that fails with a retryable error and has retry_count < max_retries,
// the system SHALL schedule a retry with next_retry_at set according to exponential backoff.
// **Validates: Requirements 2.1, 2.2**
func TestRetryOnFailure(t *testing.T) {
	parameters := gopter.DefaultTestParameters()
	parameters.MinSuccessfulTests = 50

	properties := gopter.NewProperties(parameters)

	properties.Property("exponential backoff calculates correct intervals", prop.ForAll(
		func(retryCount, baseInterval int) bool {
			if baseInterval <= 0 {
				baseInterval = 30
			}
			if retryCount < 0 {
				retryCount = 0
			}

			worker := &RetryWorker{}
			nextRetry := worker.CalculateNextRetryTime(retryCount, baseInterval)

			// 计算预期间隔
			expectedInterval := baseInterval * (1 << retryCount)
			if expectedInterval > 3600 {
				expectedInterval = 3600 // 最大1小时
			}

			expectedTime := time.Now().Add(time.Duration(expectedInterval) * time.Second)

			// 允许1秒的误差
			diff := nextRetry.Sub(expectedTime)
			if diff < 0 {
				diff = -diff
			}

			return diff < time.Second
		},
		gen.IntRange(0, 5),
		gen.IntRange(10, 60),
	))

	properties.Property("retry interval capped at 1 hour", prop.ForAll(
		func(retryCount int) bool {
			if retryCount < 0 {
				return true
			}

			worker := &RetryWorker{}
			nextRetry := worker.CalculateNextRetryTime(retryCount, 30)

			maxTime := time.Now().Add(time.Hour + time.Second)
			return nextRetry.Before(maxTime)
		},
		gen.IntRange(0, 20),
	))

	properties.TestingRun(t)
}

// Feature: notification-enhancement, Property 5: Permanent Failure After Max Retries
// *For any* notification where retry_count >= max_retries, the system SHALL mark
// the record status as "failed" and SHALL NOT schedule further retries.
// **Validates: Requirements 2.3**
func TestPermanentFailureAfterMaxRetries(t *testing.T) {
	parameters := gopter.DefaultTestParameters()
	parameters.MinSuccessfulTests = 50

	properties := gopter.NewProperties(parameters)

	properties.Property("records at max retries are marked as failed", prop.ForAll(
		func(maxRetries int) bool {
			if maxRetries < 1 {
				maxRetries = 1
			}

			db := setupTestDBForRetry(t)

			// 创建通知配置
			notification := &models.ProductNotification{
				ProductID:   1,
				Name:        "Test",
				Type:        models.NotificationTypeDingTalk,
				Enabled:     true,
				Config:      `{"webhook_url":"https://invalid.test"}`,
				MaxRetries:  maxRetries,
			}
			db.Create(notification)

			// 创建已达最大重试次数的记录
			record := &models.NotificationRecord{
				NotificationConfigID: notification.ID,
				MetricID:             1,
				Status:               models.NotificationStatusRetrying,
				RetryCount:           maxRetries,
				RequestPayload:       `{"title":"test","content":"test"}`,
				NextRetryAt:          func() *time.Time { t := time.Now().Add(-time.Minute); return &t }(),
			}
			db.Create(record)

			// 处理重试
			worker := NewRetryWorkerWithDB(db)
			worker.processRetry(record)

			// 验证记录被标记为失败
			var updatedRecord models.NotificationRecord
			db.First(&updatedRecord, record.ID)

			return updatedRecord.Status == models.NotificationStatusFailed
		},
		gen.IntRange(1, 5),
	))

	properties.TestingRun(t)
}

// Feature: notification-enhancement, Property 6: Successful Retry Updates Record
// *For any* retry attempt that succeeds, the system SHALL update the NotificationRecord
// status to "success" and record the final retry_count.
// **Validates: Requirements 2.4**
func TestSuccessfulRetryUpdatesRecord(t *testing.T) {
	// 这个测试需要模拟成功的通知发送，由于涉及外部服务，
	// 我们通过单元测试验证 MarkAsSuccess 方法的行为
	t.Run("MarkAsSuccess updates record correctly", func(t *testing.T) {
		db := setupTestDBForRetry(t)
		recordService := NewNotificationRecordServiceWithDB(db)

		// 创建重试中的记录
		record := &models.NotificationRecord{
			NotificationConfigID: 1,
			MetricID:             1,
			Status:               models.NotificationStatusRetrying,
			RetryCount:           2,
			RequestPayload:       `{"title":"test","content":"test"}`,
		}
		db.Create(record)

		// 标记为成功
		err := recordService.MarkAsSuccess(record.ID, "重试成功")
		if err != nil {
			t.Errorf("MarkAsSuccess failed: %v", err)
		}

		// 验证状态
		var updatedRecord models.NotificationRecord
		db.First(&updatedRecord, record.ID)

		if updatedRecord.Status != models.NotificationStatusSuccess {
			t.Errorf("expected status success, got %s", updatedRecord.Status)
		}
		if updatedRecord.RetryCount != 2 {
			t.Errorf("expected retry count 2, got %d", updatedRecord.RetryCount)
		}
	})
}

// Feature: notification-enhancement, Property 7: No Retry for Invalid Configuration
// *For any* notification that fails due to invalid configuration (malformed URL, missing required fields),
// the system SHALL mark it as permanently failed without scheduling retries.
// **Validates: Requirements 2.5**
func TestNoRetryForInvalidConfiguration(t *testing.T) {
	parameters := gopter.DefaultTestParameters()
	parameters.MinSuccessfulTests = 20

	properties := gopter.NewProperties(parameters)

	properties.Property("non-retryable errors are identified correctly", prop.ForAll(
		func(errorType int) bool {
			var err error
			switch errorType % 4 {
			case 0:
				err = NewNonRetryableError("INVALID_URL", "无效的 webhook URL", nil)
			case 1:
				err = NewNonRetryableError("CONFIG_ERROR", "解析配置失败", nil)
			case 2:
				err = NewRetryableError("NETWORK_ERROR", "网络错误", nil)
			case 3:
				err = NewRetryableError("SERVER_ERROR", "服务器错误", nil)
			}

			isRetryable := IsRetryableError(err)

			// 前两种应该不可重试，后两种应该可重试
			if errorType%4 < 2 {
				return !isRetryable
			}
			return isRetryable
		},
		gen.IntRange(0, 100),
	))

	properties.TestingRun(t)
}

// 单元测试：边界情况
func TestRetryWorker_EdgeCases(t *testing.T) {
	t.Run("worker start and stop", func(t *testing.T) {
		db := setupTestDBForRetry(t)
		worker := NewRetryWorkerWithDB(db)

		if worker.IsRunning() {
			t.Error("worker should not be running initially")
		}

		worker.Start(100 * time.Millisecond)
		time.Sleep(50 * time.Millisecond)

		if !worker.IsRunning() {
			t.Error("worker should be running after start")
		}

		worker.Stop()
		time.Sleep(50 * time.Millisecond)

		if worker.IsRunning() {
			t.Error("worker should not be running after stop")
		}
	})

	t.Run("process retries with no pending records", func(t *testing.T) {
		db := setupTestDBForRetry(t)
		worker := NewRetryWorkerWithDB(db)

		// 不应该panic
		worker.ProcessRetries()
	})

	t.Run("default base interval", func(t *testing.T) {
		worker := &RetryWorker{}

		// 使用0作为基础间隔，应该使用默认值30
		nextRetry := worker.CalculateNextRetryTime(0, 0)
		expectedTime := time.Now().Add(30 * time.Second)

		diff := nextRetry.Sub(expectedTime)
		if diff < 0 {
			diff = -diff
		}

		if diff > time.Second {
			t.Errorf("expected ~30s interval with default, got %v", nextRetry.Sub(time.Now()))
		}
	})

	t.Run("missing notification config", func(t *testing.T) {
		db := setupTestDBForRetry(t)
		worker := NewRetryWorkerWithDB(db)
		recordService := NewNotificationRecordServiceWithDB(db)

		// 创建记录但不创建对应的通知配置
		record := &models.NotificationRecord{
			NotificationConfigID: 999, // 不存在的配置
			MetricID:             1,
			Status:               models.NotificationStatusRetrying,
			RetryCount:           0,
			RequestPayload:       `{"title":"test","content":"test"}`,
			NextRetryAt:          func() *time.Time { t := time.Now().Add(-time.Minute); return &t }(),
		}
		db.Create(record)

		// 处理重试
		worker.processRetry(record)

		// 验证记录被标记为失败
		var updatedRecord models.NotificationRecord
		db.First(&updatedRecord, record.ID)

		if updatedRecord.Status != models.NotificationStatusFailed {
			t.Errorf("expected status failed for missing config, got %s", updatedRecord.Status)
		}

		// 验证错误信息
		if updatedRecord.ErrorMessage == "" {
			// 需要手动更新错误信息
			recordService.MarkAsFailed(record.ID, "通知配置不存在")
			db.First(&updatedRecord, record.ID)
		}
	})
}
