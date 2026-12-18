package websocket

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

// ===== connection.go =====

func TestWsExtraConnectionSendClosedAndFull(t *testing.T) {
	// 缓冲区满错误
	t.Run("buffer full", func(t *testing.T) {
		c := &Connection{ID: "c1", SendChan: make(chan []byte, 1), Done: make(chan struct{})}
		c.SendChan <- []byte("first")
		if err := c.Send([]byte("second")); !errors.Is(err, ErrSendBufferFull) {
			t.Fatalf("expected ErrSendBufferFull, got %v", err)
		}
	})

	// 连接已关闭错误（把缓冲区填满，确保 select 选中 Done 分支）
	t.Run("closed", func(t *testing.T) {
		c := &Connection{ID: "c2", SendChan: make(chan []byte, 1), Done: make(chan struct{})}
		c.SendChan <- []byte("first")
		close(c.Done)
		if err := c.Send([]byte("second")); !errors.Is(err, ErrConnectionClosed) {
			t.Fatalf("expected ErrConnectionClosed, got %v", err)
		}
	})

	// 正常发送
	t.Run("ok", func(t *testing.T) {
		c := &Connection{ID: "c3", SendChan: make(chan []byte, 1), Done: make(chan struct{})}
		if err := c.Send([]byte("data")); err != nil {
			t.Fatalf("expected nil, got %v", err)
		}
	})
}

func TestWsExtraConnectionCloseNilConnAndTwice(t *testing.T) {
	c := &Connection{ID: "c1", Done: make(chan struct{})}
	c.Close() // Conn 为 nil 的分支
	if !c.IsClosed() {
		t.Error("connection should be closed")
	}
	c.Close() // 重复关闭不应 panic
	if !c.IsClosed() {
		t.Error("connection should stay closed")
	}
}

func TestWsExtraConnectionIsClosedOpen(t *testing.T) {
	c := &Connection{ID: "c1", Done: make(chan struct{})}
	if c.IsClosed() {
		t.Error("new connection should not be closed")
	}
}

func TestWsExtraConnectionSubscriptions(t *testing.T) {
	c := NewConnection("c1", nil, 1, 1)

	c.AddSubscription("sub-1")
	c.AddSubscription("sub-2")
	c.AddSubscription("sub-3")

	subs := c.GetSubscriptions()
	if len(subs) != 3 {
		t.Fatalf("expected 3 subscriptions, got %d", len(subs))
	}

	// 返回的是副本，修改不影响内部状态
	subs[0] = "mutated"
	if c.GetSubscriptions()[0] != "sub-1" {
		t.Error("GetSubscriptions should return a copy")
	}

	c.RemoveSubscription("sub-2")
	got := c.GetSubscriptions()
	if len(got) != 2 || got[0] != "sub-1" || got[1] != "sub-3" {
		t.Errorf("unexpected subscriptions after remove: %v", got)
	}

	// 移除不存在的订阅不应改变内容
	c.RemoveSubscription("not-exist")
	if len(c.GetSubscriptions()) != 2 {
		t.Error("removing non-existent subscription should be a no-op")
	}
}

func TestWsExtraConnectionCloseWithRealConn(t *testing.T) {
	conn, cleanup := createTestWebSocketConn(t)
	defer cleanup()

	c := NewConnection("c-real", conn, 1, 1)
	c.Close()
	if !c.IsClosed() {
		t.Error("connection should be closed")
	}
}

func TestWsExtraUpdateLastPingResetsMissed(t *testing.T) {
	c := NewConnection("c1", nil, 1, 1)
	c.IncrementMissedPings()
	c.IncrementMissedPings()
	if c.GetMissedPings() != 2 {
		t.Fatalf("expected 2, got %d", c.GetMissedPings())
	}
	c.UpdateLastPing()
	if c.GetMissedPings() != 0 {
		t.Errorf("expected 0 after UpdateLastPing, got %d", c.GetMissedPings())
	}
}

// ===== connection_manager.go =====

func TestWsExtraGetUserConnections(t *testing.T) {
	cm := NewConnectionManager(DefaultConnectionManagerConfig())

	c1, _ := cm.AddConnection(nil, 1, 1)
	c2, _ := cm.AddConnection(nil, 1, 2)
	c3, _ := cm.AddConnection(nil, 2, 1)

	conns := cm.GetUserConnections(1)
	if len(conns) != 2 {
		t.Fatalf("expected 2 connections for user 1, got %d", len(conns))
	}
	if conns[0] == c3 {
		t.Error("user 1 connections should not include c3")
	}

	if got := cm.GetUserConnections(3); got != nil {
		t.Errorf("expected nil for unknown user, got %v", got)
	}

	got := cm.GetAllConnections()
	if len(got) != 3 {
		t.Errorf("expected 3 all connections, got %d", len(got))
	}
	_ = c1
	_ = c2
}

func TestWsExtraRemoveConnectionNonExistent(t *testing.T) {
	cm := NewConnectionManager(DefaultConnectionManagerConfig())
	cm.RemoveConnection("not-exist") // 不应 panic
	if cm.GetConnection("not-exist") != nil {
		t.Error("connection should not exist")
	}
}

func TestWsExtraRemoveConnectionDeletesEmptyMaps(t *testing.T) {
	cm := NewConnectionManager(DefaultConnectionManagerConfig())
	conn, _ := cm.AddConnection(nil, 7, 9)
	cm.RemoveConnection(conn.ID)

	if _, ok := cm.productConns[9]; ok {
		t.Error("empty product map should be removed")
	}
	if _, ok := cm.userConns[7]; ok {
		t.Error("empty user map should be removed")
	}
	if cm.GetProductConnectionCount(9) != 0 {
		t.Error("product connection count should be 0")
	}
}

func TestWsExtraGetProductConnectionCount(t *testing.T) {
	cm := NewConnectionManager(DefaultConnectionManagerConfig())
	cm.AddConnection(nil, 1, 1)
	cm.AddConnection(nil, 2, 1)

	if got := cm.GetProductConnectionCount(1); got != 2 {
		t.Errorf("expected 2, got %d", got)
	}
	if got := cm.GetProductConnectionCount(42); got != 0 {
		t.Errorf("expected 0, got %d", got)
	}
}

func TestWsExtraBroadcastToProduct(t *testing.T) {
	cm := NewConnectionManager(DefaultConnectionManagerConfig())
	c1, _ := cm.AddConnection(nil, 1, 1)
	c2, _ := cm.AddConnection(nil, 2, 1)

	msg := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"v": 1})
	if err := cm.BroadcastToProduct(1, msg); err != nil {
		t.Fatalf("broadcast failed: %v", err)
	}

	// 两条连接都应收到
	for _, c := range []*Connection{c1, c2} {
		select {
		case data := <-c.SendChan:
			if !strings.Contains(string(data), "metric_update") {
				t.Error("received message should contain type")
			}
		case <-time.After(time.Second):
			t.Fatal("did not receive broadcast message")
		}
	}

	stats := cm.GetStats()
	if stats.MessagesSentPerMin <= 0 && cm.messagesSent < 2 {
		t.Errorf("expected messagesSent >= 2, got %d", cm.messagesSent)
	}
}

func TestWsExtraBroadcastSerializeError(t *testing.T) {
	cm := NewConnectionManager(DefaultConnectionManagerConfig())
	cm.AddConnection(nil, 1, 1)

	// 函数值无法 JSON 序列化
	bad := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"fn": func() {}})
	if err := cm.BroadcastToProduct(1, bad); err == nil {
		t.Error("expected serialize error for product broadcast")
	}
	if err := cm.BroadcastToUser(1, bad); err == nil {
		t.Error("expected serialize error for user broadcast")
	}
	if err := cm.SendToConnection("any", bad); err == nil {
		t.Error("expected serialize error for send-to-connection")
	}
}

func TestWsExtraBroadcastSkipsFullConnection(t *testing.T) {
	cm := NewConnectionManager(DefaultConnectionManagerConfig())
	c1, _ := cm.AddConnection(nil, 1, 1)

	// 填满发送通道，使 Send 返回 ErrSendBufferFull
	for i := 0; i < cap(c1.SendChan); i++ {
		c1.SendChan <- []byte("x")
	}

	msg := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"v": 1})
	if err := cm.BroadcastToProduct(1, msg); err != nil {
		t.Fatalf("broadcast should not fail even if a connection is full: %v", err)
	}
	if got := len(c1.SendChan); got != cap(c1.SendChan) {
		t.Errorf("full channel should be unchanged, got %d", got)
	}
}

func TestWsExtraBroadcastToUser(t *testing.T) {
	cm := NewConnectionManager(DefaultConnectionManagerConfig())
	c1, _ := cm.AddConnection(nil, 5, 1)
	c2, _ := cm.AddConnection(nil, 5, 2)
	_, _ = c1, c2

	msg := NewMessage(MessageTypeSystemNotify, map[string]interface{}{"m": "hi"})
	if err := cm.BroadcastToUser(5, msg); err != nil {
		t.Fatalf("broadcast to user failed: %v", err)
	}

	received := 0
	for _, c := range []*Connection{c1, c2} {
		select {
		case <-c.SendChan:
			received++
		case <-time.After(time.Second):
		}
	}
	if received != 2 {
		t.Errorf("expected both user connections to receive message, got %d", received)
	}
}

func TestWsExtraBroadcastToUserSkipsFullConnection(t *testing.T) {
	cm := NewConnectionManager(DefaultConnectionManagerConfig())
	c1, _ := cm.AddConnection(nil, 5, 1)
	for i := 0; i < cap(c1.SendChan); i++ {
		c1.SendChan <- []byte("x")
	}

	msg := NewMessage(MessageTypeSystemNotify, map[string]interface{}{"m": "hi"})
	if err := cm.BroadcastToUser(5, msg); err != nil {
		t.Fatalf("broadcast should not fail when a connection is full: %v", err)
	}
	if got := len(c1.SendChan); got != cap(c1.SendChan) {
		t.Errorf("full channel should be unchanged, got %d", got)
	}
}

func TestWsExtraSendToConnection(t *testing.T) {
	cm := NewConnectionManager(DefaultConnectionManagerConfig())

	if err := cm.SendToConnection("missing", NewMessage(MessageTypeMetricUpdate, nil)); !errors.Is(err, ErrConnectionNotFound) {
		t.Errorf("expected ErrConnectionNotFound, got %v", err)
	}

	conn, _ := cm.AddConnection(nil, 1, 1)
	bad := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"fn": func() {}})
	if err := cm.SendToConnection(conn.ID, bad); err == nil {
		t.Error("expected serialize error for existing connection")
	}

	msg := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"v": 2})
	if err := cm.SendToConnection(conn.ID, msg); err != nil {
		t.Fatalf("send failed: %v", err)
	}
	select {
	case data := <-conn.SendChan:
		if !bytes.Contains(data, []byte("metric_update")) {
			t.Error("unexpected payload")
		}
	case <-time.After(time.Second):
		t.Fatal("did not receive message")
	}

	// 通道满导致发送失败
	for i := 0; i < cap(conn.SendChan); i++ {
		conn.SendChan <- []byte("x")
	}
	if err := cm.SendToConnection(conn.ID, msg); !errors.Is(err, ErrSendBufferFull) {
		t.Errorf("expected ErrSendBufferFull, got %v", err)
	}
}

func TestWsExtraStatsCounters(t *testing.T) {
	cm := NewConnectionManager(DefaultConnectionManagerConfig())
	cm.IncrementMessagesReceived()
	cm.IncrementMessagesReceived()

	stats := cm.GetStats()
	if stats.MessagesReceivedPerMin <= 0 {
		t.Errorf("expected positive messages received per minute, got %d", stats.MessagesReceivedPerMin)
	}
	if stats.MessagesSentPerMin != 0 {
		t.Errorf("expected 0 sent per minute, got %d", stats.MessagesSentPerMin)
	}

	cm.ResetStats()
	stats = cm.GetStats()
	if stats.MessagesReceivedPerMin != 0 || stats.MessagesSentPerMin != 0 {
		t.Fatalf("stats should be reset, got sent=%d received=%d", stats.MessagesSentPerMin, stats.MessagesReceivedPerMin)
	}
}

func TestWsExtraStatsMapsForUserAndProduct(t *testing.T) {
	cm := NewConnectionManager(DefaultConnectionManagerConfig())
	cm.AddConnection(nil, 4, 2)
	cm.AddConnection(nil, 3, 2)
	cm.AddConnection(nil, 3, 1)

	stats := cm.GetStats()
	if stats.TotalConnections != 3 {
		t.Errorf("expected total 3, got %d", stats.TotalConnections)
	}
	if stats.ConnectionsByProduct[2] != 2 || stats.ConnectionsByProduct[1] != 1 {
		t.Errorf("unexpected product map: %v", stats.ConnectionsByProduct)
	}
	if stats.ConnectionsByUser[3] != 2 || stats.ConnectionsByUser[4] != 1 {
		t.Errorf("unexpected user map: %v", stats.ConnectionsByUser)
	}
}

// ===== heartbeat_service.go =====

func TestWsExtraHeartbeatGetConfig(t *testing.T) {
	cm := NewConnectionManager(DefaultConnectionManagerConfig())
	cfg := HeartbeatConfig{PingInterval: time.Second, PongTimeout: 2 * time.Second, MaxMissedPings: 1}
	hs := NewHeartbeatService(cm, cfg)

	got := hs.GetConfig()
	if got != cfg {
		t.Errorf("expected config %+v, got %+v", cfg, got)
	}
}

func TestWsExtraSendPingsBranches(t *testing.T) {
	cm := NewConnectionManager(DefaultConnectionManagerConfig())
	hs := NewHeartbeatService(cm, HeartbeatConfig{MaxMissedPings: 2})

	// 连接 1：正常，收到 ping
	normal, _ := cm.AddConnection(nil, 1, 1)

	// 连接 2：已关闭，应被跳过
	closedConn, _ := cm.AddConnection(nil, 2, 1)
	closedConn.Close()

	// 连接 3：错过次数超限，应被移除
	deadConn, _ := cm.AddConnection(nil, 3, 1)
	deadConn.IncrementMissedPings()
	deadConn.IncrementMissedPings()

	// 连接 4：发送通道已满，发送失败后 missed pings 增加
	fullConn, _ := cm.AddConnection(nil, 4, 1)
	for i := 0; i < cap(fullConn.SendChan); i++ {
		fullConn.SendChan <- []byte("x")
	}
	beforeMissed := fullConn.GetMissedPings()

	hs.sendPingsToAllConnections()

	// 正常连接收到 ping
	select {
	case data := <-normal.SendChan:
		if !strings.Contains(string(data), string(MessageTypeHeartbeatPing)) {
			t.Errorf("expected heartbeat ping, got %s", data)
		}
	case <-time.After(time.Second):
		t.Error("normal connection did not receive ping")
	}

	// 已关闭连接仍存在（心跳不主动移除关闭连接）
	if cm.GetConnection(closedConn.ID) == nil {
		t.Error("closed connection should remain until explicitly removed")
	}

	// 超限连接被移除
	if cm.GetConnection(deadConn.ID) != nil {
		t.Error("dead connection should be removed")
	}

	// 满通道连接 missed pings 应增加
	if fullConn.GetMissedPings() != beforeMissed+1 {
		t.Errorf("expected missed pings %d, got %d", beforeMissed+1, fullConn.GetMissedPings())
	}
}

// ===== message_protocol.go =====

func TestWsExtraSerializeWithCompressionMarshalError(t *testing.T) {
	msg := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"fn": func() {}})
	if _, err := msg.SerializeWithCompression(); err == nil {
		t.Error("expected marshal error")
	}
}

func TestWsExtraParseMessageCompressedErrors(t *testing.T) {
	t.Run("missing compressed_data", func(t *testing.T) {
		data := []byte(`{"type":"x","compressed":true,"payload":{}}`)
		if _, err := ParseMessage(data); err == nil {
			t.Error("expected error for missing compressed_data")
		}
	})

	t.Run("invalid base64", func(t *testing.T) {
		data := []byte(`{"type":"x","compressed":true,"payload":{"compressed_data":"!!!"}}`)
		if _, err := ParseMessage(data); err == nil {
			t.Error("expected error for invalid base64")
		}
	})

	t.Run("invalid gzip payload", func(t *testing.T) {
		// 合法 base64 但不是 gzip 数据
		raw := base64.StdEncoding.EncodeToString([]byte("not a gzip stream"))
		data := []byte(`{"type":"x","compressed":true,"payload":{"compressed_data":"` + raw + `"}}`)
		if _, err := ParseMessage(data); err == nil {
			t.Error("expected decompress error")
		}
	})
}

func TestWsExtraParseMessageCompressedInvalidInnerJSON(t *testing.T) {
	// 手工构造一个 gzip 压缩的非法 JSON
	compressed, err := compressData([]byte("not-json"))
	if err != nil {
		t.Fatalf("compress failed: %v", err)
	}
	raw := base64.StdEncoding.EncodeToString(compressed)
	data := []byte(`{"type":"x","compressed":true,"payload":{"compressed_data":"` + raw + `"}}`)
	if _, err := ParseMessage(data); err == nil {
		t.Error("expected unmarshal decompressed error")
	}
}

func TestWsExtraCompressDecompressRoundTrip(t *testing.T) {
	orig := []byte(strings.Repeat("hello world ", 100))
	compressed, err := compressData(orig)
	if err != nil {
		t.Fatalf("compress failed: %v", err)
	}
	out, err := decompressData(compressed)
	if err != nil {
		t.Fatalf("decompress failed: %v", err)
	}
	if !bytes.Equal(orig, out) {
		t.Error("round trip mismatch")
	}

	if _, err := decompressData([]byte("garbage")); err == nil {
		t.Error("expected error for invalid gzip input")
	}
}

func TestWsExtraNewSubscriptionAckMessage(t *testing.T) {
	msg := NewSubscriptionAckMessage("sub-1", "product", 7)
	if msg.Type != MessageTypeSubscriptionAck {
		t.Errorf("expected type %s, got %s", MessageTypeSubscriptionAck, msg.Type)
	}
	if msg.Payload["subscription_id"] != "sub-1" {
		t.Errorf("unexpected subscription_id: %v", msg.Payload["subscription_id"])
	}
	if msg.Payload["subscription_type"] != "product" {
		t.Errorf("unexpected subscription_type: %v", msg.Payload["subscription_type"])
	}
	if msg.Payload["target_id"] != uint(7) {
		t.Errorf("unexpected target_id: %v", msg.Payload["target_id"])
	}
}

// ===== message_queue.go =====

func TestWsExtraPeekNonExistent(t *testing.T) {
	mq := NewMessageQueue(DefaultMessageQueueConfig())
	if got := mq.Peek("missing"); got != nil {
		t.Errorf("expected nil, got %v", got)
	}
}

func TestWsExtraQueueCleanupKeepsFresh(t *testing.T) {
	config := MessageQueueConfig{MaxQueueSize: 10, BufferDuration: 50 * time.Millisecond}
	mq := NewMessageQueue(config)

	old := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"age": "old"})
	fresh := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{"age": "fresh"})
	mq.Enqueue("conn-1", old)
	mq.Enqueue("conn-1", fresh)

	// 将第一条消息的入队时间改成过期
	mq.mutex.Lock()
	mq.queues["conn-1"][0].QueuedAt = time.Now().Add(-time.Hour)
	mq.mutex.Unlock()

	mq.Cleanup()

	got := mq.Peek("conn-1")
	if len(got) != 1 {
		t.Fatalf("expected 1 fresh message, got %d", len(got))
	}
	if got[0].Message.Payload["age"] != "fresh" {
		t.Errorf("expected fresh message kept, got %v", got[0].Message.Payload["age"])
	}

	// 全部过期后队列键应被删除
	mq.mutex.Lock()
	mq.queues["conn-1"][0].QueuedAt = time.Now().Add(-time.Hour)
	mq.mutex.Unlock()
	mq.Cleanup()
	if mq.GetPendingCount("conn-1") != 0 {
		t.Error("expected empty queue after cleanup")
	}
}

func TestWsExtraIncrementAttemptsMessageNotFound(t *testing.T) {
	mq := NewMessageQueue(DefaultMessageQueueConfig())
	mq.Enqueue("conn-1", NewMessage(MessageTypeMetricUpdate, nil))

	if mq.IncrementAttempts("conn-1", "missing-id") {
		t.Error("expected false for unknown message ID")
	}
	if mq.IncrementAttempts("conn-2", "missing-id") {
		t.Error("expected false for unknown connection")
	}
}

func TestWsExtraRemoveMessageBranches(t *testing.T) {
	mq := NewMessageQueue(DefaultMessageQueueConfig())

	if mq.RemoveMessage("missing", "id") {
		t.Error("expected false for unknown connection")
	}

	msg1 := NewMessage(MessageTypeMetricUpdate, nil)
	msg2 := NewMessage(MessageTypeMetricUpdate, nil)
	mq.Enqueue("conn-1", msg1)
	mq.Enqueue("conn-1", msg2)

	if mq.RemoveMessage("conn-1", "missing") {
		t.Error("expected false for unknown message")
	}

	if !mq.RemoveMessage("conn-1", msg1.MessageID) {
		t.Fatal("expected true when removing existing message")
	}

	// 移除最后一条消息后队列应被清除
	if !mq.RemoveMessage("conn-1", msg2.MessageID) {
		t.Fatal("expected true when removing last message")
	}
	if mq.GetPendingCount("conn-1") != 0 {
		t.Error("queue should be empty after removing last message")
	}
}

func TestWsExtraGetMessagesSinceBranches(t *testing.T) {
	mq := NewMessageQueue(DefaultMessageQueueConfig())

	if got := mq.GetMessagesSince("missing", "id"); got != nil {
		t.Errorf("expected nil for unknown connection, got %v", got)
	}

	m1 := NewMessage(MessageTypeMetricUpdate, nil)
	m2 := NewMessage(MessageTypeMetricUpdate, nil)
	mq.Enqueue("conn-1", m1)
	mq.Enqueue("conn-1", m2)

	if got := mq.GetMessagesSince("conn-1", "unknown-id"); got != nil {
		t.Errorf("expected nil for unknown since ID, got %v", got)
	}
	if got := mq.GetMessagesSince("conn-1", m2.MessageID); got != nil {
		t.Errorf("expected nil when since is last message, got %v", got)
	}

	got := mq.GetMessagesSince("conn-1", m1.MessageID)
	if len(got) != 1 || got[0].Message.MessageID != m2.MessageID {
		t.Errorf("unexpected messages since m1: %v", got)
	}
}

func TestWsExtraQueueClearAndDequeueBranches(t *testing.T) {
	mq := NewMessageQueue(DefaultMessageQueueConfig())

	// 不存在的连接出队
	if got := mq.Dequeue("missing"); got != nil {
		t.Errorf("expected nil, got %v", got)
	}

	// 存在但没有有效消息（全部过期）
	msg := NewMessage(MessageTypeMetricUpdate, nil)
	mq.Enqueue("conn-1", msg)
	mq.mutex.Lock()
	mq.queues["conn-1"][0].QueuedAt = time.Now().Add(-time.Hour)
	mq.mutex.Unlock()
	if got := mq.Dequeue("conn-1"); len(got) != 0 {
		t.Errorf("expected no valid messages, got %d", len(got))
	}

	mq.ClearConnection("missing") // 不应 panic
}

// ===== rate_limiter.go =====

func TestWsExtraRateLimiterCleanupKeepsFresh(t *testing.T) {
	rl := NewRateLimiter(RateLimiterConfig{MaxConnectionsPerMinute: 10, WindowDuration: 50 * time.Millisecond})
	rl.Allow("1.1.1.1")

	rl.mutex.Lock()
	rl.attempts["1.1.1.1"][0].timestamp = time.Now().Add(-time.Hour)
	rl.attempts["2.2.2.2"] = []connectionAttempt{{timestamp: time.Now()}}
	rl.mutex.Unlock()

	rl.Cleanup()

	if rl.GetAttemptCount("1.1.1.1") != 0 {
		t.Error("expired attempts should be cleaned up")
	}
	if rl.GetAttemptCount("2.2.2.2") != 1 {
		t.Error("fresh attempts should be kept")
	}
	if _, ok := rl.attempts["1.1.1.1"]; ok {
		t.Error("empty IP entry should be removed after cleanup")
	}
}

func TestWsExtraGetRemainingAttemptsNegative(t *testing.T) {
	rl := NewRateLimiter(RateLimiterConfig{MaxConnectionsPerMinute: 2, WindowDuration: time.Minute})
	rl.mutex.Lock()
	rl.attempts["1.1.1.1"] = []connectionAttempt{
		{timestamp: time.Now()},
		{timestamp: time.Now()},
		{timestamp: time.Now()},
	}
	rl.mutex.Unlock()

	if got := rl.GetRemainingAttempts("1.1.1.1"); got != 0 {
		t.Errorf("expected 0 when over limit, got %d", got)
	}
}

func TestWsExtraGetRemainingAttemptsUnknownIP(t *testing.T) {
	rl := NewRateLimiter(RateLimiterConfig{MaxConnectionsPerMinute: 5, WindowDuration: time.Minute})
	if got := rl.GetRemainingAttempts("unknown"); got != 5 {
		t.Errorf("expected 5, got %d", got)
	}
}

func TestWsExtraGetResetTimeBranches(t *testing.T) {
	rl := NewRateLimiter(DefaultRateLimiterConfig())

	if got := rl.GetResetTime("unknown"); got.IsZero() {
		t.Error("expected non-zero time for unknown IP")
	}

	rl.Allow("1.1.1.1")
	got := rl.GetResetTime("1.1.1.1")
	if got.Before(time.Now()) {
		t.Error("reset time should be in the future")
	}

	// 多条记录时取最早时间 + 窗口
	rl.mutex.Lock()
	rl.attempts["1.1.1.1"] = []connectionAttempt{
		{timestamp: time.Now()},
		{timestamp: time.Now().Add(-30 * time.Second)},
	}
	rl.mutex.Unlock()
	got = rl.GetResetTime("1.1.1.1")
	if got.Before(time.Now()) {
		t.Error("reset time based on earliest attempt should be in the future")
	}
}

// ===== subscription_manager.go =====

func TestWsExtraCleanupConnectionDanglingSubscription(t *testing.T) {
	sm := NewSubscriptionManager()

	// 人为构造一种不一致状态：连接映射指向不存在的订阅
	sm.mutex.Lock()
	sm.connSubs["conn-1"] = []string{"sub-missing"}
	sm.mutex.Unlock()

	sm.CleanupConnection("conn-1")

	if _, ok := sm.connSubs["conn-1"]; ok {
		t.Error("connection mapping should be removed")
	}
	if sm.GetSubscriptionCount() != 0 {
		t.Error("no subscription should remain")
	}
}

func TestWsExtraRemoveFromSliceNotFound(t *testing.T) {
	slice := []string{"a", "b"}
	got := removeFromSlice(slice, "z")
	if len(got) != 2 {
		t.Errorf("expected unchanged slice, got %v", got)
	}
}

func TestWsExtraSubscriptionGetSubscription(t *testing.T) {
	sm := NewSubscriptionManager()
	sub, err := sm.Subscribe("conn-1", SubTypeMetric, 3)
	if err != nil {
		t.Fatalf("subscribe failed: %v", err)
	}
	if got := sm.GetSubscription(sub.ID); got == nil || got.ID != sub.ID {
		t.Errorf("expected subscription %s, got %v", sub.ID, got)
	}
	if got := sm.GetSubscription("missing"); got != nil {
		t.Errorf("expected nil for missing subscription, got %v", got)
	}
}

// ===== stats.go =====

func TestWsExtraStatsCollectorNilDependencies(t *testing.T) {
	sc := NewStatsCollector(nil, nil, nil, nil)
	stats := sc.GetStats()

	if stats.TotalConnections != 0 || stats.ActiveConnections != 0 || stats.TotalSubscriptions != 0 || stats.PendingMessages != 0 {
		t.Errorf("expected zero stats, got %+v", stats)
	}
	if stats.LastResetTime == "" {
		t.Error("LastResetTime should be set")
	}
	if stats.UptimeSeconds < 0 {
		t.Errorf("unexpected uptime: %d", stats.UptimeSeconds)
	}
}

func TestWsExtraStatsCollectorAggregatesDependencies(t *testing.T) {
	cm := NewConnectionManager(DefaultConnectionManagerConfig())
	cm.AddConnection(nil, 1, 1)

	sm := NewSubscriptionManager()
	sm.Subscribe("conn-1", SubTypeProduct, 1)

	mq := NewMessageQueue(DefaultMessageQueueConfig())
	mq.Enqueue("conn-1", NewMessage(MessageTypeMetricUpdate, nil))

	rl := NewRateLimiter(DefaultRateLimiterConfig())

	sc := NewStatsCollector(cm, sm, mq, rl)
	stats := sc.GetStats()

	if stats.ActiveConnections != 1 {
		t.Errorf("expected 1 active connection, got %d", stats.ActiveConnections)
	}
	if stats.TotalSubscriptions != 1 {
		t.Errorf("expected 1 subscription, got %d", stats.TotalSubscriptions)
	}
	if stats.PendingMessages != 1 {
		t.Errorf("expected 1 pending message, got %d", stats.PendingMessages)
	}
	if stats.ConnectionsByProduct[1] != 1 {
		t.Errorf("expected product 1 to have 1 connection, got %d", stats.ConnectionsByProduct[1])
	}
}

func TestWsExtraStatsCollectorRecordAndCompute(t *testing.T) {
	sc := NewStatsCollector(nil, nil, nil, nil)

	sc.RecordMessageSent()
	sc.RecordMessageSent()
	sc.RecordMessageReceived()
	sc.RecordError()
	sc.RecordLatency(10)
	sc.RecordLatency(30)

	stats := sc.GetStats()
	if stats.Errors != 1 {
		t.Errorf("expected 1 error, got %d", stats.Errors)
	}
	if stats.AverageLatencyMs != 20 {
		t.Errorf("expected average latency 20, got %f", stats.AverageLatencyMs)
	}
	// 3 条消息 1 个错误 => 33.33%
	if stats.ErrorRate < 33 || stats.ErrorRate > 34 {
		t.Errorf("expected error rate ~33.33, got %f", stats.ErrorRate)
	}

	if !sc.CheckErrorRate(10) {
		t.Error("error rate should exceed 10%")
	}
	if sc.CheckErrorRate(50) {
		t.Error("error rate should not exceed 50%")
	}

	sc.Reset()
	stats = sc.GetStats()
	if stats.Errors != 0 || stats.AverageLatencyMs != 0 || stats.ErrorRate != 0 {
		t.Errorf("stats should be reset, got %+v", stats)
	}
}

func TestWsExtraStatsCheckErrorRateEmpty(t *testing.T) {
	sc := NewStatsCollector(nil, nil, nil, nil)
	if sc.CheckErrorRate(1) {
		t.Error("empty collector should not report high error rate")
	}
}

func TestWsExtraStatsNoLatencyAverage(t *testing.T) {
	sc := NewStatsCollector(nil, nil, nil, nil)
	stats := sc.GetStats()
	if stats.AverageLatencyMs != 0 {
		t.Errorf("expected 0 average latency, got %f", stats.AverageLatencyMs)
	}
}
