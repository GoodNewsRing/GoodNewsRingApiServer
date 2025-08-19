package services

import (
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// ScreenEventService 大屏事件服务
type ScreenEventService struct{}

// NewScreenEventService 创建新的大屏事件服务
func NewScreenEventService() *ScreenEventService {
	return &ScreenEventService{}
}

// CreateScreenEvent 创建大屏事件
func (s *ScreenEventService) CreateScreenEvent(productID, metricID uint, eventType, metricName string, oldValue, newValue, change float64, audioFile string) error {
	// 生成事件标题和消息
	title := fmt.Sprintf("%s 增长了 %.0f", metricName, change)
	message := fmt.Sprintf("%s 从 %.0f 增长到 %.0f，增长了 %.0f", metricName, oldValue, newValue, change)

	event := models.ScreenEvent{
		ProductID: productID,
		MetricID:  metricID,
		EventType: eventType,
		Title:     title,
		Message:   message,
		OldValue:  oldValue,
		NewValue:  newValue,
		Change:    change,
		IsRead:    false,
		AudioFile: audioFile,
	}

	if err := database.DB.Create(&event).Error; err != nil {
		return fmt.Errorf("创建大屏事件失败: %v", err)
	}

	log.Printf("创建大屏事件成功: %s", title)

	// 通过WebSocket推送事件到前端
	s.broadcastEventToWebSocket(productID, &event)

	return nil
}

// CreateScreenEventWithAudioConfig 使用音频配置创建大屏事件
func (s *ScreenEventService) CreateScreenEventWithAudioConfig(productID, metricID uint, eventType, metricName string, oldValue, newValue, change float64, audioConfig interface{}) error {
	// 生成事件标题和消息
	title := fmt.Sprintf("%s 增长了 %.0f", metricName, change)
	message := fmt.Sprintf("%s 从 %.0f 增长到 %.0f，增长了 %.0f", metricName, oldValue, newValue, change)

	event := models.ScreenEvent{
		ProductID: productID,
		MetricID:  metricID,
		EventType: eventType,
		Title:     title,
		Message:   message,
		OldValue:  oldValue,
		NewValue:  newValue,
		Change:    change,
		IsRead:    false,
	}

	// 处理音频配置
	if audioConfig != nil {
		// 使用反射来检查类型，避免导入循环依赖
		if configMap, ok := audioConfig.(map[string]interface{}); ok {
			alertType, _ := configMap["alert_type"].(string)
			hasCustom, _ := configMap["has_custom"].(bool)

			if alertType == "speech" {
				// 语音播报 - 将语音配置存储在AudioFile字段中作为JSON
				speechText, _ := configMap["speech_text"].(string)
				voiceType, _ := configMap["voice_type"].(string)

				speechConfig := map[string]interface{}{
					"type":       "speech",
					"text":       speechText,
					"voice_type": voiceType,
					"has_custom": hasCustom,
				}
				if speechJSON, err := json.Marshal(speechConfig); err == nil {
					event.AudioFile = string(speechJSON)
				}
			} else if alertType == "audio" {
				// 音频播放
				audioFile, _ := configMap["audio_file"].(string)
				event.AudioFile = audioFile
			}
		} else if audioFile, ok := audioConfig.(string); ok {
			// 兼容原有的字符串格式
			event.AudioFile = audioFile
		}
	}

	if err := database.DB.Create(&event).Error; err != nil {
		return fmt.Errorf("创建大屏事件失败: %v", err)
	}

	log.Printf("创建大屏事件成功: %s", title)

	// 通过WebSocket推送事件到前端
	s.broadcastEventToWebSocket(productID, &event)

	return nil
}

// GetUnreadEvents 获取未读事件
func (s *ScreenEventService) GetUnreadEvents(productID uint) ([]models.ScreenEvent, error) {
	var events []models.ScreenEvent

	err := database.DB.Where("product_id = ? AND is_read = ?", productID, false).
		Order("created_at DESC").
		Find(&events).Error

	return events, err
}

// GetRecentEvents 获取最近的事件
func (s *ScreenEventService) GetRecentEvents(productID uint, limit int) ([]models.ScreenEvent, error) {
	var events []models.ScreenEvent

	query := database.DB.Where("product_id = ?", productID).
		Order("created_at DESC")

	if limit > 0 {
		query = query.Limit(limit)
	}

	err := query.Find(&events).Error
	return events, err
}

// MarkEventAsRead 标记事件为已读
func (s *ScreenEventService) MarkEventAsRead(eventID uint) error {
	return database.DB.Model(&models.ScreenEvent{}).
		Where("id = ?", eventID).
		Update("is_read", true).Error
}

// MarkAllEventsAsRead 标记所有事件为已读
func (s *ScreenEventService) MarkAllEventsAsRead(productID uint) error {
	return database.DB.Model(&models.ScreenEvent{}).
		Where("product_id = ? AND is_read = ?", productID, false).
		Update("is_read", true).Error
}

// DeleteEvent 删除事件
func (s *ScreenEventService) DeleteEvent(eventID uint) error {
	return database.DB.Delete(&models.ScreenEvent{}, eventID).Error
}

// GetEventsByDateRange 根据日期范围获取事件
func (s *ScreenEventService) GetEventsByDateRange(productID uint, startDate, endDate time.Time) ([]models.ScreenEvent, error) {
	var events []models.ScreenEvent

	err := database.DB.Where("product_id = ? AND created_at BETWEEN ? AND ?", productID, startDate, endDate).
		Order("created_at DESC").
		Find(&events).Error

	return events, err
}

// GetEventStats 获取事件统计信息
func (s *ScreenEventService) GetEventStats(productID uint, days int) (map[string]interface{}, error) {
	startDate := time.Now().AddDate(0, 0, -days)

	stats := make(map[string]interface{})

	// 总事件数
	var totalCount int64
	if err := database.DB.Model(&models.ScreenEvent{}).
		Where("product_id = ? AND created_at >= ?", productID, startDate).
		Count(&totalCount).Error; err != nil {
		return nil, err
	}
	stats["total_events"] = totalCount

	// 未读事件数
	var unreadCount int64
	if err := database.DB.Model(&models.ScreenEvent{}).
		Where("product_id = ? AND is_read = ? AND created_at >= ?", productID, false, startDate).
		Count(&unreadCount).Error; err != nil {
		return nil, err
	}
	stats["unread_events"] = unreadCount

	// 按事件类型统计
	var eventTypeStats []struct {
		EventType string `json:"event_type"`
		Count     int64  `json:"count"`
	}
	if err := database.DB.Model(&models.ScreenEvent{}).
		Select("event_type, COUNT(*) as count").
		Where("product_id = ? AND created_at >= ?", productID, startDate).
		Group("event_type").
		Find(&eventTypeStats).Error; err != nil {
		return nil, err
	}
	stats["by_type"] = eventTypeStats

	// 按日期统计
	var dailyStats []struct {
		Date  string `json:"date"`
		Count int64  `json:"count"`
	}
	if err := database.DB.Model(&models.ScreenEvent{}).
		Select("DATE(created_at) as date, COUNT(*) as count").
		Where("product_id = ? AND created_at >= ?", productID, startDate).
		Group("DATE(created_at)").
		Order("date DESC").
		Find(&dailyStats).Error; err != nil {
		return nil, err
	}
	stats["by_date"] = dailyStats

	return stats, nil
}

// broadcastEventToWebSocket 通过WebSocket广播事件到前端
func (s *ScreenEventService) broadcastEventToWebSocket(productID uint, event *models.ScreenEvent) {
	// 构造WebSocket消息
	message := map[string]interface{}{
		"type":       "screen_event",
		"product_id": productID,
		"event_id":   event.ID,
		"event_type": event.EventType,
		"title":      event.Title,
		"message":    event.Message,
		"old_value":  event.OldValue,
		"new_value":  event.NewValue,
		"change":     event.Change,
		"audio_file": event.AudioFile,
		"timestamp":  event.CreatedAt,
	}

	log.Printf("广播大屏事件到WebSocket: %s", event.Title)

	// 使用全局事件服务发布WebSocket事件
	// 这样可以避免循环依赖
	GlobalEventService.Publish(Event{
		Type: "websocket_broadcast",
		Data: map[string]interface{}{
			"product_id": productID,
			"message":    message,
		},
		Timestamp: time.Now(),
		Source:    "screen_event_service",
	})
}

// CleanupOldEvents 清理旧事件
func (s *ScreenEventService) CleanupOldEvents(days int) error {
	cutoffDate := time.Now().AddDate(0, 0, -days)

	result := database.DB.Where("created_at < ?", cutoffDate).Delete(&models.ScreenEvent{})
	if result.Error != nil {
		return result.Error
	}

	log.Printf("清理了 %d 条旧事件", result.RowsAffected)
	return nil
}

// GetEventByID 根据ID获取事件
func (s *ScreenEventService) GetEventByID(eventID uint) (*models.ScreenEvent, error) {
	var event models.ScreenEvent
	if err := database.DB.Preload("Product").Preload("Metric").First(&event, eventID).Error; err != nil {
		return nil, err
	}
	return &event, nil
}

// UpdateEvent 更新事件
func (s *ScreenEventService) UpdateEvent(eventID uint, updates map[string]interface{}) error {
	return database.DB.Model(&models.ScreenEvent{}).Where("id = ?", eventID).Updates(updates).Error
}

// GetEventsByMetric 根据指标获取事件
func (s *ScreenEventService) GetEventsByMetric(metricID uint, limit int) ([]models.ScreenEvent, error) {
	var events []models.ScreenEvent

	query := database.DB.Where("metric_id = ?", metricID).
		Order("created_at DESC")

	if limit > 0 {
		query = query.Limit(limit)
	}

	err := query.Find(&events).Error
	return events, err
}

// GetEventsByType 根据事件类型获取事件
func (s *ScreenEventService) GetEventsByType(productID uint, eventType string, limit int) ([]models.ScreenEvent, error) {
	var events []models.ScreenEvent

	query := database.DB.Where("product_id = ? AND event_type = ?", productID, eventType).
		Order("created_at DESC")

	if limit > 0 {
		query = query.Limit(limit)
	}

	err := query.Find(&events).Error
	return events, err
}
