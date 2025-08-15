package models

import (
	"time"

	"gorm.io/gorm"
)

// ApiTokenType API Token类型
type ApiTokenType string

const (
	ApiTokenTypeUser    ApiTokenType = "user"    // 用户级别
	ApiTokenTypeProduct ApiTokenType = "product" // 产品级别
	ApiTokenTypeMetric  ApiTokenType = "metric"  // 指标级别
)

// ApiToken API Token模型
type ApiToken struct {
	ID          uint           `json:"id" gorm:"primaryKey"`
	Token       string         `json:"token" gorm:"type:varchar(255);uniqueIndex;not null"`
	Type        ApiTokenType   `json:"type" gorm:"type:varchar(50);not null"`
	Name        string         `json:"name" gorm:"type:varchar(255);not null"`        // Token名称/描述
	UserID      uint           `json:"user_id" gorm:"not null"`                       // 创建者ID
	ProductID   *uint          `json:"product_id,omitempty" gorm:"default:null"`      // 产品ID（产品级别Token）
	MetricID    *uint          `json:"metric_id,omitempty" gorm:"default:null"`       // 指标ID（指标级别Token）
	Permissions string         `json:"permissions" gorm:"type:text"`                  // 权限配置（JSON格式）
	ExpiresAt   *time.Time     `json:"expires_at,omitempty" gorm:"default:null"`      // 过期时间（可选）
	LastUsedAt  *time.Time     `json:"last_used_at,omitempty" gorm:"default:null"`    // 最后使用时间
	IsActive    bool           `json:"is_active" gorm:"default:true"`                 // 是否激活
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	User    User     `json:"user" gorm:"foreignKey:UserID"`
	Product *Product `json:"product,omitempty" gorm:"foreignKey:ProductID"`
	Metric  *Metric  `json:"metric,omitempty" gorm:"foreignKey:MetricID"`
}

// ApiTokenPermissions API Token权限配置
type ApiTokenPermissions struct {
	CanRead   bool `json:"can_read"`   // 读取权限
	CanWrite  bool `json:"can_write"`  // 写入权限
	CanReport bool `json:"can_report"` // 上报数据权限
}

// ApiTokenUsageLog API Token使用日志
type ApiTokenUsageLog struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	TokenID   uint      `json:"token_id" gorm:"not null"`
	IPAddress string    `json:"ip_address" gorm:"type:varchar(45)"`
	UserAgent string    `json:"user_agent" gorm:"type:text"`
	Endpoint  string    `json:"endpoint" gorm:"type:varchar(500)"`
	Method    string    `json:"method" gorm:"type:varchar(10)"`
	Status    int       `json:"status"`
	CreatedAt time.Time `json:"created_at"`

	// 关联关系
	Token ApiToken `json:"token" gorm:"foreignKey:TokenID"`
}

// TableName 指定表名
func (ApiToken) TableName() string {
	return "api_tokens"
}

func (ApiTokenUsageLog) TableName() string {
	return "api_token_usage_logs"
}

// IsExpired 检查Token是否过期
func (t *ApiToken) IsExpired() bool {
	if t.ExpiresAt == nil {
		return false
	}
	return time.Now().After(*t.ExpiresAt)
}

// CanAccess 检查Token是否可以访问指定资源
func (t *ApiToken) CanAccess(resourceType string, resourceID uint) bool {
	if !t.IsActive || t.IsExpired() {
		return false
	}

	switch t.Type {
	case ApiTokenTypeUser:
		// 用户级别Token可以访问该用户的所有资源
		return true
	case ApiTokenTypeProduct:
		// 产品级别Token只能访问指定产品的资源
		if resourceType == "product" {
			return t.ProductID != nil && *t.ProductID == resourceID
		}
		if resourceType == "metric" {
			// 需要检查指标是否属于该产品
			return t.ProductID != nil
		}
		return false
	case ApiTokenTypeMetric:
		// 指标级别Token只能访问指定指标
		if resourceType == "metric" {
			return t.MetricID != nil && *t.MetricID == resourceID
		}
		return false
	}

	return false
}
