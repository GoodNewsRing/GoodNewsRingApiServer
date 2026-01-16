package websocket

import (
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

// ConnectionManagerConfig 连接管理器配置
type ConnectionManagerConfig struct {
	MaxConnsPerProduct int // 每个产品的最大连接数，默认 100
}

// DefaultConnectionManagerConfig 默认配置
func DefaultConnectionManagerConfig() ConnectionManagerConfig {
	return ConnectionManagerConfig{
		MaxConnsPerProduct: 100,
	}
}

// ConnectionManager 连接管理器
type ConnectionManager struct {
	connections    map[string]*Connection      // connectionID -> Connection
	productConns   map[uint]map[string]bool    // productID -> connectionIDs
	userConns      map[uint]map[string]bool    // userID -> connectionIDs
	config         ConnectionManagerConfig
	mutex          sync.RWMutex
	
	// 统计信息
	totalConnections   int64
	messagesReceived   int64
	messagesSent       int64
	lastStatsReset     time.Time
}

// NewConnectionManager 创建连接管理器
func NewConnectionManager(config ConnectionManagerConfig) *ConnectionManager {
	return &ConnectionManager{
		connections:      make(map[string]*Connection),
		productConns:     make(map[uint]map[string]bool),
		userConns:        make(map[uint]map[string]bool),
		config:           config,
		lastStatsReset:   time.Now(),
	}
}

// GenerateConnectionID 生成唯一连接ID
func GenerateConnectionID() string {
	return fmt.Sprintf("conn-%s", uuid.New().String())
}

// AddConnection 添加新连接
func (cm *ConnectionManager) AddConnection(conn *websocket.Conn, userID, productID uint) (*Connection, error) {
	cm.mutex.Lock()
	defer cm.mutex.Unlock()

	// 检查产品连接数限制
	if productConns, exists := cm.productConns[productID]; exists {
		if len(productConns) >= cm.config.MaxConnsPerProduct {
			return nil, ErrConnectionLimitReached
		}
	}

	// 生成连接ID
	connectionID := GenerateConnectionID()

	// 创建连接
	connection := NewConnection(connectionID, conn, userID, productID)

	// 存储连接
	cm.connections[connectionID] = connection

	// 更新产品连接映射
	if cm.productConns[productID] == nil {
		cm.productConns[productID] = make(map[string]bool)
	}
	cm.productConns[productID][connectionID] = true

	// 更新用户连接映射
	if cm.userConns[userID] == nil {
		cm.userConns[userID] = make(map[string]bool)
	}
	cm.userConns[userID][connectionID] = true

	cm.totalConnections++

	return connection, nil
}

// RemoveConnection 移除连接
func (cm *ConnectionManager) RemoveConnection(connectionID string) {
	cm.mutex.Lock()
	defer cm.mutex.Unlock()

	connection, exists := cm.connections[connectionID]
	if !exists {
		return
	}

	// 关闭连接
	connection.Close()

	// 从产品连接映射中移除
	productID := connection.Metadata.ProductID
	if productConns, exists := cm.productConns[productID]; exists {
		delete(productConns, connectionID)
		if len(productConns) == 0 {
			delete(cm.productConns, productID)
		}
	}

	// 从用户连接映射中移除
	userID := connection.Metadata.UserID
	if userConns, exists := cm.userConns[userID]; exists {
		delete(userConns, connectionID)
		if len(userConns) == 0 {
			delete(cm.userConns, userID)
		}
	}

	// 从连接映射中移除
	delete(cm.connections, connectionID)
}


// GetConnection 获取连接
func (cm *ConnectionManager) GetConnection(connectionID string) *Connection {
	cm.mutex.RLock()
	defer cm.mutex.RUnlock()
	return cm.connections[connectionID]
}

// GetProductConnections 获取产品的所有连接
func (cm *ConnectionManager) GetProductConnections(productID uint) []*Connection {
	cm.mutex.RLock()
	defer cm.mutex.RUnlock()

	connIDs, exists := cm.productConns[productID]
	if !exists {
		return nil
	}

	connections := make([]*Connection, 0, len(connIDs))
	for connID := range connIDs {
		if conn, exists := cm.connections[connID]; exists {
			connections = append(connections, conn)
		}
	}
	return connections
}

// GetUserConnections 获取用户的所有连接
func (cm *ConnectionManager) GetUserConnections(userID uint) []*Connection {
	cm.mutex.RLock()
	defer cm.mutex.RUnlock()

	connIDs, exists := cm.userConns[userID]
	if !exists {
		return nil
	}

	connections := make([]*Connection, 0, len(connIDs))
	for connID := range connIDs {
		if conn, exists := cm.connections[connID]; exists {
			connections = append(connections, conn)
		}
	}
	return connections
}

// GetAllConnections 获取所有连接
func (cm *ConnectionManager) GetAllConnections() []*Connection {
	cm.mutex.RLock()
	defer cm.mutex.RUnlock()

	connections := make([]*Connection, 0, len(cm.connections))
	for _, conn := range cm.connections {
		connections = append(connections, conn)
	}
	return connections
}

// BroadcastToProduct 向产品的所有连接广播消息
func (cm *ConnectionManager) BroadcastToProduct(productID uint, message *Message) error {
	data, err := message.Serialize()
	if err != nil {
		return fmt.Errorf("failed to serialize message: %w", err)
	}

	connections := cm.GetProductConnections(productID)
	for _, conn := range connections {
		if err := conn.Send(data); err != nil {
			// 记录错误但继续发送给其他连接
			continue
		}
		cm.incrementMessagesSent()
	}
	return nil
}

// BroadcastToUser 向用户的所有连接广播消息
func (cm *ConnectionManager) BroadcastToUser(userID uint, message *Message) error {
	data, err := message.Serialize()
	if err != nil {
		return fmt.Errorf("failed to serialize message: %w", err)
	}

	connections := cm.GetUserConnections(userID)
	for _, conn := range connections {
		if err := conn.Send(data); err != nil {
			continue
		}
		cm.incrementMessagesSent()
	}
	return nil
}

// SendToConnection 向特定连接发送消息
func (cm *ConnectionManager) SendToConnection(connectionID string, message *Message) error {
	conn := cm.GetConnection(connectionID)
	if conn == nil {
		return ErrConnectionNotFound
	}

	data, err := message.Serialize()
	if err != nil {
		return fmt.Errorf("failed to serialize message: %w", err)
	}

	if err := conn.Send(data); err != nil {
		return err
	}
	cm.incrementMessagesSent()
	return nil
}

// ConnectionStats 连接统计信息
type ConnectionStats struct {
	TotalConnections       int            `json:"total_connections"`
	ActiveConnections      int            `json:"active_connections"`
	ConnectionsByProduct   map[uint]int   `json:"connections_by_product"`
	ConnectionsByUser      map[uint]int   `json:"connections_by_user"`
	MessagesSentPerMin     int64          `json:"messages_sent_per_minute"`
	MessagesReceivedPerMin int64          `json:"messages_received_per_minute"`
	AverageLatencyMs       float64        `json:"average_latency_ms"`
	ErrorRate              float64        `json:"error_rate"`
}

// GetStats 获取连接统计信息
func (cm *ConnectionManager) GetStats() ConnectionStats {
	cm.mutex.RLock()
	defer cm.mutex.RUnlock()

	stats := ConnectionStats{
		TotalConnections:     int(cm.totalConnections),
		ActiveConnections:    len(cm.connections),
		ConnectionsByProduct: make(map[uint]int),
		ConnectionsByUser:    make(map[uint]int),
	}

	// 统计每个产品的连接数
	for productID, conns := range cm.productConns {
		stats.ConnectionsByProduct[productID] = len(conns)
	}

	// 统计每个用户的连接数
	for userID, conns := range cm.userConns {
		stats.ConnectionsByUser[userID] = len(conns)
	}

	// 计算每分钟消息数
	elapsed := time.Since(cm.lastStatsReset).Minutes()
	if elapsed > 0 {
		stats.MessagesSentPerMin = int64(float64(cm.messagesSent) / elapsed)
		stats.MessagesReceivedPerMin = int64(float64(cm.messagesReceived) / elapsed)
	}

	return stats
}

// GetProductConnectionCount 获取产品连接数
func (cm *ConnectionManager) GetProductConnectionCount(productID uint) int {
	cm.mutex.RLock()
	defer cm.mutex.RUnlock()
	if conns, exists := cm.productConns[productID]; exists {
		return len(conns)
	}
	return 0
}

// incrementMessagesSent 增加发送消息计数
func (cm *ConnectionManager) incrementMessagesSent() {
	cm.mutex.Lock()
	defer cm.mutex.Unlock()
	cm.messagesSent++
}

// IncrementMessagesReceived 增加接收消息计数
func (cm *ConnectionManager) IncrementMessagesReceived() {
	cm.mutex.Lock()
	defer cm.mutex.Unlock()
	cm.messagesReceived++
}

// ResetStats 重置统计信息
func (cm *ConnectionManager) ResetStats() {
	cm.mutex.Lock()
	defer cm.mutex.Unlock()
	cm.messagesSent = 0
	cm.messagesReceived = 0
	cm.lastStatsReset = time.Now()
}
