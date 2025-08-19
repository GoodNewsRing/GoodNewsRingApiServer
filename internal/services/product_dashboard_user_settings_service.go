package services

import (
	"errors"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

type ProductDashboardUserSettingsService struct{}

func NewProductDashboardUserSettingsService() *ProductDashboardUserSettingsService {
	return &ProductDashboardUserSettingsService{}
}

// GetUserSettings 获取用户在指定产品的大屏设置
func (s *ProductDashboardUserSettingsService) GetUserSettings(userID, productID uint) (*models.ProductDashboardUserSettingsResponse, error) {
	db := database.GetDB()
	
	var settings models.ProductDashboardUserSettings
	err := db.Where("user_id = ? AND product_id = ?", userID, productID).First(&settings).Error
	
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// 如果没有找到设置，创建默认设置
			defaultSettings := models.ProductDashboardUserSettings{
				UserID:              userID,
				ProductID:           productID,
				VoiceEnabled:        true,
				VoiceType:          "zh-CN-XiaoxiaoNeural",
				VoiceSpeed:         1.0,
				VoiceVolume:        1.0,
				ThemeID:            "tech-blue",
				AutoRefresh:        true,
				RefreshInterval:    30,
				NotificationEnabled: true,
			}
			
			if err := db.Create(&defaultSettings).Error; err != nil {
				return nil, err
			}
			
			settings = defaultSettings
		} else {
			return nil, err
		}
	}
	
	response := &models.ProductDashboardUserSettingsResponse{
		ID:                  settings.ID,
		UserID:              settings.UserID,
		ProductID:           settings.ProductID,
		VoiceEnabled:        settings.VoiceEnabled,
		VoiceType:           settings.VoiceType,
		VoiceSpeed:          settings.VoiceSpeed,
		VoiceVolume:         settings.VoiceVolume,
		ThemeID:             settings.ThemeID,
		AutoRefresh:         settings.AutoRefresh,
		RefreshInterval:     settings.RefreshInterval,
		NotificationEnabled: settings.NotificationEnabled,
		CreatedAt:           settings.CreatedAt,
		UpdatedAt:           settings.UpdatedAt,
	}
	
	return response, nil
}

// UpdateUserSettings 更新用户在指定产品的大屏设置
func (s *ProductDashboardUserSettingsService) UpdateUserSettings(userID, productID uint, req *models.ProductDashboardUserSettingsRequest) (*models.ProductDashboardUserSettingsResponse, error) {
	db := database.GetDB()
	
	var settings models.ProductDashboardUserSettings
	err := db.Where("user_id = ? AND product_id = ?", userID, productID).First(&settings).Error
	
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// 如果没有找到设置，创建新的设置
			settings = models.ProductDashboardUserSettings{
				UserID:              userID,
				ProductID:           productID,
				VoiceEnabled:        true,
				VoiceType:          "zh-CN-XiaoxiaoNeural",
				VoiceSpeed:         1.0,
				VoiceVolume:        1.0,
				ThemeID:            "tech-blue",
				AutoRefresh:        true,
				RefreshInterval:    30,
				NotificationEnabled: true,
			}
		} else {
			return nil, err
		}
	}
	
	// 更新字段（只更新非nil的字段）
	if req.VoiceEnabled != nil {
		settings.VoiceEnabled = *req.VoiceEnabled
	}
	if req.VoiceType != nil {
		settings.VoiceType = *req.VoiceType
	}
	if req.VoiceSpeed != nil {
		settings.VoiceSpeed = *req.VoiceSpeed
	}
	if req.VoiceVolume != nil {
		settings.VoiceVolume = *req.VoiceVolume
	}
	if req.ThemeID != nil {
		settings.ThemeID = *req.ThemeID
	}
	if req.AutoRefresh != nil {
		settings.AutoRefresh = *req.AutoRefresh
	}
	if req.RefreshInterval != nil {
		settings.RefreshInterval = *req.RefreshInterval
	}
	if req.NotificationEnabled != nil {
		settings.NotificationEnabled = *req.NotificationEnabled
	}
	
	// 保存到数据库
	if settings.ID == 0 {
		// 新建记录
		if err := db.Create(&settings).Error; err != nil {
			return nil, err
		}
	} else {
		// 更新记录
		if err := db.Save(&settings).Error; err != nil {
			return nil, err
		}
	}
	
	response := &models.ProductDashboardUserSettingsResponse{
		ID:                  settings.ID,
		UserID:              settings.UserID,
		ProductID:           settings.ProductID,
		VoiceEnabled:        settings.VoiceEnabled,
		VoiceType:           settings.VoiceType,
		VoiceSpeed:          settings.VoiceSpeed,
		VoiceVolume:         settings.VoiceVolume,
		ThemeID:             settings.ThemeID,
		AutoRefresh:         settings.AutoRefresh,
		RefreshInterval:     settings.RefreshInterval,
		NotificationEnabled: settings.NotificationEnabled,
		CreatedAt:           settings.CreatedAt,
		UpdatedAt:           settings.UpdatedAt,
	}
	
	return response, nil
}

// ValidateProductAccess 验证用户是否有权限访问指定产品
func (s *ProductDashboardUserSettingsService) ValidateProductAccess(userID, productID uint) error {
	db := database.GetDB()
	
	var count int64
	err := db.Table("products").
		Select("1").
		Joins("LEFT JOIN product_members ON products.id = product_members.product_id").
		Where("products.id = ? AND (products.owner_id = ? OR (product_members.user_id = ? AND product_members.deleted_at IS NULL))", 
			productID, userID, userID).
		Count(&count).Error
	
	if err != nil {
		return err
	}
	
	if count == 0 {
		return errors.New("用户无权限访问该产品")
	}
	
	return nil
}
