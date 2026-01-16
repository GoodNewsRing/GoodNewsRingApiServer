package websocket

import (
	"testing"
	"time"
)

func TestNewHeartbeatService(t *testing.T) {
	config := DefaultConnectionManagerConfig()
	cm := NewConnectionManager(config)
	hbConfig := DefaultHeartbeatConfig()
	hs := NewHeartbeatService(cm, hbConfig)

	if hs == nil {
		t.Fatal("HeartbeatService should not be nil")
	}
	if hs.config.PingInterval != 30*time.Second {
		t.Errorf("Expected PingInterval 30s, got %v", hs.config.PingInterval)
	}
	if hs.config.MaxMissedPings != 3 {
		t.Errorf("Expected MaxMissedPings 3, got %d", hs.config.MaxMissedPings)
	}
}

func TestHeartbeatServiceStartStop(t *testing.T) {
	config := DefaultConnectionManagerConfig()
	cm := NewConnectionManager(config)
	hbConfig := HeartbeatConfig{
		PingInterval:   100 * time.Millisecond,
		PongTimeout:    50 * time.Millisecond,
		MaxMissedPings: 3,
	}
	hs := NewHeartbeatService(cm, hbConfig)

	// 启动服务
	hs.Start()
	if !hs.IsRunning() {
		t.Error("HeartbeatService should be running after Start()")
	}

	// 等待一小段时间
	time.Sleep(50 * time.Millisecond)

	// 停止服务
	hs.Stop()
	if hs.IsRunning() {
		t.Error("HeartbeatService should not be running after Stop()")
	}
}

func TestHeartbeatServiceDoubleStart(t *testing.T) {
	config := DefaultConnectionManagerConfig()
	cm := NewConnectionManager(config)
	hbConfig := DefaultHeartbeatConfig()
	hs := NewHeartbeatService(cm, hbConfig)

	// 双重启动不应该 panic
	hs.Start()
	hs.Start()

	if !hs.IsRunning() {
		t.Error("HeartbeatService should be running")
	}

	hs.Stop()
}

func TestHeartbeatServiceDoubleStop(t *testing.T) {
	config := DefaultConnectionManagerConfig()
	cm := NewConnectionManager(config)
	hbConfig := DefaultHeartbeatConfig()
	hs := NewHeartbeatService(cm, hbConfig)

	hs.Start()
	
	// 双重停止不应该 panic
	hs.Stop()
	hs.Stop()

	if hs.IsRunning() {
		t.Error("HeartbeatService should not be running")
	}
}

func TestCheckConnection(t *testing.T) {
	config := DefaultConnectionManagerConfig()
	cm := NewConnectionManager(config)
	hbConfig := HeartbeatConfig{
		PingInterval:   30 * time.Second,
		PongTimeout:    10 * time.Second,
		MaxMissedPings: 3,
	}
	hs := NewHeartbeatService(cm, hbConfig)

	conn, cleanup := createTestWebSocketConn(t)
	defer cleanup()

	connection, _ := cm.AddConnection(conn, 1, 1)

	// 新连接应该是健康的
	if !hs.CheckConnection(connection) {
		t.Error("New connection should be healthy")
	}

	// 增加错过的 ping 次数
	connection.IncrementMissedPings()
	connection.IncrementMissedPings()
	if !hs.CheckConnection(connection) {
		t.Error("Connection with 2 missed pings should still be healthy")
	}

	// 第三次错过应该标记为不健康
	connection.IncrementMissedPings()
	if hs.CheckConnection(connection) {
		t.Error("Connection with 3 missed pings should not be healthy")
	}
}

func TestHandlePong(t *testing.T) {
	config := DefaultConnectionManagerConfig()
	cm := NewConnectionManager(config)
	hbConfig := DefaultHeartbeatConfig()
	hs := NewHeartbeatService(cm, hbConfig)

	conn, cleanup := createTestWebSocketConn(t)
	defer cleanup()

	connection, _ := cm.AddConnection(conn, 1, 1)

	// 增加错过的 ping 次数
	connection.IncrementMissedPings()
	connection.IncrementMissedPings()

	if connection.GetMissedPings() != 2 {
		t.Errorf("Expected 2 missed pings, got %d", connection.GetMissedPings())
	}

	// 处理 pong 应该重置计数
	hs.HandlePong(connection.ID)

	if connection.GetMissedPings() != 0 {
		t.Errorf("Expected 0 missed pings after pong, got %d", connection.GetMissedPings())
	}
}

func TestHandlePongNonExistentConnection(t *testing.T) {
	config := DefaultConnectionManagerConfig()
	cm := NewConnectionManager(config)
	hbConfig := DefaultHeartbeatConfig()
	hs := NewHeartbeatService(cm, hbConfig)

	// 处理不存在的连接不应该 panic
	hs.HandlePong("non-existent-connection")
}

func TestHeartbeatRemovesDeadConnections(t *testing.T) {
	config := DefaultConnectionManagerConfig()
	cm := NewConnectionManager(config)
	hbConfig := HeartbeatConfig{
		PingInterval:   50 * time.Millisecond,
		PongTimeout:    10 * time.Millisecond,
		MaxMissedPings: 2,
	}
	hs := NewHeartbeatService(cm, hbConfig)

	conn, cleanup := createTestWebSocketConn(t)
	defer cleanup()

	connection, _ := cm.AddConnection(conn, 1, 1)
	connectionID := connection.ID

	// 模拟错过 ping
	connection.IncrementMissedPings()
	connection.IncrementMissedPings()

	// 启动心跳服务
	hs.Start()
	defer hs.Stop()

	// 等待心跳检查
	time.Sleep(100 * time.Millisecond)

	// 连接应该被移除
	if cm.GetConnection(connectionID) != nil {
		t.Error("Dead connection should be removed")
	}
}
