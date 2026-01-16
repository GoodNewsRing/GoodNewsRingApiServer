package websocket

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
)

// 创建测试用的 WebSocket 连接
func createTestWebSocketConn(t *testing.T) (*websocket.Conn, func()) {
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		// 保持连接打开
		for {
			_, _, err := conn.ReadMessage()
			if err != nil {
				break
			}
		}
	}))

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("Failed to connect to test server: %v", err)
	}

	cleanup := func() {
		conn.Close()
		server.Close()
	}

	return conn, cleanup
}

func TestNewConnectionManager(t *testing.T) {
	config := DefaultConnectionManagerConfig()
	cm := NewConnectionManager(config)

	if cm == nil {
		t.Fatal("ConnectionManager should not be nil")
	}
	if cm.config.MaxConnsPerProduct != 100 {
		t.Errorf("Expected MaxConnsPerProduct 100, got %d", cm.config.MaxConnsPerProduct)
	}
}

func TestGenerateConnectionID(t *testing.T) {
	ids := make(map[string]bool)
	for i := 0; i < 1000; i++ {
		id := GenerateConnectionID()
		if ids[id] {
			t.Errorf("Duplicate connection ID generated: %s", id)
		}
		ids[id] = true

		if !strings.HasPrefix(id, "conn-") {
			t.Errorf("Connection ID should start with 'conn-', got %s", id)
		}
	}
}

func TestAddConnection(t *testing.T) {
	config := DefaultConnectionManagerConfig()
	cm := NewConnectionManager(config)

	conn, cleanup := createTestWebSocketConn(t)
	defer cleanup()

	connection, err := cm.AddConnection(conn, 1, 1)
	if err != nil {
		t.Fatalf("Failed to add connection: %v", err)
	}

	if connection == nil {
		t.Fatal("Connection should not be nil")
	}
	if connection.Metadata.UserID != 1 {
		t.Errorf("Expected UserID 1, got %d", connection.Metadata.UserID)
	}
	if connection.Metadata.ProductID != 1 {
		t.Errorf("Expected ProductID 1, got %d", connection.Metadata.ProductID)
	}
}

func TestConnectionLimit(t *testing.T) {
	config := ConnectionManagerConfig{MaxConnsPerProduct: 2}
	cm := NewConnectionManager(config)

	// 添加两个连接
	conn1, cleanup1 := createTestWebSocketConn(t)
	defer cleanup1()
	conn2, cleanup2 := createTestWebSocketConn(t)
	defer cleanup2()
	conn3, cleanup3 := createTestWebSocketConn(t)
	defer cleanup3()

	_, err := cm.AddConnection(conn1, 1, 1)
	if err != nil {
		t.Fatalf("Failed to add first connection: %v", err)
	}

	_, err = cm.AddConnection(conn2, 2, 1)
	if err != nil {
		t.Fatalf("Failed to add second connection: %v", err)
	}

	// 第三个连接应该失败
	_, err = cm.AddConnection(conn3, 3, 1)
	if err != ErrConnectionLimitReached {
		t.Errorf("Expected ErrConnectionLimitReached, got %v", err)
	}
}

func TestRemoveConnection(t *testing.T) {
	config := DefaultConnectionManagerConfig()
	cm := NewConnectionManager(config)

	conn, cleanup := createTestWebSocketConn(t)
	defer cleanup()

	connection, _ := cm.AddConnection(conn, 1, 1)
	connectionID := connection.ID

	// 验证连接存在
	if cm.GetConnection(connectionID) == nil {
		t.Error("Connection should exist before removal")
	}

	// 移除连接
	cm.RemoveConnection(connectionID)

	// 验证连接已移除
	if cm.GetConnection(connectionID) != nil {
		t.Error("Connection should not exist after removal")
	}
}

func TestGetProductConnections(t *testing.T) {
	config := DefaultConnectionManagerConfig()
	cm := NewConnectionManager(config)

	conn1, cleanup1 := createTestWebSocketConn(t)
	defer cleanup1()
	conn2, cleanup2 := createTestWebSocketConn(t)
	defer cleanup2()
	conn3, cleanup3 := createTestWebSocketConn(t)
	defer cleanup3()

	// 添加连接到不同产品
	cm.AddConnection(conn1, 1, 1)
	cm.AddConnection(conn2, 2, 1)
	cm.AddConnection(conn3, 3, 2)

	// 获取产品1的连接
	product1Conns := cm.GetProductConnections(1)
	if len(product1Conns) != 2 {
		t.Errorf("Expected 2 connections for product 1, got %d", len(product1Conns))
	}

	// 获取产品2的连接
	product2Conns := cm.GetProductConnections(2)
	if len(product2Conns) != 1 {
		t.Errorf("Expected 1 connection for product 2, got %d", len(product2Conns))
	}

	// 获取不存在产品的连接
	product3Conns := cm.GetProductConnections(3)
	if len(product3Conns) != 0 {
		t.Errorf("Expected 0 connections for product 3, got %d", len(product3Conns))
	}
}

func TestGetStats(t *testing.T) {
	config := DefaultConnectionManagerConfig()
	cm := NewConnectionManager(config)

	conn1, cleanup1 := createTestWebSocketConn(t)
	defer cleanup1()
	conn2, cleanup2 := createTestWebSocketConn(t)
	defer cleanup2()

	cm.AddConnection(conn1, 1, 1)
	cm.AddConnection(conn2, 2, 1)

	stats := cm.GetStats()

	if stats.ActiveConnections != 2 {
		t.Errorf("Expected 2 active connections, got %d", stats.ActiveConnections)
	}
	if stats.ConnectionsByProduct[1] != 2 {
		t.Errorf("Expected 2 connections for product 1, got %d", stats.ConnectionsByProduct[1])
	}
}

func TestConcurrentAccess(t *testing.T) {
	config := ConnectionManagerConfig{MaxConnsPerProduct: 1000}
	cm := NewConnectionManager(config)

	var wg sync.WaitGroup
	numGoroutines := 10
	connsPerGoroutine := 10

	// 并发添加连接
	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func(goroutineID int) {
			defer wg.Done()
			for j := 0; j < connsPerGoroutine; j++ {
				conn, cleanup := createTestWebSocketConn(t)
				defer cleanup()
				cm.AddConnection(conn, uint(goroutineID), 1)
			}
		}(i)
	}

	wg.Wait()

	stats := cm.GetStats()
	expectedConns := numGoroutines * connsPerGoroutine
	if stats.ActiveConnections != expectedConns {
		t.Errorf("Expected %d active connections, got %d", expectedConns, stats.ActiveConnections)
	}
}
