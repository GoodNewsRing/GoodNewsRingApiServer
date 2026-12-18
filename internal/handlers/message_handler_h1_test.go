package handlers

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

func h1CreateMessage(t *testing.T, db *gorm.DB, receiver models.User, sender *models.User, status models.MessageStatus) models.Message {
	t.Helper()
	msg := models.Message{
		Type:       models.MessageTypeSystem,
		ReceiverID: receiver.ID,
		Title:      "hello",
		Content:    "content",
		Status:     status,
	}
	if sender != nil {
		msg.SenderID = &sender.ID
	}
	if err := db.Create(&msg).Error; err != nil {
		t.Fatalf("create message: %v", err)
	}
	return msg
}

// ---------- GetUserMessages ----------

func TestH1GetUserMessages(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "msguser", "msguser@example.com")
	sender := h1CreateUser(t, db, "msgsender", "msgsender@example.com")
	h1CreateMessage(t, db, user, &sender, models.MessageStatusUnread)
	h1CreateMessage(t, db, user, nil, models.MessageStatusRead)

	handler := NewMessageHandler()
	c, w := h1NewContext("GET", "/api/messages?page=1&page_size=10", nil)
	h1SetUser(c, user)
	handler.GetUserMessages(c)

	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	if body["total"].(float64) != 2 {
		t.Fatalf("unexpected total: %v", body)
	}
	if body["page"].(float64) != 1 || body["pageSize"].(float64) != 10 {
		t.Fatalf("unexpected paging: %v", body)
	}
}

func TestH1GetUserMessagesStatusFilter(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "msgfilter", "msgfilter@example.com")
	h1CreateMessage(t, db, user, nil, models.MessageStatusUnread)
	h1CreateMessage(t, db, user, nil, models.MessageStatusRead)

	handler := NewMessageHandler()
	c, w := h1NewContext("GET", "/api/messages?status=unread", nil)
	h1SetUser(c, user)
	handler.GetUserMessages(c)
	h1ExpectStatus(t, w, http.StatusOK)
	if body := h1Decode(t, w); body["total"].(float64) != 1 {
		t.Fatalf("unexpected total: %v", body)
	}
}

func TestH1GetUserMessagesDefaultPaging(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "msgdefault", "msgdefault@example.com")

	handler := NewMessageHandler()
	// page=0 被修正为 1；page_size=200 超出上限后被修正为 20
	c, w := h1NewContext("GET", "/api/messages?page=0&page_size=200", nil)
	h1SetUser(c, user)
	handler.GetUserMessages(c)
	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	if body["page"].(float64) != 1 || body["pageSize"].(float64) != 20 {
		t.Fatalf("unexpected paging: %v", body)
	}
}

func TestH1GetUserMessagesUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewMessageHandler()
	c, w := h1NewContext("GET", "/api/messages", nil)
	handler.GetUserMessages(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1GetUserMessagesDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	h1DropTable(t, db, "messages")
	handler := NewMessageHandler()
	c, w := h1NewContext("GET", "/api/messages", nil)
	c.Set("user_id", uint(1))
	handler.GetUserMessages(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- GetUnreadMessageCount ----------

func TestH1GetUnreadMessageCount(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "unreaduser", "unread@example.com")
	h1CreateMessage(t, db, user, nil, models.MessageStatusUnread)
	h1CreateMessage(t, db, user, nil, models.MessageStatusRead)

	handler := NewMessageHandler()
	c, w := h1NewContext("GET", "/api/messages/unread-count", nil)
	h1SetUser(c, user)
	handler.GetUnreadMessageCount(c)
	h1ExpectStatus(t, w, http.StatusOK)
	if body := h1Decode(t, w); body["count"].(float64) != 1 {
		t.Fatalf("unexpected count: %v", body)
	}
}

func TestH1GetUnreadMessageCountUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewMessageHandler()
	c, w := h1NewContext("GET", "/api/messages/unread-count", nil)
	handler.GetUnreadMessageCount(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1GetUnreadMessageCountDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	h1DropTable(t, db, "messages")
	handler := NewMessageHandler()
	c, w := h1NewContext("GET", "/api/messages/unread-count", nil)
	c.Set("user_id", uint(1))
	handler.GetUnreadMessageCount(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- MarkMessageAsRead ----------

func TestH1MarkMessageAsRead(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "markuser", "mark@example.com")
	msg := h1CreateMessage(t, db, user, nil, models.MessageStatusUnread)

	handler := NewMessageHandler()
	c, w := h1NewContext("PUT", "/api/messages/1/read", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(msg.ID), 10))
	h1SetUser(c, user)
	handler.MarkMessageAsRead(c)
	h1ExpectStatus(t, w, http.StatusOK)

	var updated models.Message
	if err := db.First(&updated, msg.ID).Error; err != nil {
		t.Fatalf("query: %v", err)
	}
	if updated.Status != models.MessageStatusRead {
		t.Fatalf("expected read, got %s", updated.Status)
	}
}

func TestH1MarkMessageAsReadNotFound(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewMessageHandler()
	c, w := h1NewContext("PUT", "/api/messages/999/read", nil)
	h1SetParams(c, "id", "999")
	c.Set("user_id", uint(1))
	handler.MarkMessageAsRead(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH1MarkMessageAsReadBadID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewMessageHandler()
	c, w := h1NewContext("PUT", "/api/messages/x/read", nil)
	h1SetParams(c, "id", "x")
	c.Set("user_id", uint(1))
	handler.MarkMessageAsRead(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1MarkMessageAsReadUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewMessageHandler()
	c, w := h1NewContext("PUT", "/api/messages/1/read", nil)
	h1SetParams(c, "id", "1")
	handler.MarkMessageAsRead(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1MarkMessageAsReadDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	h1DropTable(t, db, "messages")
	handler := NewMessageHandler()
	c, w := h1NewContext("PUT", "/api/messages/1/read", nil)
	h1SetParams(c, "id", "1")
	c.Set("user_id", uint(1))
	handler.MarkMessageAsRead(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- MarkAllMessagesAsRead ----------

func TestH1MarkAllMessagesAsRead(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "markall", "markall@example.com")
	h1CreateMessage(t, db, user, nil, models.MessageStatusUnread)
	h1CreateMessage(t, db, user, nil, models.MessageStatusUnread)

	handler := NewMessageHandler()
	c, w := h1NewContext("PUT", "/api/messages/read-all", nil)
	h1SetUser(c, user)
	handler.MarkAllMessagesAsRead(c)
	h1ExpectStatus(t, w, http.StatusOK)

	var count int64
	if err := db.Model(&models.Message{}).
		Where("receiver_id = ? AND status = ?", user.ID, models.MessageStatusUnread).
		Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected no unread, got %d", count)
	}
}

func TestH1MarkAllMessagesAsReadUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewMessageHandler()
	c, w := h1NewContext("PUT", "/api/messages/read-all", nil)
	handler.MarkAllMessagesAsRead(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1MarkAllMessagesAsReadDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	h1DropTable(t, db, "messages")
	handler := NewMessageHandler()
	c, w := h1NewContext("PUT", "/api/messages/read-all", nil)
	c.Set("user_id", uint(1))
	handler.MarkAllMessagesAsRead(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- GetMessageByID ----------

func TestH1GetMessageByID(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "getmsg", "getmsg@example.com")
	msg := h1CreateMessage(t, db, user, nil, models.MessageStatusUnread)

	handler := NewMessageHandler()
	c, w := h1NewContext("GET", "/api/messages/1", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(msg.ID), 10))
	h1SetUser(c, user)
	handler.GetMessageByID(c)
	h1ExpectStatus(t, w, http.StatusOK)
	if _, ok := h1Decode(t, w)["message"]; !ok {
		t.Fatalf("missing message")
	}
}

func TestH1GetMessageByIDNotFound(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "getmsg2", "getmsg2@example.com")
	other := h1CreateUser(t, db, "getmsg3", "getmsg3@example.com")
	msg := h1CreateMessage(t, db, other, nil, models.MessageStatusUnread)

	handler := NewMessageHandler()
	c, w := h1NewContext("GET", "/api/messages/1", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(msg.ID), 10))
	h1SetUser(c, user)
	handler.GetMessageByID(c)
	h1ExpectStatus(t, w, http.StatusNotFound)
}

func TestH1GetMessageByIDBadID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewMessageHandler()
	c, w := h1NewContext("GET", "/api/messages/x", nil)
	h1SetParams(c, "id", "x")
	c.Set("user_id", uint(1))
	handler.GetMessageByID(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1GetMessageByIDUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewMessageHandler()
	c, w := h1NewContext("GET", "/api/messages/1", nil)
	h1SetParams(c, "id", "1")
	handler.GetMessageByID(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

// ---------- DeleteMessage ----------

func TestH1DeleteMessage(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "delmsg", "delmsg@example.com")
	msg := h1CreateMessage(t, db, user, nil, models.MessageStatusUnread)

	handler := NewMessageHandler()
	c, w := h1NewContext("DELETE", "/api/messages/1", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(msg.ID), 10))
	h1SetUser(c, user)
	handler.DeleteMessage(c)
	h1ExpectStatus(t, w, http.StatusOK)

	var count int64
	if err := db.Model(&models.Message{}).Where("id = ?", msg.ID).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected deleted")
	}
}

func TestH1DeleteMessageNotFound(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewMessageHandler()
	c, w := h1NewContext("DELETE", "/api/messages/999", nil)
	h1SetParams(c, "id", "999")
	c.Set("user_id", uint(1))
	handler.DeleteMessage(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH1DeleteMessageBadID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewMessageHandler()
	c, w := h1NewContext("DELETE", "/api/messages/x", nil)
	h1SetParams(c, "id", "x")
	c.Set("user_id", uint(1))
	handler.DeleteMessage(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1DeleteMessageUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewMessageHandler()
	c, w := h1NewContext("DELETE", "/api/messages/1", nil)
	h1SetParams(c, "id", "1")
	handler.DeleteMessage(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1DeleteMessageDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	h1DropTable(t, db, "messages")
	handler := NewMessageHandler()
	c, w := h1NewContext("DELETE", "/api/messages/1", nil)
	h1SetParams(c, "id", "1")
	c.Set("user_id", uint(1))
	handler.DeleteMessage(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}
