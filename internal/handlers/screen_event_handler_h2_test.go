package handlers

import (
	"net/http"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// ===== ScreenEventHandler =====

// ---------- GetUnreadEvents ----------

func TestH2GetUnreadEventsBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/products/abc/events/unread")
	h2SetParams(c, "product_id", "abc")
	h.GetUnreadEvents(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetUnreadEventsSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	product := h2CreateProduct(t, db, h2CreateUser(t, db, "ue-user", "ue@example.com"), "ue-prod")
	h2CreateScreenEvent(t, db, product.ID, 1, "star", false)
	h2CreateScreenEvent(t, db, product.ID, 1, "fork", true)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/products/1/events/unread")
	h2SetParams(c, "product_id", h2UintStr(product.ID))
	h.GetUnreadEvents(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	events, _ := body["events"].([]interface{})
	if len(events) != 1 {
		t.Fatalf("expected only unread event, got %v", body["events"])
	}
}

func TestH2GetUnreadEventsDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "screen_events")
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/products/1/events/unread")
	h2SetParams(c, "product_id", "1")
	h.GetUnreadEvents(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- GetRecentEvents ----------

func TestH2GetRecentEventsBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/products/abc/events")
	h2SetParams(c, "product_id", "abc")
	h.GetRecentEvents(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetRecentEventsBadLimit(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/products/1/events?limit=abc")
	h2SetParams(c, "product_id", "1")
	h.GetRecentEvents(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetRecentEventsSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	product := h2CreateProduct(t, db, h2CreateUser(t, db, "re-user", "re@example.com"), "re-prod")
	h2CreateScreenEvent(t, db, product.ID, 1, "star", false)
	h2CreateScreenEvent(t, db, product.ID, 1, "fork", true)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/products/1/events?limit=1")
	h2SetParams(c, "product_id", h2UintStr(product.ID))
	h.GetRecentEvents(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	events, _ := body["events"].([]interface{})
	if len(events) != 1 {
		t.Fatalf("expected limit=1, got %v", body["events"])
	}
}

func TestH2GetRecentEventsDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "screen_events")
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/products/1/events")
	h2SetParams(c, "product_id", "1")
	h.GetRecentEvents(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- MarkEventAsRead ----------

func TestH2MarkEventAsReadBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewContext("POST", "/api/events/abc/read")
	h2SetParams(c, "event_id", "abc")
	h.MarkEventAsRead(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2MarkEventAsReadSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	event := h2CreateScreenEvent(t, db, 1, 1, "star", false)
	h := NewScreenEventHandler()
	c, w := h2NewContext("POST", "/api/events/1/read")
	h2SetParams(c, "event_id", h2UintStr(event.ID))
	h.MarkEventAsRead(c)
	h2ExpectStatus(t, w, http.StatusOK)
	var updated models.ScreenEvent
	if err := db.First(&updated, event.ID).Error; err != nil {
		t.Fatalf("reload event: %v", err)
	}
	if !updated.IsRead {
		t.Fatalf("event not marked read")
	}
}

func TestH2MarkEventAsReadDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "screen_events")
	h := NewScreenEventHandler()
	c, w := h2NewContext("POST", "/api/events/1/read")
	h2SetParams(c, "event_id", "1")
	h.MarkEventAsRead(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- MarkAllEventsAsRead ----------

func TestH2MarkAllEventsAsReadBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewContext("POST", "/api/products/abc/events/read-all")
	h2SetParams(c, "product_id", "abc")
	h.MarkAllEventsAsRead(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2MarkAllEventsAsReadSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	product := h2CreateProduct(t, db, h2CreateUser(t, db, "mar-user", "mar@example.com"), "mar-prod")
	h2CreateScreenEvent(t, db, product.ID, 1, "star", false)
	h2CreateScreenEvent(t, db, product.ID, 1, "fork", false)
	h := NewScreenEventHandler()
	c, w := h2NewContext("POST", "/api/products/1/events/read-all")
	h2SetParams(c, "product_id", h2UintStr(product.ID))
	h.MarkAllEventsAsRead(c)
	h2ExpectStatus(t, w, http.StatusOK)
	var unread int64
	if err := db.Model(&models.ScreenEvent{}).Where("product_id = ? AND is_read = ?", product.ID, false).Count(&unread).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if unread != 0 {
		t.Fatalf("expected no unread, got %d", unread)
	}
}

func TestH2MarkAllEventsAsReadDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "screen_events")
	h := NewScreenEventHandler()
	c, w := h2NewContext("POST", "/api/products/1/events/read-all")
	h2SetParams(c, "product_id", "1")
	h.MarkAllEventsAsRead(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- DeleteEvent ----------

func TestH2DeleteEventBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewContext("DELETE", "/api/events/abc")
	h2SetParams(c, "event_id", "abc")
	h.DeleteEvent(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2DeleteEventSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	event := h2CreateScreenEvent(t, db, 1, 1, "star", false)
	h := NewScreenEventHandler()
	c, w := h2NewContext("DELETE", "/api/events/1")
	h2SetParams(c, "event_id", h2UintStr(event.ID))
	h.DeleteEvent(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

func TestH2DeleteEventDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "screen_events")
	h := NewScreenEventHandler()
	c, w := h2NewContext("DELETE", "/api/events/1")
	h2SetParams(c, "event_id", "1")
	h.DeleteEvent(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- GetEventsByDateRange ----------

func TestH2GetEventsByDateRangeBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/products/abc/events/range")
	h2SetParams(c, "product_id", "abc")
	h.GetEventsByDateRange(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetEventsByDateRangeMissingParams(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/products/1/events/range")
	h2SetParams(c, "product_id", "1")
	h.GetEventsByDateRange(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetEventsByDateRangeBadStart(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/products/1/events/range?start_date=bad&end_date=2020-01-01")
	h2SetParams(c, "product_id", "1")
	h.GetEventsByDateRange(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetEventsByDateRangeBadEnd(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/products/1/events/range?start_date=2020-01-01&end_date=bad")
	h2SetParams(c, "product_id", "1")
	h.GetEventsByDateRange(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetEventsByDateRangeSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	product := h2CreateProduct(t, db, h2CreateUser(t, db, "dr-user", "dr@example.com"), "dr-prod")
	h2CreateScreenEvent(t, db, product.ID, 1, "star", false)
	h := NewScreenEventHandler()
	today := time.Now().Format("2006-01-02")
	c, w := h2NewContext("GET", "/api/products/1/events/range?start_date="+today+"&end_date="+today)
	h2SetParams(c, "product_id", h2UintStr(product.ID))
	h.GetEventsByDateRange(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	events, _ := body["events"].([]interface{})
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %v", body["events"])
	}
}

func TestH2GetEventsByDateRangeDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "screen_events")
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/products/1/events/range?start_date=2020-01-01&end_date=2020-01-02")
	h2SetParams(c, "product_id", "1")
	h.GetEventsByDateRange(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- GetEventStats ----------

func TestH2GetEventStatsBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/products/abc/events/stats")
	h2SetParams(c, "product_id", "abc")
	h.GetEventStats(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetEventStatsBadDays(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/products/1/events/stats?days=abc")
	h2SetParams(c, "product_id", "1")
	h.GetEventStats(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetEventStatsSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	product := h2CreateProduct(t, db, h2CreateUser(t, db, "es-user", "es@example.com"), "es-prod")
	h2CreateScreenEvent(t, db, product.ID, 1, "star", false)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/products/1/events/stats?days=30")
	h2SetParams(c, "product_id", h2UintStr(product.ID))
	h.GetEventStats(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	stats, _ := body["stats"].(map[string]interface{})
	if stats["total_events"] != float64(1) {
		t.Fatalf("unexpected stats: %v", stats)
	}
}

func TestH2GetEventStatsDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "screen_events")
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/products/1/events/stats")
	h2SetParams(c, "product_id", "1")
	h.GetEventStats(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- GetEventByID ----------

func TestH2GetEventByIDBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/events/abc")
	h2SetParams(c, "event_id", "abc")
	h.GetEventByID(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetEventByIDNotFound(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/events/999")
	h2SetParams(c, "event_id", "999")
	h.GetEventByID(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2GetEventByIDSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	event := h2CreateScreenEvent(t, db, 1, 1, "star", false)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/events/1")
	h2SetParams(c, "event_id", h2UintStr(event.ID))
	h.GetEventByID(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

// ---------- GetEventsByMetric ----------

func TestH2GetEventsByMetricBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/metrics/abc/events")
	h2SetParams(c, "metric_id", "abc")
	h.GetEventsByMetric(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetEventsByMetricBadLimit(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/metrics/1/events?limit=abc")
	h2SetParams(c, "metric_id", "1")
	h.GetEventsByMetric(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetEventsByMetricSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	h2CreateScreenEvent(t, db, 1, 42, "star", false)
	h2CreateScreenEvent(t, db, 1, 43, "fork", false)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/metrics/42/events?limit=5")
	h2SetParams(c, "metric_id", "42")
	h.GetEventsByMetric(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	events, _ := body["events"].([]interface{})
	if len(events) != 1 {
		t.Fatalf("expected 1 metric event, got %v", body["events"])
	}
}

func TestH2GetEventsByMetricDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "screen_events")
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/metrics/1/events")
	h2SetParams(c, "metric_id", "1")
	h.GetEventsByMetric(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- GetEventsByType ----------

func TestH2GetEventsByTypeBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/products/abc/events/type/star")
	h2SetParams(c, "product_id", "abc", "event_type", "star")
	h.GetEventsByType(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetEventsByTypeMissingType(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/products/1/events/type/")
	h2SetParams(c, "product_id", "1")
	h.GetEventsByType(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetEventsByTypeBadLimit(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/products/1/events/type/star?limit=abc")
	h2SetParams(c, "product_id", "1", "event_type", "star")
	h.GetEventsByType(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetEventsByTypeSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	product := h2CreateProduct(t, db, h2CreateUser(t, db, "et-user", "et@example.com"), "et-prod")
	h2CreateScreenEvent(t, db, product.ID, 1, "star", false)
	h2CreateScreenEvent(t, db, product.ID, 1, "fork", false)
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/products/1/events/type/star")
	h2SetParams(c, "product_id", h2UintStr(product.ID), "event_type", "star")
	h.GetEventsByType(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	events, _ := body["events"].([]interface{})
	if len(events) != 1 {
		t.Fatalf("expected 1 star event, got %v", body["events"])
	}
}

func TestH2GetEventsByTypeDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "screen_events")
	h := NewScreenEventHandler()
	c, w := h2NewContext("GET", "/api/products/1/events/type/star")
	h2SetParams(c, "product_id", "1", "event_type", "star")
	h.GetEventsByType(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- CreateTestEvent ----------

func TestH2CreateTestEventBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewJSONContext("POST", "/api/products/abc/events/test",
		`{"metric_id":1,"event_type":"star","new_value":10}`)
	h2SetParams(c, "product_id", "abc")
	h.CreateTestEvent(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2CreateTestEventBadJSON(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/events/test", `{`)
	h2SetParams(c, "product_id", "1")
	h.CreateTestEvent(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2CreateTestEventMissingFields(t *testing.T) {
	setupTestDBForH2(t)
	h := NewScreenEventHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/events/test",
		`{"metric_id":1,"event_type":"star"}`)
	h2SetParams(c, "product_id", "1")
	h.CreateTestEvent(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2CreateTestEventSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	product := h2CreateProduct(t, db, h2CreateUser(t, db, "ct-user", "ct@example.com"), "ct-prod")
	h := NewScreenEventHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/events/test",
		`{"metric_id":7,"event_type":"star","old_value":5,"new_value":10,"audio_file":"/audios/bell.mp3"}`)
	h2SetParams(c, "product_id", h2UintStr(product.ID))
	h.CreateTestEvent(c)
	h2ExpectStatus(t, w, http.StatusOK)
	var count int64
	if err := db.Model(&models.ScreenEvent{}).Where("product_id = ?", product.ID).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 event, got %d", count)
	}
}

func TestH2CreateTestEventDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "screen_events")
	h := NewScreenEventHandler()
	c, w := h2NewJSONContext("POST", "/api/products/1/events/test",
		`{"metric_id":7,"event_type":"star","new_value":10}`)
	h2SetParams(c, "product_id", "1")
	h.CreateTestEvent(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}
