package models

import (
	"time"

	"gorm.io/gorm"
)

// PinnedProduct 用户pin的产品表
//
// 这是**用户级**数据：同一条 pin 只属于创建它的那个 user（唯一索引按
// user_id + product_id 组合），团队成员各自 pin 各自的产品，互不覆盖。
// Alias/Icon/Color 是用户对顶栏展示的个性化设置，同样只对该用户生效。
type PinnedProduct struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UserID    uint           `json:"user_id" gorm:"not null;index"`
	ProductID uint           `json:"product_id" gorm:"not null;index"`
	Order     int            `json:"order" gorm:"not null;default:0"` // pin的顺序，数字越小越靠前
	Alias     string         `json:"alias" gorm:"size:32"`            // 顶栏显示用的简短名称，空则回落产品名
	Icon      string         `json:"icon" gorm:"size:48"`             // 顶栏图标 key（见前端 PIN_ICON_OPTIONS），空则用默认产品图标
	Color     string         `json:"color" gorm:"size:16"`            // 图标主题色，空则用主题主色
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	User    User    `json:"user" gorm:"foreignKey:UserID"`
	Product Product `json:"product" gorm:"foreignKey:ProductID"`
}

// TableName 指定表名
func (PinnedProduct) TableName() string {
	return "pinned_products"
}
