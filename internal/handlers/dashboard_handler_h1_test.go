package handlers

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/auth"
)

// ---------- GetDashboardStats ----------

func TestH1GetDashboardStats(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "dashuser", "dash@example.com")
	product := h1CreateProduct(t, db, user, "dashprod")
	metric := models.Metric{ProductID: product.ID, Name: "m", Type: "custom"}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	report := models.MetricReport{
		MetricID: metric.ID, ProductID: product.ID, UserID: user.ID,
		Value: 10, CreatedAt: time.Now(),
	}
	if err := db.Create(&report).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}
	report2 := models.MetricReport{
		MetricID: metric.ID, ProductID: product.ID, UserID: user.ID,
		Value: 5, CreatedAt: time.Now().AddDate(0, -1, 0),
	}
	if err := db.Create(&report2).Error; err != nil {
		t.Fatalf("create report2: %v", err)
	}

	handler := NewDashboardHandler()
	c, w := h1NewContext("GET", "/api/dashboard/stats", nil)
	h1SetUser(c, user)
	handler.GetDashboardStats(c)

	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	stats, _ := body["stats"].(map[string]interface{})
	if stats["my_products"].(float64) != 1 {
		t.Fatalf("unexpected my_products: %v", stats)
	}
	if stats["active_metrics"].(float64) != 1 {
		t.Fatalf("unexpected active_metrics: %v", stats)
	}
	if _, ok := stats["recent_activity"].([]interface{}); !ok {
		t.Fatalf("missing recent_activity: %v", stats)
	}
}

func TestH1GetDashboardStatsEmpty(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "dashempty", "dashempty@example.com")

	handler := NewDashboardHandler()
	c, w := h1NewContext("GET", "/api/dashboard/stats", nil)
	h1SetUser(c, user)
	handler.GetDashboardStats(c)
	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	stats, _ := body["stats"].(map[string]interface{})
	if stats["my_products"].(float64) != 0 || stats["monthly_growth"].(float64) != 0 {
		t.Fatalf("unexpected: %v", stats)
	}
}

func TestH1GetDashboardStatsUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewDashboardHandler()
	c, w := h1NewContext("GET", "/api/dashboard/stats", nil)
	handler.GetDashboardStats(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1GetDashboardStatsProductsError(t *testing.T) {
	db := setupTestDBForH1(t)
	h1DropTable(t, db, "products")
	handler := NewDashboardHandler()
	c, w := h1NewContext("GET", "/api/dashboard/stats", nil)
	c.Set("user_id", uint(1))
	handler.GetDashboardStats(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
	if body := h1Decode(t, w); body["error"] != "Failed to get user products" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1GetDashboardStatsActiveMetricsError(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "dashame", "dashame@example.com")
	h1CreateProduct(t, db, user, "dashameprod")
	h1DropTable(t, db, "metric_reports")

	handler := NewDashboardHandler()
	c, w := h1NewContext("GET", "/api/dashboard/stats", nil)
	h1SetUser(c, user)
	handler.GetDashboardStats(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
	if body := h1Decode(t, w); body["error"] != "Failed to get active metrics count" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1GetDashboardStatsTeamMembersError(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "dashtm", "dashtm@example.com")
	h1CreateProduct(t, db, user, "dashtmprod")
	h1DropTable(t, db, "product_members")

	handler := NewDashboardHandler()
	c, w := h1NewContext("GET", "/api/dashboard/stats", nil)
	h1SetUser(c, user)
	handler.GetDashboardStats(c)
	// product_members 表缺失时 GetUserProducts 内部的 LEFT JOIN 先报错，返回 products 错误。
	h1ExpectStatus(t, w, http.StatusInternalServerError)
	if body := h1Decode(t, w); body["error"] != "Failed to get user products" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1GetDashboardStatsRecentActivity(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "dashra", "dashra@example.com")
	product := h1CreateProduct(t, db, user, "dashraprod")
	metric := models.Metric{ProductID: product.ID, Name: "m", Type: "custom"}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	report := models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: user.ID, Value: 3}
	if err := db.Create(&report).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}

	handler := NewDashboardHandler()
	c, w := h1NewContext("GET", "/api/dashboard/stats", nil)
	h1SetUser(c, user)
	handler.GetDashboardStats(c)
	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	stats, _ := body["stats"].(map[string]interface{})
	activities, _ := stats["recent_activity"].([]interface{})
	if len(activities) < 2 {
		t.Fatalf("expected multiple activities, got %v", activities)
	}
}

// TestH1RefreshDeletedUser 覆盖 JWT 有效但用户已被删除。
func TestH1RefreshDeletedUser(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "delrefresh", "delrefresh@example.com")
	token, err := auth.GenerateToken(user.ID, user.Username)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	h1DropTable(t, db, "users")

	handler := NewUserHandler()
	c, w := h1NewContext("POST", "/api/auth/refresh", nil)
	c.Request.Header.Set("Authorization", "Bearer "+token)
	handler.RefreshJWTToken(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1DashboardStatsJSONShape(t *testing.T) {
	stats := DashboardStats{MyProducts: 1, RecentActivity: []RecentActivityItem{}}
	data, err := json.Marshal(stats)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, key := range []string{"my_products", "active_metrics", "team_members", "monthly_growth", "recent_activity"} {
		if _, ok := m[key]; !ok {
			t.Fatalf("missing %s in %s", key, data)
		}
	}
}
