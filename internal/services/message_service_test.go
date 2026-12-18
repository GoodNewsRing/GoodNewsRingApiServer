package services

import (
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

func TestMessageService_GetUserMessages(t *testing.T) {
	db := newServices1DB(t)
	svc1MustCreateUser(t, db, &models.User{Username: "sender", Email: "sender@x.com"})
	receiver := models.User{Username: "receiver", Email: "receiver@x.com"}
	svc1MustCreateUser(t, db, &receiver)

	var senderID uint = 1
	svc := NewMessageService()

	msgs := []models.Message{
		{Type: models.MessageTypeSystem, SenderID: &senderID, ReceiverID: receiver.ID, Title: "unread", Content: "c1", Status: models.MessageStatusUnread},
		{Type: models.MessageTypeSystem, SenderID: &senderID, ReceiverID: receiver.ID, Title: "read", Content: "c2", Status: models.MessageStatusRead},
		{Type: models.MessageTypeSystem, SenderID: &senderID, ReceiverID: receiver.ID + 1, Title: "other", Content: "c3", Status: models.MessageStatusUnread},
	}
	for i := range msgs {
		if err := svc.CreateMessage(&msgs[i]); err != nil {
			t.Fatalf("create message: %v", err)
		}
	}

	tests := []struct {
		name      string
		page      int
		pageSize  int
		status    string
		wantTotal int64
		wantLen   int
	}{
		{"all messages", 1, 10, "", 2, 2},
		{"filter unread", 1, 10, "unread", 1, 1},
		{"filter read", 1, 10, "read", 1, 1},
		{"second page empty", 2, 1, "", 2, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, total, err := svc.GetUserMessages(receiver.ID, tt.page, tt.pageSize, tt.status)
			if err != nil {
				t.Fatalf("GetUserMessages: %v", err)
			}
			if total != tt.wantTotal {
				t.Errorf("total = %d, want %d", total, tt.wantTotal)
			}
			if len(got) != tt.wantLen {
				t.Errorf("len = %d, want %d", len(got), tt.wantLen)
			}
		})
	}
}

func TestMessageService_GetUserMessages_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewMessageService()
	if _, _, err := svc.GetUserMessages(1, 1, 10, ""); err == nil {
		t.Fatal("expected count error")
	}
}

func TestMessageService_GetUnreadMessageCount(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMessageService()

	svc1MustCreate(t, db, &models.Message{Type: models.MessageTypeSystem, ReceiverID: 1, Title: "a", Content: "c", Status: models.MessageStatusUnread})
	svc1MustCreate(t, db, &models.Message{Type: models.MessageTypeSystem, ReceiverID: 1, Title: "b", Content: "c", Status: models.MessageStatusUnread})
	svc1MustCreate(t, db, &models.Message{Type: models.MessageTypeSystem, ReceiverID: 1, Title: "c", Content: "c", Status: models.MessageStatusRead})
	svc1MustCreate(t, db, &models.Message{Type: models.MessageTypeSystem, ReceiverID: 2, Title: "d", Content: "c", Status: models.MessageStatusUnread})

	count, err := svc.GetUnreadMessageCount(1)
	if err != nil {
		t.Fatalf("GetUnreadMessageCount: %v", err)
	}
	if count != 2 {
		t.Errorf("count = %d, want 2", count)
	}
}

func TestMessageService_GetUnreadMessageCount_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if _, err := NewMessageService().GetUnreadMessageCount(1); err == nil {
		t.Fatal("expected error")
	}
}

func TestMessageService_MarkMessageAsRead(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMessageService()

	msg := models.Message{Type: models.MessageTypeSystem, ReceiverID: 1, Title: "a", Content: "c", Status: models.MessageStatusUnread}
	svc1MustCreate(t, db, &msg)

	if err := svc.MarkMessageAsRead(msg.ID, 1); err != nil {
		t.Fatalf("MarkMessageAsRead: %v", err)
	}
	var loaded models.Message
	if err := db.First(&loaded, msg.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if loaded.Status != models.MessageStatusRead {
		t.Errorf("status = %q, want read", loaded.Status)
	}

	// 非接收者：RowsAffected 0 -> ErrRecordNotFound
	if err := svc.MarkMessageAsRead(msg.ID, 2); err != gorm.ErrRecordNotFound {
		t.Errorf("expected ErrRecordNotFound for other user, got %v", err)
	}
	// 不存在
	if err := svc.MarkMessageAsRead(4242, 1); err != gorm.ErrRecordNotFound {
		t.Errorf("expected ErrRecordNotFound for missing, got %v", err)
	}
}

func TestMessageService_MarkMessageAsRead_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if err := NewMessageService().MarkMessageAsRead(1, 1); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMessageService_MarkAllMessagesAsRead(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMessageService()

	for i := 0; i < 3; i++ {
		svc1MustCreate(t, db, &models.Message{Type: models.MessageTypeSystem, ReceiverID: 1, Title: "t", Content: "c", Status: models.MessageStatusUnread})
	}
	svc1MustCreate(t, db, &models.Message{Type: models.MessageTypeSystem, ReceiverID: 2, Title: "t2", Content: "c", Status: models.MessageStatusUnread})

	if err := svc.MarkAllMessagesAsRead(1); err != nil {
		t.Fatalf("MarkAllMessagesAsRead: %v", err)
	}
	var unread int64
	db.Model(&models.Message{}).Where("receiver_id = ? AND status = ?", 1, models.MessageStatusUnread).Count(&unread)
	if unread != 0 {
		t.Errorf("expected 0 unread for user 1, got %d", unread)
	}
	var otherUnread int64
	db.Model(&models.Message{}).Where("receiver_id = ? AND status = ?", 2, models.MessageStatusUnread).Count(&otherUnread)
	if otherUnread != 1 {
		t.Errorf("user 2 messages should be untouched, got %d unread", otherUnread)
	}
}

func TestMessageService_MarkAllMessagesAsRead_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if err := NewMessageService().MarkAllMessagesAsRead(1); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMessageService_CreateMessage_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewMessageService()
	err := svc.CreateMessage(&models.Message{Type: models.MessageTypeSystem, ReceiverID: 1, Title: "t", Content: "c"})
	if err == nil {
		t.Fatal("expected db error")
	}
}

func TestMessageService_CreateProductInvitationMessage(t *testing.T) {
	db := newServices1DB(t)

	inviter := models.User{Username: "inviter", Email: "inviter@x.com"}
	svc1MustCreateUser(t, db, &inviter)
	invitee := models.User{Username: "invitee", Email: "invitee@x.com"}
	svc1MustCreateUser(t, db, &invitee)

	product := models.Product{Name: "Cool Product", OwnerID: inviter.ID}
	svc1MustCreateProduct(t, db, &product)

	invitation := &models.ProductInvitation{
		ProductID:    product.ID,
		InviterID:    inviter.ID,
		InviteeEmail: invitee.Email,
		Role:         "member",
		Status:       models.InvitationStatusPending,
		Message:      "please join",
		ExpiresAt:    time.Now().Add(72 * time.Hour),
	}
	svc1MustCreate(t, db, invitation)
	// 预加载关联，服务内部会用到
	invitation.Product = product
	invitation.Inviter = inviter

	svc := NewMessageService()
	if err := svc.CreateProductInvitationMessage(invitation); err != nil {
		t.Fatalf("CreateProductInvitationMessage: %v", err)
	}

	if invitation.InviteeID == nil || *invitation.InviteeID != invitee.ID {
		t.Fatalf("expected invitee ID set, got %v", invitation.InviteeID)
	}

	var msg models.Message
	if err := db.Where("receiver_id = ? AND type = ?", invitee.ID, models.MessageTypeProductInvitation).First(&msg).Error; err != nil {
		t.Fatalf("message not created: %v", err)
	}
	if !strings.Contains(msg.Title, "Cool Product") {
		t.Errorf("title should contain product name: %q", msg.Title)
	}
	if !strings.Contains(msg.Content, "please join") {
		t.Errorf("content should append invitation message: %q", msg.Content)
	}
	if !strings.Contains(msg.ExtraData, invitation.UUID) {
		t.Errorf("extra data should include UUID: %q", msg.ExtraData)
	}
	if msg.ExpiresAt == nil || !msg.ExpiresAt.Equal(invitation.ExpiresAt) {
		t.Errorf("expiresAt mismatch: %v", msg.ExpiresAt)
	}

	// 用户不存在的情况：静默返回 nil
	missing := &models.ProductInvitation{
		ProductID:    product.ID,
		InviterID:    inviter.ID,
		InviteeEmail: "missing@x.com",
		ExpiresAt:    time.Now().Add(time.Hour),
	}
	if err := svc.CreateProductInvitationMessage(missing); err != nil {
		t.Errorf("expected nil for unknown invitee, got %v", err)
	}
}

func TestMessageService_CreateProductInvitationMessage_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewMessageService()
	inv := &models.ProductInvitation{InviteeEmail: "x@y.com", ExpiresAt: time.Now()}
	if err := svc.CreateProductInvitationMessage(inv); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMessageService_CreateProductInvitationMessage_SaveError(t *testing.T) {
	db := newServices1DB(t)
	invitee := models.User{Username: "invitee", Email: "invitee@x.com"}
	svc1MustCreateUser(t, db, &invitee)

	// 删除邀请表，使 Save 失败（但用户查找仍需成功）
	if err := db.Migrator().DropTable(&models.ProductInvitation{}); err != nil {
		t.Fatalf("drop table: %v", err)
	}

	svc := NewMessageService()
	inv := &models.ProductInvitation{
		ProductID:    1,
		InviterID:    1,
		InviteeEmail: invitee.Email,
		ExpiresAt:    time.Now(),
	}
	if err := svc.CreateProductInvitationMessage(inv); err == nil {
		t.Fatal("expected save error")
	}
}

func TestMessageService_GetMessageByID(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMessageService()

	msg := models.Message{Type: models.MessageTypeSystem, ReceiverID: 1, Title: "a", Content: "c", Status: models.MessageStatusUnread}
	svc1MustCreate(t, db, &msg)

	got, err := svc.GetMessageByID(msg.ID, 1)
	if err != nil {
		t.Fatalf("GetMessageByID: %v", err)
	}
	if got.ID != msg.ID {
		t.Errorf("got ID %d, want %d", got.ID, msg.ID)
	}

	if _, err := svc.GetMessageByID(msg.ID, 2); err == nil {
		t.Fatal("expected error for other user")
	}
	if _, err := svc.GetMessageByID(4242, 1); err == nil {
		t.Fatal("expected error for missing message")
	}
}

func TestMessageService_GetMessageByID_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if _, err := NewMessageService().GetMessageByID(1, 1); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMessageService_DeleteMessage(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMessageService()

	msg := models.Message{Type: models.MessageTypeSystem, ReceiverID: 1, Title: "a", Content: "c"}
	svc1MustCreate(t, db, &msg)

	if err := svc.DeleteMessage(msg.ID, 1); err != nil {
		t.Fatalf("DeleteMessage: %v", err)
	}
	var count int64
	db.Model(&models.Message{}).Where("id = ?", msg.ID).Count(&count)
	if count != 0 {
		t.Error("expected message deleted")
	}

	if err := svc.DeleteMessage(msg.ID, 1); err != gorm.ErrRecordNotFound {
		t.Errorf("expected ErrRecordNotFound for already deleted, got %v", err)
	}
}

func TestMessageService_DeleteMessage_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if err := NewMessageService().DeleteMessage(1, 1); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMessageService_CleanupExpiredMessages(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMessageService()

	past := time.Now().Add(-time.Hour)
	future := time.Now().Add(time.Hour)
	svc1MustCreate(t, db, &models.Message{Type: models.MessageTypeSystem, ReceiverID: 1, Title: "expired", Content: "c", ExpiresAt: &past})
	svc1MustCreate(t, db, &models.Message{Type: models.MessageTypeSystem, ReceiverID: 1, Title: "valid", Content: "c", ExpiresAt: &future})
	svc1MustCreate(t, db, &models.Message{Type: models.MessageTypeSystem, ReceiverID: 1, Title: "no expiry", Content: "c"})

	if err := svc.CleanupExpiredMessages(); err != nil {
		t.Fatalf("CleanupExpiredMessages: %v", err)
	}
	var count int64
	db.Model(&models.Message{}).Count(&count)
	if count != 2 {
		t.Errorf("expected 2 remaining messages, got %d", count)
	}
	var expired int64
	db.Model(&models.Message{}).Where("title = ?", "expired").Count(&expired)
	if expired != 0 {
		t.Error("expired message should be removed")
	}
}

func TestMessageService_CleanupExpiredMessages_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if err := NewMessageService().CleanupExpiredMessages(); err == nil {
		t.Fatal("expected db error")
	}
}
