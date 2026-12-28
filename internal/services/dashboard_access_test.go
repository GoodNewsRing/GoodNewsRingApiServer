package services

import (
	"errors"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// 判定函数本身的行为：产品没有 -> not found；开着 -> nil；关着 -> ErrDashboardNotPublic。
// handler 侧只负责把这三个结果映射成 HTTP 码，因此这里的边界就是「谁能看到大屏」的边界。
func TestDashboardAccessHelper(t *testing.T) {
	db := svc2SetupDB(t, &models.Product{})
	svc2UseGlobalDB(t, db)

	if err := DashboardAccess(999); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("不存在的产品应返回 ErrRecordNotFound，实际 %v", err)
	}

	open := models.Product{Name: "open", OwnerID: 1, WebhookToken: "wt-open"}
	if err := db.Create(&open).Error; err != nil {
		t.Fatalf("create open product: %v", err)
	}
	if err := DashboardAccess(open.ID); err != nil {
		t.Fatalf("默认新建的产品应允许公开访问，实际 %v", err)
	}

	// 关闭只能走显式更新：gorm 的 default:true 会在 Create 时把零值覆盖成默认值。
	closed := models.Product{Name: "closed", OwnerID: 1, WebhookToken: "wt-closed"}
	if err := db.Create(&closed).Error; err != nil {
		t.Fatalf("create closed product: %v", err)
	}
	if err := NewProductService().UpdateProductVisibility(closed.ID, false); err != nil {
		t.Fatalf("close visibility: %v", err)
	}
	if err := DashboardAccess(closed.ID); !errors.Is(err, ErrDashboardNotPublic) {
		t.Fatalf("关闭公开大屏的产品应返回 ErrDashboardNotPublic，实际 %v", err)
	}
}

func TestUpdateProductVisibility(t *testing.T) {
	db := svc2SetupDB(t, &models.Product{})
	svc2UseGlobalDB(t, db)

	product := models.Product{Name: "vis", OwnerID: 1, WebhookToken: "wt-vis"}
	if err := db.Create(&product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}

	if err := NewProductService().UpdateProductVisibility(product.ID, false); err != nil {
		t.Fatalf("close visibility: %v", err)
	}
	var reloaded models.Product
	if err := db.First(&reloaded, product.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.PublicDashboard {
		t.Fatalf("关闭后应落库 false")
	}

	// 只改可见性不能碰到名字/描述
	if reloaded.Name != "vis" {
		t.Fatalf("可见性更新不应改动名称，实际 %q", reloaded.Name)
	}
}
