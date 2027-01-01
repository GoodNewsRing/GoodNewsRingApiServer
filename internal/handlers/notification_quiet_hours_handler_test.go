package handlers

import (
	"net/http"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
)

// 勿扰窗口在接口层可配：创建/更新接受三个字段、非法 HH:MM 直接 400、
// 合法值被归一化成 HH:MM，列表接口给每个渠道下发勿扰状态。

const h2QuietBaseJSON = `"name":"qn","type":"work_wechat","enabled":true,"config":{"webhook_url":"http://example.invalid/w"}`

func TestH2CreateNotificationQuietHoursNormalized(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "qh-owner", "qh@example.com")
	product := h2CreateProduct(t, db, owner, "qh-prod")
	h := NewProductNotificationHandler()
	// 故意送单位数小时写法：必须被归一化成 HH:MM 再入库。
	c, w := h2NewJSONContext("POST", "/api/products/1/notifications",
		`{`+h2QuietBaseJSON+`,"quiet_hours_enabled":true,"quiet_hours_start":"22:00","quiet_hours_end":"8:00"}`)
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.CreateNotification(c)
	h2ExpectStatus(t, w, http.StatusCreated)

	body := h2Decode(t, w)
	n, _ := body["notification"].(map[string]interface{})
	if n["quiet_hours_enabled"] != true {
		t.Fatalf("quiet flag not persisted: %v", n)
	}
	if n["quiet_hours_start"] != "22:00" || n["quiet_hours_end"] != "08:00" {
		t.Fatalf("quiet window not normalized: start=%v end=%v", n["quiet_hours_start"], n["quiet_hours_end"])
	}
}

func TestH2CreateNotificationQuietHoursInvalidFormat(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "qh-owner2", "qh2@example.com")
	product := h2CreateProduct(t, db, owner, "qh-prod2")
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/notifications",
		`{`+h2QuietBaseJSON+`,"quiet_hours_enabled":true,"quiet_hours_start":"25:00","quiet_hours_end":"08:00"}`)
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.CreateNotification(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
	if msg, _ := h2Decode(t, w)["error"].(string); msg == "" {
		t.Fatalf("expected a human error message, got empty")
	}
}

func TestH2CreateNotificationQuietHoursHalfFilled(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "qh-owner3", "qh3@example.com")
	product := h2CreateProduct(t, db, owner, "qh-prod3")
	h := NewProductNotificationHandler()
	// 开了开关却没填结束时间：等于没设窗口，用户会以为夜里已经安静了，必须拒绝。
	c, w := h2NewJSONContext("POST", "/api/products/1/notifications",
		`{`+h2QuietBaseJSON+`,"quiet_hours_enabled":true,"quiet_hours_start":"22:00"}`)
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.CreateNotification(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UpdateNotificationQuietHoursPersisted(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "qhu-owner", "qhu@example.com")
	product := h2CreateProduct(t, db, owner, "qhu-prod")
	n := h2CreateNotification(t, db, product.ID, "n1")
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("PUT", "/api/notifications/1",
		`{`+h2QuietBaseJSON+`,"quiet_hours_enabled":true,"quiet_hours_start":"23:30","quiet_hours_end":"07:00"}`)
	h2SetParams(c, "id", h2UintStr(n.ID))
	h2SetUser(c, owner)
	h.UpdateNotification(c)
	h2ExpectStatus(t, w, http.StatusOK)

	// 更新只写部分字段是本仓库出现过的缺陷（摘要开关就是这样丢的），
	// 所以这里回查数据库而不是只信 200。
	var stored struct {
		QuietHoursEnabled bool
		QuietHoursStart   string
		QuietHoursEnd     string
	}
	if err := db.Model(&struct {
		QuietHoursEnabled bool
		QuietHoursStart   string
		QuietHoursEnd     string
	}{}).Table("product_notifications").Where("id = ?", n.ID).Scan(&stored).Error; err != nil {
		t.Fatalf("reload notification: %v", err)
	}
	if !stored.QuietHoursEnabled || stored.QuietHoursStart != "23:30" || stored.QuietHoursEnd != "07:00" {
		t.Fatalf("update did not persist quiet hours: %+v", stored)
	}
}

func TestH2UpdateNotificationQuietHoursInvalidFormat(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "qhu-owner2", "qhu2@example.com")
	product := h2CreateProduct(t, db, owner, "qhu-prod2")
	n := h2CreateNotification(t, db, product.ID, "n1")
	h := NewProductNotificationHandler()
	c, w := h2NewJSONContext("PUT", "/api/notifications/1",
		`{`+h2QuietBaseJSON+`,"quiet_hours_enabled":true,"quiet_hours_start":"abc","quiet_hours_end":"08:00"}`)
	h2SetParams(c, "id", h2UintStr(n.ID))
	h2SetUser(c, owner)
	h.UpdateNotification(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

// 列表接口必须把「此刻是不是勿扰中、几点补发」算好下发：前端拿浏览器时钟
// 自己算，跨时区或跨零点就会显示错的结论。
func TestH2GetProductNotificationsQuietHoursStatus(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "qhl-owner", "qhl@example.com")
	product := h2CreateProduct(t, db, owner, "qhl-prod")

	// 构造一个必然覆盖「现在」（服务器本地时间）的窗口：
	// 开始 = 一小时前，结束 = 一小时后。这样无论测试几点跑都落在窗口内。
	now := time.Now()
	cases := []struct {
		name     string
		enabled  bool
		start    string
		end      string
		inWindow bool
	}{
		{"inside", true, now.Add(-time.Hour).Format("15:04"), now.Add(time.Hour).Format("15:04"), true},
		{"disabled", false, now.Add(-time.Hour).Format("15:04"), now.Add(time.Hour).Format("15:04"), false},
	}
	ids := make([]uint, 0, len(cases))
	for _, tc := range cases {
		n := h2CreateNotification(t, db, product.ID, tc.name)
		db.Model(n).Updates(map[string]interface{}{
			"quiet_hours_enabled": tc.enabled,
			"quiet_hours_start":   tc.start,
			"quiet_hours_end":     tc.end,
		})
		ids = append(ids, n.ID)
	}

	h := NewProductNotificationHandler()
	c, w := h2NewContext("GET", "/api/products/1/notifications")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.GetProductNotifications(c)
	h2ExpectStatus(t, w, http.StatusOK)

	body := h2Decode(t, w)
	raw, ok := body["quiet_hours"].(map[string]interface{})
	if !ok {
		t.Fatalf("list payload missing quiet_hours: %v", body)
	}
	// 响应里 key 是数值 ID 的字符串形式；按 ID 定位，避免按时间字符串猜。
	item, ok := raw[h2UintStr(ids[0])].(map[string]interface{})
	if !ok {
		t.Fatalf("quiet_hours payload missing channel %d: %v", ids[0], raw)
	}
	if item["enabled"] != true || item["in_quiet_hours"] != true {
		t.Fatalf("in-window channel should be enabled+in window: %v", item)
	}
	if item["resume_at"] == "" || item["resume_at"] == nil {
		t.Fatalf("in-window channel must expose resume_at: %v", item)
	}
	// 关掉开关的渠道即便填了窗口也不能显示「勿扰中」：关了就是立刻恢复响。
	off, _ := raw[h2UintStr(ids[1])].(map[string]interface{})
	if off["enabled"] != false || off["in_quiet_hours"] != false {
		t.Fatalf("disabled channel must not report quiet window: %v", off)
	}
	if body["quiet_hours_active_count"] != float64(1) {
		t.Fatalf("expected exactly 1 active quiet channel, got %v", body["quiet_hours_active_count"])
	}
}

// 跨午夜口径与 Go 纯函数一致：服务端在测试里把「现在」固定成 23:30，
// 用同一套 services.InQuietHours 判定 22:00–08:00 命中。
func TestQuietHoursStatusMatchesServiceRule(t *testing.T) {
	at := time.Date(2027, 1, 1, 23, 30, 0, 0, time.Local)
	if !services.InQuietHours(at, "22:00", "08:00") {
		t.Fatalf("23:30 should be inside 22:00-08:00 window")
	}
	at = time.Date(2027, 1, 1, 9, 0, 0, 0, time.Local)
	if services.InQuietHours(at, "22:00", "08:00") {
		t.Fatalf("09:00 should be outside 22:00-08:00 window")
	}
}
