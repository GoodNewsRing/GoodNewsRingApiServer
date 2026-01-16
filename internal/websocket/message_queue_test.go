package websocket

import (
	"testing"
	"time"
)

func TestNewMessageQueue(t *testing.T) {
	config := DefaultMessageQueueConfig()
	mq := NewMessageQueue(config)

	if mq == nil {
		t.Fatal("MessageQueue should not be nil")
	}
	if mq.config.MaxQueueSize != 100 {
		t.Errorf("Expected MaxQueueSize 100, got %d", mq.config.MaxQueueSize)
	}
	if mq.config.BufferDuration != 5*time.Minute {
		t.Errorf("Expected BufferDuration 5m, got %v", mq.config.BufferDuration)
	}
}

func TestEnqueue(t *testing.T) {
	config := DefaultMessageQueueConfig()
	mq := NewMessageQueue(config)

	msg := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"test": "data"})
	err := mq.Enqueue("conn-1", msg)
	if err != nil {
		t.Fatalf("Failed to enqueue: %v", err)
	}

	count := mq.GetPendingCount("conn-1")
	if count != 1 {
		t.Errorf("Expected 1 pending message, got %d", count)
	}
}

func TestEnqueueMaxSize(t *testing.T) {
	config := MessageQueueConfig{
		MaxQueueSize:   3,
		BufferDuration: 5 * time.Minute,
	}
	mq := NewMessageQueue(config)

	// 添加4条消息
	for i := 0; i < 4; i++ {
		msg := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"index": i})
		mq.Enqueue("conn-1", msg)
	}

	// 应该只有3条消息（最旧的被移除）
	count := mq.GetPendingCount("conn-1")
	if count != 3 {
		t.Errorf("Expected 3 pending messages, got %d", count)
	}

	// 验证最旧的消息被移除
	messages := mq.Peek("conn-1")
	if messages[0].Message.Payload["index"].(int) != 1 {
		t.Error("Oldest message should be removed")
	}
}

func TestDequeue(t *testing.T) {
	config := DefaultMessageQueueConfig()
	mq := NewMessageQueue(config)

	// 添加消息
	msg1 := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"index": 1})
	msg2 := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"index": 2})
	mq.Enqueue("conn-1", msg1)
	mq.Enqueue("conn-1", msg2)

	// 出队
	messages := mq.Dequeue("conn-1")
	if len(messages) != 2 {
		t.Errorf("Expected 2 messages, got %d", len(messages))
	}

	// 队列应该为空
	count := mq.GetPendingCount("conn-1")
	if count != 0 {
		t.Errorf("Expected 0 pending messages after dequeue, got %d", count)
	}
}

func TestDequeueEmpty(t *testing.T) {
	config := DefaultMessageQueueConfig()
	mq := NewMessageQueue(config)

	messages := mq.Dequeue("non-existent")
	if messages != nil {
		t.Error("Expected nil for non-existent connection")
	}
}

func TestDequeueExpiredMessages(t *testing.T) {
	config := MessageQueueConfig{
		MaxQueueSize:   100,
		BufferDuration: 50 * time.Millisecond,
	}
	mq := NewMessageQueue(config)

	// 添加消息
	msg := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"test": "data"})
	mq.Enqueue("conn-1", msg)

	// 等待消息过期
	time.Sleep(100 * time.Millisecond)

	// 出队应该返回空（消息已过期）
	messages := mq.Dequeue("conn-1")
	if len(messages) != 0 {
		t.Errorf("Expected 0 messages (expired), got %d", len(messages))
	}
}

func TestPeek(t *testing.T) {
	config := DefaultMessageQueueConfig()
	mq := NewMessageQueue(config)

	msg := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"test": "data"})
	mq.Enqueue("conn-1", msg)

	// Peek 不应该移除消息
	messages := mq.Peek("conn-1")
	if len(messages) != 1 {
		t.Errorf("Expected 1 message, got %d", len(messages))
	}

	// 再次 Peek 应该还有消息
	messages = mq.Peek("conn-1")
	if len(messages) != 1 {
		t.Errorf("Expected 1 message after second peek, got %d", len(messages))
	}
}

func TestMessageQueueCleanup(t *testing.T) {
	config := MessageQueueConfig{
		MaxQueueSize:   100,
		BufferDuration: 50 * time.Millisecond,
	}
	mq := NewMessageQueue(config)

	// 添加消息
	msg := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"test": "data"})
	mq.Enqueue("conn-1", msg)

	// 等待消息过期
	time.Sleep(100 * time.Millisecond)

	// 清理
	mq.Cleanup()

	// 队列应该为空
	count := mq.GetPendingCount("conn-1")
	if count != 0 {
		t.Errorf("Expected 0 pending messages after cleanup, got %d", count)
	}
}

func TestClearConnection(t *testing.T) {
	config := DefaultMessageQueueConfig()
	mq := NewMessageQueue(config)

	msg := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"test": "data"})
	mq.Enqueue("conn-1", msg)
	mq.Enqueue("conn-2", msg)

	// 清除 conn-1
	mq.ClearConnection("conn-1")

	// conn-1 应该为空
	if mq.GetPendingCount("conn-1") != 0 {
		t.Error("conn-1 should be empty after clear")
	}

	// conn-2 应该还有消息
	if mq.GetPendingCount("conn-2") != 1 {
		t.Error("conn-2 should still have messages")
	}
}

func TestIncrementAttempts(t *testing.T) {
	config := DefaultMessageQueueConfig()
	mq := NewMessageQueue(config)

	msg := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"test": "data"})
	mq.Enqueue("conn-1", msg)

	// 增加尝试次数
	success := mq.IncrementAttempts("conn-1", msg.MessageID)
	if !success {
		t.Error("IncrementAttempts should return true")
	}

	// 验证尝试次数
	messages := mq.Peek("conn-1")
	if messages[0].Attempts != 1 {
		t.Errorf("Expected 1 attempt, got %d", messages[0].Attempts)
	}
}

func TestIncrementAttemptsNonExistent(t *testing.T) {
	config := DefaultMessageQueueConfig()
	mq := NewMessageQueue(config)

	success := mq.IncrementAttempts("non-existent", "msg-id")
	if success {
		t.Error("IncrementAttempts should return false for non-existent connection")
	}
}

func TestRemoveMessage(t *testing.T) {
	config := DefaultMessageQueueConfig()
	mq := NewMessageQueue(config)

	msg1 := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"index": 1})
	msg2 := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"index": 2})
	mq.Enqueue("conn-1", msg1)
	mq.Enqueue("conn-1", msg2)

	// 移除第一条消息
	success := mq.RemoveMessage("conn-1", msg1.MessageID)
	if !success {
		t.Error("RemoveMessage should return true")
	}

	// 应该只剩一条消息
	count := mq.GetPendingCount("conn-1")
	if count != 1 {
		t.Errorf("Expected 1 pending message, got %d", count)
	}

	// 验证剩下的是第二条消息
	messages := mq.Peek("conn-1")
	if messages[0].Message.MessageID != msg2.MessageID {
		t.Error("Wrong message remaining")
	}
}

func TestGetMessagesSince(t *testing.T) {
	config := DefaultMessageQueueConfig()
	mq := NewMessageQueue(config)

	msg1 := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"index": 1})
	msg2 := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"index": 2})
	msg3 := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"index": 3})
	mq.Enqueue("conn-1", msg1)
	mq.Enqueue("conn-1", msg2)
	mq.Enqueue("conn-1", msg3)

	// 获取 msg1 之后的消息
	messages := mq.GetMessagesSince("conn-1", msg1.MessageID)
	if len(messages) != 2 {
		t.Errorf("Expected 2 messages since msg1, got %d", len(messages))
	}

	// 获取 msg2 之后的消息
	messages = mq.GetMessagesSince("conn-1", msg2.MessageID)
	if len(messages) != 1 {
		t.Errorf("Expected 1 message since msg2, got %d", len(messages))
	}

	// 获取 msg3 之后的消息（应该为空）
	messages = mq.GetMessagesSince("conn-1", msg3.MessageID)
	if len(messages) != 0 {
		t.Errorf("Expected 0 messages since msg3, got %d", len(messages))
	}

	// 获取不存在消息之后的消息
	messages = mq.GetMessagesSince("conn-1", "non-existent")
	if messages != nil {
		t.Error("Expected nil for non-existent message ID")
	}
}

func TestGetTotalPendingCount(t *testing.T) {
	config := DefaultMessageQueueConfig()
	mq := NewMessageQueue(config)

	msg := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"test": "data"})
	mq.Enqueue("conn-1", msg)
	mq.Enqueue("conn-1", msg)
	mq.Enqueue("conn-2", msg)

	total := mq.GetTotalPendingCount()
	if total != 3 {
		t.Errorf("Expected 3 total pending messages, got %d", total)
	}
}
