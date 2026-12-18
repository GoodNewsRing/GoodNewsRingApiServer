package services

import (
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

func TestPinnedProductService_PinUnpin(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewPinnedProductService()

	user := svc2CreateUser(t, db, "u", "u@x.com", "pin")

	p1 := &models.Product{Name: "p1", OwnerID: user.ID, WebhookToken: "t1"}
	p2 := &models.Product{Name: "p2", OwnerID: user.ID, WebhookToken: "t2"}
	db.Create(p1)
	db.Create(p2)

	if err := svc.PinProduct(user.ID, p1.ID); err != nil {
		t.Fatalf("PinProduct p1: %v", err)
	}
	if !svc.IsProductPinned(user.ID, p1.ID) {
		t.Fatal("p1 should be pinned")
	}

	// 重复 pin
	if err := svc.PinProduct(user.ID, p1.ID); err == nil || err.Error() != "product already pinned" {
		t.Fatalf("expected already pinned error, got %v", err)
	}

	if err := svc.PinProduct(user.ID, p2.ID); err != nil {
		t.Fatalf("PinProduct p2: %v", err)
	}

	pins, err := svc.GetUserPinnedProducts(user.ID)
	if err != nil {
		t.Fatalf("GetUserPinnedProducts: %v", err)
	}
	if len(pins) != 2 {
		t.Fatalf("expected 2 pins, got %d", len(pins))
	}
	if pins[0].Order != 0 || pins[1].Order != 1 {
		t.Fatalf("expected orders 0,1 got %d,%d", pins[0].Order, pins[1].Order)
	}

	// 取消未 pin 的产品
	if err := svc.UnpinProduct(user.ID, 9999); err == nil || err.Error() != "product not pinned" {
		t.Fatalf("expected not pinned error, got %v", err)
	}

	// 取消 p1，剩余记录应重排序为 0
	if err := svc.UnpinProduct(user.ID, p1.ID); err != nil {
		t.Fatalf("UnpinProduct: %v", err)
	}
	if svc.IsProductPinned(user.ID, p1.ID) {
		t.Fatal("p1 should be unpinned")
	}
	pins, _ = svc.GetUserPinnedProducts(user.ID)
	if len(pins) != 1 || pins[0].Order != 0 {
		t.Fatalf("expected 1 reordered pin, got %+v", pins)
	}
}

func TestPinnedProductService_GetUserPinnedProducts_SkipsDeleted(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewPinnedProductService()

	user := svc2CreateUser(t, db, "u", "u@x.com", "pin")

	alive := &models.Product{Name: "alive", OwnerID: user.ID, WebhookToken: "alive"}
	deleted := &models.Product{Name: "gone", OwnerID: user.ID, WebhookToken: "gone"}
	db.Create(alive)
	db.Create(deleted)
	db.Create(&models.PinnedProduct{UserID: user.ID, ProductID: alive.ID})
	db.Create(&models.PinnedProduct{UserID: user.ID, ProductID: deleted.ID})
	db.Delete(&models.Product{}, deleted.ID)

	pins, err := svc.GetUserPinnedProducts(user.ID)
	if err != nil {
		t.Fatalf("GetUserPinnedProducts: %v", err)
	}
	if len(pins) != 1 || pins[0].ProductID != alive.ID {
		t.Fatalf("expected only alive product pin, got %+v", pins)
	}
}

func TestPinnedProductService_UpdatePinnedProductsOrder(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewPinnedProductService()

	user := svc2CreateUser(t, db, "u", "u@x.com", "pin")
	p1 := &models.Product{Name: "p1", OwnerID: user.ID, WebhookToken: "t1"}
	p2 := &models.Product{Name: "p2", OwnerID: user.ID, WebhookToken: "t2"}
	db.Create(p1)
	db.Create(p2)
	db.Create(&models.PinnedProduct{UserID: user.ID, ProductID: p1.ID, Order: 0})
	db.Create(&models.PinnedProduct{UserID: user.ID, ProductID: p2.ID, Order: 1})

	orders := []struct {
		ProductID uint `json:"product_id"`
		Order     int  `json:"order"`
	}{
		{ProductID: p1.ID, Order: 2},
		{ProductID: p2.ID, Order: 1},
	}
	if err := svc.UpdatePinnedProductsOrder(user.ID, orders); err != nil {
		t.Fatalf("UpdatePinnedProductsOrder: %v", err)
	}

	var pin models.PinnedProduct
	db.Where("user_id = ? AND product_id = ?", user.ID, p1.ID).First(&pin)
	if pin.Order != 2 {
		t.Fatalf("expected order 2 for p1, got %d", pin.Order)
	}

	// 空列表也应成功
	if err := svc.UpdatePinnedProductsOrder(user.ID, nil); err != nil {
		t.Fatalf("empty order update: %v", err)
	}
}
