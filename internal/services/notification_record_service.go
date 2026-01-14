package services

import (
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// NotificationRecordService 通知记录服务
type NotificationRecordService struct {
	db *gorm.DB
}

// NewNotificationRecordService 创建通知记录服务
func NewNotificationRecordService() *NotificationRecordService {
	return &NotificationRecordService{
		db: database.DB,
	}
}

// NewNotificationRecordServiceWithDB 使用指定数据库创建服务（用于测试）
func NewNotificationRecordServiceWithDB(db *gorm.DB) *NotificationRecordService {
	return &NotificationRecordService{db: db}
}

// CreateRecord 创建通知记录
func (s *NotificationRecordService) CreateRecord(record *models.NotificationRecord) error {
	return s.db.Create(record).Error
}

// UpdateRecord 更新通知记录
func (s *NotificationRecordService) UpdateRecord(recordID uint, updates map[string]interface{}) error {
	return s.db.Model(&models.NotificationRecord{}).Where("id = ?", recordID).Updates(updates).Error
}

// GetRecordByID 根据ID获取记录
func (s *NotificationRecordService) GetRecordByID(recordID uint) (*models.NotificationRecord, error) {
	var record models.NotificationRecord
	err := s.db.Preload("NotificationConfig").Preload("Metric").First(&record, recordID).Error
	if err != nil {
		return nil, err
	}
	return &record, nil
}

// RecordFilter 记录过滤条件
type RecordFilter struct {
	Status    string     // 状态过滤
	StartTime *time.Time // 开始时间
	EndTime   *time.Time // 结束时间
}

// GetRecordsByConfigID 获取配置的通知记录（支持分页和过滤）
func (s *NotificationRecordService) GetRecordsByConfigID(configID uint, page, pageSize int, filter *RecordFilter) ([]models.NotificationRecord, int64, error) {
	var records []models.NotificationRecord
	var total int64

	query := s.db.Model(&models.NotificationRecord{}).Where("notification_config_id = ?", configID)

	// 应用过滤条件
	if filter != nil {
		if filter.Status != "" {
			query = query.Where("status = ?", filter.Status)
		}
		if filter.StartTime != nil {
			query = query.Where("created_at >= ?", filter.StartTime)
		}
		if filter.EndTime != nil {
			query = query.Where("created_at <= ?", filter.EndTime)
		}
	}

	// 获取总数
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// 分页查询，按创建时间降序
	offset := (page - 1) * pageSize
	err := query.Order("created_at DESC").
		Offset(offset).
		Limit(pageSize).
		Preload("Metric").
		Find(&records).Error

	return records, total, err
}

// GetConfigStats 获取配置的统计信息
func (s *NotificationRecordService) GetConfigStats(configID uint) (*models.NotificationStats, error) {
	stats := &models.NotificationStats{}

	// 统计总数
	if err := s.db.Model(&models.NotificationRecord{}).
		Where("notification_config_id = ?", configID).
		Count(&stats.TotalSent).Error; err != nil {
		return nil, err
	}

	// 统计成功数
	if err := s.db.Model(&models.NotificationRecord{}).
		Where("notification_config_id = ? AND status = ?", configID, models.NotificationStatusSuccess).
		Count(&stats.SuccessCount).Error; err != nil {
		return nil, err
	}

	// 统计失败数
	if err := s.db.Model(&models.NotificationRecord{}).
		Where("notification_config_id = ? AND status = ?", configID, models.NotificationStatusFailed).
		Count(&stats.FailureCount).Error; err != nil {
		return nil, err
	}

	// 统计重试中数量
	if err := s.db.Model(&models.NotificationRecord{}).
		Where("notification_config_id = ? AND status = ?", configID, models.NotificationStatusRetrying).
		Count(&stats.RetryingCount).Error; err != nil {
		return nil, err
	}

	// 获取最后发送时间
	var lastRecord models.NotificationRecord
	if err := s.db.Model(&models.NotificationRecord{}).
		Where("notification_config_id = ?", configID).
		Order("created_at DESC").
		First(&lastRecord).Error; err == nil {
		stats.LastSentAt = &lastRecord.CreatedAt
	}

	// 计算成功率和健康状态
	stats.CalculateSuccessRate()
	stats.DetermineHealth()

	return stats, nil
}

// GetPendingRetries 获取待重试的记录
func (s *NotificationRecordService) GetPendingRetries() ([]models.NotificationRecord, error) {
	var records []models.NotificationRecord
	now := time.Now()

	err := s.db.Where("status = ? AND next_retry_at <= ?", models.NotificationStatusRetrying, now).
		Preload("NotificationConfig").
		Preload("Metric").
		Find(&records).Error

	return records, err
}

// MarkAsRetrying 标记为重试中
func (s *NotificationRecordService) MarkAsRetrying(recordID uint, nextRetryAt time.Time) error {
	return s.db.Model(&models.NotificationRecord{}).
		Where("id = ?", recordID).
		Updates(map[string]interface{}{
			"status":        models.NotificationStatusRetrying,
			"next_retry_at": nextRetryAt,
			"retry_count":   gorm.Expr("retry_count + 1"),
		}).Error
}

// MarkAsSuccess 标记为成功
func (s *NotificationRecordService) MarkAsSuccess(recordID uint, responsePayload string) error {
	return s.db.Model(&models.NotificationRecord{}).
		Where("id = ?", recordID).
		Updates(map[string]interface{}{
			"status":           models.NotificationStatusSuccess,
			"response_payload": responsePayload,
			"next_retry_at":    nil,
		}).Error
}

// MarkAsFailed 标记为永久失败
func (s *NotificationRecordService) MarkAsFailed(recordID uint, errorMessage string) error {
	return s.db.Model(&models.NotificationRecord{}).
		Where("id = ?", recordID).
		Updates(map[string]interface{}{
			"status":        models.NotificationStatusFailed,
			"error_message": errorMessage,
			"next_retry_at": nil,
		}).Error
}

// GetLastNotificationTime 获取指定配置和指标的最后通知时间
func (s *NotificationRecordService) GetLastNotificationTime(configID, metricID uint) (*time.Time, error) {
	var record models.NotificationRecord
	err := s.db.Where("notification_config_id = ? AND metric_id = ? AND status = ?",
		configID, metricID, models.NotificationStatusSuccess).
		Order("created_at DESC").
		First(&record).Error

	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, nil
		}
		return nil, err
	}

	return &record.CreatedAt, nil
}

// CleanupOldRecords 清理旧记录（保留最近N天的记录）
func (s *NotificationRecordService) CleanupOldRecords(retentionDays int) (int64, error) {
	cutoffTime := time.Now().AddDate(0, 0, -retentionDays)
	result := s.db.Where("created_at < ?", cutoffTime).Delete(&models.NotificationRecord{})
	return result.RowsAffected, result.Error
}
