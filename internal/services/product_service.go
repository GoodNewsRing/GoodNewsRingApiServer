package services

import (
	"crypto/rand"
	"encoding/hex"
	"errors"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

type ProductService struct{}

func NewProductService() *ProductService {
	return &ProductService{}
}

func (s *ProductService) CreateProduct(product *models.Product) error {
	// 生成唯一的webhook token
	if product.WebhookToken == "" {
		token, err := generateWebhookToken()
		if err != nil {
			return err
		}
		product.WebhookToken = token
	}

	return database.DB.Create(product).Error
}

func (s *ProductService) GetProductByID(productID uint) (*models.Product, error) {
	var product models.Product
	if err := database.DB.Preload("Owner").Preload("Members.User").Preload("Metrics").First(&product, productID).Error; err != nil {
		return nil, err
	}
	return &product, nil
}

func (s *ProductService) UpdateProduct(productID uint, name, description, githubRepo, homepageURL string) error {
	updates := map[string]interface{}{
		"name":         name,
		"description":  description,
		"github_repo":  githubRepo,
		"homepage_url": homepageURL,
	}
	return database.DB.Model(&models.Product{}).Where("id = ?", productID).Updates(updates).Error
}

func (s *ProductService) GetUserProducts(userID uint) ([]models.Product, error) {
	var products []models.Product
	err := database.DB.Preload("Owner").Preload("Members.User").Preload("Metrics").
		Joins("LEFT JOIN product_members ON products.id = product_members.product_id").
		Where("product_members.user_id = ? OR products.owner_id = ?", userID, userID).
		Group("products.id").
		Order("created_at DESC").
		Find(&products).Error
	return products, err
}

func (s *ProductService) AddMember(productID, userID uint, role string) error {
	// 检查用户是否已经是成员
	var existingMember models.ProductMember
	if err := database.DB.Where("product_id = ? AND user_id = ?", productID, userID).First(&existingMember).Error; err == nil {
		return errors.New("user is already a member")
	}

	member := &models.ProductMember{
		ProductID: productID,
		UserID:    userID,
		Role:      role,
	}

	return database.DB.Create(member).Error
}

func (s *ProductService) RemoveMember(productID, userID uint) error {
	return database.DB.Where("product_id = ? AND user_id = ?", productID, userID).Delete(&models.ProductMember{}).Error
}

// GetProductMembers 获取产品成员列表
func (s *ProductService) GetProductMembers(productID uint) ([]models.ProductMember, error) {
	var members []models.ProductMember
	err := database.DB.Preload("User").Where("product_id = ?", productID).Find(&members).Error
	return members, err
}

// IsUserProductMember 检查用户是否为产品成员
func (s *ProductService) IsUserProductMember(productID, userID uint) bool {
	var count int64
	database.DB.Model(&models.ProductMember{}).Where("product_id = ? AND user_id = ?", productID, userID).Count(&count)
	return count > 0
}

func (s *ProductService) IsUserProductOwner(productID, userID uint) bool {
	var count int64
	database.DB.Model(&models.Product{}).Where("id = ? AND owner_id = ?", productID, userID).Count(&count)
	return count > 0
}

// GetUserTeamMembersCount 获取用户参与的所有产品的团队成员总数（去重）
func (s *ProductService) GetUserTeamMembersCount(userID uint) (int, error) {
	// 获取用户参与的所有产品ID
	var productIDs []uint
	err := database.DB.Model(&models.Product{}).
		Select("products.id").
		Joins("LEFT JOIN product_members ON products.id = product_members.product_id").
		Where("product_members.user_id = ? OR products.owner_id = ?", userID, userID).
		Group("products.id").
		Pluck("id", &productIDs).Error

	if err != nil {
		return 0, err
	}

	if len(productIDs) == 0 {
		return 0, nil
	}

	// 使用map来去重所有参与这些产品的用户ID
	userSet := make(map[uint]bool)

	// 添加所有产品的所有者
	var owners []uint
	err = database.DB.Model(&models.Product{}).
		Select("owner_id").
		Where("id IN ?", productIDs).
		Pluck("owner_id", &owners).Error

	if err != nil {
		return 0, err
	}

	for _, ownerID := range owners {
		userSet[ownerID] = true
	}

	// 添加所有产品的成员
	var members []uint
	err = database.DB.Model(&models.ProductMember{}).
		Select("user_id").
		Where("product_id IN ?", productIDs).
		Pluck("user_id", &members).Error

	if err != nil {
		return 0, err
	}

	for _, memberID := range members {
		userSet[memberID] = true
	}

	// 返回去重后的用户数量
	return len(userSet), nil
}

// GetUserRecentProducts 获取用户最近创建的产品
func (s *ProductService) GetUserRecentProducts(userID uint, limit int) ([]models.Product, error) {
	var products []models.Product
	err := database.DB.Preload("Owner").
		Where("owner_id = ?", userID).
		Order("created_at DESC").
		Limit(limit).
		Find(&products).Error
	return products, err
}

// DeleteProduct 删除产品（软删除）
func (s *ProductService) DeleteProduct(productID uint) error {
	// 使用事务来确保数据一致性
	tx := database.DB.Begin()
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	// 软删除产品相关的指标
	if err := tx.Where("product_id = ?", productID).Delete(&models.Metric{}).Error; err != nil {
		tx.Rollback()
		return err
	}

	// 软删除产品成员关系
	if err := tx.Where("product_id = ?", productID).Delete(&models.ProductMember{}).Error; err != nil {
		tx.Rollback()
		return err
	}

	// 删除固定产品关系
	if err := tx.Where("product_id = ?", productID).Delete(&models.PinnedProduct{}).Error; err != nil {
		tx.Rollback()
		return err
	}

	// 软删除产品本身
	if err := tx.Delete(&models.Product{}, productID).Error; err != nil {
		tx.Rollback()
		return err
	}

	return tx.Commit().Error
}

// AddProductMember 添加产品成员
func (s *ProductService) AddProductMember(productID uint, userID uint, role string) error {
	member := &models.ProductMember{
		ProductID: productID,
		UserID:    userID,
		Role:      role,
	}
	return database.DB.Create(member).Error
}

// generateWebhookToken 生成唯一的webhook token
func generateWebhookToken() (string, error) {
	// 生成32字节的随机数据
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	// 转换为十六进制字符串
	return hex.EncodeToString(bytes), nil
}
