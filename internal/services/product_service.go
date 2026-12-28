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

// UpdateProductVisibility 只改「公开大屏」这一个字段。
// 单独一个方法而不是塞进 UpdateProduct 的可变参：AI 助手与场景编辑器走的是全文更新，
// 它们不该顺手把大屏下线（那是一次对外可见性变更，只应由所有者在本人的编辑页触发）。
func (s *ProductService) UpdateProductVisibility(productID uint, publicDashboard bool) error {
	return database.DB.Model(&models.Product{}).Where("id = ?", productID).
		Update("public_dashboard", publicDashboard).Error
}

func (s *ProductService) GetUserProducts(userID uint) ([]models.Product, error) {
	var products []models.Product
	// 租户隔离兜底：只有与用户同租户的产品才会被列出。
	// 显式带上 products.deleted_at IS NULL：GORM 的软删只作用于 Find 的根模型，
	// JOIN 进来的 product_members 与 WHERE 里的 owner_id 判断都不受软删保护。
	// 少了这一条，用户删掉的产品仍会以「自己创建的产品」出现（仪表板会把这批
	// 已删产品的历史事件与指标一起统计进去）。
	err := database.DB.Preload("Owner").Preload("Members.User").Preload("Metrics").
		Joins("LEFT JOIN product_members ON products.id = product_members.product_id AND product_members.deleted_at IS NULL").
		Where("(product_members.user_id = ? OR products.owner_id = ?)", userID, userID).
		Where("products.tenant_id = (SELECT tenant_id FROM users WHERE id = ?)", userID).
		Where("products.deleted_at IS NULL").
		Group("products.id").
		Order("products.created_at DESC").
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
// IsUserProductMember 判断用户是否为产品成员。租户隔离在这里统一兜底：
// 产品与用户必须同租户，否则一律视为无权限，避免每个 handler 各自漏判。
func (s *ProductService) IsUserProductMember(productID, userID uint) bool {
	if !sameTenant(productID, userID) {
		return false
	}
	var count int64
	database.DB.Model(&models.ProductMember{}).Where("product_id = ? AND user_id = ?", productID, userID).Count(&count)
	return count > 0
}

// IsUserProductOwner 判断用户是否为产品所有者（同样带租户校验）。
func (s *ProductService) IsUserProductOwner(productID, userID uint) bool {
	if !sameTenant(productID, userID) {
		return false
	}
	var count int64
	database.DB.Model(&models.Product{}).Where("id = ? AND owner_id = ?", productID, userID).Count(&count)
	return count > 0
}

// sameTenant 判断产品与用户是否属于同一租户。
// 任何一侧查不到都返回 false，让越权/异常落到拒绝分支。
func sameTenant(productID, userID uint) bool {
	var row struct {
		ProductTenant uint
		UserTenant    uint
	}
	err := database.DB.Raw("SELECT p.tenant_id AS product_tenant, u.tenant_id AS user_tenant "+
		"FROM products p JOIN users u ON u.id = ? WHERE p.id = ? AND p.deleted_at IS NULL AND u.deleted_at IS NULL",
		userID, productID).Scan(&row).Error
	if err != nil {
		return false
	}
	// Scan 未命中时结构体为零值；用额外的存在性查询区分「同租户 0」与「不存在」。
	var exists int64
	database.DB.Model(&models.Product{}).Where("id = ?", productID).Count(&exists)
	if exists == 0 {
		return false
	}
	return row.ProductTenant == row.UserTenant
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

	// 软删除产品指标下的提醒（提醒按 metric_id 关联，没有 product_id 外键）。
	// 只删指标会让提醒变成孤儿，清理脚本与统计都会继续看到它们。
	if err := tx.Where("metric_id IN (?)",
		tx.Model(&models.Metric{}).Select("id").Where("product_id = ?", productID)).
		Delete(&models.MetricAlert{}).Error; err != nil {
		tx.Rollback()
		return err
	}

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
