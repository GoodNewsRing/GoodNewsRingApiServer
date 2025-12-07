package services

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

type ProductNotificationService struct{}

func NewProductNotificationService() *ProductNotificationService {
	return &ProductNotificationService{}
}

// GetProductNotifications 获取产品的所有通知配置
func (s *ProductNotificationService) GetProductNotifications(productID uint, userID uint) ([]models.ProductNotification, error) {
	db := database.GetDB()

	// 检查用户是否有权限访问该产品
	if !s.hasProductAccess(productID, userID) {
		return nil, errors.New("无权限访问该产品")
	}

	var notifications []models.ProductNotification
	err := db.Where("product_id = ?", productID).Find(&notifications).Error
	if err != nil {
		return nil, fmt.Errorf("获取通知配置失败: %v", err)
	}

	return notifications, nil
}

// GetNotificationByID 根据ID获取通知配置
func (s *ProductNotificationService) GetNotificationByID(id uint, userID uint) (*models.ProductNotification, error) {
	db := database.GetDB()

	var notification models.ProductNotification
	err := db.First(&notification, id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("通知配置不存在")
		}
		return nil, fmt.Errorf("获取通知配置失败: %v", err)
	}

	// 检查用户是否有权限访问该产品
	if !s.hasProductAccess(notification.ProductID, userID) {
		return nil, errors.New("无权限访问该通知配置")
	}

	return &notification, nil
}

// CreateNotification 创建通知配置
func (s *ProductNotificationService) CreateNotification(notification *models.ProductNotification, userID uint) error {
	db := database.GetDB()

	// 检查用户是否有权限访问该产品
	if !s.hasProductAccess(notification.ProductID, userID) {
		return errors.New("无权限访问该产品")
	}

	// 验证通知配置
	if err := s.validateNotificationConfig(notification); err != nil {
		return err
	}

	err := db.Create(notification).Error
	if err != nil {
		return fmt.Errorf("创建通知配置失败: %v", err)
	}

	return nil
}

// UpdateNotification 更新通知配置
func (s *ProductNotificationService) UpdateNotification(id uint, updates *models.ProductNotification, userID uint) error {
	db := database.GetDB()

	// 获取现有通知配置
	existingNotification, err := s.GetNotificationByID(id, userID)
	if err != nil {
		return err
	}

	// 验证通知配置
	if err := s.validateNotificationConfig(updates); err != nil {
		return err
	}

	// 更新字段
	updateData := map[string]interface{}{
		"name":        updates.Name,
		"type":        updates.Type,
		"enabled":     updates.Enabled,
		"config":      updates.Config,
		"description": updates.Description,
	}

	err = db.Model(existingNotification).Updates(updateData).Error
	if err != nil {
		return fmt.Errorf("更新通知配置失败: %v", err)
	}

	return nil
}

// DeleteNotification 删除通知配置
func (s *ProductNotificationService) DeleteNotification(id uint, userID uint) error {
	db := database.GetDB()

	// 获取现有通知配置（检查权限）
	_, err := s.GetNotificationByID(id, userID)
	if err != nil {
		return err
	}

	err = db.Delete(&models.ProductNotification{}, id).Error
	if err != nil {
		return fmt.Errorf("删除通知配置失败: %v", err)
	}

	return nil
}

// hasProductAccess 检查用户是否有权限访问产品
func (s *ProductNotificationService) hasProductAccess(productID uint, userID uint) bool {
	db := database.GetDB()

	var count int64
	// 检查用户是否是产品所有者或成员
	db.Table("products").
		Where("id = ? AND (owner_id = ? OR id IN (SELECT product_id FROM product_members WHERE user_id = ?))",
			productID, userID, userID).
		Count(&count)

	return count > 0
}

// validateNotificationConfig 验证通知配置
func (s *ProductNotificationService) validateNotificationConfig(notification *models.ProductNotification) error {
	if notification.Name == "" {
		return errors.New("通知配置名称不能为空")
	}

	if notification.Config == "" {
		return errors.New("通知配置不能为空")
	}

	// 根据通知类型验证配置格式
	switch notification.Type {
	case models.NotificationTypeWorkWechat:
		var config models.WorkWechatConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("企业微信通知配置格式错误")
		}
		if config.WebhookURL == "" {
			return errors.New("企业微信Webhook URL不能为空")
		}
	case models.NotificationTypeDingTalk:
		var config models.DingTalkConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("钉钉通知配置格式错误")
		}
		if config.WebhookURL == "" {
			return errors.New("钉钉Webhook URL不能为空")
		}
	case models.NotificationTypeFeishu:
		var config models.FeishuConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("飞书通知配置格式错误")
		}
		if config.WebhookURL == "" {
			return errors.New("飞书Webhook URL不能为空")
		}
	case models.NotificationTypeServerChan:
		var config models.ServerChanConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Server酱通知配置格式错误")
		}
		if config.SendKey == "" {
			return errors.New("Server酱SendKey不能为空")
		}
	default:
		return errors.New("不支持的通知类型")
	}

	return nil
}
