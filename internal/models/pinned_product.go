package models

import (
	"time"

	"gorm.io/gorm"
)

// PinnedProduct 用户pin的产品表
type PinnedProduct struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UserID    uint           `json:"user_id" gorm:"not null;index"`
	ProductID uint           `json:"product_id" gorm:"not null;index"`
	Order     int            `json:"order" gorm:"not null;default:0"` // pin的顺序，数字越小越靠前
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
