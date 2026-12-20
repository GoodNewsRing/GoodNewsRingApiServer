package services

import (
	"strings"
	"testing"
	"unicode/utf8"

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

// TestPinnedProductService_UpdateDisplay 覆盖 pin 展示设置（简称/图标/颜色）
func TestPinnedProductService_UpdateDisplay(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewPinnedProductService()

	user := svc2CreateUser(t, db, "u", "u@x.com", "pin")
	p := &models.Product{Name: "很长的产品名字很长的产品名字很长的产品名字", OwnerID: user.ID, WebhookToken: "t"}
	db.Create(p)
	if err := svc.PinProduct(user.ID, p.ID); err != nil {
		t.Fatalf("PinProduct: %v", err)
	}

	if err := svc.UpdatePinnedProductDisplay(user.ID, p.ID, PinnedProductDisplay{
		Alias: "  短名  ", Icon: "rocket", Color: "#ff4d4f",
	}); err != nil {
		t.Fatalf("UpdatePinnedProductDisplay: %v", err)
	}

	var pin models.PinnedProduct
	db.Where("user_id = ? AND product_id = ?", user.ID, p.ID).First(&pin)
	if pin.Alias != "短名" {
		t.Fatalf("alias 应去掉首尾空白，got %q", pin.Alias)
	}
	if pin.Icon != "rocket" || pin.Color != "#ff4d4f" {
		t.Fatalf("icon/color 未写入: %+v", pin)
	}
}

// TestPinnedProductService_UpdateDisplay_TruncatesAlias 别名超长时按字符截断
func TestPinnedProductService_UpdateDisplay_TruncatesAlias(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewPinnedProductService()

	user := svc2CreateUser(t, db, "u", "u@x.com", "pin")
	p := &models.Product{Name: "p", OwnerID: user.ID, WebhookToken: "t"}
	db.Create(p)
	db.Create(&models.PinnedProduct{UserID: user.ID, ProductID: p.ID})

	long := strings.Repeat("名", 40)
	if err := svc.UpdatePinnedProductDisplay(user.ID, p.ID, PinnedProductDisplay{Alias: long}); err != nil {
		t.Fatalf("UpdatePinnedProductDisplay: %v", err)
	}
	var pin models.PinnedProduct
	db.Where("user_id = ? AND product_id = ?", user.ID, p.ID).First(&pin)
	if utf8.RuneCountInString(pin.Alias) != pinnedAliasMaxRunes {
		t.Fatalf("alias 应截断到 %d 个字符，got %d", pinnedAliasMaxRunes, utf8.RuneCountInString(pin.Alias))
	}
}

// TestPinnedProductService_UpdateDisplay_UserScoped
// pin 是用户级数据：同一产品被两个人 pin，各自改各自的展示设置，互不影响。
func TestPinnedProductService_UpdateDisplay_UserScoped(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewPinnedProductService()

	owner := svc2CreateUser(t, db, "owner", "owner@x.com", "pin")
	member := svc2CreateUser(t, db, "member", "member@x.com", "member")
	p := &models.Product{Name: "shared", OwnerID: owner.ID, WebhookToken: "t"}
	db.Create(p)

	if err := svc.PinProduct(owner.ID, p.ID); err != nil {
		t.Fatalf("owner pin: %v", err)
	}
	if err := svc.PinProduct(member.ID, p.ID); err != nil {
		t.Fatalf("member pin: %v", err)
	}

	if err := svc.UpdatePinnedProductDisplay(owner.ID, p.ID, PinnedProductDisplay{Alias: "我的名字"}); err != nil {
		t.Fatalf("owner update: %v", err)
	}

	var ownerPin, memberPin models.PinnedProduct
	db.Where("user_id = ? AND product_id = ?", owner.ID, p.ID).First(&ownerPin)
	db.Where("user_id = ? AND product_id = ?", member.ID, p.ID).First(&memberPin)
	if ownerPin.Alias != "我的名字" {
		t.Fatalf("owner alias got %q", ownerPin.Alias)
	}
	if memberPin.Alias != "" {
		t.Fatalf("member 的 pin 不应被 owner 的更新影响，got %q", memberPin.Alias)
	}

	// 未 pin 的产品不能设置展示
	if err := svc.UpdatePinnedProductDisplay(member.ID, 9999, PinnedProductDisplay{Alias: "x"}); err == nil ||
		err.Error() != "product not pinned" {
		t.Fatalf("expected product not pinned, got %v", err)
	}
}

// TestPinnedProductService_UpdateDisplay_NormalizesIconAndColor
// 未知图标 key 与非法颜色一律回落空值（渲染不出来 / 超长值会撞 strict 模式列宽）。
func TestPinnedProductService_UpdateDisplay_NormalizesIconAndColor(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewPinnedProductService()

	user := svc2CreateUser(t, db, "u", "u@x.com", "pin")
	p := &models.Product{Name: "p", OwnerID: user.ID, WebhookToken: "t"}
	db.Create(p)
	db.Create(&models.PinnedProduct{UserID: user.ID, ProductID: p.ID})

	cases := []struct {
		name        string
		icon, color string
		wantIcon    string
		wantColor   string
	}{
		{"未知图标与非法颜色回落空值", "nope", "red", "", ""},
		{"三位 hex 保留", "star", "#ABC", "star", "#abc"},
		{"六位 hex 保留", "flag", "#FF4D4F", "flag", "#ff4d4f"},
		{"超长颜色回落空值", "code", "#1234567890abcdef1234", "code", ""},
		{"带空白的已知图标", "  rocket  ", "--", "rocket", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			color := tc.color
			if color == "--" {
				color = "" // 只验证图标 trim，颜色用空值
			}
			if err := svc.UpdatePinnedProductDisplay(user.ID, p.ID, PinnedProductDisplay{
				Icon: tc.icon, Color: color,
			}); err != nil {
				t.Fatalf("UpdatePinnedProductDisplay: %v", err)
			}
			var pin models.PinnedProduct
			db.Where("user_id = ? AND product_id = ?", user.ID, p.ID).First(&pin)
			if pin.Icon != tc.wantIcon {
				t.Fatalf("icon got %q, want %q", pin.Icon, tc.wantIcon)
			}
			if pin.Color != tc.wantColor {
				t.Fatalf("color got %q, want %q", pin.Color, tc.wantColor)
			}
		})
	}
}
