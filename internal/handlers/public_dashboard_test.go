package handlers

import (
	"net/http"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/websocket"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// ===== 公开大屏开关：HTTP 与 WS 必须走同一个判定函数 =====

func pdCreateProduct(t *testing.T, db *gorm.DB, owner models.User, name string) models.Product {
	t.Helper()
	product := models.Product{Name: name, OwnerID: owner.ID, WebhookToken: "wt-" + name}
	if err := db.Create(&product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}
	return product
}

func pdCloseDashboard(t *testing.T, db *gorm.DB, product models.Product) {
	t.Helper()
	if err := db.Model(&models.Product{}).Where("id = ?", product.ID).
		Update("public_dashboard", false).Error; err != nil {
		t.Fatalf("close public dashboard: %v", err)
	}
}

// 默认值必须是「公开」：老产品没有这块设置时，大屏体验不能变。
func TestPublicDashboardDefaultsToVisible(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h1CreateUser(t, db, "pddefault", "pddefault@example.com")
	product := pdCreateProduct(t, db, owner, "pddefault")

	var reloaded models.Product
	if err := db.First(&reloaded, product.ID).Error; err != nil {
		t.Fatalf("reload product: %v", err)
	}
	if !reloaded.PublicDashboard {
		t.Fatalf("新建产品 public_dashboard 应为 true，实际为 false")
	}
}

func TestDashboardAccessOpenReturns200(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h1CreateUser(t, db, "pdopen", "pdopen@example.com")
	pdCreateProduct(t, db, owner, "pdopen")

	c, w := h2NewContext(http.MethodGet, "/api/products/1/dashboard-metrics")
	h2SetParams(c, "id", "1")
	NewMetricHandler().GetProductDashboardMetrics(c)

	if w.Code != http.StatusOK {
		t.Fatalf("公开大屏打开时应返回 200，实际 %d：%s", w.Code, w.Body.String())
	}
}

func TestDashboardAccessClosedReturns403(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h1CreateUser(t, db, "pdclosed", "pdclosed@example.com")
	product := pdCreateProduct(t, db, owner, "pdclosed")
	pdCloseDashboard(t, db, product)

	c, w := h2NewContext(http.MethodGet, "/api/products/1/dashboard-metrics")
	h2SetParams(c, "id", "1")
	NewMetricHandler().GetProductDashboardMetrics(c)

	if w.Code != http.StatusForbidden {
		t.Fatalf("公开大屏关闭时应返回 403，实际 %d：%s", w.Code, w.Body.String())
	}
	body := h2Decode(t, w)
	if body["code"] != "DASHBOARD_NOT_PUBLIC" {
		t.Fatalf("403 必须带 code=DASHBOARD_NOT_PUBLIC 供前端区分，实际 %v", body["code"])
	}
}

// 关闭后连产品所有者也不能通过公开大屏接口读取（大屏就是下线，不是「权限细分」）。
func TestDashboardAccessClosedEvenForOwnerReturns403(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h1CreateUser(t, db, "pdclosedowner", "pdclosedowner@example.com")
	product := pdCreateProduct(t, db, owner, "pdclosedowner")
	pdCloseDashboard(t, db, product)

	c, w := h2NewJSONContext(http.MethodGet, "/api/products/1/dashboard-metrics", "")
	h2SetParams(c, "id", "1")
	h2SetUser(c, owner)
	NewMetricHandler().GetProductDashboardMetrics(c)

	if w.Code != http.StatusForbidden {
		t.Fatalf("关闭后即便带 owner 身份也应 403，实际 %d", w.Code)
	}
}

func TestDashboardAccessUnknownProductStill404(t *testing.T) {
	setupTestDBForH2(t)

	c, w := h2NewContext(http.MethodGet, "/api/products/999/dashboard-metrics")
	h2SetParams(c, "id", "999")
	NewMetricHandler().GetProductDashboardMetrics(c)

	if w.Code != http.StatusNotFound {
		t.Fatalf("不存在的产品应返回 404，实际 %d", w.Code)
	}
}

// WS 与 HTTP 共用同一判定：关闭后订阅握手直接 403（不是先升级再拒绝）。
func TestWsDashboardClosedRejectsSubscription(t *testing.T) {
	db := wsHSetupDB(t)
	product, owner := wsHCreateProductFor(t, db, "wsclosed")
	pdCloseDashboard(t, db, product)
	jwt := wsHTokenFor(t, owner)

	h := wsHNewHandler(t)
	c, w := wsHNewContext(http.MethodGet, "/ws/product/1?token="+jwt)
	wsHSetParams(c, "id", wsHFmtUint(product.ID))
	h.HandleProductWebSocket(c)

	if w.Code != http.StatusForbidden {
		t.Fatalf("公开大屏关闭时 WS 订阅应 403，实际 %d：%s", w.Code, w.Body.String())
	}
	body := h2Decode(t, w)
	if body["code"] != websocket.ErrorCodePermissionDenied {
		t.Fatalf("WS 403 应带 code=%s，实际 %v", websocket.ErrorCodePermissionDenied, body["code"])
	}
}

func TestWsDashboardOpenAcceptsSubscription(t *testing.T) {
	db := wsHSetupDB(t)
	product, owner := wsHCreateProductFor(t, db, "wsopen")
	jwt := wsHTokenFor(t, owner)

	h := wsHNewHandler(t)
	wsURL, closeServer := wsHStartServer(t, func(r *gin.Engine) {
		r.GET("/ws/product/:id", h.HandleProductWebSocket)
	})
	defer closeServer()

	client := wsHDial(t, wsURL+"/ws/product/"+wsHFmtUint(product.ID)+"?token="+jwt)
	defer client.Close()

	ack := wsHReadJSON(t, client)
	if ack.Type != websocket.MessageTypeConnectionAck {
		t.Fatalf("公开大屏打开时应握手成功，收到 %s", ack.Type)
	}
}

// owner 可在产品编辑接口里关掉开关；非 owner 一律 403（沿用现有「仅所有者可改」规则）。
func TestUpdateProductPublicDashboardRequiresOwner(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h1CreateUser(t, db, "pdowner", "pdowner@example.com")
	product := pdCreateProduct(t, db, owner, "pdowner")
	member := h1CreateUser(t, db, "pdmember", "pdmember@example.com")
	if err := db.Create(&models.ProductMember{ProductID: product.ID, UserID: member.ID, Role: "member"}).Error; err != nil {
		t.Fatalf("add member: %v", err)
	}

	c, w := h2NewJSONContext(http.MethodPut, "/api/products/1", `{"public_dashboard":false}`)
	h2SetParams(c, "id", "1")
	h2SetUser(c, member)
	NewProductHandler().UpdateProduct(c)

	if w.Code != http.StatusForbidden {
		t.Fatalf("非 owner 改开关应 403，实际 %d", w.Code)
	}
	var reloaded models.Product
	if err := db.First(&reloaded, product.ID).Error; err != nil {
		t.Fatalf("reload product: %v", err)
	}
	if !reloaded.PublicDashboard {
		t.Fatalf("非 owner 的请求不应改动开关，实际已被改为 false")
	}
}

func TestUpdateProductPublicDashboardByOwnerPersists(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h1CreateUser(t, db, "pdsetowner", "pdsetowner@example.com")
	product := pdCreateProduct(t, db, owner, "pdsetowner")

	c, w := h2NewJSONContext(http.MethodPut, "/api/products/1",
		`{"name":"pdsetowner","description":"a description long enough","public_dashboard":false}`)
	h2SetParams(c, "id", "1")
	h2SetUser(c, owner)
	NewProductHandler().UpdateProduct(c)

	if w.Code != http.StatusOK {
		t.Fatalf("owner 保存应 200，实际 %d：%s", w.Code, w.Body.String())
	}
	var reloaded models.Product
	if err := db.First(&reloaded, product.ID).Error; err != nil {
		t.Fatalf("reload product: %v", err)
	}
	if reloaded.PublicDashboard {
		t.Fatalf("owner 关闭开关后应落库为 false")
	}

	// 再打开：false 必须能被 true 覆盖（不能用「留空即默认」的写法）。
	c, w = h2NewJSONContext(http.MethodPut, "/api/products/1",
		`{"name":"pdsetowner","description":"a description long enough","public_dashboard":true}`)
	h2SetParams(c, "id", "1")
	h2SetUser(c, owner)
	NewProductHandler().UpdateProduct(c)
	if w.Code != http.StatusOK {
		t.Fatalf("owner 重新打开应 200，实际 %d", w.Code)
	}
	if err := db.First(&reloaded, product.ID).Error; err != nil {
		t.Fatalf("reload product: %v", err)
	}
	if !reloaded.PublicDashboard {
		t.Fatalf("owner 重新打开后应落库为 true")
	}
}
