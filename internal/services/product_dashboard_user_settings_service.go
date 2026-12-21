package services

import (
	"encoding/json"
	"errors"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

type ProductDashboardUserSettingsService struct{}

func NewProductDashboardUserSettingsService() *ProductDashboardUserSettingsService {
	return &ProductDashboardUserSettingsService{}
}

// parseFavoriteThemes 解析收藏主题JSON字符串为数组
func parseFavoriteThemes(jsonStr string) []string {
	if jsonStr == "" {
		return []string{}
	}
	var themes []string
	if err := json.Unmarshal([]byte(jsonStr), &themes); err != nil {
		return []string{}
	}
	return themes
}

// serializeFavoriteThemes 将收藏主题数组序列化为JSON字符串
func serializeFavoriteThemes(themes []string) string {
	if themes == nil || len(themes) == 0 {
		return "[]"
	}
	data, err := json.Marshal(themes)
	if err != nil {
		return "[]"
	}
	return string(data)
}

// GetUserSettings 获取指定产品的大屏设置（产品级共享配置）
func (s *ProductDashboardUserSettingsService) GetUserSettings(userID, productID uint) (*models.ProductDashboardUserSettingsResponse, error) {
	db := database.GetDB()

	var settings models.ProductDashboardUserSettings
	// 产品级配置：同一产品所有有权限用户共享同一条设置记录
	err := db.Where("product_id = ?", productID).Order("updated_at DESC").First(&settings).Error

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// 如果没有找到设置，创建产品级默认设置
			ownerID, ownerErr := s.getProductOwnerID(db, productID)
			if ownerErr != nil {
				ownerID = userID
			}

			defaultSettings := models.ProductDashboardUserSettings{
				UserID:                 ownerID,
				ProductID:              productID,
				VoiceEnabled:           true,
				VoiceType:              "zh-CN-XiaoxiaoNeural",
				VoiceSpeed:             1.0,
				VoiceVolume:            1.0,
				ThemeID:                "tech-blue",
				FavoriteThemes:         "[]",
				AutoRefresh:            true,
				RefreshInterval:        30,
				NotificationEnabled:    true,
				BackgroundImageURL:     "",
				BackgroundImageEnabled: false,
				BackgroundOpacity:      0.3,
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
		ID:                     settings.ID,
		UserID:                 settings.UserID,
		ProductID:              settings.ProductID,
		VoiceEnabled:           settings.VoiceEnabled,
		VoiceType:              settings.VoiceType,
		VoiceSpeed:             settings.VoiceSpeed,
		VoiceVolume:            settings.VoiceVolume,
		ThemeID:                settings.ThemeID,
		FavoriteThemes:         parseFavoriteThemes(settings.FavoriteThemes),
		AutoRefresh:            settings.AutoRefresh,
		RefreshInterval:        settings.RefreshInterval,
		NotificationEnabled:    settings.NotificationEnabled,
		BackgroundImageURL:     settings.BackgroundImageURL,
		BackgroundImageEnabled: settings.BackgroundImageEnabled,
		BackgroundOpacity:      settings.BackgroundOpacity,
		CreatedAt:              settings.CreatedAt,
		UpdatedAt:              settings.UpdatedAt,
	}

	return response, nil
}

// UpdateUserSettings 更新指定产品的大屏设置（产品级共享配置）
func (s *ProductDashboardUserSettingsService) UpdateUserSettings(userID, productID uint, req *models.ProductDashboardUserSettingsRequest) (*models.ProductDashboardUserSettingsResponse, error) {
	db := database.GetDB()

	var settings models.ProductDashboardUserSettings
	// 产品级配置：同一产品所有有权限用户共享同一条设置记录
	err := db.Where("product_id = ?", productID).Order("updated_at DESC").First(&settings).Error

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// 如果没有找到设置，创建新的产品级设置
			ownerID, ownerErr := s.getProductOwnerID(db, productID)
			if ownerErr != nil {
				ownerID = userID
			}

			settings = models.ProductDashboardUserSettings{
				UserID:                 ownerID,
				ProductID:              productID,
				VoiceEnabled:           true,
				VoiceType:              "zh-CN-XiaoxiaoNeural",
				VoiceSpeed:             1.0,
				VoiceVolume:            1.0,
				ThemeID:                "tech-blue",
				FavoriteThemes:         "[]",
				AutoRefresh:            true,
				RefreshInterval:        30,
				NotificationEnabled:    true,
				BackgroundImageURL:     "",
				BackgroundImageEnabled: false,
				BackgroundOpacity:      0.3,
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
	if req.FavoriteThemes != nil {
		settings.FavoriteThemes = serializeFavoriteThemes(*req.FavoriteThemes)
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
	// 背景图片设置
	if req.BackgroundImageURL != nil {
		settings.BackgroundImageURL = *req.BackgroundImageURL
	}
	if req.BackgroundImageEnabled != nil {
		settings.BackgroundImageEnabled = *req.BackgroundImageEnabled
	}
	if req.BackgroundOpacity != nil {
		settings.BackgroundOpacity = *req.BackgroundOpacity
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
		ID:                     settings.ID,
		UserID:                 settings.UserID,
		ProductID:              settings.ProductID,
		VoiceEnabled:           settings.VoiceEnabled,
		VoiceType:              settings.VoiceType,
		VoiceSpeed:             settings.VoiceSpeed,
		VoiceVolume:            settings.VoiceVolume,
		ThemeID:                settings.ThemeID,
		FavoriteThemes:         parseFavoriteThemes(settings.FavoriteThemes),
		AutoRefresh:            settings.AutoRefresh,
		RefreshInterval:        settings.RefreshInterval,
		NotificationEnabled:    settings.NotificationEnabled,
		BackgroundImageURL:     settings.BackgroundImageURL,
		BackgroundImageEnabled: settings.BackgroundImageEnabled,
		BackgroundOpacity:      settings.BackgroundOpacity,
		CreatedAt:              settings.CreatedAt,
		UpdatedAt:              settings.UpdatedAt,
	}

	return response, nil
}

// ValidateProductAccess 验证用户是否有权限访问指定产品
func (s *ProductDashboardUserSettingsService) ValidateProductAccess(userID, productID uint) error {
	db := database.GetDB()

	var count int64
	// products.deleted_at IS NULL：已删产品不应再被授权访问（Table() 不套打软删条件）。
	err := db.Table("products").
		Joins("LEFT JOIN product_members ON products.id = product_members.product_id").
		Where("products.id = ? AND products.deleted_at IS NULL AND (products.owner_id = ? OR (product_members.user_id = ? AND product_members.deleted_at IS NULL))",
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

func (s *ProductDashboardUserSettingsService) getProductOwnerID(db *gorm.DB, productID uint) (uint, error) {
	var product models.Product
	if err := db.Select("owner_id").Where("id = ?", productID).First(&product).Error; err != nil {
		return 0, err
	}
	return product.OwnerID, nil
}
