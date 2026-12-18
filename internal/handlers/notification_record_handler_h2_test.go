package handlers

import (
	"net/http"
	"testing"
)

// ===== NotificationRecordHandler =====

// ---------- GetNotificationRecords ----------

func TestH2GetNotificationRecordsBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewNotificationRecordHandler()
	c, w := h2NewContext("GET", "/api/notifications/abc/records")
	h2SetParams(c, "id", "abc")
	h.GetNotificationRecords(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetNotificationRecordsSuccessEmpty(t *testing.T) {
	setupTestDBForH2(t)
	h := NewNotificationRecordHandler()
	c, w := h2NewContext("GET", "/api/notifications/1/records?page=0&page_size=0")
	h2SetParams(c, "id", "1")
	h.GetNotificationRecords(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["page"] != float64(1) || body["page_size"] != float64(20) {
		t.Fatalf("expected clamped pagination, got %v", body)
	}
}

func TestH2GetNotificationRecordsSuccessWithFilters(t *testing.T) {
	db := setupTestDBForH2(t)
	h2CreateNotificationRecord(t, db, 1, 1, "success")
	h2CreateNotificationRecord(t, db, 1, 1, "failed")
	h := NewNotificationRecordHandler()
	c, w := h2NewContext("GET",
		"/api/notifications/1/records?status=success&start_time=2020-01-01T00:00:00Z&end_time=2030-01-01T00:00:00Z&page=1&page_size=2")
	h2SetParams(c, "id", "1")
	h.GetNotificationRecords(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	records, _ := body["records"].([]interface{})
	if len(records) != 1 {
		t.Fatalf("expected filtered 1 record, got %v", body["records"])
	}
	if body["total"] != float64(1) {
		t.Fatalf("unexpected total: %v", body["total"])
	}
}

func TestH2GetNotificationRecordsPageSizeClamp(t *testing.T) {
	setupTestDBForH2(t)
	h := NewNotificationRecordHandler()
	c, w := h2NewContext("GET", "/api/notifications/1/records?page_size=1000")
	h2SetParams(c, "id", "1")
	h.GetNotificationRecords(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["page_size"] != float64(20) {
		t.Fatalf("page_size not clamped: %v", body)
	}
}

func TestH2GetNotificationRecordsBadTimeIgnored(t *testing.T) {
	setupTestDBForH2(t)
	h := NewNotificationRecordHandler()
	c, w := h2NewContext("GET",
		"/api/notifications/1/records?start_time=not-time&end_time=also-bad")
	h2SetParams(c, "id", "1")
	h.GetNotificationRecords(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

func TestH2GetNotificationRecordsDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "notification_records")
	h := NewNotificationRecordHandler()
	c, w := h2NewContext("GET", "/api/notifications/1/records")
	h2SetParams(c, "id", "1")
	h.GetNotificationRecords(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- GetNotificationStats ----------

func TestH2GetNotificationStatsBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewNotificationRecordHandler()
	c, w := h2NewContext("GET", "/api/notifications/abc/stats")
	h2SetParams(c, "id", "abc")
	h.GetNotificationStats(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetNotificationStatsSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	h2CreateNotificationRecord(t, db, 1, 1, "success")
	h2CreateNotificationRecord(t, db, 1, 1, "failed")
	h := NewNotificationRecordHandler()
	c, w := h2NewContext("GET", "/api/notifications/1/stats")
	h2SetParams(c, "id", "1")
	h.GetNotificationStats(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	stats, _ := body["stats"].(map[string]interface{})
	if stats["total_sent"] != float64(2) || stats["success_count"] != float64(1) {
		t.Fatalf("unexpected stats: %v", stats)
	}
}

func TestH2GetNotificationStatsDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "notification_records")
	h := NewNotificationRecordHandler()
	c, w := h2NewContext("GET", "/api/notifications/1/stats")
	h2SetParams(c, "id", "1")
	h.GetNotificationStats(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- GetRecordByID ----------

func TestH2GetRecordByIDBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewNotificationRecordHandler()
	c, w := h2NewContext("GET", "/api/notification-records/abc")
	h2SetParams(c, "id", "abc")
	h.GetRecordByID(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetRecordByIDNotFound(t *testing.T) {
	setupTestDBForH2(t)
	h := NewNotificationRecordHandler()
	c, w := h2NewContext("GET", "/api/notification-records/999")
	h2SetParams(c, "id", "999")
	h.GetRecordByID(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2GetRecordByIDSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	rec := h2CreateNotificationRecord(t, db, 1, 1, "success")
	h := NewNotificationRecordHandler()
	c, w := h2NewContext("GET", "/api/notification-records/1")
	h2SetParams(c, "id", h2UintStr(rec.ID))
	h.GetRecordByID(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["record"] == nil {
		t.Fatalf("missing record: %v", body)
	}
}
