package websocket

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"
)

// MessageType 消息类型
type MessageType string

const (
	// Server -> Client messages
	MessageTypeConnectionAck   MessageType = "connection_ack"
	MessageTypeHeartbeatPing   MessageType = "heartbeat_ping"
	MessageTypeSubscriptionAck MessageType = "subscription_ack"
	MessageTypeMetricUpdate    MessageType = "metric_update"
	MessageTypeScreenEvent     MessageType = "screen_event"
	MessageTypeSystemNotify    MessageType = "system_notification"
	MessageTypeError           MessageType = "error"
	MessageTypeTokenExpired    MessageType = "token_expired"

	// Client -> Server messages
	MessageTypeHeartbeatPong MessageType = "heartbeat_pong"
	MessageTypeSubscribe     MessageType = "subscribe"
	MessageTypeUnsubscribe   MessageType = "unsubscribe"
	MessageTypeMessageAck    MessageType = "message_ack"
)

// CompressionThreshold 压缩阈值 (1KB)
const CompressionThreshold = 1024

// Message WebSocket消息结构
type Message struct {
	Type          MessageType            `json:"type"`
	Payload       map[string]interface{} `json:"payload"`
	Timestamp     time.Time              `json:"timestamp"`
	MessageID     string                 `json:"message_id"`
	CorrelationID string                 `json:"correlation_id,omitempty"`
	Compressed    bool                   `json:"compressed,omitempty"`
}

// NewMessage 创建新消息
func NewMessage(msgType MessageType, payload map[string]interface{}) *Message {
	return &Message{
		Type:      msgType,
		Payload:   payload,
		Timestamp: time.Now(),
		MessageID: GenerateMessageID(),
	}
}

// NewMessageWithCorrelation 创建带关联ID的消息
func NewMessageWithCorrelation(msgType MessageType, payload map[string]interface{}, correlationID string) *Message {
	msg := NewMessage(msgType, payload)
	msg.CorrelationID = correlationID
	return msg
}

// GenerateMessageID 生成唯一消息ID
func GenerateMessageID() string {
	return uuid.New().String()
}


// Serialize 序列化消息为JSON字节
func (m *Message) Serialize() ([]byte, error) {
	return json.Marshal(m)
}

// SerializeWithCompression 序列化消息，大于阈值时压缩
func (m *Message) SerializeWithCompression() ([]byte, error) {
	data, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal message: %w", err)
	}

	// 如果数据小于阈值，直接返回
	if len(data) < CompressionThreshold {
		return data, nil
	}

	// 压缩数据
	compressed, err := compressData(data)
	if err != nil {
		return nil, fmt.Errorf("failed to compress message: %w", err)
	}

	// 使用 base64 编码压缩数据以便在 JSON 中传输
	encodedData := base64.StdEncoding.EncodeToString(compressed)

	// 创建压缩标记的消息
	compressedMsg := &Message{
		Type:          m.Type,
		Payload:       map[string]interface{}{"compressed_data": encodedData},
		Timestamp:     m.Timestamp,
		MessageID:     m.MessageID,
		CorrelationID: m.CorrelationID,
		Compressed:    true,
	}

	return json.Marshal(compressedMsg)
}

// ParseMessage 解析JSON字节为消息
func ParseMessage(data []byte) (*Message, error) {
	var msg Message
	if err := json.Unmarshal(data, &msg); err != nil {
		return nil, fmt.Errorf("failed to unmarshal message: %w", err)
	}

	// 如果是压缩消息，解压
	if msg.Compressed {
		encodedData, ok := msg.Payload["compressed_data"].(string)
		if !ok {
			return nil, fmt.Errorf("invalid compressed message format")
		}

		// 先 base64 解码
		compressedData, err := base64.StdEncoding.DecodeString(encodedData)
		if err != nil {
			return nil, fmt.Errorf("failed to decode compressed data: %w", err)
		}

		// 再 gzip 解压
		decompressed, err := decompressData(compressedData)
		if err != nil {
			return nil, fmt.Errorf("failed to decompress message: %w", err)
		}

		// 重新解析解压后的数据
		var originalMsg Message
		if err := json.Unmarshal(decompressed, &originalMsg); err != nil {
			return nil, fmt.Errorf("failed to unmarshal decompressed message: %w", err)
		}
		return &originalMsg, nil
	}

	return &msg, nil
}

// compressData 使用gzip压缩数据
func compressData(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	writer := gzip.NewWriter(&buf)

	if _, err := writer.Write(data); err != nil {
		return nil, err
	}

	if err := writer.Close(); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

// decompressData 解压gzip数据
func decompressData(data []byte) ([]byte, error) {
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer reader.Close()

	return io.ReadAll(reader)
}


// ===== Payload Builders =====

// ConnectionAckPayload 连接确认消息载荷
type ConnectionAckPayload struct {
	ConnectionID      string `json:"connection_id"`
	ServerTime        string `json:"server_time"`
	HeartbeatInterval int    `json:"heartbeat_interval"`
	MaxSubscriptions  int    `json:"max_subscriptions"`
}

// NewConnectionAckMessage 创建连接确认消息
func NewConnectionAckMessage(connectionID string, heartbeatInterval, maxSubscriptions int) *Message {
	return NewMessage(MessageTypeConnectionAck, map[string]interface{}{
		"connection_id":      connectionID,
		"server_time":        time.Now().Format(time.RFC3339),
		"heartbeat_interval": heartbeatInterval,
		"max_subscriptions":  maxSubscriptions,
	})
}

// MetricUpdatePayload 指标更新消息载荷
type MetricUpdatePayload struct {
	MetricID      uint    `json:"metric_id"`
	MetricName    string  `json:"metric_name"`
	OldValue      float64 `json:"old_value"`
	NewValue      float64 `json:"new_value"`
	Change        float64 `json:"change"`
	ChangePercent float64 `json:"change_percent"`
	ProductID     uint    `json:"product_id"`
}

// NewMetricUpdateMessage 创建指标更新消息
func NewMetricUpdateMessage(payload MetricUpdatePayload) *Message {
	return NewMessage(MessageTypeMetricUpdate, map[string]interface{}{
		"metric_id":      payload.MetricID,
		"metric_name":    payload.MetricName,
		"old_value":      payload.OldValue,
		"new_value":      payload.NewValue,
		"change":         payload.Change,
		"change_percent": payload.ChangePercent,
		"product_id":     payload.ProductID,
	})
}

// ScreenEventPayload 大屏事件消息载荷
type ScreenEventPayload struct {
	EventID     uint                   `json:"event_id"`
	EventType   string                 `json:"event_type"`
	Title       string                 `json:"title"`
	Content     string                 `json:"content"`
	AudioConfig map[string]interface{} `json:"audio_config,omitempty"`
	Priority    string                 `json:"priority"` // normal, important, critical
	CreatedAt   string                 `json:"created_at"`
}

// NewScreenEventMessage 创建大屏事件消息
func NewScreenEventMessage(payload ScreenEventPayload) *Message {
	p := map[string]interface{}{
		"event_id":   payload.EventID,
		"event_type": payload.EventType,
		"title":      payload.Title,
		"content":    payload.Content,
		"priority":   payload.Priority,
		"created_at": payload.CreatedAt,
	}
	if payload.AudioConfig != nil {
		p["audio_config"] = payload.AudioConfig
	}
	return NewMessage(MessageTypeScreenEvent, p)
}

// SubscriptionAckPayload 订阅确认消息载荷
type SubscriptionAckPayload struct {
	SubscriptionID   string `json:"subscription_id"`
	SubscriptionType string `json:"subscription_type"`
	TargetID         uint   `json:"target_id"`
}

// NewSubscriptionAckMessage 创建订阅确认消息
func NewSubscriptionAckMessage(subscriptionID, subType string, targetID uint) *Message {
	return NewMessage(MessageTypeSubscriptionAck, map[string]interface{}{
		"subscription_id":   subscriptionID,
		"subscription_type": subType,
		"target_id":         targetID,
	})
}

// ErrorPayload 错误消息载荷
type ErrorPayload struct {
	Code    string      `json:"code"`
	Message string      `json:"message"`
	Details interface{} `json:"details,omitempty"`
}

// NewErrorMessage 创建错误消息
func NewErrorMessage(code, message string, details interface{}) *Message {
	p := map[string]interface{}{
		"code":    code,
		"message": message,
	}
	if details != nil {
		p["details"] = details
	}
	return NewMessage(MessageTypeError, p)
}

// NewHeartbeatPingMessage 创建心跳ping消息
func NewHeartbeatPingMessage() *Message {
	return NewMessage(MessageTypeHeartbeatPing, map[string]interface{}{
		"server_time": time.Now().Format(time.RFC3339),
	})
}

// NewHeartbeatPongMessage 创建心跳pong消息
func NewHeartbeatPongMessage(correlationID string) *Message {
	return NewMessageWithCorrelation(MessageTypeHeartbeatPong, map[string]interface{}{
		"client_time": time.Now().Format(time.RFC3339),
	}, correlationID)
}

// NewTokenExpiredMessage 创建token过期消息
func NewTokenExpiredMessage(expiredAt time.Time) *Message {
	return NewMessage(MessageTypeTokenExpired, map[string]interface{}{
		"expired_at": expiredAt.Format(time.RFC3339),
		"message":    "Token has expired, please re-authenticate",
	})
}

// Error codes
const (
	ErrorCodeInvalidToken         = "E001"
	ErrorCodeTokenExpired         = "E002"
	ErrorCodeConnectionLimit      = "E003"
	ErrorCodeProductNotFound      = "E004"
	ErrorCodeSubscriptionFailed   = "E005"
	ErrorCodePermissionDenied     = "E006"
	ErrorCodeRateLimitExceeded    = "E007"
	ErrorCodeInvalidMessageFormat = "E008"
	ErrorCodeInternalError        = "E009"
)
