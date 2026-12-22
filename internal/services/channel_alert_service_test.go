package services

import (
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 渠道永久失败后，产品所有者与成员都要收到一条站内系统消息。
// 此前 MessageTypeSystem 枚举存在但没有任何写入方，渠道坏了没人知道。
func TestChannelFailureNotifiesProductMembers(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := models.User{Username: "owner", Email: "owner@test.local", ApiToken: "tok-owner"}
	member := models.User{Username: "member", Email: "member@test.local", ApiToken: "tok-member"}
	db.Create(&owner)
	db.Create(&member)

	product := models.Product{Name: "p", OwnerID: owner.ID, TenantID: 0}
	db.Create(&product)
	db.Create(&models.ProductMember{ProductID: product.ID, UserID: member.ID})

	n := models.ProductNotification{ProductID: product.ID, Name: "运营群 WebHook", Type: models.NotificationTypeWebHook, Enabled: true, Config: `{"url":"http://x"}`}
	db.Create(&n)

	// 一条重试耗尽的失败记录。
	rec := models.NotificationRecord{
		NotificationConfigID: n.ID,
		Status:               models.NotificationStatusFailed,
		RetryCount:           3,
		ErrorMessage:         "状态码: 401",
	}
	db.Create(&rec)

	svc := NewChannelAlertServiceWithDB(db)
	ok, err := svc.NotifyChannelFailure(rec.ID)
	if err != nil {
		t.Fatalf("notify: %v", err)
	}
	if !ok {
		t.Fatal("expected a system message to be written")
	}

	var msgs []models.Message
	db.Where("type = ? AND related_type = ? AND related_id = ?",
		models.MessageTypeSystem, ChannelAlertCode, product.ID).Find(&msgs)
	if len(msgs) != 2 {
		t.Fatalf("want 2 recipients (owner+member), got %d", len(msgs))
	}
	for _, m := range msgs {
		if m.ReceiverID != owner.ID && m.ReceiverID != member.ID {
			t.Fatalf("unexpected recipient %d", m.ReceiverID)
		}
		if m.Status != models.MessageStatusUnread {
			t.Fatal("channel alerts should be unread")
		}
		if m.Content == "" || m.Title == "" {
			t.Fatal("alert should carry title and content")
		}
	}
}

// 冷却窗口内同一渠道只告警一次，避免每轮重试都刷一条消息。
func TestChannelFailureAlertIsDeduped(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	user := models.User{Username: "u", Email: "u@test.local", ApiToken: "tok-u"}
	db.Create(&user)
	product := models.Product{Name: "p", OwnerID: user.ID}
	db.Create(&product)
	n := models.ProductNotification{ProductID: product.ID, Name: "ch", Type: models.NotificationTypeWebHook, Enabled: true}
	db.Create(&n)

	rec1 := models.NotificationRecord{NotificationConfigID: n.ID, Status: models.NotificationStatusFailed, ErrorMessage: "e1"}
	rec2 := models.NotificationRecord{NotificationConfigID: n.ID, Status: models.NotificationStatusFailed, ErrorMessage: "e2"}
	db.Create(&rec1)
	db.Create(&rec2)

	svc := NewChannelAlertServiceWithDB(db)
	if ok, err := svc.NotifyChannelFailure(rec1.ID); err != nil || !ok {
		t.Fatalf("first alert should be written: ok=%v err=%v", ok, err)
	}
	if ok, err := svc.NotifyChannelFailure(rec2.ID); err != nil {
		t.Fatalf("second notify: %v", err)
	} else if ok {
		t.Fatal("second alert within dedupe window should be suppressed")
	}
}

// 渠道已恢复（存在更晚的成功）时，「迟到的失败」不再告警。
func TestChannelFailureSkippedWhenRecovered(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	user := models.User{Username: "u", Email: "u@test.local", ApiToken: "tok-u"}
	db.Create(&user)
	product := models.Product{Name: "p", OwnerID: user.ID}
	db.Create(&product)
	n := models.ProductNotification{ProductID: product.ID, Name: "ch", Type: models.NotificationTypeWebHook, Enabled: true}
	db.Create(&n)

	failed := models.NotificationRecord{NotificationConfigID: n.ID, Status: models.NotificationStatusFailed, ErrorMessage: "late"}
	db.Create(&failed)
	// 后发生的成功——用户已经修好了。
	okRec := models.NotificationRecord{NotificationConfigID: n.ID, Status: models.NotificationStatusSuccess}
	db.Create(&okRec)
	db.Model(&okRec).Update("updated_at", failed.UpdatedAt.Add(3600*1e9))

	svc := NewChannelAlertServiceWithDB(db)
	written, err := svc.NotifyChannelFailure(failed.ID)
	if err != nil {
		t.Fatalf("notify: %v", err)
	}
	if written {
		t.Fatal("a failure older than the latest success should not alert")
	}
}

// 跨租户成员不会被误打扰：产品归属租户为准，成员所在租户不同则跳过。
func TestChannelFailureRespectsTenant(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := models.User{Username: "o", Email: "o@test.local", ApiToken: "tok-o", TenantID: 5}
	other := models.User{Username: "x", Email: "x@test.local", ApiToken: "tok-x", TenantID: 9}
	db.Create(&owner)
	db.Create(&other)
	product := models.Product{Name: "p", OwnerID: owner.ID, TenantID: 5}
	db.Create(&product)
	// 成员记录存在但租户不一致
	db.Create(&models.ProductMember{ProductID: product.ID, UserID: other.ID})

	n := models.ProductNotification{ProductID: product.ID, Name: "ch", Type: models.NotificationTypeWebHook, Enabled: true}
	db.Create(&n)
	rec := models.NotificationRecord{NotificationConfigID: n.ID, Status: models.NotificationStatusFailed, ErrorMessage: "e"}
	db.Create(&rec)

	svc := NewChannelAlertServiceWithDB(db)
	if _, err := svc.NotifyChannelFailure(rec.ID); err != nil {
		t.Fatalf("notify: %v", err)
	}
	var msgs []models.Message
	db.Where("type = ?", models.MessageTypeSystem).Find(&msgs)
	if len(msgs) != 1 || msgs[0].ReceiverID != owner.ID {
		t.Fatalf("only the owner (same tenant) should be notified, got %+v", msgs)
	}
}
