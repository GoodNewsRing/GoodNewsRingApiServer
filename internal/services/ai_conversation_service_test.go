package services

import (
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// AI 对话云端持久化与记忆的归属隔离测试。
//
// 重点验证：拿到别人的 conversation_id 读不到、删不掉；记忆按 user+tenant 隔离。

func TestAIConversationIsolatesByUser(t *testing.T) {
	db := newServices1DB(t)
	userA := models.User{Username: "conv-a", Email: "ca@x", ApiToken: "ca-tok", GithubID: "gh-ca"}
	svc1MustCreateUser(t, db, &userA)
	userB := models.User{Username: "conv-b", Email: "cb@x", ApiToken: "cb-tok", GithubID: "gh-cb"}
	svc1MustCreateUser(t, db, &userB)

	svc := NewAIConversationService()
	conv, err := svc.Create(0, userA.ID, 0, "A 的对话")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	svc.AppendUserMessage(0, userA.ID, conv.ID, "只属于 A 的消息")

	if _, err := svc.Get(0, userB.ID, conv.ID); err == nil {
		t.Fatal("B must not read A's conversation")
	}
	if err := svc.Delete(0, userB.ID, conv.ID); err == nil {
		t.Fatal("B must not delete A's conversation")
	}
	var reloaded models.AIConversation
	db.First(&reloaded, conv.ID)
	if reloaded.DeletedAt.Valid {
		t.Fatal("conversation was deleted by another user")
	}
}

func TestAIConversationStoresMessagesAndExecution(t *testing.T) {
	db := newServices1DB(t)
	user := models.User{Username: "conv-own", Email: "co@x", ApiToken: "co-tok", GithubID: "gh-co"}
	svc1MustCreateUser(t, db, &user)

	svc := NewAIConversationService()
	conv, _ := svc.Create(0, user.ID, 0, "")
	if err := svc.AppendUserMessage(0, user.ID, conv.ID, "第一句话"); err != nil {
		t.Fatalf("append user: %v", err)
	}
	msg, err := svc.AppendAssistantMessage(0, user.ID, conv.ID, "好的",
		[]AIAction{{Tool: "create_alert", Args: []byte(`{}`), Summary: "建提醒"}}, []string{"警告1"})
	if err != nil {
		t.Fatalf("append assistant: %v", err)
	}
	if err := svc.AttachExecution(0, user.ID, conv.ID, msg.ID,
		&AIExecuteResult{Applied: []AIAppliedAction{{Tool: "create_alert", OK: true, Detail: "已创建"}}}); err != nil {
		t.Fatalf("attach: %v", err)
	}

	loaded, err := svc.Get(0, user.ID, conv.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if len(loaded.Messages) != 2 {
		t.Fatalf("want 2 messages, got %d", len(loaded.Messages))
	}
	// 首条用户消息应成为标题。
	if loaded.Title != "第一句话" {
		t.Fatalf("title = %q", loaded.Title)
	}
	if loaded.Messages[1].Executed == "" {
		t.Fatal("execution result not persisted")
	}
}

func TestAIMemoryIsolatesByUser(t *testing.T) {
	db := newServices1DB(t)
	userA := models.User{Username: "mem-a", Email: "ma@x", ApiToken: "ma-tok", GithubID: "gh-ma"}
	svc1MustCreateUser(t, db, &userA)
	userB := models.User{Username: "mem-b", Email: "mb@x", ApiToken: "mb-tok", GithubID: "gh-mb"}
	svc1MustCreateUser(t, db, &userB)

	svc := NewAIConversationService()
	if err := svc.SaveMemory(&models.AIMemory{
		TenantID: 0, UserID: userA.ID, Kind: models.AIMemoryPreference, Content: "A 的偏好",
	}); err != nil {
		t.Fatalf("save: %v", err)
	}
	if got := svc.MemoriesFor(0, userB.ID, 0, 10); len(got) != 0 {
		t.Fatalf("B must not see A's memories, got %d", len(got))
	}
	if got := svc.MemoriesFor(0, userA.ID, 0, 10); len(got) != 1 {
		t.Fatalf("A should see own memory, got %d", len(got))
	}
	// 去重：同内容不重复写。
	svc.SaveMemory(&models.AIMemory{TenantID: 0, UserID: userA.ID, Kind: models.AIMemoryPreference, Content: "A 的偏好"})
	if got := svc.MemoriesFor(0, userA.ID, 0, 10); len(got) != 1 {
		t.Fatalf("duplicate memory written, got %d", len(got))
	}
}
