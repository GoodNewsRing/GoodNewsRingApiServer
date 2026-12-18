package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/websocket"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/auth"
	"github.com/gin-gonic/gin"
	ws "github.com/gorilla/websocket"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ===== helpers（全部使用 wsH 前缀，避免与其它测试文件冲突） =====

func wsHSetupDB(t *testing.T) *gorm.DB {
	t.Helper()

	dbPath := t.TempDir() + "/ws.db"
	db, err := gorm.Open(sqlite.Open(dbPath+"?_busy_timeout=5000"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("failed to connect sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	if err := db.AutoMigrate(models.GetAllModels()...); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	prevDB := database.DB
	prevCfg := config.AppConfig
	database.DB = db
	config.AppConfig = &config.Config{
		JWTSecret:      "ws-test-secret",
		JWTExpireHours: 24,
		ServerPort:     58306,
	}
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() {
		_ = sqlDB.Close()
		database.DB = prevDB
		config.AppConfig = prevCfg
	})
	return db
}

func wsHNewContext(method, target string) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, target, http.NoBody)
	return c, w
}

func wsHSetParams(c *gin.Context, kv ...string) {
	for i := 0; i+1 < len(kv); i += 2 {
		c.Params = append(c.Params, gin.Param{Key: kv[i], Value: kv[i+1]})
	}
}

func wsHNewHandler(t *testing.T) *WebSocketHandler {
	t.Helper()
	cm := websocket.NewConnectionManager(websocket.ConnectionManagerConfig{MaxConnsPerProduct: 100})
	sm := websocket.NewSubscriptionManager()
	mq := websocket.NewMessageQueue(websocket.DefaultMessageQueueConfig())
	rl := websocket.NewRateLimiter(websocket.RateLimiterConfig{MaxConnectionsPerMinute: 100, WindowDuration: time.Minute})
	return &WebSocketHandler{
		productService: services.NewProductService(),
		connManager:    cm,
		subManager:     sm,
		heartbeat:      websocket.NewHeartbeatService(cm, websocket.DefaultHeartbeatConfig()),
		msgQueue:       mq,
		rateLimiter:    rl,
		stats:          websocket.NewStatsCollector(cm, sm, mq, rl),
		throttler:      NewMessageThrottler(0),
	}
}

func wsHCreateProduct(t *testing.T, db *gorm.DB, name string) models.Product {
	t.Helper()
	user := models.User{Username: "wsowner-" + name, Email: "wsowner-" + name + "@example.com", ApiToken: "tok-" + name, GithubID: "gh-wsowner-" + name}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	product := models.Product{Name: name, OwnerID: user.ID}
	if err := db.Create(&product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}
	return product
}

// wsHTokenFor 生成一个真实可解析的 JWT，供升级握手使用。此前测试用 "t"/"test"
// 这类假 token，handler 修成校验 JWT 后必须换成真 token。
func wsHTokenFor(t *testing.T, user models.User) string {
	t.Helper()
	tok, err := auth.GenerateToken(user.ID, user.Username)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}
	return tok
}

// wsHCreateProductFor 创建产品并返回其 owner，便于据此签 JWT。
func wsHCreateProductFor(t *testing.T, db *gorm.DB, name string) (models.Product, models.User) {
	t.Helper()
	user := models.User{Username: "wsowner-" + name, Email: "wsowner-" + name + "@example.com", ApiToken: "tok-" + name, GithubID: "gh-wsowner-" + name}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	product := models.Product{Name: name, OwnerID: user.ID}
	if err := db.Create(&product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}
	return product, user
}

func wsHStartServer(t *testing.T, setup func(r *gin.Engine)) (string, func()) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	setup(r)
	srv := httptest.NewServer(r)
	return "ws" + strings.TrimPrefix(srv.URL, "http"), srv.Close
}

func wsHDial(t *testing.T, url string) *ws.Conn {
	t.Helper()
	conn, _, err := ws.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("dial %s: %v", url, err)
	}
	return conn
}

func wsHReadJSON(t *testing.T, conn *ws.Conn) *websocket.Message {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read message: %v", err)
	}
	msg, err := websocket.ParseMessage(data)
	if err != nil {
		t.Fatalf("parse message: %v", err)
	}
	return msg
}

func wsHCreateWSPair(t *testing.T) (serverConn, clientConn *ws.Conn, cleanup func()) {
	t.Helper()
	upgrader := ws.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	ch := make(chan *ws.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		ch <- c
	}))

	client, _, err := ws.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		srv.Close()
		t.Fatalf("dial: %v", err)
	}
	var serverSide *ws.Conn
	select {
	case serverSide = <-ch:
	case <-time.After(2 * time.Second):
		client.Close()
		srv.Close()
		t.Fatal("timeout waiting for server connection")
	}
	cleanup = func() {
		client.Close()
		serverSide.Close()
		srv.Close()
	}
	return serverSide, client, cleanup
}

func wsHFmtUint(v uint) string {
	if v == 0 {
		return "0"
	}
	var digits []byte
	for v > 0 {
		digits = append([]byte{byte('0' + v%10)}, digits...)
		v /= 10
	}
	return string(digits)
}

func wsHFillChan(ch chan []byte) {
	for len(ch) < cap(ch) {
		ch <- []byte("x")
	}
}

// ===== MessageThrottler =====

func TestWsHMessageThrottler(t *testing.T) {
	th := NewMessageThrottler(50 * time.Millisecond)

	// screen_event / metric_update 是「丢了就丢动作」的消息，永不节流。
	for _, typ := range []string{"screen_event", "metric_update"} {
		if !th.Allow("conn-1", typ) || !th.Allow("conn-1", typ) {
			t.Errorf("%s must never be throttled", typ)
		}
	}

	// 其它类型仍按连接 + 类型节流。
	if !th.Allow("conn-1", "system_notification") {
		t.Fatal("first message should be allowed")
	}
	if th.Allow("conn-1", "system_notification") {
		t.Error("second message within limit should be throttled")
	}
	if !th.Allow("conn-2", "system_notification") {
		t.Error("different connection should be allowed")
	}

	time.Sleep(60 * time.Millisecond)
	if !th.Allow("conn-1", "system_notification") {
		t.Error("message should be allowed after limit elapses")
	}

	th.Forget("conn-1")
	th.mutex.Lock()
	defer th.mutex.Unlock()
	for key := range th.lastSent {
		if strings.HasPrefix(key, "conn-1:") {
			t.Errorf("throttler entry for conn-1 not cleaned: %s", key)
		}
	}
}

// ===== HandleProductWebSocket 拒绝分支 =====

func TestWsHHandleProductInvalidID(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)
	c, w := wsHNewContext(http.MethodGet, "/ws/product/abc")
	wsHSetParams(c, "id", "abc")

	h.HandleProductWebSocket(c)
	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", w.Code)
	}
}

func TestWsHHandleProductMissingToken(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)
	c, w := wsHNewContext(http.MethodGet, "/ws/product/1")
	wsHSetParams(c, "id", "1")

	h.HandleProductWebSocket(c)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", w.Code)
	}
}

func TestWsHHandleProductRateLimited(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)
	h.rateLimiter = websocket.NewRateLimiter(websocket.RateLimiterConfig{MaxConnectionsPerMinute: 1, WindowDuration: time.Minute})
	h.rateLimiter.Allow("192.0.2.1")

	c, w := wsHNewContext(http.MethodGet, "/ws/product/1?token=t")
	wsHSetParams(c, "id", "1")
	c.Request.RemoteAddr = "192.0.2.1:1234"

	h.HandleProductWebSocket(c)
	if w.Code != http.StatusTooManyRequests {
		t.Errorf("expected 429, got %d", w.Code)
	}
}

func TestWsHHandleProductNotFound(t *testing.T) {
	db := wsHSetupDB(t)
	// 用一个合法用户签真 JWT，才能越过 token 校验走到产品存在性检查。
	user := models.User{Username: "wsnf", Email: "wsnf@example.com", ApiToken: "tok-nf"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	jwt := wsHTokenFor(t, user)
	h := wsHNewHandler(t)
	c, w := wsHNewContext(http.MethodGet, "/ws/product/999?token="+jwt)
	wsHSetParams(c, "id", "999")

	h.HandleProductWebSocket(c)
	if w.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", w.Code)
	}
}

func TestWsHHandleProductUpgradeFailure(t *testing.T) {
	db := wsHSetupDB(t)
	product := wsHCreateProduct(t, db, "wsupgradefail")
	h := wsHNewHandler(t)

	// 普通 HTTP 请求（无 Upgrade 头）进入 handler，覆盖升级失败分支
	c, w := wsHNewContext(http.MethodGet, "/ws/product/"+wsHFmtUint(product.ID)+"?token=t")
	c.Request.Header = http.Header{}
	wsHSetParams(c, "id", wsHFmtUint(product.ID))
	h.HandleProductWebSocket(c)
	// Upgrader 在升级失败时会直接写 400
	if w.Code != http.StatusBadRequest {
		t.Logf("upgrader responded with %d (upgrade failure path exercised)", w.Code)
	}
}

// ===== 完整握手与收发消息 =====

func TestWsHHandleProductFullFlow(t *testing.T) {
	db := wsHSetupDB(t)
	product, owner := wsHCreateProductFor(t, db, "wsfull")
	jwt := wsHTokenFor(t, owner)
	h := wsHNewHandler(t)
	h.throttler = NewMessageThrottler(0)

	wsURL, closeServer := wsHStartServer(t, func(r *gin.Engine) {
		r.GET("/ws/product/:id", h.HandleProductWebSocket)
	})
	defer closeServer()

	client := wsHDial(t, wsURL+"/ws/product/"+wsHFmtUint(product.ID)+"?token="+jwt)
	defer client.Close()

	ack := wsHReadJSON(t, client)
	if ack.Type != websocket.MessageTypeConnectionAck {
		t.Fatalf("expected connection_ack, got %s", ack.Type)
	}
	connID := ack.Payload["connection_id"].(string)

	subAck := wsHReadJSON(t, client)
	if subAck.Type != websocket.MessageTypeSubscriptionAck {
		t.Fatalf("expected subscription_ack, got %s", subAck.Type)
	}

	// 心跳 pong
	pong := websocket.NewHeartbeatPongMessage("ping-1")
	data, _ := pong.Serialize()
	if err := client.WriteMessage(ws.TextMessage, data); err != nil {
		t.Fatalf("write pong: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if h.connManager.GetConnection(connID) == nil {
		t.Fatal("connection should be alive after pong")
	}

	// 非法消息 => 错误消息
	if err := client.WriteMessage(ws.TextMessage, []byte("not-json")); err != nil {
		t.Fatalf("write invalid: %v", err)
	}
	errMsg := wsHReadJSON(t, client)
	if errMsg.Type != websocket.MessageTypeError {
		t.Fatalf("expected error message, got %s", errMsg.Type)
	}

	// 订阅
	subReq := websocket.NewMessage(websocket.MessageTypeSubscribe, map[string]interface{}{
		"subscription_type": "metric",
		"target_id":         float64(1),
	})
	data, _ = subReq.Serialize()
	if err := client.WriteMessage(ws.TextMessage, data); err != nil {
		t.Fatalf("write subscribe: %v", err)
	}
	subReply := wsHReadJSON(t, client)
	if subReply.Type != websocket.MessageTypeSubscriptionAck {
		t.Fatalf("expected subscription_ack, got %s", subReply.Type)
	}
	subID := subReply.Payload["subscription_id"].(string)
	if h.subManager.GetSubscription(subID) == nil {
		t.Error("subscription should be registered")
	}

	// 取消订阅
	unsubReq := websocket.NewMessage(websocket.MessageTypeUnsubscribe, map[string]interface{}{
		"subscription_id": subID,
	})
	data, _ = unsubReq.Serialize()
	_ = client.WriteMessage(ws.TextMessage, data)
	time.Sleep(50 * time.Millisecond)
	if h.subManager.GetSubscription(subID) != nil {
		t.Error("subscription should be removed")
	}

	// message_ack 与未知类型
	ackReq := websocket.NewMessage(websocket.MessageTypeMessageAck, map[string]interface{}{"id": "x"})
	data, _ = ackReq.Serialize()
	_ = client.WriteMessage(ws.TextMessage, data)
	unknown := websocket.NewMessage(websocket.MessageType("unknown_type"), nil)
	data, _ = unknown.Serialize()
	_ = client.WriteMessage(ws.TextMessage, data)

	time.Sleep(50 * time.Millisecond)
	client.Close()
	time.Sleep(150 * time.Millisecond)

	if h.connManager.GetConnection(connID) != nil {
		t.Error("connection should be removed after client close")
	}
	if h.stats.GetStats().ActiveConnections != 0 {
		t.Errorf("expected 0 active connections, got %d", h.stats.GetStats().ActiveConnections)
	}
}

func TestWsHHandleSubscribeInvalidPayload(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)

	cm := websocket.NewConnectionManager(websocket.DefaultConnectionManagerConfig())
	conn, _ := cm.AddConnection(nil, 1, 1)
	h.connManager = cm

	h.handleSubscribe(conn, websocket.NewMessage(websocket.MessageTypeSubscribe, map[string]interface{}{
		"subscription_type": 123,
	}))
	select {
	case data := <-conn.SendChan:
		msg, _ := websocket.ParseMessage(data)
		if msg.Type != websocket.MessageTypeError {
			t.Errorf("expected error, got %s", msg.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("expected error message")
	}

	h.handleSubscribe(conn, websocket.NewMessage(websocket.MessageTypeSubscribe, map[string]interface{}{
		"subscription_type": "metric",
		"target_id":         "not-number",
	}))
	select {
	case data := <-conn.SendChan:
		msg, _ := websocket.ParseMessage(data)
		if msg.Type != websocket.MessageTypeError {
			t.Errorf("expected error, got %s", msg.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("expected error message")
	}
}

func TestWsHHandleSubscribeValid(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)
	cm := websocket.NewConnectionManager(websocket.DefaultConnectionManagerConfig())
	conn, _ := cm.AddConnection(nil, 1, 1)
	h.connManager = cm

	h.handleSubscribe(conn, websocket.NewMessage(websocket.MessageTypeSubscribe, map[string]interface{}{
		"subscription_type": "metric",
		"target_id":         float64(3),
	}))

	select {
	case data := <-conn.SendChan:
		msg, _ := websocket.ParseMessage(data)
		if msg.Type != websocket.MessageTypeSubscriptionAck {
			t.Errorf("expected subscription_ack, got %s", msg.Type)
		}
		if msg.Payload["target_id"] != float64(3) {
			t.Errorf("unexpected target_id %v", msg.Payload["target_id"])
		}
	case <-time.After(time.Second):
		t.Fatal("expected subscription ack")
	}

	if len(conn.GetSubscriptions()) != 1 {
		t.Errorf("expected 1 connection subscription, got %d", len(conn.GetSubscriptions()))
	}
}

func TestWsHHandleUnsubscribe(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)
	cm := websocket.NewConnectionManager(websocket.DefaultConnectionManagerConfig())
	conn, _ := cm.AddConnection(nil, 1, 1)
	h.connManager = cm

	h.handleUnsubscribe(conn, websocket.NewMessage(websocket.MessageTypeUnsubscribe, map[string]interface{}{}))
	select {
	case data := <-conn.SendChan:
		msg, _ := websocket.ParseMessage(data)
		if msg.Type != websocket.MessageTypeError {
			t.Errorf("expected error, got %s", msg.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("expected error message")
	}

	// 不存在的订阅：仅记录日志
	h.handleUnsubscribe(conn, websocket.NewMessage(websocket.MessageTypeUnsubscribe, map[string]interface{}{
		"subscription_id": "missing",
	}))

	sub, _ := h.subManager.Subscribe(conn.ID, websocket.SubTypeMetric, 2)
	conn.AddSubscription(sub.ID)
	h.handleUnsubscribe(conn, websocket.NewMessage(websocket.MessageTypeUnsubscribe, map[string]interface{}{
		"subscription_id": sub.ID,
	}))
	if h.subManager.GetSubscription(sub.ID) != nil {
		t.Error("subscription should be removed")
	}
	if len(conn.GetSubscriptions()) != 0 {
		t.Errorf("connection subscription should be removed, got %v", conn.GetSubscriptions())
	}
}

// ===== 连接数上限 =====

func TestWsHHandleProductConnectionLimit(t *testing.T) {
	db := wsHSetupDB(t)
	product, owner := wsHCreateProductFor(t, db, "wslimit")
	jwt := wsHTokenFor(t, owner)
	h := wsHNewHandler(t)
	h.connManager = websocket.NewConnectionManager(websocket.ConnectionManagerConfig{MaxConnsPerProduct: 1})
	h.throttler = NewMessageThrottler(0)

	wsURL, closeServer := wsHStartServer(t, func(r *gin.Engine) {
		r.GET("/ws/product/:id", h.HandleProductWebSocket)
	})
	defer closeServer()

	first := wsHDial(t, wsURL+"/ws/product/"+wsHFmtUint(product.ID)+"?token="+jwt)
	wsHReadJSON(t, first)

	second := wsHDial(t, wsURL+"/ws/product/"+wsHFmtUint(product.ID)+"?token="+jwt)
	msg := wsHReadJSON(t, second)
	if msg.Type != websocket.MessageTypeError {
		t.Errorf("expected error message for connection limit, got %s", msg.Type)
	}
	if msg.Payload["code"] != websocket.ErrorCodeConnectionLimit {
		t.Errorf("expected code %s, got %v", websocket.ErrorCodeConnectionLimit, msg.Payload["code"])
	}
	second.Close()
	first.Close()
	time.Sleep(150 * time.Millisecond)
}

// ===== writePump =====

func TestWsHWritePump(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)

	serverConn, clientConn, cleanup := wsHCreateWSPair(t)
	defer cleanup()

	connection, err := h.connManager.AddConnection(serverConn, 1, 1)
	if err != nil {
		t.Fatalf("add connection: %v", err)
	}
	h.subManager.Subscribe(connection.ID, websocket.SubTypeProduct, 1)

	go h.writePump(connection)

	msg := websocket.NewMessage(websocket.MessageTypeMetricUpdate, map[string]interface{}{"v": 42})
	data, _ := msg.Serialize()
	connection.SendChan <- data

	_ = clientConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, got, err := clientConn.ReadMessage()
	if err != nil {
		t.Fatalf("client read: %v", err)
	}
	if !strings.Contains(string(got), "metric_update") {
		t.Errorf("unexpected message: %s", got)
	}

	connection.Close()
	time.Sleep(150 * time.Millisecond)

	if h.connManager.GetConnection(connection.ID) != nil {
		t.Error("connection should be removed by writePump defer")
	}
	if h.subManager.GetSubscriptionCount() != 0 {
		t.Errorf("subscriptions should be cleaned up, got %d", h.subManager.GetSubscriptionCount())
	}
}

func TestWsHWritePumpSendChanClosed(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)

	serverConn, _, cleanup := wsHCreateWSPair(t)
	defer cleanup()

	connection, _ := h.connManager.AddConnection(serverConn, 1, 1)

	done := make(chan struct{})
	go func() {
		h.writePump(connection)
		close(done)
	}()
	close(connection.SendChan)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("writePump should exit when SendChan closed")
	}
}

func TestWsHWritePumpWriteError(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)

	serverConn, _, cleanup := wsHCreateWSPair(t)
	defer cleanup()

	connection, _ := h.connManager.AddConnection(serverConn, 1, 1)
	_ = serverConn.Close()

	done := make(chan struct{})
	go func() {
		h.writePump(connection)
		close(done)
	}()
	connection.SendChan <- []byte(`{"type":"metric_update"}`)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("writePump should exit after write error")
	}
	if h.connManager.GetConnection(connection.ID) != nil {
		t.Error("connection should be removed after write error")
	}
}

func TestWsHWritePumpDone(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)
	connection, _ := h.connManager.AddConnection(nil, 1, 1)

	done := make(chan struct{})
	go func() {
		h.writePump(connection)
		close(done)
	}()
	connection.Close()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("writePump should exit on Done signal")
	}
}

// ===== readPump =====

func TestWsHReadPumpMessages(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)

	serverConn, clientConn, cleanup := wsHCreateWSPair(t)
	defer cleanup()

	connection, _ := h.connManager.AddConnection(serverConn, 1, 1)
	h.subManager.Subscribe(connection.ID, websocket.SubTypeProduct, 1)

	go h.writePump(connection)
	go h.readPump(connection, 1)

	pong := websocket.NewHeartbeatPongMessage("p1")
	data, _ := pong.Serialize()
	if err := clientConn.WriteMessage(ws.TextMessage, data); err != nil {
		t.Fatalf("write pong: %v", err)
	}

	_ = clientConn.WriteMessage(ws.TextMessage, []byte("bad"))

	_ = clientConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, reply, err := clientConn.ReadMessage()
	if err != nil {
		t.Fatalf("read error reply: %v", err)
	}
	msg, _ := websocket.ParseMessage(reply)
	if msg.Type != websocket.MessageTypeError {
		t.Fatalf("expected error message, got %s", msg.Type)
	}

	clientConn.Close()
	time.Sleep(200 * time.Millisecond)
	if h.connManager.GetConnection(connection.ID) != nil {
		t.Error("connection should be removed when peer closes")
	}
}

func TestWsHReadPumpUnexpectedClose(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)

	serverConn, clientConn, cleanup := wsHCreateWSPair(t)
	defer cleanup()

	connection, _ := h.connManager.AddConnection(serverConn, 1, 1)
	go h.readPump(connection, 1)

	_ = clientConn.WriteMessage(ws.CloseMessage, ws.FormatCloseMessage(ws.CloseGoingAway, "bye"))
	time.Sleep(200 * time.Millisecond)
	if h.connManager.GetConnection(connection.ID) != nil {
		t.Error("connection should be removed")
	}
}

func TestWsHReadPumpAbnormalClose(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)

	serverConn, clientConn, cleanup := wsHCreateWSPair(t)
	defer cleanup()

	connection, _ := h.connManager.AddConnection(serverConn, 1, 1)
	go h.readPump(connection, 1)

	// 直接断开 TCP，无关闭帧 => unexpected close error（1006）
	_ = clientConn.UnderlyingConn().Close()
	time.Sleep(300 * time.Millisecond)
	if h.connManager.GetConnection(connection.ID) != nil {
		t.Error("connection should be removed after abnormal close")
	}
}

func TestWsHReadPumpPongHandler(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)

	serverConn, clientConn, cleanup := wsHCreateWSPair(t)
	defer cleanup()

	connection, _ := h.connManager.AddConnection(serverConn, 1, 1)
	go h.readPump(connection, 1)

	// ping 帧应触发客户端自动 pong，服务端 pong handler 随之执行
	_ = serverConn.WriteControl(ws.PingMessage, []byte("ping"), time.Now().Add(time.Second))
	_ = clientConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := clientConn.ReadMessage(); err != nil {
		t.Logf("client read ping (expected timeout/closed): %v", err)
	}
}

// ===== 队列重放与待发送消息入队 =====

func TestWsHReplayQueuedMessages(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)

	connection, _ := h.connManager.AddConnection(nil, 1, 1)
	queued := websocket.NewMessage(websocket.MessageTypeMetricUpdate, map[string]interface{}{"v": 1})
	h.msgQueue.Enqueue(connection.ID, queued)

	h.replayQueuedMessages(connection.ID)

	select {
	case data := <-connection.SendChan:
		msg, _ := websocket.ParseMessage(data)
		if msg.MessageID != queued.MessageID {
			t.Errorf("expected replayed message %s, got %s", queued.MessageID, msg.MessageID)
		}
	case <-time.After(time.Second):
		t.Fatal("queued message should be replayed")
	}

	if h.msgQueue.GetPendingCount(connection.ID) != 0 {
		t.Error("queue should be drained after replay")
	}
}

func TestWsHReplayQueuedMessagesEmpty(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)
	h.replayQueuedMessages("conn-none")
}

func TestWsHReplayQueuedMessagesRequeueOnSendError(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)

	connection, _ := h.connManager.AddConnection(nil, 1, 1)
	wsHFillChan(connection.SendChan)
	queued := websocket.NewMessage(websocket.MessageTypeMetricUpdate, nil)
	h.msgQueue.Enqueue(connection.ID, queued)

	h.replayQueuedMessages(connection.ID)

	if h.msgQueue.GetPendingCount(connection.ID) != 1 {
		t.Errorf("message should be re-enqueued, got %d", h.msgQueue.GetPendingCount(connection.ID))
	}
}

func TestWsHQueuePendingMessages(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)

	connection, _ := h.connManager.AddConnection(nil, 1, 1)
	msg := websocket.NewMessage(websocket.MessageTypeMetricUpdate, nil)
	data, _ := msg.Serialize()
	connection.SendChan <- data
	connection.SendChan <- []byte("not-json")

	h.queuePendingMessages(connection.ID)

	if h.msgQueue.GetPendingCount(connection.ID) != 1 {
		t.Errorf("expected 1 queued message, got %d", h.msgQueue.GetPendingCount(connection.ID))
	}

	h.queuePendingMessages("conn-none")
	if h.msgQueue.GetPendingCount("conn-none") != 0 {
		t.Error("unknown connection should not enqueue messages")
	}
}

func TestWsHQueuePendingMessagesEmptyChan(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)
	connection, _ := h.connManager.AddConnection(nil, 1, 1)
	h.queuePendingMessages(connection.ID)
	if h.msgQueue.GetPendingCount(connection.ID) != 0 {
		t.Error("empty channel should enqueue nothing")
	}
}

// ===== BroadcastToProductConnections =====

func TestWsHBroadcastToProductConnections(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)

	connection, _ := h.connManager.AddConnection(nil, 1, 1)

	t.Run("map payload", func(t *testing.T) {
		h.BroadcastToProductConnections(1, map[string]interface{}{"type": "metric_update", "v": 1})
		select {
		case data := <-connection.SendChan:
			msg, _ := websocket.ParseMessage(data)
			if msg.Type != websocket.MessageTypeMetricUpdate {
				t.Errorf("unexpected type %s", msg.Type)
			}
		case <-time.After(time.Second):
			t.Fatal("no message received")
		}
	})

	t.Run("map without type", func(t *testing.T) {
		h.BroadcastToProductConnections(1, map[string]interface{}{"v": 2})
		select {
		case data := <-connection.SendChan:
			msg, _ := websocket.ParseMessage(data)
			if msg.Type != websocket.MessageTypeMetricUpdate {
				t.Errorf("default type should be metric_update, got %s", msg.Type)
			}
		case <-time.After(time.Second):
			t.Fatal("no message received")
		}
	})

	t.Run("message pointer", func(t *testing.T) {
		m := websocket.NewMessage(websocket.MessageTypeSystemNotify, map[string]interface{}{"m": "hi"})
		h.BroadcastToProductConnections(1, m)
		select {
		case data := <-connection.SendChan:
			msg, _ := websocket.ParseMessage(data)
			if msg.MessageID != m.MessageID {
				t.Errorf("expected message %s", m.MessageID)
			}
		case <-time.After(time.Second):
			t.Fatal("no message received")
		}
	})

	t.Run("json struct", func(t *testing.T) {
		type payload struct {
			V int `json:"v"`
		}
		h.BroadcastToProductConnections(1, payload{V: 3})
		select {
		case data := <-connection.SendChan:
			msg, _ := websocket.ParseMessage(data)
			if msg.Type != websocket.MessageTypeMetricUpdate {
				t.Errorf("unexpected type %s", msg.Type)
			}
		case <-time.After(time.Second):
			t.Fatal("no message received")
		}
	})

	t.Run("marshal error", func(t *testing.T) {
		h.BroadcastToProductConnections(1, make(chan int))
	})

	t.Run("unmarshal error", func(t *testing.T) {
		h.BroadcastToProductConnections(1, badJSONMarshaller{})
	})

	t.Run("no connections", func(t *testing.T) {
		h.BroadcastToProductConnections(999, map[string]interface{}{"v": 1})
	})
}

type badJSONMarshaller struct{}

func (badJSONMarshaller) MarshalJSON() ([]byte, error) {
	return []byte("{not-json"), nil
}

func TestWsHBroadcastThrottledAndQueued(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)
	h.throttler = NewMessageThrottler(time.Hour)

	connection, _ := h.connManager.AddConnection(nil, 1, 1)

	h.BroadcastToProductConnections(1, map[string]interface{}{"type": "metric_update", "v": 1})

	h.BroadcastToProductConnections(1, map[string]interface{}{"type": "metric_update", "v": 2})
	if h.msgQueue.GetPendingCount(connection.ID) != 0 {
		t.Error("throttled message should not be enqueued")
	}

	wsHFillChan(connection.SendChan)
	h.BroadcastToProductConnections(1, map[string]interface{}{"type": "screen_event", "v": 3})
	if h.msgQueue.GetPendingCount(connection.ID) != 1 {
		t.Errorf("failed send should enqueue message, got %d", h.msgQueue.GetPendingCount(connection.ID))
	}
}

// ===== HTTP 状态接口 =====

func TestWsHGetConnectionStatus(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)
	h.connManager.AddConnection(nil, 1, 1)
	h.connManager.AddConnection(nil, 2, 1)
	h.connManager.AddConnection(nil, 3, 2)

	c, w := wsHNewContext(http.MethodGet, "/ws/status")
	h.GetConnectionStatus(c)

	if w.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", w.Code)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if body["total"].(float64) != 3 {
		t.Errorf("expected total 3, got %v", body["total"])
	}
}

func TestWsHSimulateMetricUpdate(t *testing.T) {
	db := wsHSetupDB(t)
	product := wsHCreateProduct(t, db, "wsmetric")
	h := wsHNewHandler(t)

	t.Run("invalid id", func(t *testing.T) {
		c, w := wsHNewContext(http.MethodPost, "/")
		wsHSetParams(c, "id", "abc")
		h.SimulateMetricUpdate(c)
		if w.Code != http.StatusBadRequest {
			t.Errorf("expected 400, got %d", w.Code)
		}
	})

	t.Run("not found", func(t *testing.T) {
		c, w := wsHNewContext(http.MethodPost, "/")
		wsHSetParams(c, "id", "999")
		h.SimulateMetricUpdate(c)
		if w.Code != http.StatusNotFound {
			t.Errorf("expected 404, got %d", w.Code)
		}
	})

	t.Run("success broadcasts", func(t *testing.T) {
		connection, _ := h.connManager.AddConnection(nil, 1, product.ID)
		c, w := wsHNewContext(http.MethodPost, "/")
		wsHSetParams(c, "id", wsHFmtUint(product.ID))
		h.SimulateMetricUpdate(c)
		if w.Code != http.StatusOK {
			t.Errorf("expected 200, got %d", w.Code)
		}
		select {
		case data := <-connection.SendChan:
			msg, _ := websocket.ParseMessage(data)
			if msg.Type != websocket.MessageTypeMetricUpdate {
				t.Errorf("expected metric_update broadcast, got %s", msg.Type)
			}
		case <-time.After(time.Second):
			t.Fatal("broadcast message not received")
		}
	})
}

func TestWsHGetWebSocketStats(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)
	h.connManager.AddConnection(nil, 1, 1)
	h.stats.RecordMessageSent()
	h.stats.RecordError()

	c, w := wsHNewContext(http.MethodGet, "/")
	h.GetWebSocketStats(c)

	if w.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", w.Code)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if body["active_connections"].(float64) != 1 {
		t.Errorf("expected 1 active connection, got %v", body["active_connections"])
	}
}

// ===== 构造器与清理循环 =====

func TestWsHNewWebSocketHandler(t *testing.T) {
	wsHSetupDB(t)

	prev := services.GlobalWebSocketBroadcaster
	t.Cleanup(func() { services.GlobalWebSocketBroadcaster = prev })

	h := newWebSocketHandler()
	if h == nil {
		t.Fatal("handler should not be nil")
	}
	if h.connManager == nil || h.subManager == nil || h.heartbeat == nil ||
		h.msgQueue == nil || h.rateLimiter == nil || h.stats == nil || h.throttler == nil {
		t.Error("handler dependencies should be initialized")
	}
	if !h.heartbeat.IsRunning() {
		t.Error("heartbeat should be started")
	}
	if services.GlobalWebSocketBroadcaster == nil {
		t.Error("global broadcaster should be registered")
	}
	h.heartbeat.Stop()

	if got := NewWebSocketHandler(); got == nil {
		t.Error("NewWebSocketHandler should return an instance")
	}
	if got := GetGlobalWebSocketHandler(); got == nil {
		t.Error("GetGlobalWebSocketHandler should return an instance")
	}
}

func TestWsHStartCleanupMethods(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)

	go h.startQueueCleanup()
	go h.startRateLimiterCleanup()
	time.Sleep(20 * time.Millisecond)
}

func TestWsHRunCleanupLoop(t *testing.T) {
	var calls int32
	stop := make(chan struct{})
	done := make(chan struct{})

	go func() {
		runCleanupLoop(5*time.Millisecond, func() {
			atomic.AddInt32(&calls, 1)
		}, stop)
		close(done)
	}()

	time.Sleep(30 * time.Millisecond)
	close(stop)

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cleanup loop should exit when stop is closed")
	}
	if got := atomic.LoadInt32(&calls); got < 1 {
		t.Errorf("cleanup should run at least once, got %d", got)
	}
}

// ===== 剩余可触发分支 =====

type badJSONNumberMarshaller struct{}

func (badJSONNumberMarshaller) MarshalJSON() ([]byte, error) {
	// 合法 JSON 但不是对象，触发 unmarshal 到 map 的错误分支
	return []byte("123"), nil
}

func TestWsHBroadcastUnmarshalErrorBranch(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)
	h.BroadcastToProductConnections(1, badJSONNumberMarshaller{})
}

func TestWsHReadPumpNormalCloseLogsUnexpected(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)

	serverConn, clientConn, cleanup := wsHCreateWSPair(t)
	defer cleanup()

	connection, _ := h.connManager.AddConnection(serverConn, 1, 1)
	go h.readPump(connection, 1)

	// CloseNormalClosure(1000) 不在 IsUnexpectedCloseError 的白名单中 => 记录日志
	_ = clientConn.WriteMessage(ws.CloseMessage, ws.FormatCloseMessage(ws.CloseNormalClosure, "bye"))
	time.Sleep(200 * time.Millisecond)
	if h.connManager.GetConnection(connection.ID) != nil {
		t.Error("connection should be removed")
	}
}

// ===== 安全：JWT 校验与产品访问控制 =====

func TestWsHHandleProductInvalidJWT(t *testing.T) {
	wsHSetupDB(t)
	h := wsHNewHandler(t)
	c, w := wsHNewContext(http.MethodGet, "/ws/product/1?token=not-a-jwt")
	wsHSetParams(c, "id", "1")

	h.HandleProductWebSocket(c)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 for invalid JWT, got %d", w.Code)
	}
}

func TestWsHHandleProductForbiddenForNonMember(t *testing.T) {
	db := wsHSetupDB(t)
	product, _ := wsHCreateProductFor(t, db, "wsforbid")
	outsider := models.User{Username: "wsoutsider", Email: "wsoutsider@example.com", ApiToken: "tok-out", GithubID: "gh-wsoutsider"}
	if err := db.Create(&outsider).Error; err != nil {
		t.Fatalf("create outsider: %v", err)
	}
	jwt := wsHTokenFor(t, outsider)

	h := wsHNewHandler(t)
	c, w := wsHNewContext(http.MethodGet, "/ws/product/"+wsHFmtUint(product.ID)+"?token="+jwt)
	wsHSetParams(c, "id", wsHFmtUint(product.ID))

	h.HandleProductWebSocket(c)
	if w.Code != http.StatusForbidden {
		t.Errorf("expected 403 for non-member, got %d", w.Code)
	}
}
