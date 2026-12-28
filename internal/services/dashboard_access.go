package services

import (
	"errors"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// ErrDashboardNotPublic 表示产品存在、但所有者把公开大屏关掉了。
// 缓存不缓存由业务决定；对外的语义统一是「403 + 明确代码」，不是 404：
// 404 会让人以为地址写错，而这里要说的是「这块屏不对外了」。
var ErrDashboardNotPublic = errors.New("dashboard not public")

// DashboardAccess 是「谁能看这块公开大屏」的唯一判定点。
//
// 为什么必须只有一个判定函数：公开的 HTTP 接口 dashboard-metrics 与
// WebSocket /ws/products/:id 是同一块屏的两个入口。任何一处漏判，
// 关掉开关的产品仍然能从另一个入口被看到，而用户以为自己已经下线了。
// 因此两处 handler 都只调用这里，不允许各自写判断。
//
// 返回值语义：产品不存在 -> gorm.ErrRecordNotFound；产品存在但已关闭 -> ErrDashboardNotPublic；
// 允许公开访问 -> nil。
func DashboardAccess(productID uint) error {
	db := database.DB
	if db == nil {
		return gorm.ErrRecordNotFound
	}

	var product models.Product
	if err := db.Select("id", "public_dashboard").First(&product, productID).Error; err != nil {
		return err
	}
	if !product.PublicDashboard {
		return ErrDashboardNotPublic
	}
	return nil
}
