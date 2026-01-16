package websocket

import (
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Connection 表示一个 WebSocket 连接
type Connection struct {
	ID       string
	Conn     *websocket.Conn
	Metadata ConnectionMetadata
	SendChan chan []byte
	Done     chan struct{}
	mutex    sync.RWMutex
}

// ConnectionMetadata 连接元数据
type ConnectionMetadata struct {
	ConnectionID  string    `json:"connection_id"`
	UserID        uint      `json:"user_id"`
	ProductID     uint      `json:"product_id"`
	ConnectedAt   time.Time `json:"connected_at"`
	LastPingAt    time.Time `json:"last_ping_at"`
	MissedPings   int       `json:"missed_pings"`
	Subscriptions []string  `json:"subscriptions"`
}

// NewConnection 创建新连接
func NewConnection(id string, conn *websocket.Conn, userID, productID uint) *Connection {
	return &Connection{
		ID:   id,
		Conn: conn,
		Metadata: ConnectionMetadata{
			ConnectionID:  id,
			UserID:        userID,
			ProductID:     productID,
			ConnectedAt:   time.Now(),
			LastPingAt:    time.Now(),
			MissedPings:   0,
			Subscriptions: make([]string, 0),
		},
		SendChan: make(chan []byte, 256),
		Done:     make(chan struct{}),
	}
}

// Send 发送消息到连接
func (c *Connection) Send(data []byte) error {
	select {
	case c.SendChan <- data:
		return nil
	case <-c.Done:
		return ErrConnectionClosed
	default:
		return ErrSendBufferFull
	}
}

// Close 关闭连接
func (c *Connection) Close() {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	select {
	case <-c.Done:
		// 已经关闭
		return
	default:
		close(c.Done)
	}

	if c.Conn != nil {
		c.Conn.Close()
	}
}

// IsClosed 检查连接是否已关闭
func (c *Connection) IsClosed() bool {
	select {
	case <-c.Done:
		return true
	default:
		return false
	}
}

// UpdateLastPing 更新最后 ping 时间
func (c *Connection) UpdateLastPing() {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.Metadata.LastPingAt = time.Now()
	c.Metadata.MissedPings = 0
}

// IncrementMissedPings 增加错过的 ping 计数
func (c *Connection) IncrementMissedPings() int {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.Metadata.MissedPings++
	return c.Metadata.MissedPings
}

// GetMissedPings 获取错过的 ping 计数
func (c *Connection) GetMissedPings() int {
	c.mutex.RLock()
	defer c.mutex.RUnlock()
	return c.Metadata.MissedPings
}

// AddSubscription 添加订阅
func (c *Connection) AddSubscription(subscriptionID string) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.Metadata.Subscriptions = append(c.Metadata.Subscriptions, subscriptionID)
}

// RemoveSubscription 移除订阅
func (c *Connection) RemoveSubscription(subscriptionID string) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	for i, id := range c.Metadata.Subscriptions {
		if id == subscriptionID {
			c.Metadata.Subscriptions = append(c.Metadata.Subscriptions[:i], c.Metadata.Subscriptions[i+1:]...)
			return
		}
	}
}

// GetSubscriptions 获取所有订阅
func (c *Connection) GetSubscriptions() []string {
	c.mutex.RLock()
	defer c.mutex.RUnlock()
	result := make([]string, len(c.Metadata.Subscriptions))
	copy(result, c.Metadata.Subscriptions)
	return result
}
