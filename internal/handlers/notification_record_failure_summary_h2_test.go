package handlers

import (
	"strconv"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 记录列表/详情是用户修渠道时唯一会打开的地方；failed 行必须带着「丢了什么」，
// 否则用户只能靠点开单条去看不可读的 payload 猜。
func TestH2RecordAPIsExposeFailureSummary(t *testing.T) {
	db := setupTestDBForH2(t)

	owner := models.User{Username: "rs-owner", Email: "rs@test.local", ApiToken: "tok-rs"}
	db.Create(&owner)
	product := models.Product{Name: "增长看板", OwnerID: owner.ID}
	db.Create(&product)
	metric := models.Metric{ProductID: product.ID, Name: "注册数", Unit: "人"}
	db.Create(&metric)
	notif := models.ProductNotification{ProductID: product.ID, Name: "运营群", Type: models.NotificationTypeWebHook, Enabled: true, Config: `{"url":"http://x"}`}
	db.Create(&notif)

	report := models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: owner.ID, Value: 1260, Change: 56}
	db.Create(&report)

	failed := models.NotificationRecord{
		NotificationConfigID: notif.ID,
		MetricID:             metric.ID,
		MetricReportID:       report.ID,
		Status:               models.NotificationStatusFailed,
		ErrorMessage:         "状态码: 401",
		RequestPayload:       `{"title":"注册数突破 1200","content":"内容"}`,
	}
	db.Create(&failed)
	success := models.NotificationRecord{
		NotificationConfigID: notif.ID,
		MetricID:             metric.ID,
		Status:               models.NotificationStatusSuccess,
	}
	db.Create(&success)

	h := NewNotificationRecordHandler()

	// 列表：failed 有摘要，success 没有；key 是记录 ID 字符串。
	c, w := h2NewContext("GET", "/api/notifications/"+strconv.FormatUint(uint64(notif.ID), 10)+"/records")
	h2SetParams(c, "id", strconv.FormatUint(uint64(notif.ID), 10))
	c.Set("user_id", owner.ID)
	c.Set("user", owner)
	h.GetNotificationRecords(c)
	h2ExpectStatus(t, w, 200)
	body := h2Decode(t, w)

	rawSummaries, ok := body["failure_summaries"].(map[string]interface{})
	if !ok {
		t.Fatalf("failure_summaries missing or wrong type: %#v", body["failure_summaries"])
	}
	key := strconv.FormatUint(uint64(failed.ID), 10)
	sum, ok := rawSummaries[key].(map[string]interface{})
	if !ok {
		t.Fatalf("failed record %s should have a summary, got %#v", key, rawSummaries)
	}
	if sum["product_name"] != "增长看板" || sum["metric_name"] != "注册数" {
		t.Fatalf("summary names = %v/%v", sum["product_name"], sum["metric_name"])
	}
	if _, exists := rawSummaries[strconv.FormatUint(uint64(success.ID), 10)]; exists {
		t.Fatal("success record must not appear in failure_summaries")
	}

	// 详情：failed 记录返回 failure_summary 字段，且值变化可读。
	c2, w2 := h2NewContext("GET", "/api/notification-records/"+key)
	h2SetParams(c2, "id", key)
	c2.Set("user_id", owner.ID)
	c2.Set("user", owner)
	h.GetRecordByID(c2)
	h2ExpectStatus(t, w2, 200)
	body2 := h2Decode(t, w2)
	detail, ok := body2["failure_summary"].(map[string]interface{})
	if !ok {
		t.Fatalf("detail failure_summary missing: %#v", body2)
	}
	if detail["new_value"] != float64(1260) || detail["old_value"] != float64(1204) || detail["change"] != float64(56) {
		t.Fatalf("detail values = %v -> %v (%v)", detail["old_value"], detail["new_value"], detail["change"])
	}
	if detail["has_event"] != true {
		t.Fatalf("has_event = %v, want true", detail["has_event"])
	}

	// success 详情不带摘要字段（避免前端把成功行也渲染成失败样式）。
	c3, w3 := h2NewContext("GET", "/api/notification-records/"+strconv.FormatUint(uint64(success.ID), 10))
	h2SetParams(c3, "id", strconv.FormatUint(uint64(success.ID), 10))
	c3.Set("user_id", owner.ID)
	c3.Set("user", owner)
	h.GetRecordByID(c3)
	h2ExpectStatus(t, w3, 200)
	if _, exists := h2Decode(t, w3)["failure_summary"]; exists {
		t.Fatal("success record detail must not carry failure_summary")
	}
}
