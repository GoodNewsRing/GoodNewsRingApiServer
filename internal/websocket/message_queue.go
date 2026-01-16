package websocket

import (
	"sync"
	"time"
)

// MessageQueueConfig 消息队列配置
type MessageQueueConfig struct {
	MaxQueueSize   int           // 每个连接的最大队列大小，默认 100
	BufferDuration time.Duration // 消息缓存时长，默认 5 分钟
}

// DefaultMessageQueueConfig 默认消息队列配置
func DefaultMessageQueueConfig() MessageQueueConfig {
	return MessageQueueConfig{
		MaxQueueSize:   100,
		BufferDuration: 5 * time.Minute,
	}
}

// QueuedMessage 队列中的消息
type QueuedMessage struct {
	Message  *Message
	QueuedAt time.Time
	Attempts int
}

// MessageQueue 消息队列
type MessageQueue struct {
	queues map[string][]*QueuedMessage // connectionID -> messages
	config MessageQueueConfig
	mutex  sync.RWMutex
}

// NewMessageQueue 创建消息队列
func NewMessageQueue(config MessageQueueConfig) *MessageQueue {
	mq := &MessageQueue{
		queues: make(map[string][]*QueuedMessage),
		config: config,
	}
	return mq
}

// Enqueue 将消息加入队列
func (mq *MessageQueue) Enqueue(connectionID string, message *Message) error {
	mq.mutex.Lock()
	defer mq.mutex.Unlock()

	// 获取或创建队列
	queue, exists := mq.queues[connectionID]
	if !exists {
		queue = make([]*QueuedMessage, 0)
	}

	// 检查队列大小限制
	if len(queue) >= mq.config.MaxQueueSize {
		// 移除最旧的消息
		queue = queue[1:]
	}

	// 添加新消息
	queuedMsg := &QueuedMessage{
		Message:  message,
		QueuedAt: time.Now(),
		Attempts: 0,
	}
	mq.queues[connectionID] = append(queue, queuedMsg)

	return nil
}

// Dequeue 获取并清空连接的所有待发送消息
func (mq *MessageQueue) Dequeue(connectionID string) []*QueuedMessage {
	mq.mutex.Lock()
	defer mq.mutex.Unlock()

	queue, exists := mq.queues[connectionID]
	if !exists || len(queue) == 0 {
		return nil
	}

	// 过滤掉过期的消息
	validMessages := make([]*QueuedMessage, 0, len(queue))
	now := time.Now()
	for _, msg := range queue {
		if now.Sub(msg.QueuedAt) <= mq.config.BufferDuration {
			validMessages = append(validMessages, msg)
		}
	}

	// 清空队列
	delete(mq.queues, connectionID)

	return validMessages
}

// Peek 查看连接的待发送消息（不移除）
func (mq *MessageQueue) Peek(connectionID string) []*QueuedMessage {
	mq.mutex.RLock()
	defer mq.mutex.RUnlock()

	queue, exists := mq.queues[connectionID]
	if !exists {
		return nil
	}

	// 复制一份返回
	result := make([]*QueuedMessage, len(queue))
	copy(result, queue)
	return result
}

// GetPendingCount 获取连接的待发送消息数量
func (mq *MessageQueue) GetPendingCount(connectionID string) int {
	mq.mutex.RLock()
	defer mq.mutex.RUnlock()

	queue, exists := mq.queues[connectionID]
	if !exists {
		return 0
	}
	return len(queue)
}

// GetTotalPendingCount 获取所有连接的待发送消息总数
func (mq *MessageQueue) GetTotalPendingCount() int {
	mq.mutex.RLock()
	defer mq.mutex.RUnlock()

	total := 0
	for _, queue := range mq.queues {
		total += len(queue)
	}
	return total
}

// Cleanup 清理过期消息
func (mq *MessageQueue) Cleanup() {
	mq.mutex.Lock()
	defer mq.mutex.Unlock()

	now := time.Now()
	for connID, queue := range mq.queues {
		validMessages := make([]*QueuedMessage, 0, len(queue))
		for _, msg := range queue {
			if now.Sub(msg.QueuedAt) <= mq.config.BufferDuration {
				validMessages = append(validMessages, msg)
			}
		}

		if len(validMessages) == 0 {
			delete(mq.queues, connID)
		} else {
			mq.queues[connID] = validMessages
		}
	}
}

// ClearConnection 清除连接的所有待发送消息
func (mq *MessageQueue) ClearConnection(connectionID string) {
	mq.mutex.Lock()
	defer mq.mutex.Unlock()
	delete(mq.queues, connectionID)
}

// IncrementAttempts 增加消息的发送尝试次数
func (mq *MessageQueue) IncrementAttempts(connectionID string, messageID string) bool {
	mq.mutex.Lock()
	defer mq.mutex.Unlock()

	queue, exists := mq.queues[connectionID]
	if !exists {
		return false
	}

	for _, msg := range queue {
		if msg.Message.MessageID == messageID {
			msg.Attempts++
			return true
		}
	}
	return false
}

// RemoveMessage 从队列中移除特定消息
func (mq *MessageQueue) RemoveMessage(connectionID string, messageID string) bool {
	mq.mutex.Lock()
	defer mq.mutex.Unlock()

	queue, exists := mq.queues[connectionID]
	if !exists {
		return false
	}

	for i, msg := range queue {
		if msg.Message.MessageID == messageID {
			mq.queues[connectionID] = append(queue[:i], queue[i+1:]...)
			if len(mq.queues[connectionID]) == 0 {
				delete(mq.queues, connectionID)
			}
			return true
		}
	}
	return false
}

// GetMessagesSince 获取指定消息ID之后的所有消息
func (mq *MessageQueue) GetMessagesSince(connectionID string, sinceMessageID string) []*QueuedMessage {
	mq.mutex.RLock()
	defer mq.mutex.RUnlock()

	queue, exists := mq.queues[connectionID]
	if !exists {
		return nil
	}

	// 找到指定消息的位置
	startIndex := -1
	for i, msg := range queue {
		if msg.Message.MessageID == sinceMessageID {
			startIndex = i + 1
			break
		}
	}

	if startIndex == -1 || startIndex >= len(queue) {
		return nil
	}

	// 返回之后的所有消息
	result := make([]*QueuedMessage, len(queue)-startIndex)
	copy(result, queue[startIndex:])
	return result
}
