package services

import (
	"errors"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

type PinnedProductService struct{}

func NewPinnedProductService() *PinnedProductService {
	return &PinnedProductService{}
}

// PinProduct pin一个产品到导航栏
func (s *PinnedProductService) PinProduct(userID, productID uint) error {
	// 检查是否已经pin过
	var existingPin models.PinnedProduct
	if err := database.DB.Where("user_id = ? AND product_id = ?", userID, productID).First(&existingPin).Error; err == nil {
		return errors.New("product already pinned")
	}

	// 获取当前用户pin的产品数量，用于设置order
	var count int64
	database.DB.Model(&models.PinnedProduct{}).Where("user_id = ?", userID).Count(&count)

	// 创建新的pin记录
	pinnedProduct := models.PinnedProduct{
		UserID:    userID,
		ProductID: productID,
		Order:     int(count), // 新pin的产品排在最后
	}

	return database.DB.Create(&pinnedProduct).Error
}

// UnpinProduct 取消pin一个产品
func (s *PinnedProductService) UnpinProduct(userID, productID uint) error {
	// 查找要删除的pin记录
	var pinnedProduct models.PinnedProduct
	if err := database.DB.Where("user_id = ? AND product_id = ?", userID, productID).First(&pinnedProduct).Error; err != nil {
		return errors.New("product not pinned")
	}

	// 删除pin记录
	if err := database.DB.Delete(&pinnedProduct).Error; err != nil {
		return err
	}

	// 重新排序剩余的pin记录
	return s.reorderPinnedProducts(userID)
}

// GetUserPinnedProducts 获取用户pin的产品列表
func (s *PinnedProductService) GetUserPinnedProducts(userID uint) ([]models.PinnedProduct, error) {
	var pinnedProducts []models.PinnedProduct
	// 使用Joins来确保只返回产品存在且未删除的pin记录
	err := database.DB.
		Joins("JOIN products ON products.id = pinned_products.product_id AND products.deleted_at IS NULL").
		Preload("Product").
		Where("pinned_products.user_id = ?", userID).
		Order("pinned_products.`order` ASC").
		Find(&pinnedProducts).Error
	return pinnedProducts, err
}

// UpdatePinnedProductsOrder 更新pin产品的顺序
func (s *PinnedProductService) UpdatePinnedProductsOrder(userID uint, productOrders []struct {
	ProductID uint `json:"product_id"`
	Order     int  `json:"order"`
}) error {
	// 开始事务
	tx := database.DB.Begin()
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	// 更新每个产品的order
	for _, item := range productOrders {
		if err := tx.Model(&models.PinnedProduct{}).
			Where("user_id = ? AND product_id = ?", userID, item.ProductID).
			Update("\"order\"", item.Order).Error; err != nil {
			tx.Rollback()
			return err
		}
	}

	return tx.Commit().Error
}

// IsProductPinned 检查产品是否被用户pin
func (s *PinnedProductService) IsProductPinned(userID, productID uint) bool {
	var count int64
	database.DB.Model(&models.PinnedProduct{}).
		Where("user_id = ? AND product_id = ?", userID, productID).
		Count(&count)
	return count > 0
}

// reorderPinnedProducts 重新排序pin的产品（删除后调用）
func (s *PinnedProductService) reorderPinnedProducts(userID uint) error {
	var pinnedProducts []models.PinnedProduct
	if err := database.DB.Where("user_id = ?", userID).
		Order("`order` ASC").
		Find(&pinnedProducts).Error; err != nil {
		return err
	}

	// 重新设置order
	tx := database.DB.Begin()
	for i, pin := range pinnedProducts {
		if err := tx.Model(&pin).Update("`order`", i).Error; err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit().Error
}
