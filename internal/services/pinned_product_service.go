package services

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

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
			Update("order", item.Order).Error; err != nil {
			tx.Rollback()
			return err
		}
	}

	return tx.Commit().Error
}

// PinnedProductDisplay 用户对顶栏展示的个性化设置。
// Alias/Icon/Color 都是可选的覆盖值，空值表示「沿用默认」（产品名 / 默认图标 / 主题色）。
type PinnedProductDisplay struct {
	Alias string `json:"alias"`
	Icon  string `json:"icon"`
	Color string `json:"color"`
}

// pinnedIconKeys 是允许存库的图标 key，必须与前端
// GoodNewsRingWebPage/src/components/PinIconPicker 的 PIN_ICON_OPTIONS 保持一致。
// 后端不信任客户端传来的任意字符串：未知 key 直接落空值（回落默认图标），
// 免得库列里塞进前端渲染不出来的东西。
var pinnedIconKeys = map[string]bool{
	"":        true, // 默认（产品图标）
	"rocket":  true,
	"fire":    true,
	"thunder": true,
	"star":    true,
	"heart":   true,
	"bell":    true,
	"cart":    true,
	"chart":   true,
	"trophy":  true,
	"lab":     true,
	"globe":   true,
	"cloud":   true,
	"bug":     true,
	"code":    true,
	"flag":    true,
}

// normalizePinIcon 只接受已知 key，其余一律回落空值。
func normalizePinIcon(icon string) string {
	icon = strings.TrimSpace(icon)
	if !pinnedIconKeys[icon] {
		return ""
	}
	return icon
}

// normalizePinColor 只接受 #RGB / #RRGGBB 形式的十六进制色值（前端 ColorPicker
// 统一转 hex 提交）。合法则统一成小写 #rrggbb，其余一律回落空值。
func normalizePinColor(color string) string {
	color = strings.TrimSpace(color)
	if !pinHexColor.MatchString(color) {
		return ""
	}
	return strings.ToLower(color)
}

var pinHexColor = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

// UpdatePinnedProductDisplay 更新某个 pin 的展示设置。
//
// 只允许改当前用户自己的 pin：WHERE 里同时带 user_id 与 product_id，
// pin 数据是用户级隔离的，团队里别人 pin 同一个产品也不会被这里的更新命中。
func (s *PinnedProductService) UpdatePinnedProductDisplay(userID, productID uint, display PinnedProductDisplay) error {
	var pin models.PinnedProduct
	if err := database.DB.Where("user_id = ? AND product_id = ?", userID, productID).
		First(&pin).Error; err != nil {
		return errors.New("product not pinned")
	}

	// 名称是单行展示，去掉首尾空白并限制长度，避免把整段描述塞进导航栏。
	alias := strings.TrimSpace(display.Alias)
	if utf8.RuneCountInString(alias) > pinnedAliasMaxRunes {
		alias = string([]rune(alias)[:pinnedAliasMaxRunes])
	}

	return database.DB.Model(&pin).Updates(map[string]interface{}{
		"alias": alias,
		"icon":  normalizePinIcon(display.Icon),
		"color": normalizePinColor(display.Color),
	}).Error
}

const pinnedAliasMaxRunes = 32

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
		if err := tx.Model(&pin).Update("order", i).Error; err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit().Error
}
