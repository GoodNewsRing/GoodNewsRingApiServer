package handlers

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// ===== MetricAlertHandler =====

// ---------- CreateAlert ----------

func TestH2CreateAlertUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/alerts", `{"name":"a","alert_type":"speech"}`)
	h2SetParams(c, "metric_id", "1")
	h.CreateAlert(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2CreateAlertBadMetricID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ca-user", "ca@example.com")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/abc/alerts", `{"name":"a"}`)
	h2SetParams(c, "metric_id", "abc")
	h2SetUser(c, user)
	h.CreateAlert(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2CreateAlertMetricNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ca-user2", "ca2@example.com")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/999/alerts", `{"name":"a"}`)
	h2SetParams(c, "metric_id", "999")
	h2SetUser(c, user)
	h.CreateAlert(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2CreateAlertMissingUser(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ca-owner", "caown@example.com")
	product := h2CreateProduct(t, db, owner, "ca-prod")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/alerts", `{"name":"a"}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	c.Set("user_id", owner.ID)
	h.CreateAlert(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2CreateAlertBadUserType(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ca-owner2", "caown2@example.com")
	product := h2CreateProduct(t, db, owner, "ca-prod2")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/alerts", `{"name":"a"}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	c.Set("user_id", owner.ID)
	c.Set("user", 3)
	h.CreateAlert(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2CreateAlertForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ca-owner3", "caown3@example.com")
	outsider := h2CreateUser(t, db, "ca-out", "caout@example.com")
	product := h2CreateProduct(t, db, owner, "ca-prod3")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/alerts", `{"name":"a"}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, outsider)
	h.CreateAlert(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2CreateAlertBadJSON(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ca-owner4", "caown4@example.com")
	product := h2CreateProduct(t, db, owner, "ca-prod4")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/alerts", `{`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.CreateAlert(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2CreateAlertInvalidType(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ca-owner5", "caown5@example.com")
	product := h2CreateProduct(t, db, owner, "ca-prod5")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/alerts",
		`{"name":"a","alert_type":"bad","trigger_condition":"{\"type\":\"any\"}"}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.CreateAlert(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2CreateAlertSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ca-owner6", "caown6@example.com")
	product := h2CreateProduct(t, db, owner, "ca-prod6")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/alerts",
		`{"name":"alert","alert_type":"speech","speech_text":"hi","trigger_condition":"{\"type\":\"any\"}"}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.CreateAlert(c)
	h2ExpectStatus(t, w, http.StatusCreated)
	body := h2Decode(t, w)
	alert, _ := body["alert"].(map[string]interface{})
	if alert["metric_id"] != float64(metric.ID) {
		t.Fatalf("unexpected alert: %v", alert)
	}
}

func TestH2CreateAlertDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ca-owner7", "caown7@example.com")
	product := h2CreateProduct(t, db, owner, "ca-prod7")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	h2AbortTrigger(t, db, "metric_alerts", "INSERT")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("POST", "/api/metrics/1/alerts",
		`{"name":"alert","alert_type":"speech","trigger_condition":"{\"type\":\"any\"}"}`)
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.CreateAlert(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- GetMetricAlerts ----------

func TestH2GetMetricAlertsUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricAlertHandler()
	c, w := h2NewContext("GET", "/api/metrics/1/alerts")
	h2SetParams(c, "metric_id", "1")
	h.GetMetricAlerts(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2GetMetricAlertsBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "gma-user", "gma@example.com")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("GET", "/api/metrics/abc/alerts")
	h2SetParams(c, "metric_id", "abc")
	h2SetUser(c, user)
	h.GetMetricAlerts(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetMetricAlertsNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "gma-user2", "gma2@example.com")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("GET", "/api/metrics/999/alerts")
	h2SetParams(c, "metric_id", "999")
	h2SetUser(c, user)
	h.GetMetricAlerts(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2GetMetricAlertsMissingUser(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gma-owner", "gmaown@example.com")
	product := h2CreateProduct(t, db, owner, "gma-prod")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("GET", "/api/metrics/1/alerts")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	c.Set("user_id", owner.ID)
	h.GetMetricAlerts(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2GetMetricAlertsForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gma-owner2", "gmaown2@example.com")
	outsider := h2CreateUser(t, db, "gma-out", "gmaout@example.com")
	product := h2CreateProduct(t, db, owner, "gma-prod2")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("GET", "/api/metrics/1/alerts")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, outsider)
	h.GetMetricAlerts(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2GetMetricAlertsSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gma-owner3", "gmaown3@example.com")
	product := h2CreateProduct(t, db, owner, "gma-prod3")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	h2CreateAlert(t, db, metric.ID, "speech-alert", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("GET", "/api/metrics/1/alerts")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.GetMetricAlerts(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	alerts, _ := body["alerts"].([]interface{})
	if len(alerts) != 1 {
		t.Fatalf("unexpected alerts: %v", body["alerts"])
	}
}

// ---------- GetAlert ----------

func TestH2GetAlertUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricAlertHandler()
	c, w := h2NewContext("GET", "/api/alerts/1")
	h2SetParams(c, "alert_id", "1")
	h.GetAlert(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2GetAlertBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ga-user", "ga@example.com")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("GET", "/api/alerts/abc")
	h2SetParams(c, "alert_id", "abc")
	h2SetUser(c, user)
	h.GetAlert(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetAlertNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ga-user2", "ga2@example.com")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("GET", "/api/alerts/999")
	h2SetParams(c, "alert_id", "999")
	h2SetUser(c, user)
	h.GetAlert(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2GetAlertMissingUser(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ga-owner", "gaown@example.com")
	product := h2CreateProduct(t, db, owner, "ga-prod")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("GET", "/api/alerts/1")
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	c.Set("user_id", owner.ID)
	h.GetAlert(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2GetAlertBadUserType(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ga-owner2", "gaown2@example.com")
	product := h2CreateProduct(t, db, owner, "ga-prod2")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("GET", "/api/alerts/1")
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	c.Set("user_id", owner.ID)
	c.Set("user", "bad")
	h.GetAlert(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2GetAlertForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ga-owner3", "gaown3@example.com")
	outsider := h2CreateUser(t, db, "ga-out", "gaout@example.com")
	product := h2CreateProduct(t, db, owner, "ga-prod3")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("GET", "/api/alerts/1")
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	h2SetUser(c, outsider)
	h.GetAlert(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2GetAlertSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ga-owner4", "gaown4@example.com")
	product := h2CreateProduct(t, db, owner, "ga-prod4")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("GET", "/api/alerts/1")
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	h2SetUser(c, owner)
	h.GetAlert(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["alert"] == nil {
		t.Fatalf("missing alert: %v", body)
	}
}

// ---------- UpdateAlert ----------

func TestH2UpdateAlertUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("PUT", "/api/alerts/1", `{"name":"x"}`)
	h2SetParams(c, "alert_id", "1")
	h.UpdateAlert(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2UpdateAlertBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ua-user", "ua@example.com")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("PUT", "/api/alerts/abc", `{"name":"x"}`)
	h2SetParams(c, "alert_id", "abc")
	h2SetUser(c, user)
	h.UpdateAlert(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UpdateAlertNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ua-user2", "ua2@example.com")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("PUT", "/api/alerts/999", `{"name":"x"}`)
	h2SetParams(c, "alert_id", "999")
	h2SetUser(c, user)
	h.UpdateAlert(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2UpdateAlertMissingUser(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ua-owner", "uaown@example.com")
	product := h2CreateProduct(t, db, owner, "ua-prod")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("PUT", "/api/alerts/1", `{"name":"x"}`)
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	c.Set("user_id", owner.ID)
	h.UpdateAlert(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2UpdateAlertForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ua-owner2", "uaown2@example.com")
	outsider := h2CreateUser(t, db, "ua-out", "uaout@example.com")
	product := h2CreateProduct(t, db, owner, "ua-prod2")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("PUT", "/api/alerts/1", `{"name":"x"}`)
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	h2SetUser(c, outsider)
	h.UpdateAlert(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2UpdateAlertBadJSON(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ua-owner3", "uaown3@example.com")
	product := h2CreateProduct(t, db, owner, "ua-prod3")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("PUT", "/api/alerts/1", `{`)
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	h2SetUser(c, owner)
	h.UpdateAlert(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UpdateAlertDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ua-owner4", "uaown4@example.com")
	product := h2CreateProduct(t, db, owner, "ua-prod4")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h2AbortTrigger(t, db, "metric_alerts", "UPDATE")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("PUT", "/api/alerts/1",
		`{"name":"b","alert_type":"speech","trigger_condition":"{\"type\":\"any\"}"}`)
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	h2SetUser(c, owner)
	h.UpdateAlert(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2UpdateAlertSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ua-owner5", "uaown5@example.com")
	product := h2CreateProduct(t, db, owner, "ua-prod5")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("PUT", "/api/alerts/1",
		`{"name":"renamed","alert_type":"speech","trigger_condition":"{\"type\":\"any\"}"}`)
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	h2SetUser(c, owner)
	h.UpdateAlert(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	a, _ := body["alert"].(map[string]interface{})
	if a["name"] != "renamed" {
		t.Fatalf("unexpected alert: %v", a)
	}
}

// ---------- DeleteAlert ----------

func TestH2DeleteAlertUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricAlertHandler()
	c, w := h2NewContext("DELETE", "/api/alerts/1")
	h2SetParams(c, "alert_id", "1")
	h.DeleteAlert(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2DeleteAlertBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "da-user", "da@example.com")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("DELETE", "/api/alerts/abc")
	h2SetParams(c, "alert_id", "abc")
	h2SetUser(c, user)
	h.DeleteAlert(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2DeleteAlertNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "da-user2", "da2@example.com")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("DELETE", "/api/alerts/999")
	h2SetParams(c, "alert_id", "999")
	h2SetUser(c, user)
	h.DeleteAlert(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2DeleteAlertMissingUser(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "da-owner", "daown@example.com")
	product := h2CreateProduct(t, db, owner, "da-prod")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("DELETE", "/api/alerts/1")
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	c.Set("user_id", owner.ID)
	h.DeleteAlert(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2DeleteAlertForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "da-owner2", "daown2@example.com")
	outsider := h2CreateUser(t, db, "da-out", "daout@example.com")
	product := h2CreateProduct(t, db, owner, "da-prod2")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("DELETE", "/api/alerts/1")
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	h2SetUser(c, outsider)
	h.DeleteAlert(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2DeleteAlertSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "da-owner3", "daown3@example.com")
	product := h2CreateProduct(t, db, owner, "da-prod3")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("DELETE", "/api/alerts/1")
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	h2SetUser(c, owner)
	h.DeleteAlert(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

func TestH2DeleteAlertDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "da-owner4", "daown4@example.com")
	product := h2CreateProduct(t, db, owner, "da-prod4")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	// GORM 软删除 -> UPDATE。
	h2AbortTrigger(t, db, "metric_alerts", "UPDATE")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("DELETE", "/api/alerts/1")
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	h2SetUser(c, owner)
	h.DeleteAlert(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- ToggleAlertStatus ----------

func TestH2ToggleAlertStatusUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("POST", "/api/alerts/1/toggle", `{"enabled":true}`)
	h2SetParams(c, "alert_id", "1")
	h.ToggleAlertStatus(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2ToggleAlertStatusBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "tas-user", "tas@example.com")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("POST", "/api/alerts/abc/toggle", `{"enabled":true}`)
	h2SetParams(c, "alert_id", "abc")
	h2SetUser(c, user)
	h.ToggleAlertStatus(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2ToggleAlertStatusNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "tas-user2", "tas2@example.com")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("POST", "/api/alerts/999/toggle", `{"enabled":true}`)
	h2SetParams(c, "alert_id", "999")
	h2SetUser(c, user)
	h.ToggleAlertStatus(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2ToggleAlertStatusMissingUser(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "tas-owner", "tasown@example.com")
	product := h2CreateProduct(t, db, owner, "tas-prod")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("POST", "/api/alerts/1/toggle", `{"enabled":true}`)
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	c.Set("user_id", owner.ID)
	h.ToggleAlertStatus(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2ToggleAlertStatusForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "tas-owner2", "tasown2@example.com")
	outsider := h2CreateUser(t, db, "tas-out", "tasout@example.com")
	product := h2CreateProduct(t, db, owner, "tas-prod2")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("POST", "/api/alerts/1/toggle", `{"enabled":true}`)
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	h2SetUser(c, outsider)
	h.ToggleAlertStatus(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2ToggleAlertStatusBadJSON(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "tas-owner3", "tasown3@example.com")
	product := h2CreateProduct(t, db, owner, "tas-prod3")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("POST", "/api/alerts/1/toggle", `{`)
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	h2SetUser(c, owner)
	h.ToggleAlertStatus(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2ToggleAlertStatusSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "tas-owner4", "tasown4@example.com")
	product := h2CreateProduct(t, db, owner, "tas-prod4")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("POST", "/api/alerts/1/toggle", `{"enabled":false}`)
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	h2SetUser(c, owner)
	h.ToggleAlertStatus(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

// ---------- 内置资源 ----------

func TestH2GetBuiltinAudios(t *testing.T) {
	h := NewMetricAlertHandler()
	c, w := h2NewContext("GET", "/api/alerts/builtin-audios")
	h.GetBuiltinAudios(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	audios, _ := body["audios"].([]interface{})
	if len(audios) == 0 {
		t.Fatalf("expected non-empty audios")
	}
}

func TestH2GetBuiltinVoiceTypes(t *testing.T) {
	h := NewMetricAlertHandler()
	c, w := h2NewContext("GET", "/api/alerts/voice-types")
	h.GetBuiltinVoiceTypes(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	voices, _ := body["voice_types"].([]interface{})
	if len(voices) == 0 {
		t.Fatalf("expected non-empty voice types")
	}
}

func TestH2GetDefaultSpeechTemplates(t *testing.T) {
	h := NewMetricAlertHandler()
	c, w := h2NewContext("GET", "/api/alerts/speech-templates")
	h.GetDefaultSpeechTemplates(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	templates, _ := body["templates"].([]interface{})
	if len(templates) == 0 {
		t.Fatalf("expected non-empty templates")
	}
}

// ---------- TestAlert ----------

func TestH2TestAlertUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricAlertHandler()
	c, w := h2NewContext("POST", "/api/alerts/1/test")
	h2SetParams(c, "alert_id", "1")
	h.TestAlert(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2TestAlertBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ta-user", "ta@example.com")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("POST", "/api/alerts/abc/test")
	h2SetParams(c, "alert_id", "abc")
	h2SetUser(c, user)
	h.TestAlert(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2TestAlertNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ta-user2", "ta2@example.com")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("POST", "/api/alerts/999/test")
	h2SetParams(c, "alert_id", "999")
	h2SetUser(c, user)
	h.TestAlert(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2TestAlertMissingUser(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ta-owner", "taown@example.com")
	product := h2CreateProduct(t, db, owner, "ta-prod")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("POST", "/api/alerts/1/test")
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	c.Set("user_id", owner.ID)
	h.TestAlert(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2TestAlertForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ta-owner2", "taown2@example.com")
	outsider := h2CreateUser(t, db, "ta-out", "taout@example.com")
	product := h2CreateProduct(t, db, owner, "ta-prod2")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("POST", "/api/alerts/1/test")
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	h2SetUser(c, outsider)
	h.TestAlert(c)
	h2ExpectStatus(t, w, http.StatusForbidden)
}

func TestH2TestAlertSpeechSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ta-owner3", "taown3@example.com")
	product := h2CreateProduct(t, db, owner, "ta-prod3")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("POST", "/api/alerts/1/test")
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	h2SetUser(c, owner)
	h.TestAlert(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["type"] != "speech" {
		t.Fatalf("unexpected response: %v", body)
	}
	if body["text"] == "" {
		t.Fatalf("expected rendered speech text, got %v", body)
	}
}

func TestH2TestAlertAudioSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ta-owner4", "taown4@example.com")
	product := h2CreateProduct(t, db, owner, "ta-prod4")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "audio")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("POST", "/api/alerts/1/test")
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	h2SetUser(c, owner)
	h.TestAlert(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["type"] != "audio" || body["audio_file"] != alert.AudioFile {
		t.Fatalf("unexpected response: %v", body)
	}
}

// ---------- UploadAudioFile ----------

func TestH2UploadAudioUnauthenticated(t *testing.T) {
	setupTestDBForH2(t)
	h := NewMetricAlertHandler()
	c, w := h2NewContext("POST", "/api/alerts/upload-audio")
	h.UploadAudioFile(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2UploadAudioNoFile(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ua-file", "uaf@example.com")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("POST", "/api/alerts/upload-audio")
	c.Request.Header.Set("Content-Type", "multipart/form-data; boundary=xxx")
	userID := user.ID
	c.Set("user_id", userID)
	h.UploadAudioFile(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UploadAudioBadExtension(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ua-file2", "uaf2@example.com")
	_ = db
	h2ChdirTemp(t)
	h := NewMetricAlertHandler()

	bodyReader, contentType := h2MultipartFile(t, "audio", "evil.txt", []byte("hello"))
	c, w := h2NewBodyContext("POST", "/api/alerts/upload-audio", bodyReader)
	c.Request.Header.Set("Content-Type", contentType)
	c.Set("user_id", user.ID)
	h.UploadAudioFile(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UploadAudioTooLarge(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ua-file3", "uaf3@example.com")
	_ = db
	h2ChdirTemp(t)
	h := NewMetricAlertHandler()

	// 构造一个超过 10MB 的文件（只影响 multipart 头中记录的大小）。
	large := make([]byte, 10*1024*1024+1)
	bodyReader, contentType := h2MultipartFile(t, "audio", "big.mp3", large)
	c, w := h2NewBodyContext("POST", "/api/alerts/upload-audio", bodyReader)
	c.Request.Header.Set("Content-Type", contentType)
	c.Set("user_id", user.ID)
	h.UploadAudioFile(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UploadAudioMissingProduct(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ua-file4", "uaf4@example.com")
	h2ChdirTemp(t)
	h := NewMetricAlertHandler()

	bodyReader, contentType := h2MultipartFile(t, "audio", "ok.mp3", []byte("audio-bytes"))
	c, w := h2NewBodyContext("POST", "/api/alerts/upload-audio", bodyReader)
	c.Request.Header.Set("Content-Type", contentType)
	c.Set("user_id", user.ID)
	h.UploadAudioFile(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2UploadAudioSaveError(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ua-file4b", "uaf4b@example.com")
	product := h2CreateProduct(t, db, user, "ua-save-err")
	dir := h2ChdirTemp(t)
	t.Setenv("GNR_SOUND_DIR", filepath.Join(dir, "data"))
	// 在 cwd 放一个名为 data 的普通文件，让 os.MkdirAll("data/sounds") 失败。
	if err := os.WriteFile(filepath.Join(dir, "data"), []byte("blocked"), 0o644); err != nil {
		t.Fatalf("block data dir: %v", err)
	}

	h := NewMetricAlertHandler()
	bodyReader, contentType := h2MultipartFile(t, "audio", "ok.mp3", []byte("audio-bytes"))
	c, w := h2NewBodyContext("POST", "/api/alerts/upload-audio?product_id="+h2UintStr(product.ID), bodyReader)
	c.Request.Header.Set("Content-Type", contentType)
	c.Set("user_id", user.ID)
	h.UploadAudioFile(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2UploadAudioSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ua-file5", "uaf5@example.com")
	product := h2CreateProduct(t, db, user, "ua-success")
	dir := h2ChdirTemp(t)
	t.Setenv("GNR_SOUND_DIR", dir)
	h := NewMetricAlertHandler()

	bodyReader, contentType := h2MultipartFile(t, "audio", "ok.mp3", []byte("audio-bytes"))
	c, w := h2NewBodyContext("POST", "/api/alerts/upload-audio?product_id="+h2UintStr(product.ID), bodyReader)
	c.Request.Header.Set("Content-Type", contentType)
	c.Set("user_id", user.ID)
	h.UploadAudioFile(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["message"] != "File uploaded successfully" {
		t.Fatalf("unexpected response: %v", body)
	}
	ref, ok := body["audio_ref"].(map[string]interface{})
	if !ok || ref["kind"] != "custom" || ref["id"] == "" {
		t.Fatalf("expected custom audio_ref, got %v", body["audio_ref"])
	}
	url, _ := body["url"].(string)
	if !strings.HasPrefix(url, "/api/audio-files/") {
		t.Fatalf("unexpected url %q", url)
	}

	// 同一份内容再次上传 -> 命中去重分支
	bodyReader2, contentType2 := h2MultipartFile(t, "audio", "again.mp3", []byte("audio-bytes"))
	c2, w2 := h2NewBodyContext("POST", "/api/alerts/upload-audio?product_id="+h2UintStr(product.ID), bodyReader2)
	c2.Request.Header.Set("Content-Type", contentType2)
	c2.Set("user_id", user.ID)
	h.UploadAudioFile(c2)
	h2ExpectStatus(t, w2, http.StatusOK)
	if h2Decode(t, w2)["message"] != "File already exists" {
		t.Fatalf("expected dedupe hit on identical content")
	}

	// 列表能看到，公开读取 200
	var file models.SoundFile
	if err := db.First(&file).Error; err != nil {
		t.Fatalf("sound file not persisted: %v", err)
	}
	c3, w3 := h2NewContext("GET", "/api/audio-files/"+file.Slug)
	h2SetParams(c3, "slug", file.Slug)
	h.GetAudioFile(c3)
	h2ExpectStatus(t, w3, http.StatusOK)
}

func TestH2GetAudioFileNotFound(t *testing.T) {
	setupTestDBForH2(t)
	h2ChdirTemp(t)
	h := NewMetricAlertHandler()
	c, w := h2NewContext("GET", "/api/audio-files/nope")
	h2SetParams(c, "slug", "nope")
	h.GetAudioFile(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

// ---------- 补充：user 类型错误分支 ----------

func TestH2GetMetricAlertsBadUserType(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gma-bt-owner", "gmabt@example.com")
	product := h2CreateProduct(t, db, owner, "gma-bt-prod")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("GET", "/api/metrics/1/alerts")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	c.Set("user_id", owner.ID)
	c.Set("user", 1)
	h.GetMetricAlerts(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2UpdateAlertBadUserType(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ua-bt-owner", "uabt@example.com")
	product := h2CreateProduct(t, db, owner, "ua-bt-prod")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("PUT", "/api/alerts/1", `{"name":"x"}`)
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	c.Set("user_id", owner.ID)
	c.Set("user", "bad")
	h.UpdateAlert(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2DeleteAlertBadUserType(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "da-bt-owner", "dabt@example.com")
	product := h2CreateProduct(t, db, owner, "da-bt-prod")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("DELETE", "/api/alerts/1")
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	c.Set("user_id", owner.ID)
	c.Set("user", "bad")
	h.DeleteAlert(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2ToggleAlertStatusBadUserType(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "tas-bt-owner", "tasbt@example.com")
	product := h2CreateProduct(t, db, owner, "tas-bt-prod")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("POST", "/api/alerts/1/toggle", `{"enabled":true}`)
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	c.Set("user_id", owner.ID)
	c.Set("user", "bad")
	h.ToggleAlertStatus(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2TestAlertBadUserType(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ta-bt-owner", "tabt@example.com")
	product := h2CreateProduct(t, db, owner, "ta-bt-prod")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("POST", "/api/alerts/1/test")
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	c.Set("user_id", owner.ID)
	c.Set("user", "bad")
	h.TestAlert(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2ToggleAlertStatusDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "tas-db-owner", "tasdb@example.com")
	product := h2CreateProduct(t, db, owner, "tas-db-prod")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	alert := h2CreateAlert(t, db, metric.ID, "a", "speech")
	h2AbortTrigger(t, db, "metric_alerts", "UPDATE")
	h := NewMetricAlertHandler()
	c, w := h2NewJSONContext("POST", "/api/alerts/1/toggle", `{"enabled":true}`)
	h2SetParams(c, "alert_id", h2UintStr(alert.ID))
	h2SetUser(c, owner)
	h.ToggleAlertStatus(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2GetMetricAlertsDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gma-db-owner", "gmadb@example.com")
	product := h2CreateProduct(t, db, owner, "gma-db-prod")
	metric := h2CreateMetric(t, db, product.ID, "m", "custom", "")
	h2DropTable(t, db, "metric_alerts")
	h := NewMetricAlertHandler()
	c, w := h2NewContext("GET", "/api/metrics/1/alerts")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.GetMetricAlerts(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// TestH2UploadAudioSaveUploadedFileError 覆盖“目录创建成功但保存文件失败”的分支。
func TestH2UploadAudioSaveUploadedFileError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: read-only dir does not block writes")
	}
	db := setupTestDBForH2(t)
	user := h2CreateUser(t, db, "ua-file6", "uaf6@example.com")
	product := h2CreateProduct(t, db, user, "ua-ro")
	dir := h2ChdirTemp(t)
	soundRoot := filepath.Join(dir, "sounds")
	uploadDir := filepath.Join(soundRoot, "product", h2UintStr(product.ID))
	if err := os.MkdirAll(uploadDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.Chmod(uploadDir, 0o555); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(uploadDir, 0o755) })
	t.Setenv("GNR_SOUND_DIR", soundRoot)

	h := NewMetricAlertHandler()
	bodyReader, contentType := h2MultipartFile(t, "audio", "ok.mp3", []byte("audio-bytes"))
	c, w := h2NewBodyContext("POST", "/api/alerts/upload-audio?product_id="+h2UintStr(product.ID), bodyReader)
	c.Request.Header.Set("Content-Type", contentType)
	c.Set("user_id", user.ID)
	h.UploadAudioFile(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}
