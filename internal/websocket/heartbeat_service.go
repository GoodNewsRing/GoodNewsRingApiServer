package websocket

import (
	"log"
	"sync"
	"time"
)

// HeartbeatConfig 心跳服务配置
type HeartbeatConfig struct {
	PingInterval   time.Duration // 发送 ping 的间隔，默认 30s
	PongTimeout    time.Duration // 等待 pong 响应的超时时间，默认 10s
	MaxMissedPings int           // 最大允许错过的 ping 次数，默认 3
}

// DefaultHeartbeatConfig 默认心跳配置
func DefaultHeartbeatConfig() HeartbeatConfig {
	return HeartbeatConfig{
		PingInterval:   30 * time.Second,
		PongTimeout:    10 * time.Second,
		MaxMissedPings: 3,
	}
}

// HeartbeatService 心跳服务
type HeartbeatService struct {
	connManager *ConnectionManager
	config      HeartbeatConfig
	stopChan    chan struct{}
	running     bool
	mutex       sync.RWMutex
}

// NewHeartbeatService 创建心跳服务
func NewHeartbeatService(connManager *ConnectionManager, config HeartbeatConfig) *HeartbeatService {
	return &HeartbeatService{
		connManager: connManager,
		config:      config,
		stopChan:    make(chan struct{}),
	}
}

// Start 启动心跳服务
func (hs *HeartbeatService) Start() {
	hs.mutex.Lock()
	if hs.running {
		hs.mutex.Unlock()
		return
	}
	hs.running = true
	hs.stopChan = make(chan struct{})
	hs.mutex.Unlock()

	go hs.heartbeatLoop()
}

// Stop 停止心跳服务
func (hs *HeartbeatService) Stop() {
	hs.mutex.Lock()
	defer hs.mutex.Unlock()

	if !hs.running {
		return
	}

	close(hs.stopChan)
	hs.running = false
}

// IsRunning 检查服务是否运行中
func (hs *HeartbeatService) IsRunning() bool {
	hs.mutex.RLock()
	defer hs.mutex.RUnlock()
	return hs.running
}

// heartbeatLoop 心跳循环
func (hs *HeartbeatService) heartbeatLoop() {
	ticker := time.NewTicker(hs.config.PingInterval)
	defer ticker.Stop()

	for {
		select {
		case <-hs.stopChan:
			return
		case <-ticker.C:
			hs.sendPingsToAllConnections()
		}
	}
}

// sendPingsToAllConnections 向所有连接发送 ping
func (hs *HeartbeatService) sendPingsToAllConnections() {
	connections := hs.connManager.GetAllConnections()

	for _, conn := range connections {
		if conn.IsClosed() {
			continue
		}

		// 检查是否超过最大错过次数
		if !hs.CheckConnection(conn) {
			log.Printf("Connection %s exceeded max missed pings, closing", conn.ID)
			hs.connManager.RemoveConnection(conn.ID)
			continue
		}

		// 发送 ping 消息
		pingMsg := NewHeartbeatPingMessage()
		if err := hs.connManager.SendToConnection(conn.ID, pingMsg); err != nil {
			log.Printf("Failed to send ping to connection %s: %v", conn.ID, err)
			conn.IncrementMissedPings()
		}
	}
}

// CheckConnection 检查连接是否健康
// 返回 true 表示连接健康，false 表示应该关闭
func (hs *HeartbeatService) CheckConnection(conn *Connection) bool {
	missedPings := conn.GetMissedPings()
	return missedPings < hs.config.MaxMissedPings
}

// HandlePong 处理 pong 响应
func (hs *HeartbeatService) HandlePong(connectionID string) {
	conn := hs.connManager.GetConnection(connectionID)
	if conn == nil {
		return
	}
	conn.UpdateLastPing()
}

// GetConfig 获取配置
func (hs *HeartbeatService) GetConfig() HeartbeatConfig {
	return hs.config
}
