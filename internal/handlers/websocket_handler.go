package handlers

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/websocket"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/auth"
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
	// 大屏事件、指标更新、错误与 Token 过期属于「丢了就丢动作」，不做节流，
	// 一次 celebration 被限流吞掉等于用户根本没听到。
	switch messageType {
	case "screen_event", "metric_update", "error", "token_expired":
		return true
	}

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

// Forget 连接断开时清掉该连接的节流记录，避免 map 随连接数无限增长。
func (t *MessageThrottler) Forget(connectionID string) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	for key := range t.lastSent {
		if strings.HasPrefix(key, connectionID+":") {
			delete(t.lastSent, key)
		}
	}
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
	runCleanupLoop(1*time.Minute, h.msgQueue.Cleanup, nil)
}

func (h *WebSocketHandler) startRateLimiterCleanup() {
	runCleanupLoop(5*time.Minute, h.rateLimiter.Cleanup, nil)
}

// runCleanupLoop 周期性执行 cleanup；stop 为 nil 时永久运行。
func runCleanupLoop(interval time.Duration, cleanup func(), stop <-chan struct{}) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			cleanup()
		case <-stop:
			return
		}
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

	// 校验 JWT：此前这里只判非空、并把 userID 固定为 1，任何非空字符串都能订阅
	// 任意产品的实时数据。现在必须解出真实用户，并确认其对目标产品有访问权。
	claims, err := auth.ParseToken(token)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": "Invalid or expired token",
			"code":  websocket.ErrorCodeInvalidToken,
		})
		return
	}
	userID := claims.UserID

	// 检查产品是否存在
	product, err := h.productService.GetProductByID(uint(productID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"error": "Product not found",
			"code":  websocket.ErrorCodeProductNotFound,
		})
		return
	}

	// 产品存在性不能替代读权限：非成员/非 owner 不允许订阅。
	if !h.productService.IsUserProductMember(uint(productID), userID) &&
		!h.productService.IsUserProductOwner(uint(productID), userID) {
		c.JSON(http.StatusForbidden, gin.H{
			"error": "Access denied to this product",
			"code":  websocket.ErrorCodeInvalidToken,
		})
		return
	}
	_ = product

	// 与 HTTP /api/products/:id/dashboard-metrics 共用同一个判定：所有者关掉公开大屏后，
	// 这块屏的两个入口必须一起下线。放在 upgrade 之前拒绝，客户端拿到的是明确的 403，
	// 而不是「连接建立成功、却永远收不到数据」。
	if err := services.DashboardAccess(uint(productID)); err != nil {
		if errors.Is(err, services.ErrDashboardNotPublic) {
			c.JSON(http.StatusForbidden, gin.H{
				"error": "Public dashboard is closed for this product",
				"code":  websocket.ErrorCodePermissionDenied,
			})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to check dashboard access",
			"code":  websocket.ErrorCodeInternalError,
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
		h.throttler.Forget(connection.ID)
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
		"connections":       stats.ConnectionsByProduct,
		"total":             stats.ActiveConnections,
		"total_connections": stats.TotalConnections,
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
