package websocket

import (
	"sync"
	"time"
)

// StatsCollector 统计收集器
type StatsCollector struct {
	connManager *ConnectionManager
	subManager  *SubscriptionManager
	msgQueue    *MessageQueue
	rateLimiter *RateLimiter

	// 消息统计
	messagesSent     int64
	messagesReceived int64
	errors           int64
	lastResetTime    time.Time

	// 延迟统计
	latencySum   int64
	latencyCount int64

	mutex sync.RWMutex
}

// NewStatsCollector 创建统计收集器
func NewStatsCollector(
	connManager *ConnectionManager,
	subManager *SubscriptionManager,
	msgQueue *MessageQueue,
	rateLimiter *RateLimiter,
) *StatsCollector {
	return &StatsCollector{
		connManager:   connManager,
		subManager:    subManager,
		msgQueue:      msgQueue,
		rateLimiter:   rateLimiter,
		lastResetTime: time.Now(),
	}
}

// WebSocketStats 完整的 WebSocket 统计信息
type WebSocketStats struct {
	// 连接统计
	TotalConnections     int          `json:"total_connections"`
	ActiveConnections    int          `json:"active_connections"`
	ConnectionsByProduct map[uint]int `json:"connections_by_product"`

	// 订阅统计
	TotalSubscriptions int `json:"total_subscriptions"`

	// 消息统计
	MessagesSentPerMin     int64   `json:"messages_sent_per_minute"`
	MessagesReceivedPerMin int64   `json:"messages_received_per_minute"`
	PendingMessages        int     `json:"pending_messages"`
	AverageLatencyMs       float64 `json:"average_latency_ms"`

	// 错误统计
	ErrorRate float64 `json:"error_rate"`
	Errors    int64   `json:"errors"`

	// 时间信息
	UptimeSeconds int64  `json:"uptime_seconds"`
	LastResetTime string `json:"last_reset_time"`
}

// GetStats 获取完整统计信息
func (sc *StatsCollector) GetStats() WebSocketStats {
	sc.mutex.RLock()
	defer sc.mutex.RUnlock()

	stats := WebSocketStats{
		ConnectionsByProduct: make(map[uint]int),
		LastResetTime:        sc.lastResetTime.Format(time.RFC3339),
		UptimeSeconds:        int64(time.Since(sc.lastResetTime).Seconds()),
	}

	// 连接统计
	if sc.connManager != nil {
		connStats := sc.connManager.GetStats()
		stats.TotalConnections = connStats.TotalConnections
		stats.ActiveConnections = connStats.ActiveConnections
		stats.ConnectionsByProduct = connStats.ConnectionsByProduct
	}

	// 订阅统计
	if sc.subManager != nil {
		stats.TotalSubscriptions = sc.subManager.GetSubscriptionCount()
	}

	// 消息队列统计
	if sc.msgQueue != nil {
		stats.PendingMessages = sc.msgQueue.GetTotalPendingCount()
	}

	// 计算每分钟消息数
	elapsed := time.Since(sc.lastResetTime).Minutes()
	if elapsed > 0 {
		stats.MessagesSentPerMin = int64(float64(sc.messagesSent) / elapsed)
		stats.MessagesReceivedPerMin = int64(float64(sc.messagesReceived) / elapsed)
	}

	// 计算平均延迟
	if sc.latencyCount > 0 {
		stats.AverageLatencyMs = float64(sc.latencySum) / float64(sc.latencyCount)
	}

	// 计算错误率
	totalMessages := sc.messagesSent + sc.messagesReceived
	if totalMessages > 0 {
		stats.ErrorRate = float64(sc.errors) / float64(totalMessages) * 100
	}
	stats.Errors = sc.errors

	return stats
}

// RecordMessageSent 记录发送的消息
func (sc *StatsCollector) RecordMessageSent() {
	sc.mutex.Lock()
	defer sc.mutex.Unlock()
	sc.messagesSent++
}

// RecordMessageReceived 记录接收的消息
func (sc *StatsCollector) RecordMessageReceived() {
	sc.mutex.Lock()
	defer sc.mutex.Unlock()
	sc.messagesReceived++
}

// RecordError 记录错误
func (sc *StatsCollector) RecordError() {
	sc.mutex.Lock()
	defer sc.mutex.Unlock()
	sc.errors++
}

// RecordLatency 记录延迟（毫秒）
func (sc *StatsCollector) RecordLatency(latencyMs int64) {
	sc.mutex.Lock()
	defer sc.mutex.Unlock()
	sc.latencySum += latencyMs
	sc.latencyCount++
}

// Reset 重置统计
func (sc *StatsCollector) Reset() {
	sc.mutex.Lock()
	defer sc.mutex.Unlock()
	sc.messagesSent = 0
	sc.messagesReceived = 0
	sc.errors = 0
	sc.latencySum = 0
	sc.latencyCount = 0
	sc.lastResetTime = time.Now()
}

// CheckErrorRate 检查错误率是否超过阈值
func (sc *StatsCollector) CheckErrorRate(thresholdPercent float64) bool {
	sc.mutex.RLock()
	defer sc.mutex.RUnlock()

	totalMessages := sc.messagesSent + sc.messagesReceived
	if totalMessages == 0 {
		return false
	}

	errorRate := float64(sc.errors) / float64(totalMessages) * 100
	return errorRate > thresholdPercent
}
