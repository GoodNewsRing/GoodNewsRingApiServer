package services

import (
	"errors"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

type ProductService struct{}

func NewProductService() *ProductService {
	return &ProductService{}
}

func (s *ProductService) CreateProduct(product *models.Product) error {
	return database.DB.Create(product).Error
}

func (s *ProductService) GetProductByID(productID uint) (*models.Product, error) {
	var product models.Product
	if err := database.DB.Preload("Owner").Preload("Members.User").Preload("Metrics").First(&product, productID).Error; err != nil {
		return nil, err
	}
	return &product, nil
}

func (s *ProductService) UpdateProduct(productID uint, name, description, githubRepo string) error {
	updates := map[string]interface{}{
		"name":        name,
		"description": description,
		"github_repo": githubRepo,
	}
	return database.DB.Model(&models.Product{}).Where("id = ?", productID).Updates(updates).Error
}

func (s *ProductService) GetUserProducts(userID uint) ([]models.Product, error) {
	var products []models.Product
	err := database.DB.Preload("Owner").Preload("Members.User").Preload("Metrics").
		Joins("LEFT JOIN product_members ON products.id = product_members.product_id").
		Where("product_members.user_id = ? OR products.owner_id = ?", userID, userID).
		Group("products.id").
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
