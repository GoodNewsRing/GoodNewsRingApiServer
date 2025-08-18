package services

import (
	"fmt"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

type MessageService struct {
	db *gorm.DB
}

func NewMessageService() *MessageService {
	return &MessageService{
		db: database.GetDB(),
	}
}

// GetUserMessages 获取用户的消息列表
func (s *MessageService) GetUserMessages(userID uint, page, pageSize int, status string) ([]models.Message, int64, error) {
	var messages []models.Message
	var total int64

	query := s.db.Where("receiver_id = ?", userID)

	// 状态过滤
	if status != "" {
		query = query.Where("status = ?", status)
	}

	// 获取总数
	if err := query.Model(&models.Message{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// 分页查询
	offset := (page - 1) * pageSize
	if err := query.Preload("Sender").
		Order("created_at DESC").
		Offset(offset).
		Limit(pageSize).
		Find(&messages).Error; err != nil {
		return nil, 0, err
	}

	return messages, total, nil
}

// GetUnreadMessageCount 获取用户未读消息数量
func (s *MessageService) GetUnreadMessageCount(userID uint) (int64, error) {
	var count int64
	err := s.db.Model(&models.Message{}).
		Where("receiver_id = ? AND status = ?", userID, models.MessageStatusUnread).
		Count(&count).Error
	return count, err
}

// MarkMessageAsRead 标记消息为已读
func (s *MessageService) MarkMessageAsRead(messageID, userID uint) error {
	result := s.db.Model(&models.Message{}).
		Where("id = ? AND receiver_id = ?", messageID, userID).
		Update("status", models.MessageStatusRead)

	if result.Error != nil {
		return result.Error
	}

	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}

	return nil
}

// MarkAllMessagesAsRead 标记用户所有消息为已读
func (s *MessageService) MarkAllMessagesAsRead(userID uint) error {
	return s.db.Model(&models.Message{}).
		Where("receiver_id = ? AND status = ?", userID, models.MessageStatusUnread).
		Update("status", models.MessageStatusRead).Error
}

// CreateMessage 创建消息
func (s *MessageService) CreateMessage(message *models.Message) error {
	return s.db.Create(message).Error
}

// CreateProductInvitationMessage 创建产品邀请消息
func (s *MessageService) CreateProductInvitationMessage(invitation *models.ProductInvitation) error {
	// 查找被邀请用户
	var invitee models.User
	if err := s.db.Where("email = ?", invitation.InviteeEmail).First(&invitee).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			// 用户不存在，暂时不发送消息，等用户注册后再处理
			return nil
		}
		return err
	}

	// 更新邀请记录的被邀请者ID
	invitation.InviteeID = &invitee.ID
	if err := s.db.Save(invitation).Error; err != nil {
		return err
	}

	// 创建邀请消息
	message := &models.Message{
		Type:        models.MessageTypeProductInvitation,
		SenderID:    &invitation.InviterID,
		ReceiverID:  invitee.ID,
		Title:       fmt.Sprintf("产品邀请：%s", invitation.Product.Name),
		Content:     fmt.Sprintf("用户 %s 邀请您加入产品 \"%s\"", invitation.Inviter.Username, invitation.Product.Name),
		Status:      models.MessageStatusUnread,
		RelatedID:   &invitation.ID,
		RelatedType: "invitation",
		ExtraData:   fmt.Sprintf(`{"invitation_uuid":"%s"}`, invitation.UUID), // 存储邀请UUID
		ExpiresAt:   &invitation.ExpiresAt,
	}

	if invitation.Message != "" {
		message.Content += fmt.Sprintf("\n\n邀请消息：%s", invitation.Message)
	}

	return s.CreateMessage(message)
}

// GetMessageByID 根据ID获取消息
func (s *MessageService) GetMessageByID(messageID, userID uint) (*models.Message, error) {
	var message models.Message
	err := s.db.Preload("Sender").
		Where("id = ? AND receiver_id = ?", messageID, userID).
		First(&message).Error

	if err != nil {
		return nil, err
	}

	return &message, nil
}

// DeleteMessage 删除消息
func (s *MessageService) DeleteMessage(messageID, userID uint) error {
	result := s.db.Where("id = ? AND receiver_id = ?", messageID, userID).
		Delete(&models.Message{})

	if result.Error != nil {
		return result.Error
	}

	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}

	return nil
}

// CleanupExpiredMessages 清理过期消息
func (s *MessageService) CleanupExpiredMessages() error {
	now := time.Now()
	return s.db.Where("expires_at IS NOT NULL AND expires_at < ?", now).
		Delete(&models.Message{}).Error
}
