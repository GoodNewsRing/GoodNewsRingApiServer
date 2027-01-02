package models

import (
	"time"

	"gorm.io/gorm"
)

type Product struct {
	ID           uint   `json:"id" gorm:"primaryKey"`
	Name         string `json:"name" gorm:"type:varchar(255);not null"`
	Description  string `json:"description" gorm:"type:text"`
	OwnerID      uint   `json:"owner_id" gorm:"not null"`
	TenantID     uint   `json:"tenant_id" gorm:"not null;default:0;index"`
	GithubRepo   string `json:"github_repo" gorm:"type:varchar(500)"`
	HomepageURL  string `json:"homepage_url" gorm:"type:varchar(500)"`
	WebhookToken string `json:"webhook_token" gorm:"type:varchar(255);unique;index"` // GitHub Webhook认证Token
	// WebhookSecret 是 GitHub 仓库 Webhook 里填的 Secret（用于 X-Hub-Signature-256 HMAC 校验）。
	// 这是与产品级 token 性质不同的第二把钥匙：token 只说明「这条 URL 属于哪个产品」，
	// 而 URL 会出现在详情页、场景页与别人的截图里，光靠它无法阻止任何人伪造一次
	// star/fork 变化把用户的曲线与提醒刷起来。secret 为空表示沿用老行为（校验跳过）。
	//
	// 存储与既有 GitHub API Token 一致：明文入库、接口与日志一律不回显（只给
	// secret_set 布尔），因为它是「需要能拿回去贴到 GitHub」的凭证，加密后用户就
	// 无法核对自己填的是不是同一个值了。
	WebhookSecret string `json:"-" gorm:"type:varchar(255)"`
	// WebhookSecretUpdatedAt 记录最近一次设置/清除的时间，用于详情页回答
	// 「这个密钥是我什么时候设的」。清除时归零。
	WebhookSecretUpdatedAt *time.Time `json:"-"`
	// PublicDashboard 决定这块大屏是否对外公开。默认 true：老产品与「会议室里挂着的那块屏」
	// 行为不变；关掉后公开的 dashboard-metrics 与 WS 订阅同时下线（见 services.DashboardAccess）
	// —— 此前大屏能否被外人看到只能靠「猜不到 ID」，那是安全上的运气而不是控制权。
	//
	// 注意 gorm default:true 在 Create 时会把零值覆盖成默认，因此「新建即私有」不成立：
	// 新建产品一律公开，关闭只能走编辑接口显式写 false（ProductService.UpdateProductVisibility）。
	PublicDashboard bool           `json:"public_dashboard" gorm:"not null;default:true"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
	DeletedAt       gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	Owner   User            `json:"owner" gorm:"foreignKey:OwnerID"`
	Members []ProductMember `json:"members" gorm:"foreignKey:ProductID"`
	Metrics []Metric        `json:"metrics" gorm:"foreignKey:ProductID"`
}

type ProductMember struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	ProductID uint           `json:"product_id" gorm:"not null"`
	UserID    uint           `json:"user_id" gorm:"not null"`
	Role      string         `json:"role" gorm:"type:varchar(50);default:'member'"` // owner, member
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	Product Product `json:"product" gorm:"foreignKey:ProductID"`
	User    User    `json:"user" gorm:"foreignKey:UserID"`
}
