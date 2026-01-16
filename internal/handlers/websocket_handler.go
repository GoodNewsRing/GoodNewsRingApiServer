package handlers

import (
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/websocket"
	"github.com/gin-gonic/gin"
	ws "github.com/gorilla/websocket"
)

var upgrader = ws.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		return true
	},
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
}

// WebSocketHandler WebSocket处理器
type WebSocketHandler struct {
	productService *services.ProductService
	connManager    *websocket.ConnectionManager
	subManager     *websocket.SubscriptionManager
	heartbeat      *websocket.HeartbeatService
	msgQueue       *websocket.MessageQueue
	rateLimiter    *websocket.RateLimiter
	stats          *websocket.StatsCollector
	throttler      *MessageThrottler
	mutex          sync.RWMutex
}

// MessageThrottler 消息节流器
type MessageThrottler struct {
	lastSent map[string]time.Time
	limit    time.Duration
	mutex    sync.RWMutex
}

func NewMessageThrottler(limit time.Duration) *MessageThrottler {
	return &MessageThrottler{
		lastSent: make(map[string]time.Time),
		limit:    limit,
	}
}

func (t *MessageThrottler) Allow(connectionID, messageType string) bool {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	key := connectionID + ":" + messageType
	lastTime, exists := t.lastSent[key]
	now := time.Now()
	if !exists || now.Sub(lastTime) >= t.limit {
		t.lastSent[key] = now
		return true
	}
	return false
}


var globalWSHandler *WebSocketHandler
var wsHandlerOnce sync.Once

func GetGlobalWebSocketHandler() *WebSocketHandler {
	wsHandlerOnce.Do(func() {
		globalWSHandler = newWebSocketHandler()
	})
	return globalWSHandler
}

func newWebSocketHandler() *WebSocketHandler {
	connConfig := websocket.DefaultConnectionManagerConfig()
	connManager := websocket.NewConnectionManager(connConfig)
	subManager := websocket.NewSubscriptionManager()
	heartbeatConfig := websocket.DefaultHeartbeatConfig()
	heartbeat := websocket.NewHeartbeatService(connManager, heartbeatConfig)
	msgQueueConfig := websocket.DefaultMessageQueueConfig()
	msgQueue := websocket.NewMessageQueue(msgQueueConfig)
	rateLimiterConfig := websocket.DefaultRateLimiterConfig()
	rateLimiter := websocket.NewRateLimiter(rateLimiterConfig)
	stats := websocket.NewStatsCollector(connManager, subManager, msgQueue, rateLimiter)
	throttler := NewMessageThrottler(100 * time.Millisecond)

	handler := &WebSocketHandler{
		productService: services.NewProductService(),
		connManager:    connManager,
		subManager:     subManager,
		heartbeat:      heartbeat,
		msgQueue:       msgQueue,
		rateLimiter:    rateLimiter,
		stats:          stats,
		throttler:      throttler,
	}
	heartbeat.Start()
	go handler.startQueueCleanup()
	go handler.startRateLimiterCleanup()
	services.GlobalWebSocketBroadcaster = handler.BroadcastToProductConnections
	return handler
}

func NewWebSocketHandler() *WebSocketHandler {
	return GetGlobalWebSocketHandler()
}

func (h *WebSocketHandler) startQueueCleanup() {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		h.msgQueue.Cleanup()
	}
}

func (h *WebSocketHandler) startRateLimiterCleanup() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		h.rateLimiter.Cleanup()
	}
}


// HandleProductWebSocket WebSocket连接处理
func (h *WebSocketHandler) HandleProductWebSocket(c *gin.Context) {
	productIDStr := c.Param("id")
	productID, err := strconv.ParseUint(productIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	// 获取客户端IP
	clientIP := c.ClientIP()

	// 速率限制检查
	if !h.rateLimiter.Allow(clientIP) {
		c.JSON(http.StatusTooManyRequests, gin.H{
			"error": "Rate limit exceeded",
			"code":  websocket.ErrorCodeRateLimitExceeded,
		})
		return
	}

	// 从查询参数获取token
	token := c.Query("token")
	if token == "" {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": "Token required",
			"code":  websocket.ErrorCodeInvalidToken,
		})
		return
	}

	// TODO: 添加JWT验证，获取userID
	// 目前简化处理，使用固定userID
	var userID uint = 1

	// 检查产品是否存在
	product, err := h.productService.GetProductByID(uint(productID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"error": "Product not found",
			"code":  websocket.ErrorCodeProductNotFound,
		})
		return
	}

	// 升级HTTP连接为WebSocket
	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		log.Printf("WebSocket upgrade failed: %v", err)
		return
	}

	// 添加连接到管理器
	connection, err := h.connManager.AddConnection(conn, userID, uint(productID))
	if err != nil {
		log.Printf("Failed to add connection: %v", err)
		errMsg := websocket.NewErrorMessage(
			websocket.ErrorCodeConnectionLimit,
			"Connection limit exceeded",
			nil,
		)
		data, _ := errMsg.Serialize()
		conn.WriteMessage(ws.TextMessage, data)
		conn.Close()
		return
	}

	// 发送连接确认消息
	ackMsg := websocket.NewConnectionAckMessage(
		connection.ID,
		int(h.heartbeat.GetConfig().PingInterval.Seconds()),
		100,
	)
	if err := h.connManager.SendToConnection(connection.ID, ackMsg); err != nil {
		log.Printf("Failed to send connection ack: %v", err)
	}

	// 自动订阅产品
	sub, _ := h.subManager.Subscribe(connection.ID, websocket.SubTypeProduct, uint(productID))
	if sub != nil {
		connection.AddSubscription(sub.ID)
		subAck := websocket.NewSubscriptionAckMessage(sub.ID, string(websocket.SubTypeProduct), uint(productID))
		h.connManager.SendToConnection(connection.ID, subAck)
	}

	// 重放缓冲的消息
	h.replayQueuedMessages(connection.ID)

	log.Printf("WebSocket connected: %s, product: %s (%d)", connection.ID, product.Name, productID)

	// 启动消息发送协程
	go h.writePump(connection)

	// 监听客户端消息
	h.readPump(connection, uint(productID))
}


// writePump 消息发送协程
func (h *WebSocketHandler) writePump(connection *websocket.Connection) {
	defer func() {
		h.connManager.RemoveConnection(connection.ID)
		h.subManager.CleanupConnection(connection.ID)
	}()

	for {
		select {
		case message, ok := <-connection.SendChan:
			if !ok {
				connection.Conn.WriteMessage(ws.CloseMessage, []byte{})
				return
			}

			if err := connection.Conn.WriteMessage(ws.TextMessage, message); err != nil {
				log.Printf("Write error: %v", err)
				return
			}
			h.stats.RecordMessageSent()

		case <-connection.Done:
			return
		}
	}
}

// readPump 消息接收协程
func (h *WebSocketHandler) readPump(connection *websocket.Connection, productID uint) {
	defer func() {
		h.connManager.RemoveConnection(connection.ID)
		h.subManager.CleanupConnection(connection.ID)
		
		// 将未发送的消息加入队列
		h.queuePendingMessages(connection.ID)
	}()

	connection.Conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	connection.Conn.SetPongHandler(func(string) error {
		connection.Conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})

	for {
		_, message, err := connection.Conn.ReadMessage()
		if err != nil {
			if ws.IsUnexpectedCloseError(err, ws.CloseGoingAway, ws.CloseAbnormalClosure) {
				log.Printf("Read error: %v", err)
			}
			break
		}

		h.stats.RecordMessageReceived()
		h.connManager.IncrementMessagesReceived()

		// 解析消息
		msg, err := websocket.ParseMessage(message)
		if err != nil {
			log.Printf("Failed to parse message: %v", err)
			h.stats.RecordError()
			errMsg := websocket.NewErrorMessage(
				websocket.ErrorCodeInvalidMessageFormat,
				"Invalid message format",
				nil,
			)
			h.connManager.SendToConnection(connection.ID, errMsg)
			continue
		}

		// 处理消息
		h.handleMessage(connection, msg, productID)
	}
}

// handleMessage 处理客户端消息
func (h *WebSocketHandler) handleMessage(connection *websocket.Connection, msg *websocket.Message, productID uint) {
	switch msg.Type {
	case websocket.MessageTypeHeartbeatPong:
		h.heartbeat.HandlePong(connection.ID)

	case websocket.MessageTypeSubscribe:
		h.handleSubscribe(connection, msg)

	case websocket.MessageTypeUnsubscribe:
		h.handleUnsubscribe(connection, msg)

	case websocket.MessageTypeMessageAck:
		// 处理消息确认
		log.Printf("Message ack received: %s", msg.MessageID)

	default:
		log.Printf("Unknown message type: %s", msg.Type)
	}
}

// handleSubscribe 处理订阅请求
func (h *WebSocketHandler) handleSubscribe(connection *websocket.Connection, msg *websocket.Message) {
	subTypeStr, ok := msg.Payload["subscription_type"].(string)
	if !ok {
		errMsg := websocket.NewErrorMessage(
			websocket.ErrorCodeInvalidMessageFormat,
			"Invalid subscription_type",
			nil,
		)
		h.connManager.SendToConnection(connection.ID, errMsg)
		return
	}

	targetIDFloat, ok := msg.Payload["target_id"].(float64)
	if !ok {
		errMsg := websocket.NewErrorMessage(
			websocket.ErrorCodeInvalidMessageFormat,
			"Invalid target_id",
			nil,
		)
		h.connManager.SendToConnection(connection.ID, errMsg)
		return
	}
	targetID := uint(targetIDFloat)

	subType := websocket.SubscriptionType(subTypeStr)
	sub, err := h.subManager.Subscribe(connection.ID, subType, targetID)
	if err != nil {
		log.Printf("Subscription failed: %v", err)
		errMsg := websocket.NewErrorMessage(
			websocket.ErrorCodeSubscriptionFailed,
			"Subscription failed",
			map[string]interface{}{"error": err.Error()},
		)
		h.connManager.SendToConnection(connection.ID, errMsg)
		return
	}

	connection.AddSubscription(sub.ID)
	ackMsg := websocket.NewSubscriptionAckMessage(sub.ID, string(subType), targetID)
	h.connManager.SendToConnection(connection.ID, ackMsg)
	log.Printf("Subscription created: %s for connection %s", sub.ID, connection.ID)
}

// handleUnsubscribe 处理取消订阅请求
func (h *WebSocketHandler) handleUnsubscribe(connection *websocket.Connection, msg *websocket.Message) {
	subscriptionID, ok := msg.Payload["subscription_id"].(string)
	if !ok {
		errMsg := websocket.NewErrorMessage(
			websocket.ErrorCodeInvalidMessageFormat,
			"Invalid subscription_id",
			nil,
		)
		h.connManager.SendToConnection(connection.ID, errMsg)
		return
	}

	if err := h.subManager.Unsubscribe(subscriptionID); err != nil {
		log.Printf("Unsubscribe failed: %v", err)
		return
	}

	connection.RemoveSubscription(subscriptionID)
	log.Printf("Unsubscribed: %s from connection %s", subscriptionID, connection.ID)
}

// replayQueuedMessages 重放缓冲的消息
func (h *WebSocketHandler) replayQueuedMessages(connectionID string) {
	messages := h.msgQueue.Dequeue(connectionID)
	if len(messages) == 0 {
		return
	}

	log.Printf("Replaying %d queued messages for connection %s", len(messages), connectionID)
	for _, qm := range messages {
		if err := h.connManager.SendToConnection(connectionID, qm.Message); err != nil {
			log.Printf("Failed to replay message: %v", err)
			// 重新入队
			h.msgQueue.Enqueue(connectionID, qm.Message)
		}
	}
}

// queuePendingMessages 将待发送消息加入队列
func (h *WebSocketHandler) queuePendingMessages(connectionID string) {
	connection := h.connManager.GetConnection(connectionID)
	if connection == nil {
		return
	}

	// 从发送通道中取出未发送的消息
	for {
		select {
		case data := <-connection.SendChan:
			msg, err := websocket.ParseMessage(data)
			if err != nil {
				continue
			}
			h.msgQueue.Enqueue(connectionID, msg)
		default:
			return
		}
	}
}

// BroadcastToProductConnections 向产品的所有连接广播消息
func (h *WebSocketHandler) BroadcastToProductConnections(productID uint, message interface{}) {
	// 将旧格式消息转换为新格式
	var msg *websocket.Message
	
	switch v := message.(type) {
	case map[string]interface{}:
		msgType, _ := v["type"].(string)
		if msgType == "" {
			msgType = "metric_update"
		}
		msg = websocket.NewMessage(websocket.MessageType(msgType), v)
	case *websocket.Message:
		msg = v
	default:
		// 尝试序列化为JSON
		data, err := json.Marshal(message)
		if err != nil {
			log.Printf("Failed to marshal message: %v", err)
			return
		}
		var payload map[string]interface{}
		if err := json.Unmarshal(data, &payload); err != nil {
			log.Printf("Failed to unmarshal message: %v", err)
			return
		}
		msg = websocket.NewMessage(websocket.MessageTypeMetricUpdate, payload)
	}

	// 使用节流器
	connections := h.connManager.GetProductConnections(productID)
	for _, conn := range connections {
		if h.throttler.Allow(conn.ID, string(msg.Type)) {
			if err := h.connManager.SendToConnection(conn.ID, msg); err != nil {
				log.Printf("Failed to send message to %s: %v", conn.ID, err)
				// 消息入队
				h.msgQueue.Enqueue(conn.ID, msg)
			}
		}
	}
}


// GetConnectionStatus 获取连接状态（兼容旧接口）
func (h *WebSocketHandler) GetConnectionStatus(c *gin.Context) {
	stats := h.connManager.GetStats()
	
	c.JSON(http.StatusOK, gin.H{
		"connections":         stats.ConnectionsByProduct,
		"total":              stats.ActiveConnections,
		"total_connections":  stats.TotalConnections,
	})
}

// SimulateMetricUpdate 模拟指标更新（兼容旧接口）
func (h *WebSocketHandler) SimulateMetricUpdate(c *gin.Context) {
	productIDStr := c.Param("id")
	productID, err := strconv.ParseUint(productIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	product, err := h.productService.GetProductByID(uint(productID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Product not found"})
		return
	}

	// 创建指标更新消息
	updateMsg := websocket.NewMetricUpdateMessage(websocket.MetricUpdatePayload{
		MetricID:      1,
		MetricName:    "github_stars",
		OldValue:      128,
		NewValue:      129,
		Change:        1,
		ChangePercent: 0.78,
		ProductID:     uint(productID),
	})

	// 广播消息
	h.connManager.BroadcastToProduct(uint(productID), updateMsg)

	c.JSON(http.StatusOK, gin.H{
		"message":      "Metric update simulated",
		"product_name": product.Name,
		"data":         updateMsg,
	})
}

// GetWebSocketStats 获取WebSocket统计信息（新接口）
func (h *WebSocketHandler) GetWebSocketStats(c *gin.Context) {
	stats := h.stats.GetStats()
	
	// 检查错误率
	if h.stats.CheckErrorRate(10.0) {
		log.Printf("WARNING: Error rate exceeded 10%% - Current: %.2f%%", stats.ErrorRate)
	}
	
	c.JSON(http.StatusOK, stats)
}
