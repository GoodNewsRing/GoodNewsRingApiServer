package services

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 失败记录可手动重发：修好渠道后还能把「丢掉的那一条」补发出去。
func TestRetryRecordNowSuccess(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	var got bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = true
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	user := models.User{Username: "u", Email: "u@t.local", ApiToken: "tok-u"}
	db.Create(&user)
	product := models.Product{Name: "p", OwnerID: user.ID}
	db.Create(&product)
	n := models.ProductNotification{ProductID: product.ID, Name: "ch", Type: models.NotificationTypeWebHook, Enabled: true,
		Config: `{"url":"` + srv.URL + `","method":"POST","body_template":"{\"t\":\"${product_name}\"}"}`}
	db.Create(&n)

	payload, _ := json.Marshal(map[string]string{"title": "T", "content": "C"})
	rec := models.NotificationRecord{NotificationConfigID: n.ID, Status: models.NotificationStatusFailed,
		ErrorMessage: "状态码: 401", RequestPayload: string(payload)}
	db.Create(&rec)

	svc := NewNotificationRecordServiceWithDB(db)
	updated, err := svc.RetryRecordNow(rec.ID)
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if !got {
		t.Fatal("webhook should have been called")
	}
	if updated.Status != models.NotificationStatusSuccess {
		t.Fatalf("want success, got %s (%s)", updated.Status, updated.ErrorMessage)
	}
	if updated.ErrorMessage != "" {
		t.Fatalf("error message should be cleared on success, got %q", updated.ErrorMessage)
	}
}

// 已成功的记录不允许重发（避免重复送达）。
func TestRetryRecordNowRejectsSuccess(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	product := models.Product{Name: "p", OwnerID: 1}
	db.Create(&product)
	n := models.ProductNotification{ProductID: product.ID, Name: "ch", Type: models.NotificationTypeWebHook, Enabled: true}
	db.Create(&n)
	rec := models.NotificationRecord{NotificationConfigID: n.ID, Status: models.NotificationStatusSuccess,
		RequestPayload: `{"title":"T","content":"C"}`}
	db.Create(&rec)

	svc := NewNotificationRecordServiceWithDB(db)
	if _, err := svc.RetryRecordNow(rec.ID); err == nil {
		t.Fatal("successful record should not be retryable")
	} else if ne, ok := err.(*NotificationError); !ok || ne.Code != "ALREADY_SENT" {
		t.Fatalf("want ALREADY_SENT, got %v", err)
	}
}

// 正在发送中的记录不允许重发（并发重复送达）。
func TestRetryRecordNowRejectsInFlight(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	product := models.Product{Name: "p", OwnerID: 1}
	db.Create(&product)
	n := models.ProductNotification{ProductID: product.ID, Name: "ch", Type: models.NotificationTypeWebHook, Enabled: true}
	db.Create(&n)
	for _, st := range []string{models.NotificationStatusPending, models.NotificationStatusProcessing} {
		rec := models.NotificationRecord{NotificationConfigID: n.ID, Status: st,
			RequestPayload: `{"title":"T","content":"C"}`}
		db.Create(&rec)
		svc := NewNotificationRecordServiceWithDB(db)
		if _, err := svc.RetryRecordNow(rec.ID); err == nil {
			t.Fatalf("status %s should not be retryable", st)
		}
	}
}

// 重发时渠道仍不可用：记录回到 failed 并写回错误，不被误标为成功。
func TestRetryRecordNowKeepsFailureWhenChannelBroken(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	product := models.Product{Name: "p", OwnerID: 1}
	db.Create(&product)
	n := models.ProductNotification{ProductID: product.ID, Name: "ch", Type: models.NotificationTypeWebHook, Enabled: true,
		Config: `{"url":"` + srv.URL + `","method":"POST","body_template":"{}"}`}
	db.Create(&n)
	rec := models.NotificationRecord{NotificationConfigID: n.ID, Status: models.NotificationStatusFailed,
		ErrorMessage: "old", RequestPayload: `{"title":"T","content":"C"}`}
	db.Create(&rec)

	svc := NewNotificationRecordServiceWithDB(db)
	updated, err := svc.RetryRecordNow(rec.ID)
	if err != nil {
		t.Fatalf("retry call: %v", err)
	}
	if updated.Status != models.NotificationStatusFailed {
		t.Fatalf("want failed, got %s", updated.Status)
	}
	if updated.ErrorMessage == "" {
		t.Fatal("error message should be recorded on failed resend")
	}
}
