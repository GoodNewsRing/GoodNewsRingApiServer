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

// setupTestDB 创建测试数据库
func setupTestDB(t *testing.T) *gorm.DB {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}

	// 迁移表结构
	err = db.AutoMigrate(&models.NotificationRecord{}, &models.ProductNotification{}, &models.Metric{})
	if err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	return db
}

// Feature: notification-enhancement, Property 1: Notification Record Creation
// *For any* notification send attempt, the system SHALL create a NotificationRecord
// containing all required fields (notification_config_id, metric_id, status, timestamps)
// before the send operation completes.
// **Validates: Requirements 1.1, 1.3**
func TestNotificationRecordCreation(t *testing.T) {
	parameters := gopter.DefaultTestParameters()
	parameters.MinSuccessfulTests = 100

	properties := gopter.NewProperties(parameters)

	properties.Property("created record contains all required fields", prop.ForAll(
		func(configID, metricID int, statusIdx int) bool {
			// 确保ID为正数
			if configID <= 0 || metricID <= 0 {
				return true // 跳过无效输入
			}

			statuses := []string{
				models.NotificationStatusPending,
				models.NotificationStatusSuccess,
				models.NotificationStatusFailed,
				models.NotificationStatusRetrying,
			}
			status := statuses[statusIdx%len(statuses)]

			db := setupTestDB(t)
			service := NewNotificationRecordServiceWithDB(db)

			record := &models.NotificationRecord{
				NotificationConfigID: uint(configID),
				MetricID:             uint(metricID),
				Status:               status,
				RequestPayload:       "test payload",
			}

			err := service.CreateRecord(record)
			if err != nil {
				return false
			}

			// 验证记录已创建且包含所有必需字段
			if record.ID == 0 {
				return false
			}
			if record.NotificationConfigID != uint(configID) {
				return false
			}
			if record.MetricID != uint(metricID) {
				return false
			}
			if record.Status != status {
				return false
			}
			if record.CreatedAt.IsZero() {
				return false
			}

			return true
		},
		gen.IntRange(1, 10000),
		gen.IntRange(1, 10000),
		gen.IntRange(0, 3),
	))

	properties.TestingRun(t)
}

// Feature: notification-enhancement, Property 2: Record Pagination and Sorting
// *For any* request for notification records with pagination parameters,
// the returned records SHALL be sorted by created_at descending,
// and the total count SHALL equal the actual number of matching records.
// **Validates: Requirements 1.2**
func TestRecordPaginationAndSorting(t *testing.T) {
	parameters := gopter.DefaultTestParameters()
	parameters.MinSuccessfulTests = 50

	properties := gopter.NewProperties(parameters)

	properties.Property("records are sorted by created_at descending", prop.ForAll(
		func(numRecords int) bool {
			if numRecords < 2 {
				return true // 需要至少2条记录来验证排序
			}

			db := setupTestDB(t)
			service := NewNotificationRecordServiceWithDB(db)

			configID := uint(1)

			// 创建多条记录
			for i := 0; i < numRecords; i++ {
				record := &models.NotificationRecord{
					NotificationConfigID: configID,
					MetricID:             uint(i + 1),
					Status:               models.NotificationStatusSuccess,
				}
				if err := service.CreateRecord(record); err != nil {
					return false
				}
				// 添加小延迟确保时间戳不同
				time.Sleep(time.Millisecond)
			}

			// 获取记录
			records, total, err := service.GetRecordsByConfigID(configID, 1, 100, nil)
			if err != nil {
				return false
			}

			// 验证总数
			if int(total) != numRecords {
				return false
			}

			// 验证排序（降序）
			for i := 1; i < len(records); i++ {
				if records[i-1].CreatedAt.Before(records[i].CreatedAt) {
					return false
				}
			}

			return true
		},
		gen.IntRange(2, 10),
	))

	properties.Property("pagination returns correct page size", prop.ForAll(
		func(totalRecords, pageSize int) bool {
			if totalRecords < 1 || pageSize < 1 {
				return true
			}

			db := setupTestDB(t)
			service := NewNotificationRecordServiceWithDB(db)

			configID := uint(1)

			// 创建记录
			for i := 0; i < totalRecords; i++ {
				record := &models.NotificationRecord{
					NotificationConfigID: configID,
					MetricID:             uint(i + 1),
					Status:               models.NotificationStatusSuccess,
				}
				service.CreateRecord(record)
			}

			// 获取第一页
			records, total, err := service.GetRecordsByConfigID(configID, 1, pageSize, nil)
			if err != nil {
				return false
			}

			// 验证总数
			if int(total) != totalRecords {
				return false
			}

			// 验证返回的记录数
			expectedCount := pageSize
			if totalRecords < pageSize {
				expectedCount = totalRecords
			}
			if len(records) != expectedCount {
				return false
			}

			return true
		},
		gen.IntRange(1, 20),
		gen.IntRange(1, 10),
	))

	properties.TestingRun(t)
}

// Feature: notification-enhancement, Property 3: Record Filtering
// *For any* filter criteria (status, type, time range) applied to notification records,
// all returned records SHALL match the specified criteria.
// **Validates: Requirements 1.4**
func TestRecordFiltering(t *testing.T) {
	parameters := gopter.DefaultTestParameters()
	parameters.MinSuccessfulTests = 50

	properties := gopter.NewProperties(parameters)

	properties.Property("status filter returns only matching records", prop.ForAll(
		func(successCount, failedCount int) bool {
			db := setupTestDB(t)
			service := NewNotificationRecordServiceWithDB(db)

			configID := uint(1)

			// 创建成功记录
			for i := 0; i < successCount; i++ {
				record := &models.NotificationRecord{
					NotificationConfigID: configID,
					MetricID:             uint(i + 1),
					Status:               models.NotificationStatusSuccess,
				}
				service.CreateRecord(record)
			}

			// 创建失败记录
			for i := 0; i < failedCount; i++ {
				record := &models.NotificationRecord{
					NotificationConfigID: configID,
					MetricID:             uint(successCount + i + 1),
					Status:               models.NotificationStatusFailed,
				}
				service.CreateRecord(record)
			}

			// 过滤成功记录
			filter := &RecordFilter{Status: models.NotificationStatusSuccess}
			records, total, err := service.GetRecordsByConfigID(configID, 1, 100, filter)
			if err != nil {
				return false
			}

			// 验证数量
			if int(total) != successCount {
				return false
			}

			// 验证所有记录状态
			for _, r := range records {
				if r.Status != models.NotificationStatusSuccess {
					return false
				}
			}

			return true
		},
		gen.IntRange(0, 10),
		gen.IntRange(0, 10),
	))

	properties.TestingRun(t)
}

// Feature: notification-enhancement, Property 9: Statistics Calculation
// *For any* notification config with N total records, S successful records, and F failed records:
// - total_sent SHALL equal N
// - success_count SHALL equal S
// - failure_count SHALL equal F
// - success_rate SHALL equal (S / N) * 100 when N > 0, else 0
// - is_healthy SHALL be true when success_rate >= 80 or N == 0
// **Validates: Requirements 4.1, 4.2, 4.3**
func TestStatisticsCalculation(t *testing.T) {
	parameters := gopter.DefaultTestParameters()
	parameters.MinSuccessfulTests = 100

	properties := gopter.NewProperties(parameters)

	properties.Property("statistics are calculated correctly", prop.ForAll(
		func(successCount, failedCount, retryingCount int) bool {
			db := setupTestDB(t)
			service := NewNotificationRecordServiceWithDB(db)

			configID := uint(1)
			totalCount := successCount + failedCount + retryingCount

			// 创建成功记录
			for i := 0; i < successCount; i++ {
				record := &models.NotificationRecord{
					NotificationConfigID: configID,
					MetricID:             uint(i + 1),
					Status:               models.NotificationStatusSuccess,
				}
				service.CreateRecord(record)
			}

			// 创建失败记录
			for i := 0; i < failedCount; i++ {
				record := &models.NotificationRecord{
					NotificationConfigID: configID,
					MetricID:             uint(successCount + i + 1),
					Status:               models.NotificationStatusFailed,
				}
				service.CreateRecord(record)
			}

			// 创建重试中记录
			for i := 0; i < retryingCount; i++ {
				record := &models.NotificationRecord{
					NotificationConfigID: configID,
					MetricID:             uint(successCount + failedCount + i + 1),
					Status:               models.NotificationStatusRetrying,
				}
				service.CreateRecord(record)
			}

			// 获取统计
			stats, err := service.GetConfigStats(configID)
			if err != nil {
				return false
			}

			// 验证总数
			if int(stats.TotalSent) != totalCount {
				return false
			}

			// 验证成功数
			if int(stats.SuccessCount) != successCount {
				return false
			}

			// 验证失败数
			if int(stats.FailureCount) != failedCount {
				return false
			}

			// 验证成功率
			var expectedRate float64
			if totalCount > 0 {
				expectedRate = float64(successCount) / float64(totalCount) * 100
			}
			if stats.SuccessRate != expectedRate {
				return false
			}

			// 验证健康状态
			expectedHealthy := totalCount == 0 || stats.SuccessRate >= 80
			if stats.IsHealthy != expectedHealthy {
				return false
			}

			return true
		},
		gen.IntRange(0, 10),
		gen.IntRange(0, 10),
		gen.IntRange(0, 5),
	))

	properties.TestingRun(t)
}

// 单元测试：边界情况
func TestNotificationRecordService_EdgeCases(t *testing.T) {
	t.Run("empty config has zero stats", func(t *testing.T) {
		db := setupTestDB(t)
		service := NewNotificationRecordServiceWithDB(db)

		stats, err := service.GetConfigStats(999)
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}

		if stats.TotalSent != 0 {
			t.Errorf("expected 0 total, got %d", stats.TotalSent)
		}
		if stats.SuccessRate != 0 {
			t.Errorf("expected 0 success rate, got %f", stats.SuccessRate)
		}
		if !stats.IsHealthy {
			t.Error("empty config should be healthy")
		}
	})

	t.Run("update record status", func(t *testing.T) {
		db := setupTestDB(t)
		service := NewNotificationRecordServiceWithDB(db)

		record := &models.NotificationRecord{
			NotificationConfigID: 1,
			MetricID:             1,
			Status:               models.NotificationStatusPending,
		}
		service.CreateRecord(record)

		err := service.MarkAsSuccess(record.ID, "success response")
		if err != nil {
			t.Errorf("failed to mark as success: %v", err)
		}

		updated, _ := service.GetRecordByID(record.ID)
		if updated.Status != models.NotificationStatusSuccess {
			t.Errorf("expected success status, got %s", updated.Status)
		}
	})
}
