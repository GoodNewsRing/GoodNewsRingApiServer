package models

import (
	"time"

	"gorm.io/gorm"
)

// ProductDashboardUserSettings 产品大屏用户设置
type ProductDashboardUserSettings struct {
	ID        uint `json:"id" gorm:"primaryKey"`
	UserID    uint `json:"user_id" gorm:"not null;index"`
	ProductID uint `json:"product_id" gorm:"not null;index"`

	// 语音设置
	VoiceEnabled bool    `json:"voice_enabled" gorm:"default:true"`
	VoiceType    string  `json:"voice_type" gorm:"type:varchar(100);default:'zh-CN-XiaoxiaoNeural'"`
	VoiceSpeed   float32 `json:"voice_speed" gorm:"default:1.0"`
	VoiceVolume  float32 `json:"voice_volume" gorm:"default:1.0"`

	// 主题设置
	ThemeID        string `json:"theme_id" gorm:"type:varchar(50);default:'tech-blue'"`
	FavoriteThemes string `json:"favorite_themes" gorm:"type:text"` // JSON数组格式存储收藏的主题ID

	// 显示设置
	AutoRefresh     bool `json:"auto_refresh" gorm:"default:true"`
	RefreshInterval int  `json:"refresh_interval" gorm:"default:30"` // 秒

	// 通知设置
	NotificationEnabled bool `json:"notification_enabled" gorm:"default:true"`

	// 背景图片设置
	BackgroundImageURL     string  `json:"background_image_url" gorm:"type:text"`
	BackgroundImageEnabled bool    `json:"background_image_enabled" gorm:"default:false"`
	BackgroundOpacity      float32 `json:"background_opacity" gorm:"default:0.3"`

	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	User    User    `json:"user" gorm:"foreignKey:UserID"`
	Product Product `json:"product" gorm:"foreignKey:ProductID"`
}

// TableName 指定表名
func (ProductDashboardUserSettings) TableName() string {
	return "product_dashboard_user_settings"
}

// ProductDashboardUserSettingsRequest 用户设置请求结构
type ProductDashboardUserSettingsRequest struct {
	VoiceEnabled        *bool     `json:"voice_enabled,omitempty"`
	VoiceType           *string   `json:"voice_type,omitempty"`
	VoiceSpeed          *float32  `json:"voice_speed,omitempty"`
	VoiceVolume         *float32  `json:"voice_volume,omitempty"`
	ThemeID             *string   `json:"theme_id,omitempty"`
	FavoriteThemes      *[]string `json:"favorite_themes,omitempty"` // 收藏的主题ID列表
	AutoRefresh         *bool     `json:"auto_refresh,omitempty"`
	RefreshInterval     *int      `json:"refresh_interval,omitempty"`
	NotificationEnabled *bool     `json:"notification_enabled,omitempty"`
	// 背景图片设置
	BackgroundImageURL     *string  `json:"background_image_url,omitempty"`
	BackgroundImageEnabled *bool    `json:"background_image_enabled,omitempty"`
	BackgroundOpacity      *float32 `json:"background_opacity,omitempty"`
}

// ProductDashboardUserSettingsResponse 用户设置响应结构
type ProductDashboardUserSettingsResponse struct {
	ID                  uint      `json:"id"`
	UserID              uint      `json:"user_id"`
	ProductID           uint      `json:"product_id"`
	VoiceEnabled        bool      `json:"voice_enabled"`
	VoiceType           string    `json:"voice_type"`
	VoiceSpeed          float32   `json:"voice_speed"`
	VoiceVolume         float32   `json:"voice_volume"`
	ThemeID             string    `json:"theme_id"`
	FavoriteThemes      []string  `json:"favorite_themes"` // 收藏的主题ID列表
	AutoRefresh         bool      `json:"auto_refresh"`
	RefreshInterval     int       `json:"refresh_interval"`
	NotificationEnabled bool      `json:"notification_enabled"`
	// 背景图片设置
	BackgroundImageURL     string  `json:"background_image_url"`
	BackgroundImageEnabled bool    `json:"background_image_enabled"`
	BackgroundOpacity      float32 `json:"background_opacity"`
	CreatedAt              time.Time `json:"created_at"`
	UpdatedAt              time.Time `json:"updated_at"`
}
