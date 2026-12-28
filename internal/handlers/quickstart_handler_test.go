package handlers

// 「90 秒上手」接口契约：一次调用返回全部下一步，badge 免登录且是合法 SVG。

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// quickstartHandlerDB 用 handlers-2 片的临时 sqlite 库（已设为全局 database.DB）。
func quickstartHandlerDB(t *testing.T) *gorm.DB {
	t.Helper()
	return setupTestDBForH2(t)
}

func quickstartHandlerUser(t *testing.T, db *gorm.DB) models.User {
	t.Helper()
	return h1CreateUser(t, db, "qs-h-"+t.Name(), t.Name()+"@example.com")
}

// POST /api/quickstart 只收 name/value，返回全部下一步。
func TestQuickstartStartReturnsEverything(t *testing.T) {
	db := quickstartHandlerDB(t)
	user := quickstartHandlerUser(t, db)
	t.Setenv("FRONTEND_URL", "https://gnr.example.com")

	h := NewQuickstartHandlerWithDB(db)
	body, _ := json.Marshal(map[string]interface{}{"name": "星标仓库", "value": 88})
	c, w := h2NewJSONContext(http.MethodPost, "/api/quickstart", string(body))
	h2SetUser(c, user)

	h.Start(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	var resp struct {
		Quickstart struct {
			ProductID    uint   `json:"product_id"`
			MetricID     uint   `json:"metric_id"`
			AlertID      uint   `json:"alert_id"`
			DashboardURL string `json:"dashboard_url"`
			ShareURL     string `json:"share_url"`
			BadgeURL     string `json:"badge_url"`
			Ring         *struct {
				AlreadySounded bool   `json:"already_sounded"`
				AlertName      string `json:"alert_name"`
			} `json:"ring"`
		} `json:"quickstart"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v (%s)", err, w.Body.String())
	}
	qs := resp.Quickstart
	if qs.ProductID == 0 || qs.MetricID == 0 || qs.AlertID == 0 {
		t.Fatalf("missing ids: %+v", qs)
	}
	for label, u := range map[string]string{
		"dashboard_url": qs.DashboardURL, "share_url": qs.ShareURL, "badge_url": qs.BadgeURL,
	} {
		if !strings.HasPrefix(u, "https://gnr.example.com") && !strings.Contains(u, "/api/products/") {
			t.Errorf("%s = %q, want an absolute link", label, u)
		}
	}
	if qs.Ring == nil || !qs.Ring.AlreadySounded || qs.Ring.AlertName == "" {
		t.Errorf("ring = %+v, want a real first ring", qs.Ring)
	}
}

// 未登录必须拒绝：入口建产品，不能让匿名请求写库。
func TestQuickstartStartRequiresAuth(t *testing.T) {
	db := quickstartHandlerDB(t)
	h := NewQuickstartHandlerWithDB(db)
	c, w := h2NewJSONContext(http.MethodPost, "/api/quickstart", `{"name":"x","value":1}`)
	h.Start(c)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
}

// badge 免登录、Content-Type 是 image/svg+xml、含产品名与当前值。
func TestQuickstartBadgeIsPublicSVG(t *testing.T) {
	db := quickstartHandlerDB(t)
	product := models.Product{Name: "公开产品", OwnerID: 1, WebhookToken: "tok-badge"}
	if err := db.Create(&product).Error; err != nil {
		t.Fatalf("product: %v", err)
	}
	metric := models.Metric{ProductID: product.ID, Name: "星标", Type: "custom", Enabled: true}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("metric: %v", err)
	}
	if err := db.Create(&models.MetricReport{
		MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 2048,
	}).Error; err != nil {
		t.Fatalf("report: %v", err)
	}

	h := NewQuickstartHandlerWithDB(db)
	c, w := h2NewContext(http.MethodGet, "/api/products/"+strconv.FormatUint(uint64(product.ID), 10)+"/share/badge.svg")
	h2SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h.GetBadge(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "image/svg+xml") {
		t.Errorf("Content-Type = %q", ct)
	}
	body := w.Body.String()
	if !strings.HasPrefix(body, "<svg") || !strings.Contains(body, "</svg>") {
		t.Errorf("not an SVG: %.80q", body)
	}
	if !strings.Contains(body, "公开产品") || !strings.Contains(body, "2,048") {
		t.Errorf("badge should carry name and value: %.200s", body)
	}
}

// 产品不存在返回 404，而不是把内部错误透出去。
func TestQuickstartBadgeUnknownProductIs404(t *testing.T) {
	db := quickstartHandlerDB(t)
	h := NewQuickstartHandlerWithDB(db)
	c, w := h2NewContext(http.MethodGet, "/api/products/999999/share/badge.svg")
	h2SetParams(c, "id", "999999")
	h.GetBadge(c)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
}
