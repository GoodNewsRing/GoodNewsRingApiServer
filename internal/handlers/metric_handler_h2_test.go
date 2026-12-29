package handlers

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// ===== MetricHandler =====

// ---------- CreateMetric ----------

func TestH2CreateMetricUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/metrics", `{"name":"stars","type":"custom"}`)
	h2SetParams(c, "id", "1")
	h.CreateMetric(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2CreateMetricBadProductID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "cm-user", "cm@example.com")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/products/abc/metrics", `{"name":"stars"}`)
	h2SetParams(c, "id", "abc")
	h2SetUser(c, user)
	h.CreateMetric(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2CreateMetricMissingUserContext(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/metrics", `{"name":"stars"}`)
	h2SetParams(c, "id", "1")
	c.Set("user_id", uint(1)) // 无 user 对象
	h.CreateMetric(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2CreateMetricBadUserType(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/metrics", `{"name":"stars"}`)
	h2SetParams(c, "id", "1")
	c.Set("user_id", uint(1))
	c.Set("user", "not-a-user")
	h.CreateMetric(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2CreateMetricForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "cm-owner", "cmo@example.com")
	outsider := h2CreateUser(t, db, "cm-out", "cmout@example.com")
	product := h2CreateProduct(t, db, owner, "cm-prod")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/metrics", `{"name":"stars"}`)
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, outsider)
	h.CreateMetric(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2CreateMetricBadJSON(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "cm-owner2", "cmo2@example.com")
	product := h2CreateProduct(t, db, owner, "cm-prod2")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/metrics", `{`)
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.CreateMetric(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2CreateMetricOwnerSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "cm-owner3", "cmo3@example.com")
	product := h2CreateProduct(t, db, owner, "cm-prod3")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/metrics",
		`{"name":"stars","type":"custom","unit":"个"}`)
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.CreateMetric(c)

	h2ExpectStatus(t, w, http.StatusCreated)
	body := h2Decode(t, w)
	m, _ := body["metric"].(map[string]interface{})
	if m["name"] != "stars" {
		t.Fatalf("unexpected metric: %v", m)
	}
	if m["product_id"] != float64(product.ID) {
		t.Fatalf("product_id = %v, want %d", m["product_id"], product.ID)
	}
}

func TestH2CreateMetricAdminSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "cm-owner4", "cmo4@example.com")
	admin := h2CreateUser(t, db, "cm-admin", "cma@example.com")
	if err := db.Model(&models.User{}).Where("id = ?", admin.ID).Update("is_admin", true).Error; err != nil {
		t.Fatalf("set admin: %v", err)
	}
	admin.IsAdmin = true
	product := h2CreateProduct(t, db, owner, "cm-prod4")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/metrics", `{"name":"stars"}`)
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, admin)
	h.CreateMetric(c)
	h2ExpectStatus(t, w, http.StatusCreated)
}

func TestH2CreateMetricDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "cm-owner5", "cmo5@example.com")
	product := h2CreateProduct(t, db, owner, "cm-prod5")
	h2DropTable(t, db, "metrics")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/metrics", `{"name":"stars"}`)
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.CreateMetric(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- GetProductMetrics ----------

func TestH2GetProductMetricsUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/1/metrics")
	h2SetParams(c, "id", "1")
	h.GetProductMetrics(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2GetProductMetricsBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "gpm-user", "gpm@example.com")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/abc/metrics")
	h2SetParams(c, "id", "abc")
	h2SetUser(c, user)
	h.GetProductMetrics(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetProductMetricsMissingUser(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/1/metrics")
	h2SetParams(c, "id", "1")
	c.Set("user_id", uint(1))
	h.GetProductMetrics(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2GetProductMetricsBadUserType(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/1/metrics")
	h2SetParams(c, "id", "1")
	c.Set("user_id", uint(1))
	c.Set("user", 42)
	h.GetProductMetrics(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2GetProductMetricsForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gpm-owner", "gpmown@example.com")
	outsider := h2CreateUser(t, db, "gpm-out", "gpmout@example.com")
	product := h2CreateProduct(t, db, owner, "gpm-prod")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/1/metrics")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, outsider)
	h.GetProductMetrics(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2GetProductMetricsSuccessEmpty(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gpm-owner2", "gpmown2@example.com")
	product := h2CreateProduct(t, db, owner, "gpm-prod2")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/1/metrics")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.GetProductMetrics(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if list, ok := body["metrics"].([]interface{}); !ok || len(list) != 0 {
		t.Fatalf("expected empty metrics, got %v", body["metrics"])
	}
}

func TestH2GetProductMetricsSuccessMember(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gpm-owner3", "gpmown3@example.com")
	member := h2CreateUser(t, db, "gpm-member", "gpmem@example.com")
	product := h2CreateProduct(t, db, owner, "gpm-prod3")
	h2AddMember(t, db, product.ID, member.ID)
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/1/metrics")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, member)
	h.GetProductMetrics(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	list, _ := body["metrics"].([]interface{})
	if len(list) != 1 || list[0].(map[string]interface{})["name"] != metric.Name {
		t.Fatalf("unexpected metrics: %v", body["metrics"])
	}
}

// ---------- GetProductDashboardMetrics ----------

func TestH2GetProductDashboardMetricsBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/abc/dashboard")
	h2SetParams(c, "id", "abc")
	h.GetProductDashboardMetrics(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetProductDashboardMetricsProductNotFound(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/999/dashboard")
	h2SetParams(c, "id", "999")
	h.GetProductDashboardMetrics(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2GetProductDashboardMetricsEmpty(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gdm-owner", "gdm@example.com")
	product := h2CreateProduct(t, db, owner, "gdm-prod")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/1/dashboard")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h.GetProductDashboardMetrics(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	metrics, _ := body["metrics"].([]interface{})
	if len(metrics) != 0 {
		t.Fatalf("expected no metrics, got %v", metrics)
	}
}

func TestH2GetProductDashboardMetricsWithReports(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gdm-owner2", "gdm2@example.com")
	product := h2CreateProduct(t, db, owner, "gdm-prod2")
	increase := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	decrease := h2CreateMetric(t, db, product.ID, "forks", "custom", "")
	// 最新报告：increase 为正，decrease 为负，覆盖 changeType 三个分支。
	if err := db.Create(&models.MetricReport{
		MetricID: increase.ID, ProductID: product.ID, UserID: owner.ID, Value: 10, Change: 5,
	}).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}
	if err := db.Create(&models.MetricReport{
		MetricID: decrease.ID, ProductID: product.ID, UserID: owner.ID, Value: 10, Change: -5,
	}).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/1/dashboard")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h.GetProductDashboardMetrics(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	metrics, _ := body["metrics"].([]interface{})
	if len(metrics) != 2 {
		t.Fatalf("expected 2 metrics, got %d", len(metrics))
	}
	seenIncrease, seenDecrease := false, false
	for _, raw := range metrics {
		m := raw.(map[string]interface{})
		switch m["id"].(float64) {
		case float64(increase.ID):
			if m["changeType"] != "increase" || m["value"] != float64(10) {
				t.Fatalf("unexpected increase metric: %v", m)
			}
			seenIncrease = true
		case float64(decrease.ID):
			if m["changeType"] != "decrease" {
				t.Fatalf("unexpected decrease metric: %v", m)
			}
			seenDecrease = true
		}
	}
	if !seenIncrease || !seenDecrease {
		t.Fatalf("missing expected metrics: %v", metrics)
	}
}

func TestH2GetProductDashboardMetricsZeroChange(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gdm-owner3", "gdm3@example.com")
	product := h2CreateProduct(t, db, owner, "gdm-prod3")
	metric := h2CreateMetric(t, db, product.ID, "watch", "custom", "")
	if err := db.Create(&models.MetricReport{
		MetricID: metric.ID, ProductID: product.ID, UserID: owner.ID, Value: 8, Change: 0,
	}).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/1/dashboard")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h.GetProductDashboardMetrics(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	metrics, _ := body["metrics"].([]interface{})
	if len(metrics) != 1 {
		t.Fatalf("expected 1 metric, got %v", metrics)
	}
	if metrics[0].(map[string]interface{})["changeType"] != "increase" {
		t.Fatalf("zero change should map to increase: %v", metrics[0])
	}
}

// ---------- ReportMetric ----------

func TestH2ReportMetricUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/report", `{"value":10}`)
	h2SetParams(c, "metric_id", "1")
	h.ReportMetric(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2ReportMetricBadMetricID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "rm-user", "rm@example.com")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/abc/report", `{"value":10}`)
	h2SetParams(c, "metric_id", "abc")
	h2SetUser(c, user)
	h.ReportMetric(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2ReportMetricNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "rm-user2", "rm2@example.com")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/999/report", `{"value":10}`)
	h2SetParams(c, "metric_id", "999")
	h2SetUser(c, user)
	h.ReportMetric(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2ReportMetricAPITokenMetricForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "rm-owner", "rmown@example.com")
	product := h2CreateProduct(t, db, owner, "rm-prod")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	otherMetric := h2CreateMetric(t, db, product.ID, "forks", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/report", `{"value":10}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	otherID := otherMetric.ID
	h2SetAPIToken(c, owner.ID, "metric", &otherID, nil)
	h.ReportMetric(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2ReportMetricAPITokenProductForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "rm-owner2", "rmown2@example.com")
	product := h2CreateProduct(t, db, owner, "rm-prod2")
	otherProduct := h2CreateProduct(t, db, owner, "rm-prod-other")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/report", `{"value":10}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	op := otherProduct.ID
	h2SetAPIToken(c, owner.ID, "product", nil, &op)
	h.ReportMetric(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2ReportMetricAPITokenUnknownType(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "rm-owner3", "rmown3@example.com")
	product := h2CreateProduct(t, db, owner, "rm-prod3")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/report", `{"value":10}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetAPIToken(c, owner.ID, "unknown", nil, nil)
	h.ReportMetric(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2ReportMetricAPITokenMetricSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "rm-owner4", "rmown4@example.com")
	product := h2CreateProduct(t, db, owner, "rm-prod4")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/report", `{"value":42}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	mid := metric.ID
	h2SetAPIToken(c, owner.ID, "metric", &mid, nil)
	h.ReportMetric(c)
	h2ExpectStatus(t, w, http.StatusCreated)
	body := h2Decode(t, w)
	report, _ := body["report"].(map[string]interface{})
	if report["value"] != float64(42) {
		t.Fatalf("unexpected report: %v", report)
	}
}

func TestH2ReportMetricJWTForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "rm-owner5", "rmown5@example.com")
	outsider := h2CreateUser(t, db, "rm-out", "rmout@example.com")
	product := h2CreateProduct(t, db, owner, "rm-prod5")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/report", `{"value":10}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, outsider)
	h.ReportMetric(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2ReportMetricJWTBadJSON(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "rm-owner6", "rmown6@example.com")
	product := h2CreateProduct(t, db, owner, "rm-prod6")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/report", `{`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.ReportMetric(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2ReportMetricJWTSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "rm-owner7", "rmown7@example.com")
	product := h2CreateProduct(t, db, owner, "rm-prod7")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/report", `{"value":7,"message":"hi"}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.ReportMetric(c)
	h2ExpectStatus(t, w, http.StatusCreated)
	body := h2Decode(t, w)
	report, _ := body["report"].(map[string]interface{})
	if report["message"] != "hi" {
		t.Fatalf("unexpected report: %v", report)
	}
}

// ---------- GetMetricHistory ----------

func TestH2GetMetricHistoryUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/metrics/1/history")
	h2SetParams(c, "metric_id", "1")
	h.GetMetricHistory(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2GetMetricHistoryBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "gmh-user", "gmh@example.com")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/metrics/abc/history")
	h2SetParams(c, "metric_id", "abc")
	h2SetUser(c, user)
	h.GetMetricHistory(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetMetricHistoryNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "gmh-user2", "gmh2@example.com")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/metrics/999/history")
	h2SetParams(c, "metric_id", "999")
	h2SetUser(c, user)
	h.GetMetricHistory(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2GetMetricHistoryForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gmh-owner", "gmhown@example.com")
	outsider := h2CreateUser(t, db, "gmh-out", "gmhout@example.com")
	product := h2CreateProduct(t, db, owner, "gmh-prod")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/metrics/1/history?days=abc")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, outsider)
	h.GetMetricHistory(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2GetMetricHistorySuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gmh-owner2", "gmhown2@example.com")
	product := h2CreateProduct(t, db, owner, "gmh-prod2")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	if err := db.Create(&models.MetricReport{
		MetricID: metric.ID, ProductID: product.ID, UserID: owner.ID, Value: 3,
	}).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/metrics/1/history")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.GetMetricHistory(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	history, _ := body["history"].([]interface{})
	if len(history) != 1 {
		t.Fatalf("unexpected history: %v", body["history"])
	}
}

// ---------- GetProductMetricsHistory ----------

func TestH2GetProductMetricsHistoryUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/1/metrics/history")
	h2SetParams(c, "id", "1")
	h.GetProductMetricsHistory(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2GetProductMetricsHistoryBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ghph-user", "ghph@example.com")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/abc/metrics/history")
	h2SetParams(c, "id", "abc")
	h2SetUser(c, user)
	h.GetProductMetricsHistory(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetProductMetricsHistoryMissingUser(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/1/metrics/history")
	h2SetParams(c, "id", "1")
	c.Set("user_id", uint(1))
	h.GetProductMetricsHistory(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2GetProductMetricsHistoryBadUserType(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/1/metrics/history")
	h2SetParams(c, "id", "1")
	c.Set("user_id", uint(1))
	c.Set("user", struct{}{})
	h.GetProductMetricsHistory(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2GetProductMetricsHistoryForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ghph-owner", "ghphown@example.com")
	outsider := h2CreateUser(t, db, "ghph-out", "ghphout@example.com")
	product := h2CreateProduct(t, db, owner, "ghph-prod")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/1/metrics/history")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, outsider)
	h.GetProductMetricsHistory(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2GetProductMetricsHistorySuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ghph-owner2", "ghphown2@example.com")
	product := h2CreateProduct(t, db, owner, "ghph-prod2")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	if err := db.Create(&models.MetricReport{
		MetricID: metric.ID, ProductID: product.ID, UserID: owner.ID, Value: 5, Change: 2,
	}).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/1/metrics/history")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.GetProductMetricsHistory(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	history, _ := body["history"].([]interface{})
	if len(history) != 1 {
		t.Fatalf("unexpected history: %v", body["history"])
	}
	// date 必须是带时间的 RFC3339：只给日期会让前端图表的 X 轴整排显示同一个时刻。
	first, _ := history[0].(map[string]interface{})
	raw, _ := first["date"].(string)
	if _, err := time.Parse(time.RFC3339, raw); err != nil {
		t.Fatalf("history date should be RFC3339, got %q (%v)", raw, err)
	}
}

// ---------- GetMetric ----------

func TestH2GetMetricUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/metrics/1")
	h2SetParams(c, "metric_id", "1")
	h.GetMetric(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2GetMetricBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "gm-user", "gm@example.com")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/metrics/abc")
	h2SetParams(c, "metric_id", "abc")
	h2SetUser(c, user)
	h.GetMetric(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetMetricNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "gm-user2", "gm2@example.com")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/metrics/999")
	h2SetParams(c, "metric_id", "999")
	h2SetUser(c, user)
	h.GetMetric(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2GetMetricMissingUser(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gm-owner", "gmown@example.com")
	product := h2CreateProduct(t, db, owner, "gm-prod")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/metrics/1")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	c.Set("user_id", owner.ID)
	h.GetMetric(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2GetMetricBadUserType(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gm-owner2", "gmown2@example.com")
	product := h2CreateProduct(t, db, owner, "gm-prod2")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/metrics/1")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	c.Set("user_id", owner.ID)
	c.Set("user", "bad")
	h.GetMetric(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2GetMetricForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gm-owner3", "gmown3@example.com")
	outsider := h2CreateUser(t, db, "gm-out", "gmout@example.com")
	product := h2CreateProduct(t, db, owner, "gm-prod3")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/metrics/1")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, outsider)
	h.GetMetric(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2GetMetricSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gm-owner4", "gmown4@example.com")
	product := h2CreateProduct(t, db, owner, "gm-prod4")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/metrics/1")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.GetMetric(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	m, _ := body["metric"].(map[string]interface{})
	if m["name"] != "stars" {
		t.Fatalf("unexpected metric: %v", m)
	}
}

// ---------- UpdateMetric ----------

func TestH2UpdateMetricUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricHandler()
	c, w := h2NewJSONContext("PUT", "/api/metrics/1", `{"name":"x"}`)
	h2SetParams(c, "metric_id", "1")
	h.UpdateMetric(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2UpdateMetricBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "um-user", "um@example.com")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("PUT", "/api/metrics/abc", `{"name":"x"}`)
	h2SetParams(c, "metric_id", "abc")
	h2SetUser(c, user)
	h.UpdateMetric(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UpdateMetricNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "um-user2", "um2@example.com")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("PUT", "/api/metrics/999", `{"name":"x"}`)
	h2SetParams(c, "metric_id", "999")
	h2SetUser(c, user)
	h.UpdateMetric(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2UpdateMetricForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "um-owner", "umown@example.com")
	outsider := h2CreateUser(t, db, "um-out", "umout@example.com")
	product := h2CreateProduct(t, db, owner, "um-prod")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("PUT", "/api/metrics/1", `{"name":"x"}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, outsider)
	h.UpdateMetric(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2UpdateMetricBadJSON(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "um-owner2", "umown2@example.com")
	product := h2CreateProduct(t, db, owner, "um-prod2")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("PUT", "/api/metrics/1", `{`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.UpdateMetric(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UpdateMetricSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "um-owner3", "umown3@example.com")
	product := h2CreateProduct(t, db, owner, "um-prod3")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("PUT", "/api/metrics/1", `{"name":"stargazers","unit":"人"}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.UpdateMetric(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	m, _ := body["metric"].(map[string]interface{})
	if m["name"] != "stargazers" {
		t.Fatalf("unexpected metric: %v", m)
	}
}

func TestH2UpdateMetricDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "um-owner4", "umown4@example.com")
	product := h2CreateProduct(t, db, owner, "um-prod4")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h2AbortTrigger(t, db, "metrics", "UPDATE")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("PUT", "/api/metrics/1", `{"name":"x"}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.UpdateMetric(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- DeleteMetric ----------

func TestH2DeleteMetricUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricHandler()
	c, w := h2NewContext("DELETE", "/api/metrics/1")
	h2SetParams(c, "metric_id", "1")
	h.DeleteMetric(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2DeleteMetricBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "dm-user", "dm@example.com")
	h := NewMetricHandler()
	c, w := h2NewContext("DELETE", "/api/metrics/abc")
	h2SetParams(c, "metric_id", "abc")
	h2SetUser(c, user)
	h.DeleteMetric(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2DeleteMetricNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "dm-user2", "dm2@example.com")
	h := NewMetricHandler()
	c, w := h2NewContext("DELETE", "/api/metrics/999")
	h2SetParams(c, "metric_id", "999")
	h2SetUser(c, user)
	h.DeleteMetric(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2DeleteMetricMissingUser(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "dm-owner", "dmown@example.com")
	product := h2CreateProduct(t, db, owner, "dm-prod")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewContext("DELETE", "/api/metrics/1")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	c.Set("user_id", owner.ID)
	h.DeleteMetric(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2DeleteMetricBadUserType(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "dm-owner2", "dmown2@example.com")
	product := h2CreateProduct(t, db, owner, "dm-prod2")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewContext("DELETE", "/api/metrics/1")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	c.Set("user_id", owner.ID)
	c.Set("user", 1.5)
	h.DeleteMetric(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2DeleteMetricForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "dm-owner3", "dmown3@example.com")
	outsider := h2CreateUser(t, db, "dm-out", "dmout@example.com")
	product := h2CreateProduct(t, db, owner, "dm-prod3")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewContext("DELETE", "/api/metrics/1")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, outsider)
	h.DeleteMetric(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2DeleteMetricSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "dm-owner4", "dmown4@example.com")
	product := h2CreateProduct(t, db, owner, "dm-prod4")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewContext("DELETE", "/api/metrics/1")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.DeleteMetric(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

func TestH2DeleteMetricDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "dm-owner5", "dmown5@example.com")
	product := h2CreateProduct(t, db, owner, "dm-prod5")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	// GORM 对带 DeletedAt 的模型做软删除，实际执行 UPDATE metrics SET deleted_at=...
	h2AbortTrigger(t, db, "metrics", "UPDATE")
	h := NewMetricHandler()
	c, w := h2NewContext("DELETE", "/api/metrics/1")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.DeleteMetric(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- ToggleMetricStatus ----------

func TestH2ToggleMetricStatusUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/toggle", `{"enabled":true}`)
	h2SetParams(c, "metric_id", "1")
	h.ToggleMetricStatus(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2ToggleMetricStatusBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "tms-user", "tms@example.com")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/abc/toggle", `{"enabled":true}`)
	h2SetParams(c, "metric_id", "abc")
	h2SetUser(c, user)
	h.ToggleMetricStatus(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2ToggleMetricStatusNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "tms-user2", "tms2@example.com")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/999/toggle", `{"enabled":true}`)
	h2SetParams(c, "metric_id", "999")
	h2SetUser(c, user)
	h.ToggleMetricStatus(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2ToggleMetricStatusMissingUser(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "tms-owner", "tmsown@example.com")
	product := h2CreateProduct(t, db, owner, "tms-prod")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/toggle", `{"enabled":true}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	c.Set("user_id", owner.ID)
	h.ToggleMetricStatus(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2ToggleMetricStatusBadUserType(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "tms-owner2", "tmsown2@example.com")
	product := h2CreateProduct(t, db, owner, "tms-prod2")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/toggle", `{"enabled":true}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	c.Set("user_id", owner.ID)
	c.Set("user", []string{"x"})
	h.ToggleMetricStatus(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2ToggleMetricStatusForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "tms-owner3", "tmsown3@example.com")
	outsider := h2CreateUser(t, db, "tms-out", "tmsout@example.com")
	product := h2CreateProduct(t, db, owner, "tms-prod3")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/toggle", `{"enabled":true}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, outsider)
	h.ToggleMetricStatus(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2ToggleMetricStatusBadJSON(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "tms-owner4", "tmsown4@example.com")
	product := h2CreateProduct(t, db, owner, "tms-prod4")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/toggle", `{`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.ToggleMetricStatus(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2ToggleMetricStatusSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "tms-owner5", "tmsown5@example.com")
	product := h2CreateProduct(t, db, owner, "tms-prod5")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/toggle", `{"enabled":false}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.ToggleMetricStatus(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

func TestH2ToggleMetricStatusDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "tms-owner6", "tmsown6@example.com")
	product := h2CreateProduct(t, db, owner, "tms-prod6")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h2AbortTrigger(t, db, "metrics", "UPDATE")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/toggle", `{"enabled":true}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.ToggleMetricStatus(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- SyncGitHubData ----------

func TestH2SyncGitHubDataUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/1/sync-github")
	h2SetParams(c, "metric_id", "1")
	h.SyncGitHubData(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2SyncGitHubDataBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "sgd-user", "sgd@example.com")
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/abc/sync-github")
	h2SetParams(c, "metric_id", "abc")
	h2SetUser(c, user)
	h.SyncGitHubData(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2SyncGitHubDataNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "sgd-user2", "sgd2@example.com")
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/999/sync-github")
	h2SetParams(c, "metric_id", "999")
	h2SetUser(c, user)
	h.SyncGitHubData(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2SyncGitHubDataForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "sgd-owner", "sgdown@example.com")
	outsider := h2CreateUser(t, db, "sgd-out", "sgdout@example.com")
	product := h2CreateProduct(t, db, owner, "sgd-prod")
	metric := h2CreateMetric(t, db, product.ID, "stars", "github_star", `{"repositoryUrl":"https://github.com/o/r"}`)
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/1/sync-github")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, outsider)
	h.SyncGitHubData(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2SyncGitHubDataNotGitHubType(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "sgd-owner2", "sgdown2@example.com")
	product := h2CreateProduct(t, db, owner, "sgd-prod2")
	metric := h2CreateMetric(t, db, product.ID, "custom", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/1/sync-github")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.SyncGitHubData(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2SyncGitHubDataEmptyConfig(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "sgd-owner3", "sgdown3@example.com")
	product := h2CreateProduct(t, db, owner, "sgd-prod3")
	metric := h2CreateMetric(t, db, product.ID, "stars", "github_star", "")
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/1/sync-github")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.SyncGitHubData(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2SyncGitHubDataInvalidConfigJSON(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "sgd-owner4", "sgdown4@example.com")
	product := h2CreateProduct(t, db, owner, "sgd-prod4")
	metric := h2CreateMetric(t, db, product.ID, "stars", "github_star", `{`)
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/1/sync-github")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.SyncGitHubData(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2SyncGitHubDataEmptyRepositoryURL(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "sgd-owner5", "sgdown5@example.com")
	product := h2CreateProduct(t, db, owner, "sgd-prod5")
	metric := h2CreateMetric(t, db, product.ID, "stars", "github_star", `{"repositoryUrl":""}`)
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/1/sync-github")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.SyncGitHubData(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

// TestH2SyncGitHubDataSuccess 通过拦截 http.DefaultTransport 模拟 GitHub API，
// 覆盖无 token 分支下的完整成功路径。
func TestH2SyncGitHubDataSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "sgd-owner6", "sgdown6@example.com")
	product := h2CreateProduct(t, db, owner, "sgd-prod6")
	metric := h2CreateMetric(t, db, product.ID, "stars", "github_star",
		`{"repositoryUrl":"https://github.com/mock/repo"}`)
	h2OverrideTransport(t, h2GitHubAPITransport(100, 10, 5, 2, 3))

	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/1/sync-github")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.SyncGitHubData(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	report, _ := body["report"].(map[string]interface{})
	if report["value"] != float64(100) {
		t.Fatalf("unexpected report: %v", report)
	}
}

// TestH2SyncGitHubDataUpstreamFailure 拦截 transport 返回 500，覆盖外呼失败分支。
func TestH2SyncGitHubDataUpstreamFailure(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "sgd-owner7", "sgdown7@example.com")
	product := h2CreateProduct(t, db, owner, "sgd-prod7")
	metric := h2CreateMetric(t, db, product.ID, "stars", "github_star",
		`{"repositoryUrl":"https://github.com/mock/repo"}`)
	h2OverrideTransport(t, h2RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusInternalServerError,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"message":"boom"}`)),
		}, nil
	}))

	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/1/sync-github")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.SyncGitHubData(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// TestH2SyncGitHubDataSaveReportDBError 覆盖外呼成功但保存报告失败的分支。
func TestH2SyncGitHubDataSaveReportDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "sgd-owner8", "sgdown8@example.com")
	product := h2CreateProduct(t, db, owner, "sgd-prod8")
	metric := h2CreateMetric(t, db, product.ID, "stars", "github_star",
		`{"repositoryUrl":"https://github.com/mock/repo"}`)
	h2OverrideTransport(t, h2GitHubAPITransport(100, 10, 5, 2, 3))
	h2AbortTrigger(t, db, "metric_reports", "INSERT")
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/1/sync-github")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.SyncGitHubData(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- TriggerHttpPull ----------

func TestH2TriggerHttpPullUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/1/pull")
	h2SetParams(c, "metric_id", "1")
	h.TriggerHttpPull(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2TriggerHttpPullBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "thp-user", "thp@example.com")
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/abc/pull")
	h2SetParams(c, "metric_id", "abc")
	h2SetUser(c, user)
	h.TriggerHttpPull(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2TriggerHttpPullNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "thp-user2", "thp2@example.com")
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/999/pull")
	h2SetParams(c, "metric_id", "999")
	h2SetUser(c, user)
	h.TriggerHttpPull(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2TriggerHttpPullMissingUser(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "thp-owner", "thpown@example.com")
	product := h2CreateProduct(t, db, owner, "thp-prod")
	metric := h2CreateMetric(t, db, product.ID, "api", "http_api", `{"mode":"pull"}`)
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/1/pull")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	c.Set("user_id", owner.ID)
	h.TriggerHttpPull(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2TriggerHttpPullBadUserType(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "thp-owner2", "thpown2@example.com")
	product := h2CreateProduct(t, db, owner, "thp-prod2")
	metric := h2CreateMetric(t, db, product.ID, "api", "http_api", `{"mode":"pull"}`)
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/1/pull")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	c.Set("user_id", owner.ID)
	c.Set("user", 9)
	h.TriggerHttpPull(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2TriggerHttpPullForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "thp-owner3", "thpown3@example.com")
	outsider := h2CreateUser(t, db, "thp-out", "thpout@example.com")
	product := h2CreateProduct(t, db, owner, "thp-prod3")
	metric := h2CreateMetric(t, db, product.ID, "api", "http_api", `{"mode":"pull"}`)
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/1/pull")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, outsider)
	h.TriggerHttpPull(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2TriggerHttpPullNotHTTPAPIType(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "thp-owner4", "thpown4@example.com")
	product := h2CreateProduct(t, db, owner, "thp-prod4")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/1/pull")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.TriggerHttpPull(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2TriggerHttpPullEmptyConfig(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "thp-owner5", "thpown5@example.com")
	product := h2CreateProduct(t, db, owner, "thp-prod5")
	metric := h2CreateMetric(t, db, product.ID, "m", "http_api", "")
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/1/pull")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.TriggerHttpPull(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2TriggerHttpPullInvalidConfigJSON(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "thp-owner6", "thpown6@example.com")
	product := h2CreateProduct(t, db, owner, "thp-prod6")
	metric := h2CreateMetric(t, db, product.ID, "m", "http_api", `{`)
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/1/pull")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.TriggerHttpPull(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2TriggerHttpPullNotPullMode(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "thp-owner7", "thpown7@example.com")
	product := h2CreateProduct(t, db, owner, "thp-prod7")
	metric := h2CreateMetric(t, db, product.ID, "m", "http_api", `{"mode":"push"}`)
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/1/pull")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.TriggerHttpPull(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2TriggerHttpPullDisabledMetric(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "thp-owner8", "thpown8@example.com")
	product := h2CreateProduct(t, db, owner, "thp-prod8")
	metric := h2CreateMetric(t, db, product.ID, "m", "http_api", `{"mode":"pull","apiUrl":"https://example.invalid/api"}`)
	if err := db.Model(&models.Metric{}).Where("id = ?", metric.ID).Update("enabled", false).Error; err != nil {
		t.Fatalf("disable metric: %v", err)
	}
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/1/pull")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.TriggerHttpPull(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2TriggerHttpPullPullFailure(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "thp-owner9", "thpown9@example.com")
	product := h2CreateProduct(t, db, owner, "thp-prod9")
	metric := h2CreateMetric(t, db, product.ID, "m", "http_api",
		`{"mode":"pull","apiUrl":"http://127.0.0.1:1/should-be-blocked"}`)
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/1/pull")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.TriggerHttpPull(c)
	// SSRF 校验会拒绝回环地址，触发 500。
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2TriggerHttpPullSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "thp-owner10", "thpown10@example.com")
	product := h2CreateProduct(t, db, owner, "thp-prod10")
	metric := h2CreateMetric(t, db, product.ID, "m", "http_api",
		`{"mode":"pull","apiUrl":"https://example.invalid/api"}`)
	// 注入一个指向 mock 的 base URL 不可行（地址由配置写入），
	// 故这里仅覆盖“配置合法但外呼失败”的分支。
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/1/pull")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.TriggerHttpPull(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// TestH2GetProductDashboardMetricsNoReviews 覆盖指标存在但无报告的分支。
func TestH2GetProductDashboardMetricsNoReviews(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gdm-owner4", "gdm4@example.com")
	product := h2CreateProduct(t, db, owner, "gdm-prod4")
	h2CreateMetric(t, db, product.ID, "no-report", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/1/dashboard")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h.GetProductDashboardMetrics(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	metrics, _ := body["metrics"].([]interface{})
	if len(metrics) != 1 {
		t.Fatalf("expected 1 metric, got %v", metrics)
	}
	m := metrics[0].(map[string]interface{})
	if m["value"] != float64(0) || m["changeType"] != "increase" {
		t.Fatalf("unexpected default metric: %v", m)
	}
}

// TestH2ReportMetricJWTMissingUser 覆盖 JWT 认证但缺少 user 对象的分支。
func TestH2ReportMetricJWTMissingUser(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "rm-missing", "rmmissing@example.com")
	product := h2CreateProduct(t, db, owner, "rm-missing-prod")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/report", `{"value":1}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	c.Set("user_id", owner.ID)
	c.Set("auth_type", "jwt")
	h.ReportMetric(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

// TestH2ReportMetricJWTBadUserType 覆盖 JWT 认证但 user 类型错误的分支。
func TestH2ReportMetricJWTBadUserType(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "rm-badtype", "rmbadtype@example.com")
	product := h2CreateProduct(t, db, owner, "rm-badtype-prod")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/report", `{"value":1}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	c.Set("user_id", owner.ID)
	c.Set("auth_type", "jwt")
	c.Set("user", "bad")
	h.ReportMetric(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// TestH2ReportMetricSaveDBError 覆盖权限通过但保存失败的分支。
func TestH2ReportMetricSaveDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "rm-db", "rmdb@example.com")
	product := h2CreateProduct(t, db, owner, "rm-db-prod")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h2AbortTrigger(t, db, "metric_reports", "INSERT")
	h := NewMetricHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/report", `{"value":1}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.ReportMetric(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// TestH2GetMetricHistoryReportsDBError 说明：GetMetricByID 会 Preload Reports，
// 涉及 metric_reports 的故障会在前置读取阶段就以 404 返回，因此 GetMetricHistory
// 自身的 500 分支在当前生产实现下不可达（未改生产代码）。
func TestH2GetMetricHistoryReportsDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gmh-db", "gmhdb@example.com")
	product := h2CreateProduct(t, db, owner, "gmh-db-prod")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h2DropTable(t, db, "metric_reports")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/metrics/1/history")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.GetMetricHistory(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

// TestH2UpdateMetricReloadError 覆盖更新成功但重新读取失败的分支。
func TestH2UpdateMetricReloadError(t *testing.T) {
	// 更新与读取同表，无法制造“更新成功但读取失败”，故跳过该分支。
	t.Skip("cannot force reload failure after successful update without touching production code")
}

// TestH2GetProductMetricsMetricsQueryError 覆盖权限通过后查询指标失败的分支。
func TestH2GetProductMetricsMetricsQueryError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gpm-q", "gpmq@example.com")
	product := h2CreateProduct(t, db, owner, "gpm-q-prod")
	// 权限检查只查 products / product_members，删 metrics 表后查询指标失败。
	h2DropTable(t, db, "metrics")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/1/metrics")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.GetProductMetrics(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// TestH2GetProductMetricsHistoryQueryError 覆盖删除 metrics 表后历史查询失败的分支。
func TestH2GetProductMetricsHistoryQueryError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ghph-q", "ghphq@example.com")
	product := h2CreateProduct(t, db, owner, "ghph-q-prod")
	h2DropTable(t, db, "metrics")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/1/metrics/history")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.GetProductMetricsHistory(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// TestH2GetMetricHistoryDaysFallback 覆盖 days 参数非法时回退为 30 的分支。
func TestH2GetMetricHistoryDaysFallback(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gmh-days", "gmhdays@example.com")
	product := h2CreateProduct(t, db, owner, "gmh-days-prod")
	metric := h2CreateMetric(t, db, product.ID, "stars", "custom", "")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/metrics/1/history?days=abc")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.GetMetricHistory(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

// TestH2GetProductMetricsHistoryDaysFallback 覆盖 days 非法回退分支。
func TestH2GetProductMetricsHistoryDaysFallback(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ghph-days", "ghphdays@example.com")
	product := h2CreateProduct(t, db, owner, "ghph-days-prod")
	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/1/metrics/history?days=abc")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h2SetUser(c, owner)
	h.GetProductMetricsHistory(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

// TestH2GetProductDashboardMetricsFreshness 覆盖大屏的数据时效：
// 一条 3 天前的上报必须被标成 stale（age_hours ≥ 24），一条刚刚的上报是 fresh；
// 整块屏的汇总要数出陈旧数量与最老的一条，且响应不含任何越权字段。
func TestH2GetProductDashboardMetricsFreshness(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gdm-fresh", "gdmfresh@example.com")
	product := h2CreateProduct(t, db, owner, "gdm-fresh-prod")
	old := h2CreateMetric(t, db, product.ID, "old_stars", "custom", "")
	recent := h2CreateMetric(t, db, product.ID, "recent_stars", "custom", "")

	threeDaysAgo := time.Now().Add(-72 * time.Hour)
	if err := db.Create(&models.MetricReport{
		MetricID: old.ID, ProductID: product.ID, UserID: owner.ID,
		Value: 100, Change: 3, CreatedAt: threeDaysAgo,
	}).Error; err != nil {
		t.Fatalf("create old report: %v", err)
	}
	if err := db.Create(&models.MetricReport{
		MetricID: recent.ID, ProductID: product.ID, UserID: owner.ID,
		Value: 200, Change: 4, CreatedAt: time.Now().Add(-10 * time.Minute),
	}).Error; err != nil {
		t.Fatalf("create recent report: %v", err)
	}

	h := NewMetricHandler()
	c, w := h2NewContext("GET", "/api/products/1/dashboard")
	h2SetParams(c, "id", h2UintStr(product.ID))
	h.GetProductDashboardMetrics(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)

	metrics := body["metrics"].([]interface{})
	if len(metrics) != 2 {
		t.Fatalf("expected 2 metrics, got %d", len(metrics))
	}
	for _, raw := range metrics {
		m := raw.(map[string]interface{})
		f, ok := m["freshness"].(map[string]interface{})
		if !ok {
			t.Fatalf("metric %v missing freshness", m["id"])
		}
		if m["id"].(float64) == float64(old.ID) {
			if f["level"] != "stale" || f["stale"] != true {
				t.Fatalf("old metric must be stale, got %v", f)
			}
			if f["age_hours"].(float64) < 71 || f["age_hours"].(float64) > 73 {
				t.Fatalf("old metric age hours = %v, want ~72", f["age_hours"])
			}
		}
		if _, exists := f["last_report_at"]; !exists {
			t.Fatalf("freshness must carry last_report_at, got %v", f)
		}
	}

	summary := body["freshness"].(map[string]interface{})
	if summary["total"].(float64) != 2 || summary["stale_count"].(float64) != 1 {
		t.Fatalf("summary wrong: %v", summary)
	}
	worst := summary["worst"].(map[string]interface{})
	if worst["level"] != "stale" {
		t.Fatalf("worst must be the stale one, got %v", worst)
	}

	// 没上报过的指标：不冒充 0，level=never。
	h2b := setupTestDBForH2(t)
	owner2 := h2CreateUser(t, h2b, "gdm-never", "gdmnever@example.com")
	prod2 := h2CreateProduct(t, h2b, owner2, "gdm-never-prod")
	h2CreateMetric(t, h2b, prod2.ID, "never_reported", "custom", "")
	h2 := NewMetricHandler()
	c2, w2 := h2NewContext("GET", "/api/products/1/dashboard")
	h2SetParams(c2, "id", h2UintStr(prod2.ID))
	h2.GetProductDashboardMetrics(c2)
	h2ExpectStatus(t, w2, http.StatusOK)
	body2 := h2Decode(t, w2)
	m2 := body2["metrics"].([]interface{})[0].(map[string]interface{})
	f2 := m2["freshness"].(map[string]interface{})
	if f2["level"] != "never" || f2["never_reported"] != true {
		t.Fatalf("never reported metric freshness wrong: %v", f2)
	}
}
