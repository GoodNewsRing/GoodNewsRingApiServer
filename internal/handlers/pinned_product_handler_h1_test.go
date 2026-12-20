package handlers

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

func h1PinProduct(t *testing.T, db *gorm.DB, userID, productID uint) {
	t.Helper()
	pin := models.PinnedProduct{UserID: userID, ProductID: productID}
	if err := db.Create(&pin).Error; err != nil {
		t.Fatalf("create pin: %v", err)
	}
}

// ---------- PinProduct ----------

func TestH1PinProductOwner(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "pinowner", "pinowner@example.com")
	product := h1CreateProduct(t, db, owner, "pinprod")

	handler := NewPinnedProductHandler()
	c, w := h1NewContext("POST", "/api/products/1/pin", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.PinProduct(c)

	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	if body["message"] != "Product pinned successfully" {
		t.Fatalf("unexpected: %v", body)
	}

	var count int64
	if err := db.Model(&models.PinnedProduct{}).
		Where("user_id = ? AND product_id = ?", owner.ID, product.ID).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected pin created")
	}
}

func TestH1PinProductMember(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "pinowner2", "pinowner2@example.com")
	member := h1CreateUser(t, db, "pinmember", "pinmember@example.com")
	product := h1CreateProduct(t, db, owner, "pinprod2")
	h1AddMember(t, db, product.ID, member.ID)

	handler := NewPinnedProductHandler()
	c, w := h1NewContext("POST", "/api/products/1/pin", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, member)
	handler.PinProduct(c)
	h1ExpectStatus(t, w, http.StatusOK)
}

func TestH1PinProductAdmin(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "pinowner3", "pinowner3@example.com")
	admin := h1CreateUser(t, db, "pinadmin", "pinadmin@example.com")
	admin.IsAdmin = true
	product := h1CreateProduct(t, db, owner, "pinprod3")

	handler := NewPinnedProductHandler()
	c, w := h1NewContext("POST", "/api/products/1/pin", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, admin)
	handler.PinProduct(c)
	h1ExpectStatus(t, w, http.StatusOK)
}

func TestH1PinProductAlreadyPinned(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "pinowner4", "pinowner4@example.com")
	product := h1CreateProduct(t, db, owner, "pinprod4")
	h1PinProduct(t, db, owner.ID, product.ID)

	handler := NewPinnedProductHandler()
	c, w := h1NewContext("POST", "/api/products/1/pin", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.PinProduct(c)
	h1ExpectStatus(t, w, http.StatusConflict)
	if body := h1Decode(t, w); body["error"] != "Product already pinned" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1PinProductAccessDenied(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "pinowner5", "pinowner5@example.com")
	other := h1CreateUser(t, db, "pinother", "pinother@example.com")
	product := h1CreateProduct(t, db, owner, "pinprod5")

	handler := NewPinnedProductHandler()
	c, w := h1NewContext("POST", "/api/products/1/pin", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, other)
	handler.PinProduct(c)
	h1ExpectStatus(t, w, http.StatusForbidden)
}

func TestH1PinProductBadID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewPinnedProductHandler()
	c, w := h1NewContext("POST", "/api/products/x/pin", nil)
	h1SetParams(c, "id", "x")
	c.Set("user_id", uint(1))
	handler.PinProduct(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1PinProductUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewPinnedProductHandler()
	c, w := h1NewContext("POST", "/api/products/1/pin", nil)
	h1SetParams(c, "id", "1")
	handler.PinProduct(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1PinProductMissingUserContext(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "pinowner6", "pinowner6@example.com")
	product := h1CreateProduct(t, db, owner, "pinprod6")

	handler := NewPinnedProductHandler()
	c, w := h1NewContext("POST", "/api/products/1/pin", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	c.Set("user_id", owner.ID)
	handler.PinProduct(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1PinProductBadUserType(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "pinowner7", "pinowner7@example.com")
	product := h1CreateProduct(t, db, owner, "pinprod7")

	handler := NewPinnedProductHandler()
	c, w := h1NewContext("POST", "/api/products/1/pin", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	c.Set("user_id", owner.ID)
	c.Set("user", "not-user")
	handler.PinProduct(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
	if body := h1Decode(t, w); body["error"] != "用户信息格式错误" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1PinProductDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "pinowner8", "pinowner8@example.com")
	product := h1CreateProduct(t, db, owner, "pinprod8")
	h1DropTable(t, db, "pinned_products")

	handler := NewPinnedProductHandler()
	c, w := h1NewContext("POST", "/api/products/1/pin", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.PinProduct(c)
	// 表不存在 -> "product already pinned" 判断 First 报错（非 nil），随后 Count 报错被忽略，
	// Create 报错 -> 500
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- UnpinProduct ----------

func TestH1UnpinProductSuccess(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "unpinowner", "unpinowner@example.com")
	product := h1CreateProduct(t, db, owner, "unpinprod")
	h1PinProduct(t, db, owner.ID, product.ID)

	handler := NewPinnedProductHandler()
	c, w := h1NewContext("DELETE", "/api/products/1/pin", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.UnpinProduct(c)

	h1ExpectStatus(t, w, http.StatusOK)
	var count int64
	if err := db.Model(&models.PinnedProduct{}).
		Where("user_id = ? AND product_id = ?", owner.ID, product.ID).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected unpinned")
	}
}

func TestH1UnpinProductNotPinned(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "unpinowner2", "unpinowner2@example.com")
	product := h1CreateProduct(t, db, owner, "unpinprod2")

	handler := NewPinnedProductHandler()
	c, w := h1NewContext("DELETE", "/api/products/1/pin", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.UnpinProduct(c)
	h1ExpectStatus(t, w, http.StatusNotFound)
	if body := h1Decode(t, w); body["error"] != "Product not pinned" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1UnpinProductBadID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewPinnedProductHandler()
	c, w := h1NewContext("DELETE", "/api/products/x/pin", nil)
	h1SetParams(c, "id", "x")
	c.Set("user_id", uint(1))
	handler.UnpinProduct(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1UnpinProductUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewPinnedProductHandler()
	c, w := h1NewContext("DELETE", "/api/products/1/pin", nil)
	h1SetParams(c, "id", "1")
	handler.UnpinProduct(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1UnpinProductDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "unpinowner3", "unpinowner3@example.com")
	h1DropTable(t, db, "pinned_products")

	handler := NewPinnedProductHandler()
	c, w := h1NewContext("DELETE", "/api/products/1/pin", nil)
	h1SetParams(c, "id", "1")
	h1SetUser(c, owner)
	handler.UnpinProduct(c)
	h1ExpectStatus(t, w, http.StatusNotFound)
}

// ---------- GetPinnedProducts ----------

func TestH1GetPinnedProducts(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "gppowner", "gppowner@example.com")
	product := h1CreateProduct(t, db, owner, "gpprod")
	h1PinProduct(t, db, owner.ID, product.ID)

	handler := NewPinnedProductHandler()
	c, w := h1NewContext("GET", "/api/pinned-products", nil)
	h1SetUser(c, owner)
	handler.GetPinnedProducts(c)
	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	pins, _ := body["pinned_products"].([]interface{})
	if len(pins) != 1 {
		t.Fatalf("expected 1 pin, got %d", len(pins))
	}
}

func TestH1GetPinnedProductsEmpty(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "gppowner2", "gppowner2@example.com")

	handler := NewPinnedProductHandler()
	c, w := h1NewContext("GET", "/api/pinned-products", nil)
	h1SetUser(c, owner)
	handler.GetPinnedProducts(c)
	h1ExpectStatus(t, w, http.StatusOK)
}

func TestH1GetPinnedProductsUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewPinnedProductHandler()
	c, w := h1NewContext("GET", "/api/pinned-products", nil)
	handler.GetPinnedProducts(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1GetPinnedProductsDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "gppowner3", "gppowner3@example.com")
	h1DropTable(t, db, "pinned_products")

	handler := NewPinnedProductHandler()
	c, w := h1NewContext("GET", "/api/pinned-products", nil)
	h1SetUser(c, owner)
	handler.GetPinnedProducts(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- UpdatePinnedProductsOrder ----------

func TestH1UpdatePinnedProductsOrder(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "upoowner", "upoowner@example.com")
	p1 := h1CreateProduct(t, db, owner, "upo1")
	p2 := h1CreateProduct(t, db, owner, "upo2")
	h1PinProduct(t, db, owner.ID, p1.ID)
	h1PinProduct(t, db, owner.ID, p2.ID)

	handler := NewPinnedProductHandler()
	c, w := h1NewJSONContext("PUT", "/api/pinned-products/order",
		`{"product_orders":[{"product_id":`+strconv.FormatUint(uint64(p1.ID), 10)+`,"order":1},{"product_id":`+strconv.FormatUint(uint64(p2.ID), 10)+`,"order":0}]}`)
	h1SetUser(c, owner)
	handler.UpdatePinnedProductsOrder(c)
	h1ExpectStatus(t, w, http.StatusOK)

	var pin models.PinnedProduct
	if err := db.Where("user_id = ? AND product_id = ?", owner.ID, p1.ID).First(&pin).Error; err != nil {
		t.Fatalf("query: %v", err)
	}
	if pin.Order != 1 {
		t.Fatalf("expected order 1, got %d", pin.Order)
	}
}

func TestH1UpdatePinnedProductsOrderEmpty(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "upoowner2", "upoowner2@example.com")

	handler := NewPinnedProductHandler()
	c, w := h1NewJSONContext("PUT", "/api/pinned-products/order", `{"product_orders":[]}`)
	h1SetUser(c, owner)
	handler.UpdatePinnedProductsOrder(c)
	h1ExpectStatus(t, w, http.StatusOK)
}

func TestH1UpdatePinnedProductsOrderBadJSON(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewPinnedProductHandler()
	c, w := h1NewJSONContext("PUT", "/api/pinned-products/order", `{`)
	c.Set("user_id", uint(1))
	handler.UpdatePinnedProductsOrder(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1UpdatePinnedProductsOrderUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewPinnedProductHandler()
	c, w := h1NewJSONContext("PUT", "/api/pinned-products/order", `{}`)
	handler.UpdatePinnedProductsOrder(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1UpdatePinnedProductsOrderDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "upoowner3", "upoowner3@example.com")
	h1DropTable(t, db, "pinned_products")

	handler := NewPinnedProductHandler()
	c, w := h1NewJSONContext("PUT", "/api/pinned-products/order",
		`{"product_orders":[{"product_id":1,"order":0}]}`)
	h1SetUser(c, owner)
	handler.UpdatePinnedProductsOrder(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- CheckPinStatus ----------

func TestH1CheckPinStatusPinned(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "cpsuser", "cpsuser@example.com")
	product := h1CreateProduct(t, db, owner, "cpsprod")
	h1PinProduct(t, db, owner.ID, product.ID)

	handler := NewPinnedProductHandler()
	c, w := h1NewContext("GET", "/api/products/1/pin-status", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.CheckPinStatus(c)
	h1ExpectStatus(t, w, http.StatusOK)
	if body := h1Decode(t, w); body["is_pinned"] != true {
		t.Fatalf("expected pinned: %v", body)
	}
}

func TestH1CheckPinStatusNotPinned(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "cpsuser2", "cpsuser2@example.com")
	product := h1CreateProduct(t, db, owner, "cpsprod2")

	handler := NewPinnedProductHandler()
	c, w := h1NewContext("GET", "/api/products/1/pin-status", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.CheckPinStatus(c)
	h1ExpectStatus(t, w, http.StatusOK)
	if body := h1Decode(t, w); body["is_pinned"] != false {
		t.Fatalf("expected not pinned: %v", body)
	}
}

func TestH1CheckPinStatusBadID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewPinnedProductHandler()
	c, w := h1NewContext("GET", "/api/products/x/pin-status", nil)
	h1SetParams(c, "id", "x")
	c.Set("user_id", uint(1))
	handler.CheckPinStatus(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1CheckPinStatusUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewPinnedProductHandler()
	c, w := h1NewContext("GET", "/api/products/1/pin-status", nil)
	h1SetParams(c, "id", "1")
	handler.CheckPinStatus(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1UnpinProductServiceDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "updbe", "updbe@example.com")
	product := h1CreateProduct(t, db, owner, "updbe")
	h1PinProduct(t, db, owner.ID, product.ID)
	// 删除 pinned_products 表：UnpinProduct 的 First 报错（被当作 not pinned）-> 404。
	h1DropTable(t, db, "pinned_products")

	handler := NewPinnedProductHandler()
	c, w := h1NewContext("DELETE", "/api/products/1/pin", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.UnpinProduct(c)
	h1ExpectStatus(t, w, http.StatusNotFound)
}

// TestH1UnpinProductDeleteFail 覆盖 Delete 失败分支：先 pin，再让 DELETE 触发器失败。
func TestH1UnpinProductDeleteFail(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "updf", "updf@example.com")
	product := h1CreateProduct(t, db, owner, "updf")
	h1PinProduct(t, db, owner.ID, product.ID)
	if err := db.Exec(`CREATE TRIGGER pd_fail BEFORE UPDATE ON pinned_products BEGIN SELECT RAISE(ABORT, 'boom'); END;`).Error; err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	handler := NewPinnedProductHandler()
	c, w := h1NewContext("DELETE", "/api/products/1/pin", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.UnpinProduct(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
	if body := h1Decode(t, w); body["error"] != "Failed to unpin product" {
		t.Fatalf("unexpected: %v", body)
	}
}

// ---------- UpdatePinnedProductDisplay ----------

func TestH1UpdatePinnedDisplay(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "dispown", "dispown@example.com")
	product := h1CreateProduct(t, db, owner, "dispprod")
	h1PinProduct(t, db, owner.ID, product.ID)

	handler := NewPinnedProductHandler()
	c, w := h1NewJSONContext("PUT", "/api/pinned-products/1/display",
		`{"alias":"  短名 ","icon":"rocket","color":"#ff4d4f"}`)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.UpdatePinnedProductDisplay(c)

	h1ExpectStatus(t, w, http.StatusOK)
	var pin models.PinnedProduct
	db.Where("user_id = ? AND product_id = ?", owner.ID, product.ID).First(&pin)
	if pin.Alias != "短名" || pin.Icon != "rocket" || pin.Color != "#ff4d4f" {
		t.Fatalf("展示设置未写入: %+v", pin)
	}
}

func TestH1UpdatePinnedDisplayNotPinned(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "dispnp", "dispnp@example.com")
	product := h1CreateProduct(t, db, owner, "dispnp")

	handler := NewPinnedProductHandler()
	c, w := h1NewJSONContext("PUT", "/api/pinned-products/1/display", `{"alias":"x"}`)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.UpdatePinnedProductDisplay(c)

	h1ExpectStatus(t, w, http.StatusNotFound)
}

func TestH1UpdatePinnedDisplayInvalidBody(t *testing.T) {
	handler := NewPinnedProductHandler()
	c, w := h1NewJSONContext("PUT", "/api/pinned-products/1/display", `not-json`)
	h1SetParams(c, "id", "1")
	c.Set("user_id", uint(1))
	handler.UpdatePinnedProductDisplay(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1UpdatePinnedDisplayInvalidID(t *testing.T) {
	handler := NewPinnedProductHandler()
	c, w := h1NewJSONContext("PUT", "/api/pinned-products/x/display", `{"alias":"x"}`)
	h1SetParams(c, "id", "abc")
	c.Set("user_id", uint(1))
	handler.UpdatePinnedProductDisplay(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1UpdatePinnedDisplayUnauthorized(t *testing.T) {
	handler := NewPinnedProductHandler()
	c, w := h1NewJSONContext("PUT", "/api/pinned-products/1/display", `{"alias":"x"}`)
	h1SetParams(c, "id", "1")
	handler.UpdatePinnedProductDisplay(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}
