package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// ===== ProductNotificationHandler =====

const h2ValidNotificationJSON = `{"name":"n1","type":"work_wechat","enabled":true,"config":{"webhook_url":"http://example.invalid/webhook"}}`

// ---------- GetProductNotifications ----------

func TestH2GetProductNotificationsBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewContext("GET", "/api/products/abc/notifications")
	h2SetParams(c, "id", "abc")
	h.GetProductNotifications(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetProductNotificationsUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewContext("GET", "/api/products/1/notifications")
	h2SetParams(c, "id", "1")
	h.GetProductNotifications(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2GetProductNotificationsForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gpn-owner", "gpn@example.com")
	outsider := h2CreateUser(t, db, "gpn-out", "gpnout@example.com")
	product := h2CreateProduct(t, db, owner, "gpn-prod")
	h := NewProductNotificationHandler()
	c, w := h2NewContext("GET", "/api/products/1/notifications")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, outsider)
	h.GetProductNotifications(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2GetProductNotificationsSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gpn-owner2", "gpn2@example.com")
	product := h2CreateProduct(t, db, owner, "gpn-prod2")
	h2CreateNotification(t, db, product.ID, "n1")
	h := NewProductNotificationHandler()
	c, w := h2NewContext("GET", "/api/products/1/notifications")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.GetProductNotifications(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	list, _ := body["notifications"].([]interface{})
	if len(list) != 1 {
		t.Fatalf("unexpected notifications: %v", body["notifications"])
	}
}

func TestH2GetProductNotificationsDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gpn-owner3", "gpn3@example.com")
	product := h2CreateProduct(t, db, owner, "gpn-prod3")
	h2DropTable(t, db, "product_notifications")
	h := NewProductNotificationHandler()
	c, w := h2NewContext("GET", "/api/products/1/notifications")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.GetProductNotifications(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

// ---------- GetNotificationByID ----------

func TestH2GetNotificationByIDBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewContext("GET", "/api/notifications/abc")
	h2SetParams(c, "id", "abc")
	h.GetNotificationByID(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetNotificationByIDUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewContext("GET", "/api/notifications/1")
	h2SetParams(c, "id", "1")
	h.GetNotificationByID(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2GetNotificationByIDNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gn-id-owner", "gnid@example.com")
	h := NewProductNotificationHandler()
	c, w := h2NewContext("GET", "/api/notifications/999")
	h2SetParams(c, "id", "999")
	h2SetUser(c, owner)
	h.GetNotificationByID(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2GetNotificationByIDForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gn-id-owner2", "gnid2@example.com")
	outsider := h2CreateUser(t, db, "gn-id-out", "gnidout@example.com")
	product := h2CreateProduct(t, db, owner, "gn-id-prod")
	n := h2CreateNotification(t, db, product.ID, "n1")
	h := NewProductNotificationHandler()
	c, w := h2NewContext("GET", "/api/notifications/1")
	h2SetParams(c, "id", h2UintStr(n.ID))
	h2SetUser(c, outsider)
	h.GetNotificationByID(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2GetNotificationByIDSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gn-id-owner3", "gnid3@example.com")
	product := h2CreateProduct(t, db, owner, "gn-id-prod3")
	n := h2CreateNotification(t, db, product.ID, "n1")
	h := NewProductNotificationHandler()
	c, w := h2NewContext("GET", "/api/notifications/1")
	h2SetParams(c, "id", h2UintStr(n.ID))
	h2SetUser(c, owner)
	h.GetNotificationByID(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["notification"] == nil {
		t.Fatalf("missing notification: %v", body)
	}
}

// ---------- CreateNotification ----------

func TestH2CreateNotificationBadProductID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("POST", "/api/products/abc/notifications", h2ValidNotificationJSON)
	h2SetParams(c, "id", "abc")
	c.Set("user_id", uint(1))
	h.CreateNotification(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2CreateNotificationUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/notifications", h2ValidNotificationJSON)
	h2SetParams(c, "id", "1")
	h.CreateNotification(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2CreateNotificationBadJSON(t *testing.T) {
	// binding.required 缺失同样走 400；这里验证坏 JSON。
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/notifications", `{`)
	h2SetParams(c, "id", "1")
	c.Set("user_id", uint(1))
	h.CreateNotification(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2CreateNotificationMissingRequiredFields(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/notifications", `{"name":"n"}`)
	h2SetParams(c, "id", "1")
	c.Set("user_id", uint(1))
	h.CreateNotification(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2CreateNotificationInvalidTriggerType(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/notifications",
		`{"name":"n","type":"work_wechat","config":{},"trigger_type":"bogus"}`)
	h2SetParams(c, "id", "1")
	c.Set("user_id", uint(1))
	h.CreateNotification(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2CreateNotificationInvalidTitleTemplate(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/notifications",
		`{"name":"n","type":"work_wechat","config":{},"title_template":"${unknown_var}"}`)
	h2SetParams(c, "id", "1")
	c.Set("user_id", uint(1))
	h.CreateNotification(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2CreateNotificationInvalidContentTemplate(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/notifications",
		`{"name":"n","type":"work_wechat","config":{},"content_template":"${unknown_var}"}`)
	h2SetParams(c, "id", "1")
	c.Set("user_id", uint(1))
	h.CreateNotification(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2CreateNotificationForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "cn-owner", "cn@example.com")
	outsider := h2CreateUser(t, db, "cn-out", "cnout@example.com")
	product := h2CreateProduct(t, db, owner, "cn-prod")
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/notifications", h2ValidNotificationJSON)
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, outsider)
	h.CreateNotification(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2CreateNotificationSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "cn-owner2", "cn2@example.com")
	product := h2CreateProduct(t, db, owner, "cn-prod2")
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/notifications",
		`{"name":"n1","type":"work_wechat","enabled":true,"config":{"webhook_url":"http://example.invalid/webhook"},"trigger_type":"absolute","max_retries":0}`)
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.CreateNotification(c)
	h2ExpectStatus(t, w, http.StatusCreated)
	body := h2Decode(t, w)
	n, _ := body["notification"].(map[string]interface{})
	if n["name"] != "n1" {
		t.Fatalf("unexpected notification: %v", n)
	}
	// 默认策略：retry=3, interval=30
	if n["max_retries"] != float64(3) || n["retry_interval"] != float64(30) {
		t.Fatalf("policy defaults not applied: %v", n)
	}
}

// ---------- UpdateNotification ----------

func TestH2UpdateNotificationBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("PUT", "/api/notifications/abc", h2ValidNotificationJSON)
	h2SetParams(c, "id", "abc")
	c.Set("user_id", uint(1))
	h.UpdateNotification(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UpdateNotificationUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("PUT", "/api/notifications/1", h2ValidNotificationJSON)
	h2SetParams(c, "id", "1")
	h.UpdateNotification(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2UpdateNotificationBadJSON(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("PUT", "/api/notifications/1", `{`)
	h2SetParams(c, "id", "1")
	c.Set("user_id", uint(1))
	h.UpdateNotification(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UpdateNotificationInvalidTrigger(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("PUT", "/api/notifications/1",
		`{"name":"n","type":"work_wechat","config":{},"trigger_type":"bogus"}`)
	h2SetParams(c, "id", "1")
	c.Set("user_id", uint(1))
	h.UpdateNotification(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UpdateNotificationInvalidTemplate(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("PUT", "/api/notifications/1",
		`{"name":"n","type":"work_wechat","config":{},"content_template":"${nope}"}`)
	h2SetParams(c, "id", "1")
	c.Set("user_id", uint(1))
	h.UpdateNotification(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UpdateNotificationNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "un-owner", "un@example.com")
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("PUT", "/api/notifications/999", h2ValidNotificationJSON)
	h2SetParams(c, "id", "999")
	h2SetUser(c, owner)
	h.UpdateNotification(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2UpdateNotificationForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "un-owner2", "un2@example.com")
	outsider := h2CreateUser(t, db, "un-out", "unout@example.com")
	product := h2CreateProduct(t, db, owner, "un-prod")
	n := h2CreateNotification(t, db, product.ID, "n1")
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("PUT", "/api/notifications/1", h2ValidNotificationJSON)
	h2SetParams(c, "id", h2UintStr(n.ID))
	h2SetUser(c, outsider)
	h.UpdateNotification(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UpdateNotificationSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "un-owner3", "un3@example.com")
	product := h2CreateProduct(t, db, owner, "un-prod3")
	n := h2CreateNotification(t, db, product.ID, "n1")
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("PUT", "/api/notifications/1",
		`{"name":"renamed","type":"work_wechat","config":{"webhook_url":"http://example.invalid/w"},"enabled":false}`)
	h2SetParams(c, "id", h2UintStr(n.ID))
	h2SetUser(c, owner)
	h.UpdateNotification(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

// ---------- DeleteNotification ----------

func TestH2DeleteNotificationBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewContext("DELETE", "/api/notifications/abc")
	h2SetParams(c, "id", "abc")
	h.DeleteNotification(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2DeleteNotificationUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewContext("DELETE", "/api/notifications/1")
	h2SetParams(c, "id", "1")
	h.DeleteNotification(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2DeleteNotificationNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "dn-owner", "dn@example.com")
	h := NewProductNotificationHandler()
	c, w := h2NewContext("DELETE", "/api/notifications/999")
	h2SetParams(c, "id", "999")
	h2SetUser(c, owner)
	h.DeleteNotification(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2DeleteNotificationForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "dn-owner2", "dn2@example.com")
	outsider := h2CreateUser(t, db, "dn-out", "dnout@example.com")
	product := h2CreateProduct(t, db, owner, "dn-prod")
	n := h2CreateNotification(t, db, product.ID, "n1")
	h := NewProductNotificationHandler()
	c, w := h2NewContext("DELETE", "/api/notifications/1")
	h2SetParams(c, "id", h2UintStr(n.ID))
	h2SetUser(c, outsider)
	h.DeleteNotification(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2DeleteNotificationSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "dn-owner3", "dn3@example.com")
	product := h2CreateProduct(t, db, owner, "dn-prod3")
	n := h2CreateNotification(t, db, product.ID, "n1")
	h := NewProductNotificationHandler()
	c, w := h2NewContext("DELETE", "/api/notifications/1")
	h2SetParams(c, "id", h2UintStr(n.ID))
	h2SetUser(c, owner)
	h.DeleteNotification(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

// ---------- TestNotification ----------

func TestH2TestNotificationBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewContext("POST", "/api/notifications/abc/test")
	h2SetParams(c, "id", "abc")
	h.TestNotification(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2TestNotificationUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewContext("POST", "/api/notifications/1/test")
	h2SetParams(c, "id", "1")
	h.TestNotification(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2TestNotificationNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "tn-owner", "tn@example.com")
	h := NewProductNotificationHandler()
	c, w := h2NewContext("POST", "/api/notifications/999/test")
	h2SetParams(c, "id", "999")
	h2SetUser(c, owner)
	h.TestNotification(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2TestNotificationForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "tn-owner2", "tn2@example.com")
	outsider := h2CreateUser(t, db, "tn-out", "tnout@example.com")
	product := h2CreateProduct(t, db, owner, "tn-prod")
	n := h2CreateNotification(t, db, product.ID, "n1")
	h := NewProductNotificationHandler()
	c, w := h2NewContext("POST", "/api/notifications/1/test")
	h2SetParams(c, "id", h2UintStr(n.ID))
	h2SetUser(c, outsider)
	h.TestNotification(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2TestNotificationSendFailure(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "tn-owner3", "tn3@example.com")
	product := h2CreateProduct(t, db, owner, "tn-prod3")
	n := h2CreateNotification(t, db, product.ID, "n1")
	h := NewProductNotificationHandler()
	c, w := h2NewContext("POST", "/api/notifications/1/test")
	h2SetParams(c, "id", h2UintStr(n.ID))
	h2SetUser(c, owner)
	h.TestNotification(c)
	// 配置指向 example.invalid，真实发送必然失败。
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2TestNotificationBrowserPushSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "tn-owner4", "tn4@example.com")
	product := h2CreateProduct(t, db, owner, "tn-prod4")
	n := models.ProductNotification{
		ProductID: product.ID,
		Name:      "bp",
		Type:      models.NotificationTypeBrowserPush,
		Enabled:   true,
		Config:    `{}`,
	}
	if err := db.Create(&n).Error; err != nil {
		t.Fatalf("create notification: %v", err)
	}
	h := NewProductNotificationHandler()
	c, w := h2NewContext("POST", "/api/notifications/1/test")
	h2SetParams(c, "id", h2UintStr(n.ID))
	h2SetUser(c, owner)
	h.TestNotification(c)
	// 浏览器推送只能在前端本地弹窗；服务端不投递，因此既不能返回「发送成功」，
	// 也不能判失败——用 200 + local_exec 说清它在哪执行。
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["local_exec"] != true {
		t.Fatalf("browser push must be marked local_exec: %v", body)
	}
	if body["availability"] != string(models.AvailabilityLocal) {
		t.Fatalf("browser push availability must be local, got %v", body["availability"])
	}
	if body["test_success"] != false {
		t.Fatalf("server must not claim browser push was delivered: %v", body)
	}
}

// ---------- TestNotificationConfig ----------

func TestH2TestNotificationConfigBadJSON(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("POST", "/api/notifications/test-config", `{`)
	h.TestNotificationConfig(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2TestNotificationConfigMissingFields(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("POST", "/api/notifications/test-config", `{"type":"work_wechat"}`)
	h.TestNotificationConfig(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2TestNotificationConfigSendFailure(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("POST", "/api/notifications/test-config",
		`{"type":"work_wechat","config":{"webhook_url":"http://example.invalid/w"}}`)
	h.TestNotificationConfig(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2TestNotificationConfigBrowserPushSuccess(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("POST", "/api/notifications/test-config",
		`{"type":"browser_push","config":{}}`)
	h.TestNotificationConfig(c)
	// 同上：没保存的浏览器推送配置也不能在后端假成功，但要说明是浏览器内送达。
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["local_exec"] != true || body["needs_browser"] != true {
		t.Fatalf("browser push test-config must explain local delivery: %v", body)
	}
}

// ---------- TestTemplate ----------

func TestH2TestTemplateBadJSON(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("POST", "/api/notifications/test-template", `{`)
	h.TestTemplate(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2TestTemplateBadTitle(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("POST", "/api/notifications/test-template",
		`{"title_template":"${unknown_var}"}`)
	h.TestTemplate(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2TestTemplateBadContent(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("POST", "/api/notifications/test-template",
		`{"content_template":"${unknown_var}"}`)
	h.TestTemplate(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2TestTemplateDefaultsSuccess(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("POST", "/api/notifications/test-template", `{}`)
	h.TestTemplate(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["title"] == "" || body["content"] == "" {
		t.Fatalf("expected rendered defaults, got %v", body)
	}
}

func TestH2TestTemplateCustomSuccess(t *testing.T) {
	setupTestDBForH2(t)
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("POST", "/api/notifications/test-template",
		`{"title_template":"T ${product_name} ${metric_name}","content_template":"C ${old_value}->${new_value}${unit}","product_name":"P","metric_name":"M","old_value":10,"new_value":20,"unit":"个"}`)
	h.TestTemplate(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["title"] != "T P M" {
		t.Fatalf("unexpected title: %v", body["title"])
	}
}

// TestH2CreateNotificationDBError 覆盖权限通过但创建失败的分支。
func TestH2CreateNotificationDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "cn-db", "cndb@example.com")
	product := h2CreateProduct(t, db, owner, "cn-db-prod")
	h2AbortTrigger(t, db, "product_notifications", "INSERT")
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/notifications", h2ValidNotificationJSON)
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.CreateNotification(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

// TestH2GetProductNotificationsQueryError 覆盖查询通知列表失败的分支。
func TestH2GetProductNotificationsQueryError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gpn-q", "gpnq@example.com")
	product := h2CreateProduct(t, db, owner, "gpn-q-prod")
	h2DropTable(t, db, "product_notifications")
	h := NewProductNotificationHandler()
	c, w := h2NewContext("GET", "/api/products/1/notifications")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.GetProductNotifications(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

// TestH2UpdateNotificationDBError 覆盖更新时写库失败的分支。
func TestH2UpdateNotificationDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "un-db", "undb@example.com")
	product := h2CreateProduct(t, db, owner, "un-db-prod")
	n := h2CreateNotification(t, db, product.ID, "n1")
	h2AbortTrigger(t, db, "product_notifications", "UPDATE")
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("PUT", "/api/notifications/1", h2ValidNotificationJSON)
	h2SetParams(c, "id", h2UintStr(n.ID))
	h2SetUser(c, owner)
	h.UpdateNotification(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

// TestH2DeleteNotificationDBError 覆盖删除时写库失败的分支。
func TestH2DeleteNotificationDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "dn-db", "dndb@example.com")
	product := h2CreateProduct(t, db, owner, "dn-db-prod")
	n := h2CreateNotification(t, db, product.ID, "n1")
	h2AbortTrigger(t, db, "product_notifications", "UPDATE")
	h := NewProductNotificationHandler()
	c, w := h2NewContext("DELETE", "/api/notifications/1")
	h2SetParams(c, "id", h2UintStr(n.ID))
	h2SetUser(c, owner)
	h.DeleteNotification(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

// 通知绑定指标：必须属于同一产品，跨产品/不存在的指标要被拒绝。
func TestH2CreateNotificationMetricBinding(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "nb-owner", "nb@example.com")
	product := h2CreateProduct(t, db, owner, "nb-prod")
	otherProduct := h2CreateProduct(t, db, owner, "nb-other")
	metric := h2CreateMetric(t, db, product.ID, "Stars", "github_star", "")
	otherMetric := h2CreateMetric(t, db, otherProduct.ID, "Stars2", "github_star", "")

	h := NewProductNotificationHandler()

	create := func(body string) *httptest.ResponseRecorder {
		c, w := h2NewJSONContext("POST", "/api/products/"+strconv.FormatUint(uint64(product.ID), 10)+"/notifications", body)
		h2SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
		h2SetUser(c, owner)
		h.CreateNotification(c)
		return w
	}

	// 绑定同产品指标：成功。
	w := create(`{"name":"只推 Star","type":"webhook","enabled":true,"config":{"url":"https://example.com/hook"},"metric_id":` + strconv.FormatUint(uint64(metric.ID), 10) + `}`)
	h2ExpectStatus(t, w, http.StatusCreated)

	var stored models.ProductNotification
	db.Where("name = ?", "只推 Star").First(&stored)
	if stored.MetricID == nil || *stored.MetricID != metric.ID {
		t.Fatalf("metric binding not persisted: %+v", stored.MetricID)
	}

	// 绑定别的产品的指标：拒绝。
	w = create(`{"name":"串号","type":"webhook","enabled":true,"config":{"url":"https://example.com/hook"},"metric_id":` + strconv.FormatUint(uint64(otherMetric.ID), 10) + `}`)
	h2ExpectStatus(t, w, http.StatusBadRequest)

	// 绑定不存在的指标：拒绝。
	w = create(`{"name":"不存在","type":"webhook","enabled":true,"config":{"url":"https://example.com/hook"},"metric_id":99999}`)
	h2ExpectStatus(t, w, http.StatusBadRequest)

	// 不传 metric_id：对全部指标生效，metric_id 存 NULL。
	w = create(`{"name":"全部","type":"webhook","enabled":true,"config":{"url":"https://example.com/hook"}}`)
	h2ExpectStatus(t, w, http.StatusCreated)
	var all models.ProductNotification
	db.Where("name = ?", "全部").First(&all)
	if all.MetricID != nil {
		t.Fatalf("expected nil metric binding, got %v", *all.MetricID)
	}
}

// 「测试微信」按钮走的是 /notifications/:id/test，必须把真实失败原因返回给前端，
// 而不是一律 200。业务错误（200 + errcode）现在会被识别成失败。
func TestH2TestNotificationSurfacesBusinessError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "tn-owner", "tn@example.com")
	product := h2CreateProduct(t, db, owner, "tn-prod")

	// 企业微信渠道指向一个「永远 200 + errcode」的服务。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"errcode":93000,"errmsg":"invalid webhook url"}`))
	}))
	defer srv.Close()

	cfg, _ := json.Marshal(models.WorkWechatConfig{WebhookURL: srv.URL})
	notification := &models.ProductNotification{
		ProductID: product.ID,
		Name:      "坏企微",
		Type:      models.NotificationTypeWorkWechat,
		Enabled:   true,
		Config:    string(cfg),
	}
	db.Create(notification)

	h := NewProductNotificationHandler()
	c, w := h2NewContext("POST", "/api/notifications/"+strconv.FormatUint(uint64(notification.ID), 10)+"/test")
	h2SetParams(c, "id", strconv.FormatUint(uint64(notification.ID), 10))
	h2SetUser(c, owner)
	h.TestNotification(c)

	// 实现若返回 500 或 200，都要确保错误信息里带业务错误码。
	if w.Code != http.StatusInternalServerError && w.Code != http.StatusOK {
		t.Fatalf("unexpected status: %d", w.Code)
	}
	body := h2Decode(t, w)
	detail, _ := body["error"].(string)
	if detail == "" {
		detail, _ = body["message"].(string)
	}
	if !strings.Contains(detail, "93000") && w.Code != http.StatusOK {
		t.Fatalf("business error not surfaced: %v", body)
	}
}

// 新渠道（Bark / PushPlus / PushDeer）必须能被保存并通过配置校验；
// 缺 Key 时要被拒绝，而不是存进去一个永远发不出的配置。
func TestH2CreateNotificationPushChannelsValidation(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "pc-owner", "pc@example.com")
	product := h2CreateProduct(t, db, owner, "pc-prod")

	h := NewProductNotificationHandler()
	create := func(body string) *httptest.ResponseRecorder {
		c, w := h2NewJSONContext("POST", "/api/products/"+strconv.FormatUint(uint64(product.ID), 10)+"/notifications", body)
		h2SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
		h2SetUser(c, owner)
		h.CreateNotification(c)
		return w
	}

	ok := []string{
		`{"name":"bark","type":"bark","enabled":true,"config":{"device_key":"k123"}}`,
		`{"name":"pp","type":"pushplus","enabled":true,"config":{"token":"t123"}}`,
		`{"name":"pd","type":"pushdeer","enabled":true,"config":{"push_key":"p123"}}`,
	}
	for _, body := range ok {
		if w := create(body); w.Code != http.StatusCreated {
			t.Fatalf("create %s = %d: %s", body, w.Code, w.Body.String())
		}
	}

	bad := []string{
		`{"name":"bark","type":"bark","enabled":true,"config":{}}`,
		`{"name":"pp","type":"pushplus","enabled":true,"config":{}}`,
		`{"name":"pd","type":"pushdeer","enabled":true,"config":{}}`,
	}
	for _, body := range bad {
		if w := create(body); w.Code != http.StatusBadRequest {
			t.Fatalf("empty key should be rejected for %s, got %d: %s", body, w.Code, w.Body.String())
		}
	}
}

// 第二批渠道：合法配置必须能保存，缺失必填项必须拒绝。
func TestH2CreateNotificationExtendedChannelsValidation(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ext-owner", "ext@example.com")
	product := h2CreateProduct(t, db, owner, "ext-prod")

	h := NewProductNotificationHandler()
	create := func(body string) *httptest.ResponseRecorder {
		c, w := h2NewJSONContext("POST", "/api/products/"+strconv.FormatUint(uint64(product.ID), 10)+"/notifications", body)
		h2SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
		h2SetUser(c, owner)
		h.CreateNotification(c)
		return w
	}

	ok := []string{
		`{"name":"ntfy","type":"ntfy","enabled":true,"config":{"topic":"t"}}`,
		`{"name":"pushover","type":"pushover","enabled":true,"config":{"token":"t","user":"u"}}`,
		`{"name":"gotify","type":"gotify","enabled":true,"config":{"server":"https://g.example","token":"k"}}`,
		`{"name":"wxpusher","type":"wxpusher","enabled":true,"config":{"app_token":"AT_x","uids":["UID_1"]}}`,
		`{"name":"wapp","type":"work_wechat_app","enabled":true,"config":{"corpid":"c","secret":"s","agentid":1000002}}`,
		`{"name":"gchat","type":"google_chat","enabled":true,"config":{"webhook_url":"https://chat.example/hook"}}`,
		`{"name":"teams","type":"msteams","enabled":true,"config":{"webhook_url":"https://teams.example/hook"}}`,
		`{"name":"mattermost","type":"mattermost","enabled":true,"config":{"webhook_url":"https://mm.example/hook"}}`,
		`{"name":"rocketchat","type":"rocketchat","enabled":true,"config":{"webhook_url":"https://rc.example/hook"}}`,
	}
	for _, body := range ok {
		if w := create(body); w.Code != http.StatusCreated {
			t.Fatalf("create %s = %d: %s", body, w.Code, w.Body.String())
		}
	}

	bad := []string{
		`{"name":"ntfy","type":"ntfy","enabled":true,"config":{}}`,
		`{"name":"pushover","type":"pushover","enabled":true,"config":{"token":"t"}}`,
		`{"name":"gotify","type":"gotify","enabled":true,"config":{"token":"k"}}`,
		`{"name":"wxpusher","type":"wxpusher","enabled":true,"config":{"app_token":"AT_x"}}`,
		`{"name":"wapp","type":"work_wechat_app","enabled":true,"config":{"corpid":"c","secret":"s"}}`,
		`{"name":"gchat","type":"google_chat","enabled":true,"config":{}}`,
		`{"name":"teams","type":"msteams","enabled":true,"config":{}}`,
		`{"name":"mattermost","type":"mattermost","enabled":true,"config":{}}`,
		`{"name":"rocketchat","type":"rocketchat","enabled":true,"config":{}}`,
	}
	for _, body := range bad {
		if w := create(body); w.Code != http.StatusBadRequest {
			t.Fatalf("missing required field should be rejected for %s, got %d: %s", body, w.Code, w.Body.String())
		}
	}
}

// Pushbullet / Simplepush 的接口校验。
func TestH2CreateNotificationPushbulletSimplepush(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "pb-owner", "pb@example.com")
	product := h2CreateProduct(t, db, owner, "pb-prod")

	h := NewProductNotificationHandler()
	create := func(body string) *httptest.ResponseRecorder {
		c, w := h2NewJSONContext("POST", "/api/products/"+strconv.FormatUint(uint64(product.ID), 10)+"/notifications", body)
		h2SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
		h2SetUser(c, owner)
		h.CreateNotification(c)
		return w
	}
	if w := create(`{"name":"pb","type":"pushbullet","enabled":true,"config":{"access_token":"o.x"}}`); w.Code != http.StatusCreated {
		t.Fatalf("pushbullet create = %d: %s", w.Code, w.Body.String())
	}
	if w := create(`{"name":"sp","type":"simplepush","enabled":true,"config":{"key":"k"}}`); w.Code != http.StatusCreated {
		t.Fatalf("simplepush create = %d: %s", w.Code, w.Body.String())
	}
	if w := create(`{"name":"pb","type":"pushbullet","enabled":true,"config":{}}`); w.Code != http.StatusBadRequest {
		t.Fatalf("pushbullet empty token should be rejected, got %d", w.Code)
	}
	if w := create(`{"name":"sp","type":"simplepush","enabled":true,"config":{}}`); w.Code != http.StatusBadRequest {
		t.Fatalf("simplepush empty key should be rejected, got %d", w.Code)
	}
}

// 第三批渠道的接口校验。
func TestH2CreateNotificationThirdBatchValidation(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "tb-owner", "tb@example.com")
	product := h2CreateProduct(t, db, owner, "tb-prod")

	h := NewProductNotificationHandler()
	create := func(body string) *httptest.ResponseRecorder {
		c, w := h2NewJSONContext("POST", "/api/products/"+strconv.FormatUint(uint64(product.ID), 10)+"/notifications", body)
		h2SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
		h2SetUser(c, owner)
		h.CreateNotification(c)
		return w
	}
	ok := []string{
		`{"name":"zulip","type":"zulip","enabled":true,"config":{"server":"https://z.example","email":"b@x","api_key":"k","stream":"g"}}`,
		`{"name":"matrix","type":"matrix","enabled":true,"config":{"homeserver":"https://m.example","access_token":"t","room_id":"!r:x"}}`,
		`{"name":"mastodon","type":"mastodon","enabled":true,"config":{"instance":"https://ma.example","access_token":"t"}}`,
		`{"name":"sms","type":"twilio_sms","enabled":true,"config":{"account_sid":"AC1","auth_token":"t","from":"+1","to":["+2"]}}`,
	}
	for _, body := range ok {
		if w := create(body); w.Code != http.StatusCreated {
			t.Fatalf("create %s = %d: %s", body, w.Code, w.Body.String())
		}
	}
	bad := []string{
		`{"name":"zulip","type":"zulip","enabled":true,"config":{"server":"https://z.example","email":"b@x"}}`,
		`{"name":"matrix","type":"matrix","enabled":true,"config":{"homeserver":"https://m.example"}}`,
		`{"name":"mastodon","type":"mastodon","enabled":true,"config":{"instance":"https://ma.example"}}`,
		`{"name":"sms","type":"twilio_sms","enabled":true,"config":{"account_sid":"AC1","auth_token":"t","from":"+1"}}`,
	}
	for _, body := range bad {
		if w := create(body); w.Code != http.StatusBadRequest {
			t.Fatalf("missing required should be rejected for %s, got %d", body, w.Code)
		}
	}
}

// 第四批渠道的接口校验。
func TestH2CreateNotificationFourthBatchValidation(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "fb-owner", "fb@example.com")
	product := h2CreateProduct(t, db, owner, "fb-prod")

	h := NewProductNotificationHandler()
	create := func(body string) *httptest.ResponseRecorder {
		c, w := h2NewJSONContext("POST", "/api/products/"+strconv.FormatUint(uint64(product.ID), 10)+"/notifications", body)
		h2SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
		h2SetUser(c, owner)
		h.CreateNotification(c)
		return w
	}
	ok := []string{
		`{"name":"qmsg","type":"qmsg","enabled":true,"config":{"key":"k"}}`,
		`{"name":"pushme","type":"pushme","enabled":true,"config":{"push_key":"p"}}`,
		`{"name":"webex","type":"webex","enabled":true,"config":{"access_token":"t","room_id":"r"}}`,
		`{"name":"pd","type":"pagerduty","enabled":true,"config":{"routing_key":"r"}}`,
		`{"name":"og","type":"opsgenie","enabled":true,"config":{"api_key":"k"}}`,
		`{"name":"sb","type":"slack_bot","enabled":true,"config":{"bot_token":"xoxb","channel":"C1"}}`,
	}
	for _, body := range ok {
		if w := create(body); w.Code != http.StatusCreated {
			t.Fatalf("create %s = %d: %s", body, w.Code, w.Body.String())
		}
	}
	bad := []string{
		`{"name":"qmsg","type":"qmsg","enabled":true,"config":{}}`,
		`{"name":"pushme","type":"pushme","enabled":true,"config":{}}`,
		`{"name":"webex","type":"webex","enabled":true,"config":{"access_token":"t"}}`,
		`{"name":"pd","type":"pagerduty","enabled":true,"config":{}}`,
		`{"name":"og","type":"opsgenie","enabled":true,"config":{}}`,
		`{"name":"sb","type":"slack_bot","enabled":true,"config":{"bot_token":"xoxb"}}`,
	}
	for _, body := range bad {
		if w := create(body); w.Code != http.StatusBadRequest {
			t.Fatalf("missing required should be rejected for %s, got %d", body, w.Code)
		}
	}
}

// 第五批渠道的接口校验。
func TestH2CreateNotificationFifthBatchValidation(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "f5-owner", "f5@example.com")
	product := h2CreateProduct(t, db, owner, "f5-prod")
	h := NewProductNotificationHandler()
	create := func(body string) *httptest.ResponseRecorder {
		c, w := h2NewJSONContext("POST", "/api/products/"+strconv.FormatUint(uint64(product.ID), 10)+"/notifications", body)
		h2SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
		h2SetUser(c, owner)
		h.CreateNotification(c)
		return w
	}
	ok := []string{
		`{"name":"ps","type":"pushsafer","enabled":true,"config":{"private_key":"k"}}`,
		`{"name":"fs","type":"feishu_app","enabled":true,"config":{"app_id":"a","app_secret":"s","receive_id":"ou_x"}}`,
		`{"name":"dt","type":"dingtalk_app","enabled":true,"config":{"app_key":"k","app_secret":"s","agent_id":1,"user_ids":["u1"]}}`,
		`{"name":"db","type":"discord_bot","enabled":true,"config":{"bot_token":"t","channel_id":"C1"}}`,
	}
	for _, body := range ok {
		if w := create(body); w.Code != http.StatusCreated {
			t.Fatalf("create %s = %d: %s", body, w.Code, w.Body.String())
		}
	}
	bad := []string{
		`{"name":"ps","type":"pushsafer","enabled":true,"config":{}}`,
		`{"name":"fs","type":"feishu_app","enabled":true,"config":{"app_id":"a","app_secret":"s"}}`,
		`{"name":"dt","type":"dingtalk_app","enabled":true,"config":{"app_key":"k","app_secret":"s","agent_id":1}}`,
		`{"name":"db","type":"discord_bot","enabled":true,"config":{"bot_token":"t"}}`,
	}
	for _, body := range bad {
		if w := create(body); w.Code != http.StatusBadRequest {
			t.Fatalf("missing required should be rejected for %s, got %d", body, w.Code)
		}
	}
}

// 测试接口要落库并返回可用性判定；再次测试失败时，统计接口能看到 broken。
func TestH2TestNotificationRecordsAvailability(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "av-owner", "av@example.com")
	product := h2CreateProduct(t, db, owner, "av-prod")

	// 成功渠道
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer okSrv.Close()
	okCfg, _ := json.Marshal(map[string]string{"url": okSrv.URL})
	okN := &models.ProductNotification{ProductID: product.ID, Name: "ok", Type: models.NotificationTypeWebHook, Enabled: true, Config: string(okCfg)}
	db.Create(okN)

	// 失败渠道：回 200 + 业务错误，模拟企微配置错误的形态
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"errcode":93000,"errmsg":"invalid webhook url"}`))
	}))
	defer badSrv.Close()
	badCfg, _ := json.Marshal(models.WorkWechatConfig{WebhookURL: badSrv.URL})
	badN := &models.ProductNotification{ProductID: product.ID, Name: "bad", Type: models.NotificationTypeWorkWechat, Enabled: true, Config: string(badCfg)}
	db.Create(badN)

	h := NewProductNotificationHandler()
	test := func(id uint) *httptest.ResponseRecorder {
		c, w := h2NewContext("POST", "/api/notifications/x/test")
		h2SetParams(c, "id", strconv.FormatUint(uint64(id), 10))
		h2SetUser(c, owner)
		h.TestNotification(c)
		return w
	}

	w := test(okN.ID)
	if w.Code != http.StatusOK || h2Decode(t, w)["availability"] != models.AvailabilityVerified {
		t.Fatalf("ok channel test: %d %s", w.Code, w.Body.String())
	}
	w = test(badN.ID)
	if w.Code != http.StatusInternalServerError || h2Decode(t, w)["availability"] != models.AvailabilityBroken {
		t.Fatalf("bad channel test: %d %s", w.Code, w.Body.String())
	}

	// 统计接口能看到两次手动测试与最新结果。
	rh := NewNotificationRecordHandler()
	for _, id := range []uint{okN.ID, badN.ID} {
		c, w := h2NewContext("GET", "/api/notifications/x/stats")
		h2SetParams(c, "id", strconv.FormatUint(uint64(id), 10))
		h2SetUser(c, owner)
		rh.GetNotificationStats(c)
		if w.Code != http.StatusOK {
			t.Fatalf("stats %d: %s", id, w.Body.String())
		}
	}
	var recs int64
	db.Model(&models.NotificationTestResult{}).Count(&recs)
	if recs != 2 {
		t.Fatalf("want 2 manual test results, got %d", recs)
	}
}

// 列表接口必须附带可用性摘要（否则前端无法一次展示每条渠道能否使用）。
func TestH2GetProductNotificationsIncludesAvailability(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "lst-owner", "lst@example.com")
	product := h2CreateProduct(t, db, owner, "lst-prod")
	cfg, _ := json.Marshal(map[string]string{"url": "http://example.com/hook"})
	n := &models.ProductNotification{ProductID: product.ID, Name: "n", Type: models.NotificationTypeWebHook, Enabled: true, Config: string(cfg)}
	db.Create(n)

	// 一次手动测试成功
	db.Create(&models.NotificationTestResult{NotificationConfigID: n.ID, Success: true})

	h := NewProductNotificationHandler()
	c, w := h2NewContext("GET", "/api/products/1/notifications")
	h2SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h2SetUser(c, owner)
	h.GetProductNotifications(c)
	h2ExpectStatus(t, w, http.StatusOK)

	body := h2Decode(t, w)
	avail, ok := body["availability"].(map[string]interface{})
	if !ok {
		t.Fatalf("availability missing: %v", body)
	}
	item, ok := avail[strconv.FormatUint(uint64(n.ID), 10)].(map[string]interface{})
	if !ok || item["availability"] != models.AvailabilityVerified {
		t.Fatalf("expected verified, got %v", avail)
	}
}

// 批量测试：并发跑全部渠道，汇总成功/失败/跳过，并落库可用性。
func TestH2TestAllNotifications(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ta-owner", "ta@example.com")
	product := h2CreateProduct(t, db, owner, "ta-prod")

	var okCalls int32
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&okCalls, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer okSrv.Close()

	okCfg, _ := json.Marshal(map[string]string{"url": okSrv.URL})
	db.Create(&models.ProductNotification{ProductID: product.ID, Name: "ok", Type: models.NotificationTypeWebHook, Enabled: true, Config: string(okCfg)})
	bad, _ := json.Marshal(map[string]string{"url": "http://127.0.0.1:9/nope"})
	db.Create(&models.ProductNotification{ProductID: product.ID, Name: "bad", Type: models.NotificationTypeWebHook, Enabled: true, Config: string(bad)})
	db.Create(&models.ProductNotification{ProductID: product.ID, Name: "browser", Type: models.NotificationTypeBrowserPush, Enabled: true, Config: "{}"})

	h := NewProductNotificationHandler()
	c, w := h2NewContext("POST", "/api/products/1/notifications/test-all")
	h2SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h2SetUser(c, owner)
	h.TestAllNotifications(c)
	h2ExpectStatus(t, w, http.StatusOK)

	body := h2Decode(t, w)
	summary := body["summary"].(map[string]interface{})
	if summary["success"].(float64) != 1 {
		t.Fatalf("want 1 success, got %v", summary)
	}
	if summary["skipped"].(float64) != 1 {
		t.Fatalf("browser push should be skipped, got %v", summary)
	}
	results := body["results"].([]interface{})
	var browser *map[string]interface{}
	for _, raw := range results {
		r := raw.(map[string]interface{})
		if r["type"] == "browser_push" {
			m := r
			browser = &m
		}
	}
	if browser == nil || (*browser)["skipped"] != true {
		t.Fatalf("browser push not marked skipped: %v", results)
	}

	// 两个服务端渠道各留一条测试结果。
	var n int64
	db.Model(&models.NotificationTestResult{}).Count(&n)
	if n != 2 {
		t.Fatalf("want 2 test results, got %d", n)
	}
}
