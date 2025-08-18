package handlers

import (
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// 初始化WebSocket广播器
func init() {
	services.GlobalWebSocketBroadcaster = BroadcastToProductConnections
}

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		// 允许所有来源，生产环境中应该更严格
		return true
	},
}

// WebSocket连接管理器
type ConnectionManager struct {
	connections map[uint]map[*websocket.Conn]bool // productID -> connections
	mutex       sync.RWMutex
}

var connManager = &ConnectionManager{
	connections: make(map[uint]map[*websocket.Conn]bool),
}

// 添加连接
func (cm *ConnectionManager) AddConnection(productID uint, conn *websocket.Conn) {
	cm.mutex.Lock()
	defer cm.mutex.Unlock()

	if cm.connections[productID] == nil {
		cm.connections[productID] = make(map[*websocket.Conn]bool)
	}
	cm.connections[productID][conn] = true

	log.Printf("WebSocket连接已添加，产品ID: %d，当前连接数: %d", productID, len(cm.connections[productID]))
}

// 移除连接
func (cm *ConnectionManager) RemoveConnection(productID uint, conn *websocket.Conn) {
	cm.mutex.Lock()
	defer cm.mutex.Unlock()

	if cm.connections[productID] != nil {
		delete(cm.connections[productID], conn)
		if len(cm.connections[productID]) == 0 {
			delete(cm.connections, productID)
		}
	}

	log.Printf("WebSocket连接已移除，产品ID: %d", productID)
}

// GetConnectionManager 获取全局连接管理器
func GetConnectionManager() *ConnectionManager {
	return connManager
}

// BroadcastToProductConnections 全局函数，用于向指定产品的所有连接广播消息
func BroadcastToProductConnections(productID uint, message interface{}) {
	connManager.BroadcastToProduct(productID, message)
}

// BroadcastScreenEvent 广播大屏事件到指定产品的所有连接
func (cm *ConnectionManager) BroadcastScreenEvent(productID uint, event map[string]interface{}) {
	cm.BroadcastToProduct(productID, event)
}

// 广播消息到指定产品的所有连接
func (cm *ConnectionManager) BroadcastToProduct(productID uint, message interface{}) {
	cm.mutex.RLock()
	defer cm.mutex.RUnlock()

	connections, exists := cm.connections[productID]
	if !exists {
		return
	}

	messageBytes, err := json.Marshal(message)
	if err != nil {
		log.Printf("序列化消息失败: %v", err)
		return
	}

	for conn := range connections {
		err := conn.WriteMessage(websocket.TextMessage, messageBytes)
		if err != nil {
			log.Printf("发送WebSocket消息失败: %v", err)
			// 连接已断开，移除它
			delete(connections, conn)
			conn.Close()
		}
	}
}

type WebSocketHandler struct {
	productService *services.ProductService
}

func NewWebSocketHandler() *WebSocketHandler {
	return &WebSocketHandler{
		productService: services.NewProductService(),
	}
}

// 指标更新消息结构
type MetricUpdateMessage struct {
	Type        string    `json:"type"`
	ProductID   uint      `json:"product_id"`
	MetricName  string    `json:"metric_name"`
	OldValue    int       `json:"old_value"`
	NewValue    int       `json:"new_value"`
	Change      int       `json:"change"`
	Timestamp   time.Time `json:"timestamp"`
	ProductName string    `json:"product_name"`
}

// WebSocket连接处理
func (h *WebSocketHandler) HandleProductWebSocket(c *gin.Context) {
	// 获取产品ID
	productIDStr := c.Param("id")
	productID, err := strconv.ParseUint(productIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	// 从查询参数获取token
	token := c.Query("token")
	if token == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Token required"})
		return
	}

	// 验证token（这里简化处理，实际应该使用JWT验证）
	// TODO: 添加proper JWT验证

	// 检查产品是否存在
	product, err := h.productService.GetProductByID(uint(productID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Product not found"})
		return
	}

	// 升级HTTP连接为WebSocket
	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		log.Printf("WebSocket升级失败: %v", err)
		return
	}
	defer conn.Close()

	// 添加连接到管理器
	connManager.AddConnection(uint(productID), conn)
	defer connManager.RemoveConnection(uint(productID), conn)

	// 发送欢迎消息
	welcomeMsg := map[string]interface{}{
		"type":         "welcome",
		"product_id":   productID,
		"product_name": product.Name,
		"message":      "WebSocket连接已建立",
		"timestamp":    time.Now(),
	}

	if err := conn.WriteJSON(welcomeMsg); err != nil {
		log.Printf("发送欢迎消息失败: %v", err)
		return
	}

	// 启动心跳检测
	go h.heartbeat(conn)

	// 监听客户端消息
	for {
		var msg map[string]interface{}
		err := conn.ReadJSON(&msg)
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseAbnormalClosure) {
				log.Printf("WebSocket错误: %v", err)
			}
			break
		}

		// 处理客户端消息
		h.handleClientMessage(uint(productID), msg)
	}
}

// 心跳检测
func (h *WebSocketHandler) heartbeat(conn *websocket.Conn) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

// 处理客户端消息
func (h *WebSocketHandler) handleClientMessage(productID uint, msg map[string]interface{}) {
	msgType, ok := msg["type"].(string)
	if !ok {
		return
	}

	switch msgType {
	case "ping":
		// 响应ping消息
		pongMsg := map[string]interface{}{
			"type":      "pong",
			"timestamp": time.Now(),
		}
		connManager.BroadcastToProduct(productID, pongMsg)
	}
}

// 模拟指标更新（用于测试）
func (h *WebSocketHandler) SimulateMetricUpdate(c *gin.Context) {
	productIDStr := c.Param("id")
	productID, err := strconv.ParseUint(productIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	// 获取产品信息
	product, err := h.productService.GetProductByID(uint(productID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Product not found"})
		return
	}

	// 模拟GitHub stars增加
	oldValue := 128
	change := 1
	newValue := oldValue + change

	updateMsg := MetricUpdateMessage{
		Type:        "metric_update",
		ProductID:   uint(productID),
		MetricName:  "github_stars",
		OldValue:    oldValue,
		NewValue:    newValue,
		Change:      change,
		Timestamp:   time.Now(),
		ProductName: product.Name,
	}

	// 广播更新消息
	connManager.BroadcastToProduct(uint(productID), updateMsg)

	c.JSON(http.StatusOK, gin.H{
		"message": "Metric update simulated",
		"data":    updateMsg,
	})
}

// 获取连接状态
func (h *WebSocketHandler) GetConnectionStatus(c *gin.Context) {
	connManager.mutex.RLock()
	defer connManager.mutex.RUnlock()

	status := make(map[string]interface{})
	for productID, connections := range connManager.connections {
		status[strconv.Itoa(int(productID))] = len(connections)
	}

	c.JSON(http.StatusOK, gin.H{
		"connections": status,
		"total":       len(connManager.connections),
	})
}
