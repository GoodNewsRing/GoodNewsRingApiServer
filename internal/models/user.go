package models

import (
	"time"

	"gorm.io/gorm"
)

// 身份提供方（Identity Provider）标识。
// 每个用户账号只由一个 provider 的 (provider, subject) 组合唯一确定；
// 邮箱只是展示/联系信息，不参与认人（否则任一 IdP 声称某邮箱即可接管账号）。
const (
	IdentityProviderGitHub = "github"
	IdentityProviderGuest  = "guest"
)

type User struct {
	ID       uint   `json:"id" gorm:"primaryKey"`
	Username string `json:"username" gorm:"type:varchar(255);unique;not null"`
	Email    string `json:"email" gorm:"type:varchar(255);unique;not null"`
	Avatar   string `json:"avatar" gorm:"type:text"`

	// Provider 是身份来源（github / 未来 oidc:<providerID> 等）。
	// Subject 是该 provider 内稳定的用户唯一标识（GitHub 的数字 id、OIDC 的 sub）。
	// 两者组成复合唯一键，是认人的唯一依据。
	//
	// 注意：不要给 Provider/Subject 单独加 uniqueIndex——空值会让第二个同类用户
	// 直接建不出来，也会让空串查询命中任意一个用户。
	Provider string `json:"provider" gorm:"type:varchar(64);not null;default:'';index:idx_user_identity,composite:provider"`
	Subject  string `json:"subject" gorm:"type:varchar(255);not null;default:'';index:idx_user_identity,composite:subject"`

	// GithubID 是历史字段，保留用于兼容旧数据展示与旧查询；
	// 认人逻辑已改走 (Provider, Subject)，本字段不再参与身份判定。
	GithubID string `json:"github_id" gorm:"type:varchar(255)"`

	// EmailVerified 表示该邮箱是否经身份提供方验证。只有 verified 邮箱才可用于展示/找回。
	EmailVerified bool `json:"email_verified" gorm:"default:false"`

	// TenantID 是用户所属租户。租户隔离以 Tenant 为根，Product 归属租户，
	// 用户只能加入/查看本租户的产品。0 表示历史默认租户（单租户部署时全部为 0）。
	TenantID uint `json:"tenant_id" gorm:"default:0;index"`

	// ExternalGroups 保存 SSO 带来的组/角色（JSON 数组），可用于未来的部门管理员映射。
	ExternalGroups string `json:"external_groups" gorm:"type:text"`

	// ApiToken 是旧版单 token 兼容字段。用 json:"-" 禁止它随 User 一起序列化：
	// GET /api/user 等接口直接返回 User，会把长期凭证一并吐给客户端和日志。
	ApiToken    string         `json:"-" gorm:"type:varchar(255);unique"`
	IsAdmin     bool           `json:"is_admin" gorm:"default:false"`  // 是否为管理员
	IsBanned    bool           `json:"is_banned" gorm:"default:false"` // 是否被封禁
	LastLoginAt *time.Time     `json:"last_login_at"`                  // 最后登录时间
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	OwnedProducts  []Product       `json:"owned_products" gorm:"foreignKey:OwnerID"`
	ProductMembers []ProductMember `json:"product_members" gorm:"foreignKey:UserID"`
	MetricReports  []MetricReport  `json:"metric_reports" gorm:"foreignKey:UserID"`
}
