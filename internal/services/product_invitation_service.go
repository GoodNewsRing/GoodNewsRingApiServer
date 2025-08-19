package services

import (
	"errors"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

type ProductInvitationService struct {
	db             *gorm.DB
	messageService *MessageService
	productService *ProductService
}

func NewProductInvitationService() *ProductInvitationService {
	return &ProductInvitationService{
		db:             database.GetDB(),
		messageService: NewMessageService(),
		productService: NewProductService(),
	}
}

// CreateInvitation 创建产品邀请
func (s *ProductInvitationService) CreateInvitation(productID, inviterID uint, inviteeEmail, role, message string) (*models.ProductInvitation, error) {
	// 检查邀请者是否为产品owner
	if !s.productService.IsUserProductOwner(productID, inviterID) {
		return nil, errors.New("only product owner can invite members")
	}

	// 检查被邀请用户是否存在
	var inviteeUser models.User
	err := s.db.Where("email = ?", inviteeEmail).First(&inviteeUser).Error
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, errors.New("该邮箱用户尚未注册，请先邀请用户注册账号")
		}
		return nil, err
	}

	// 检查被邀请者是否已经是产品成员
	var existingMember models.ProductMember
	err = s.db.Where("product_id = ? AND user_id = ?", productID, inviteeUser.ID).
		First(&existingMember).Error

	if err == nil {
		return nil, errors.New("该用户已经是产品成员")
	} else if err != gorm.ErrRecordNotFound {
		return nil, err
	}

	// 检查是否已有待处理的邀请
	var existingInvitation models.ProductInvitation
	err = s.db.Where("product_id = ? AND invitee_email = ? AND status = ?",
		productID, inviteeEmail, models.InvitationStatusPending).
		First(&existingInvitation).Error

	if err == nil {
		return nil, errors.New("该用户已有待处理的邀请，请勿重复邀请")
	} else if err != gorm.ErrRecordNotFound {
		return nil, err
	}

	// 创建邀请
	invitation := &models.ProductInvitation{
		ProductID:    productID,
		InviterID:    inviterID,
		InviteeEmail: inviteeEmail,
		Role:         role,
		Status:       models.InvitationStatusPending,
		Message:      message,
		ExpiresAt:    time.Now().Add(7 * 24 * time.Hour), // 7天后过期
	}

	if err := s.db.Create(invitation).Error; err != nil {
		return nil, err
	}

	// 预加载关联数据
	if err := s.db.Preload("Product").Preload("Inviter").First(invitation, invitation.ID).Error; err != nil {
		return nil, err
	}

	// 创建邀请消息
	if err := s.messageService.CreateProductInvitationMessage(invitation); err != nil {
		// 消息创建失败不影响邀请创建，只记录错误
		// TODO: 可以考虑添加日志记录
	}

	return invitation, nil
}

// GetInvitationByUUID 根据UUID获取邀请
func (s *ProductInvitationService) GetInvitationByUUID(uuid string) (*models.ProductInvitation, error) {
	var invitation models.ProductInvitation
	err := s.db.Preload("Product").Preload("Inviter").Preload("Invitee").
		Where("uuid = ?", uuid).First(&invitation).Error

	if err != nil {
		return nil, err
	}

	return &invitation, nil
}

// AcceptInvitation 接受邀请
func (s *ProductInvitationService) AcceptInvitation(uuid string, userID uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		// 获取邀请
		var invitation models.ProductInvitation
		if err := tx.Preload("Product").Where("uuid = ?", uuid).First(&invitation).Error; err != nil {
			return err
		}

		// 检查邀请是否可以接受
		if !invitation.CanAccept() {
			if invitation.IsExpired() {
				return errors.New("invitation has expired")
			}
			return errors.New("invitation cannot be accepted")
		}

		// 检查用户邮箱是否匹配
		var user models.User
		if err := tx.First(&user, userID).Error; err != nil {
			return err
		}

		if user.Email != invitation.InviteeEmail {
			return errors.New("email does not match invitation")
		}

		// 检查用户是否已经是产品成员
		var existingMember models.ProductMember
		err := tx.Where("product_id = ? AND user_id = ?", invitation.ProductID, userID).
			First(&existingMember).Error

		if err == nil {
			return errors.New("user is already a member of this product")
		} else if err != gorm.ErrRecordNotFound {
			return err
		}

		// 接受邀请
		if err := invitation.Accept(userID); err != nil {
			return err
		}

		if err := tx.Save(&invitation).Error; err != nil {
			return err
		}

		// 添加用户为产品成员
		member := &models.ProductMember{
			ProductID: invitation.ProductID,
			UserID:    userID,
			Role:      invitation.Role,
		}

		if err := tx.Create(member).Error; err != nil {
			return err
		}

		return nil
	})
}

// RejectInvitation 拒绝邀请
func (s *ProductInvitationService) RejectInvitation(uuid string, userID uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		// 获取邀请
		var invitation models.ProductInvitation
		if err := tx.Where("uuid = ?", uuid).First(&invitation).Error; err != nil {
			return err
		}

		// 检查用户邮箱是否匹配
		var user models.User
		if err := tx.First(&user, userID).Error; err != nil {
			return err
		}

		if user.Email != invitation.InviteeEmail {
			return errors.New("email does not match invitation")
		}

		// 检查邀请是否可以拒绝
		if !invitation.CanReject() {
			if invitation.IsExpired() {
				return errors.New("invitation has expired")
			}
			return errors.New("invitation cannot be rejected")
		}

		// 拒绝邀请
		if err := invitation.Reject(); err != nil {
			return err
		}

		return tx.Save(&invitation).Error
	})
}

// CancelInvitation 取消邀请
func (s *ProductInvitationService) CancelInvitation(invitationID, userID uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		// 获取邀请
		var invitation models.ProductInvitation
		if err := tx.Where("id = ?", invitationID).First(&invitation).Error; err != nil {
			return err
		}

		// 检查权限（只有邀请者或产品owner可以取消）
		if invitation.InviterID != userID && !s.productService.IsUserProductOwner(invitation.ProductID, userID) {
			return errors.New("permission denied")
		}

		// 取消邀请
		if err := invitation.Cancel(); err != nil {
			return err
		}

		return tx.Save(&invitation).Error
	})
}

// GetProductInvitations 获取产品的邀请列表
func (s *ProductInvitationService) GetProductInvitations(productID, userID uint) ([]models.ProductInvitation, error) {
	// 检查权限
	if !s.productService.IsUserProductOwner(productID, userID) {
		return nil, errors.New("permission denied")
	}

	var invitations []models.ProductInvitation
	err := s.db.Preload("Inviter").Preload("Invitee").
		Where("product_id = ?", productID).
		Order("created_at DESC").
		Find(&invitations).Error

	return invitations, err
}

// UpdateExpiredInvitations 更新过期邀请状态
func (s *ProductInvitationService) UpdateExpiredInvitations() error {
	var invitations []models.ProductInvitation
	if err := s.db.Where("status = ? AND expires_at < ?",
		models.InvitationStatusPending, time.Now()).Find(&invitations).Error; err != nil {
		return err
	}

	for _, invitation := range invitations {
		if invitation.UpdateExpiredStatus() {
			s.db.Save(&invitation)
		}
	}

	return nil
}
