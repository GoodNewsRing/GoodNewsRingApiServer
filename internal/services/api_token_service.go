package services

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

type ApiTokenService struct{}

func NewApiTokenService() *ApiTokenService {
	return &ApiTokenService{}
}

// CreateUserToken 创建用户级别的API Token
func (s *ApiTokenService) CreateUserToken(userID uint, name string, permissions models.ApiTokenPermissions, expiresAt *time.Time) (*models.ApiToken, error) {
	token, err := generateSecureToken()
	if err != nil {
		return nil, err
	}

	permissionsJSON, err := json.Marshal(permissions)
	if err != nil {
		return nil, err
	}

	apiToken := &models.ApiToken{
		Token:       token,
		Type:        models.ApiTokenTypeUser,
		Name:        name,
		UserID:      userID,
		Permissions: string(permissionsJSON),
		ExpiresAt:   expiresAt,
		IsActive:    true,
	}

	if err := database.DB.Create(apiToken).Error; err != nil {
		return nil, err
	}

	return apiToken, nil
}

// CreateProductToken 创建产品级别的API Token
func (s *ApiTokenService) CreateProductToken(userID uint, productID uint, name string, permissions models.ApiTokenPermissions, expiresAt *time.Time) (*models.ApiToken, error) {
	// 检查用户是否有权限创建该产品的Token
	if !s.canUserAccessProduct(userID, productID) {
		return nil, errors.New("user does not have permission to create token for this product")
	}

	token, err := generateSecureToken()
	if err != nil {
		return nil, err
	}

	permissionsJSON, err := json.Marshal(permissions)
	if err != nil {
		return nil, err
	}

	apiToken := &models.ApiToken{
		Token:       token,
		Type:        models.ApiTokenTypeProduct,
		Name:        name,
		UserID:      userID,
		ProductID:   &productID,
		Permissions: string(permissionsJSON),
		ExpiresAt:   expiresAt,
		IsActive:    true,
	}

	if err := database.DB.Create(apiToken).Error; err != nil {
		return nil, err
	}

	return apiToken, nil
}

// CreateMetricToken 创建指标级别的API Token
func (s *ApiTokenService) CreateMetricToken(userID uint, metricID uint, name string, permissions models.ApiTokenPermissions, expiresAt *time.Time) (*models.ApiToken, error) {
	// 检查用户是否有权限创建该指标的Token
	if !s.canUserAccessMetric(userID, metricID) {
		return nil, errors.New("user does not have permission to create token for this metric")
	}

	token, err := generateSecureToken()
	if err != nil {
		return nil, err
	}

	permissionsJSON, err := json.Marshal(permissions)
	if err != nil {
		return nil, err
	}

	apiToken := &models.ApiToken{
		Token:       token,
		Type:        models.ApiTokenTypeMetric,
		Name:        name,
		UserID:      userID,
		MetricID:    &metricID,
		Permissions: string(permissionsJSON),
		ExpiresAt:   expiresAt,
		IsActive:    true,
	}

	if err := database.DB.Create(apiToken).Error; err != nil {
		return nil, err
	}

	return apiToken, nil
}

// GetUserTokens 获取用户的所有Token
func (s *ApiTokenService) GetUserTokens(userID uint) ([]models.ApiToken, error) {
	var tokens []models.ApiToken
	err := database.DB.Where("user_id = ?", userID).
		Preload("Product").
		Preload("Metric").
		Order("created_at DESC").
		Find(&tokens).Error
	return tokens, err
}

// GetTokenByValue 根据Token值获取Token信息
func (s *ApiTokenService) GetTokenByValue(tokenValue string) (*models.ApiToken, error) {
	var token models.ApiToken
	err := database.DB.Where("token = ? AND is_active = ?", tokenValue, true).
		Preload("User").
		Preload("Product").
		Preload("Metric").
		First(&token).Error
	if err != nil {
		return nil, err
	}

	// 更新最后使用时间
	now := time.Now()
	database.DB.Model(&token).Update("last_used_at", now)

	return &token, nil
}

// RenewToken 重新生成Token
func (s *ApiTokenService) RenewToken(tokenID uint, userID uint) (*models.ApiToken, error) {
	var token models.ApiToken
	if err := database.DB.Where("id = ? AND user_id = ?", tokenID, userID).First(&token).Error; err != nil {
		return nil, err
	}

	newTokenValue, err := generateSecureToken()
	if err != nil {
		return nil, err
	}

	token.Token = newTokenValue
	token.LastUsedAt = nil // 重置最后使用时间

	if err := database.DB.Save(&token).Error; err != nil {
		return nil, err
	}

	return &token, nil
}

// DeactivateToken 停用Token
func (s *ApiTokenService) DeactivateToken(tokenID uint, userID uint) error {
	return database.DB.Model(&models.ApiToken{}).
		Where("id = ? AND user_id = ?", tokenID, userID).
		Update("is_active", false).Error
}

// DeleteToken 删除Token
func (s *ApiTokenService) DeleteToken(tokenID uint, userID uint) error {
	return database.DB.Where("id = ? AND user_id = ?", tokenID, userID).
		Delete(&models.ApiToken{}).Error
}

// LogTokenUsage 记录Token使用日志
func (s *ApiTokenService) LogTokenUsage(tokenID uint, ipAddress, userAgent, endpoint, method string, status int) error {
	log := &models.ApiTokenUsageLog{
		TokenID:   tokenID,
		IPAddress: ipAddress,
		UserAgent: userAgent,
		Endpoint:  endpoint,
		Method:    method,
		Status:    status,
	}

	return database.DB.Create(log).Error
}

// canUserAccessProduct 检查用户是否可以访问产品
func (s *ApiTokenService) canUserAccessProduct(userID uint, productID uint) bool {
	var count int64
	database.DB.Model(&models.Product{}).
		Where("id = ? AND (owner_id = ? OR id IN (SELECT product_id FROM product_members WHERE user_id = ?))",
			productID, userID, userID).
		Count(&count)
	return count > 0
}

// canUserAccessMetric 检查用户是否可以访问指标
func (s *ApiTokenService) canUserAccessMetric(userID uint, metricID uint) bool {
	var count int64
	database.DB.Model(&models.Metric{}).
		Joins("JOIN products ON metrics.product_id = products.id").
		Where("metrics.id = ? AND (products.owner_id = ? OR products.id IN (SELECT product_id FROM product_members WHERE user_id = ?))",
			metricID, userID, userID).
		Count(&count)
	return count > 0
}

// generateSecureToken 生成安全的Token
func generateSecureToken() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}
