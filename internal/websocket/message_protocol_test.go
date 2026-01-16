package websocket

import (
	"strings"
	"testing"
	"time"
)

func TestGenerateMessageID(t *testing.T) {
	// Test uniqueness
	ids := make(map[string]bool)
	for i := 0; i < 1000; i++ {
		id := GenerateMessageID()
		if ids[id] {
			t.Errorf("Duplicate message ID generated: %s", id)
		}
		ids[id] = true
	}
}

func TestNewMessage(t *testing.T) {
	payload := map[string]interface{}{
		"key": "value",
	}
	msg := NewMessage(MessageTypeMetricUpdate, payload)

	if msg.Type != MessageTypeMetricUpdate {
		t.Errorf("Expected type %s, got %s", MessageTypeMetricUpdate, msg.Type)
	}
	if msg.Payload["key"] != "value" {
		t.Errorf("Expected payload key 'value', got %v", msg.Payload["key"])
	}
	if msg.MessageID == "" {
		t.Error("Message ID should not be empty")
	}
	if msg.Timestamp.IsZero() {
		t.Error("Timestamp should not be zero")
	}
}

func TestNewMessageWithCorrelation(t *testing.T) {
	correlationID := "test-correlation-123"
	msg := NewMessageWithCorrelation(MessageTypeHeartbeatPong, nil, correlationID)

	if msg.CorrelationID != correlationID {
		t.Errorf("Expected correlation ID %s, got %s", correlationID, msg.CorrelationID)
	}
}

func TestMessageSerialize(t *testing.T) {
	msg := NewMessage(MessageTypeConnectionAck, map[string]interface{}{
		"connection_id": "test-conn-123",
	})

	data, err := msg.Serialize()
	if err != nil {
		t.Fatalf("Failed to serialize message: %v", err)
	}

	if len(data) == 0 {
		t.Error("Serialized data should not be empty")
	}

	// Verify JSON structure
	if !strings.Contains(string(data), `"type":"connection_ack"`) {
		t.Error("Serialized data should contain message type")
	}
	if !strings.Contains(string(data), `"connection_id":"test-conn-123"`) {
		t.Error("Serialized data should contain payload")
	}
}

func TestParseMessage(t *testing.T) {
	original := NewMessage(MessageTypeMetricUpdate, map[string]interface{}{
		"metric_id":   float64(1),
		"metric_name": "GitHub Stars",
		"new_value":   float64(100),
	})

	data, err := original.Serialize()
	if err != nil {
		t.Fatalf("Failed to serialize: %v", err)
	}

	parsed, err := ParseMessage(data)
	if err != nil {
		t.Fatalf("Failed to parse message: %v", err)
	}

	if parsed.Type != original.Type {
		t.Errorf("Expected type %s, got %s", original.Type, parsed.Type)
	}
	if parsed.MessageID != original.MessageID {
		t.Errorf("Expected message ID %s, got %s", original.MessageID, parsed.MessageID)
	}
	if parsed.Payload["metric_name"] != "GitHub Stars" {
		t.Errorf("Expected metric_name 'GitHub Stars', got %v", parsed.Payload["metric_name"])
	}
}

func TestParseMessageInvalid(t *testing.T) {
	_, err := ParseMessage([]byte("invalid json"))
	if err == nil {
		t.Error("Expected error for invalid JSON")
	}
}


func TestCompression(t *testing.T) {
	// Create a large payload that exceeds compression threshold
	largeContent := strings.Repeat("This is a test content for compression. ", 100)
	msg := NewMessage(MessageTypeScreenEvent, map[string]interface{}{
		"content": largeContent,
	})

	// Serialize without compression
	uncompressed, err := msg.Serialize()
	if err != nil {
		t.Fatalf("Failed to serialize: %v", err)
	}

	// Serialize with compression
	compressed, err := msg.SerializeWithCompression()
	if err != nil {
		t.Fatalf("Failed to serialize with compression: %v", err)
	}

	// Compressed should be smaller (for repetitive content)
	t.Logf("Uncompressed size: %d, Compressed size: %d", len(uncompressed), len(compressed))

	// Parse the compressed message - should return the original message
	parsedMsg, err := ParseMessage(compressed)
	if err != nil {
		t.Fatalf("Failed to parse compressed message: %v", err)
	}

	// Verify the parsed message has the original content
	if parsedMsg.Type != MessageTypeScreenEvent {
		t.Errorf("Expected type %s, got %s", MessageTypeScreenEvent, parsedMsg.Type)
	}
	if parsedMsg.Payload["content"] != largeContent {
		t.Error("Parsed message should have original content")
	}
	if parsedMsg.MessageID != msg.MessageID {
		t.Errorf("Expected message ID %s, got %s", msg.MessageID, parsedMsg.MessageID)
	}
}

func TestSmallMessageNoCompression(t *testing.T) {
	// Create a small payload that doesn't need compression
	msg := NewMessage(MessageTypeHeartbeatPing, map[string]interface{}{
		"time": time.Now().Format(time.RFC3339),
	})

	data, err := msg.SerializeWithCompression()
	if err != nil {
		t.Fatalf("Failed to serialize: %v", err)
	}

	parsed, err := ParseMessage(data)
	if err != nil {
		t.Fatalf("Failed to parse: %v", err)
	}

	// Small messages should not be compressed
	if parsed.Compressed {
		t.Error("Small message should not be compressed")
	}
}

func TestNewConnectionAckMessage(t *testing.T) {
	msg := NewConnectionAckMessage("conn-123", 30, 10)

	if msg.Type != MessageTypeConnectionAck {
		t.Errorf("Expected type %s, got %s", MessageTypeConnectionAck, msg.Type)
	}
	if msg.Payload["connection_id"] != "conn-123" {
		t.Errorf("Expected connection_id 'conn-123', got %v", msg.Payload["connection_id"])
	}
	if msg.Payload["heartbeat_interval"] != 30 {
		t.Errorf("Expected heartbeat_interval 30, got %v", msg.Payload["heartbeat_interval"])
	}
}

func TestNewMetricUpdateMessage(t *testing.T) {
	payload := MetricUpdatePayload{
		MetricID:      1,
		MetricName:    "GitHub Stars",
		OldValue:      100,
		NewValue:      105,
		Change:        5,
		ChangePercent: 5.0,
		ProductID:     1,
	}
	msg := NewMetricUpdateMessage(payload)

	if msg.Type != MessageTypeMetricUpdate {
		t.Errorf("Expected type %s, got %s", MessageTypeMetricUpdate, msg.Type)
	}
	if msg.Payload["metric_name"] != "GitHub Stars" {
		t.Errorf("Expected metric_name 'GitHub Stars', got %v", msg.Payload["metric_name"])
	}
	if msg.Payload["change"].(float64) != 5 {
		t.Errorf("Expected change 5, got %v", msg.Payload["change"])
	}
}

func TestNewScreenEventMessage(t *testing.T) {
	payload := ScreenEventPayload{
		EventID:   1,
		EventType: "github_star",
		Title:     "New Star!",
		Content:   "Someone starred your repo",
		Priority:  "important",
		CreatedAt: time.Now().Format(time.RFC3339),
		AudioConfig: map[string]interface{}{
			"type": "speech",
			"text": "New star received!",
		},
	}
	msg := NewScreenEventMessage(payload)

	if msg.Type != MessageTypeScreenEvent {
		t.Errorf("Expected type %s, got %s", MessageTypeScreenEvent, msg.Type)
	}
	if msg.Payload["priority"] != "important" {
		t.Errorf("Expected priority 'important', got %v", msg.Payload["priority"])
	}
	if msg.Payload["audio_config"] == nil {
		t.Error("Expected audio_config to be present")
	}
}

func TestNewErrorMessage(t *testing.T) {
	msg := NewErrorMessage(ErrorCodeTokenExpired, "Token has expired", map[string]interface{}{
		"expired_at": time.Now().Format(time.RFC3339),
	})

	if msg.Type != MessageTypeError {
		t.Errorf("Expected type %s, got %s", MessageTypeError, msg.Type)
	}
	if msg.Payload["code"] != ErrorCodeTokenExpired {
		t.Errorf("Expected code %s, got %v", ErrorCodeTokenExpired, msg.Payload["code"])
	}
}

func TestNewHeartbeatMessages(t *testing.T) {
	ping := NewHeartbeatPingMessage()
	if ping.Type != MessageTypeHeartbeatPing {
		t.Errorf("Expected type %s, got %s", MessageTypeHeartbeatPing, ping.Type)
	}

	pong := NewHeartbeatPongMessage(ping.MessageID)
	if pong.Type != MessageTypeHeartbeatPong {
		t.Errorf("Expected type %s, got %s", MessageTypeHeartbeatPong, pong.Type)
	}
	if pong.CorrelationID != ping.MessageID {
		t.Errorf("Expected correlation ID %s, got %s", ping.MessageID, pong.CorrelationID)
	}
}

func TestNewTokenExpiredMessage(t *testing.T) {
	expiredAt := time.Now().Add(-time.Hour)
	msg := NewTokenExpiredMessage(expiredAt)

	if msg.Type != MessageTypeTokenExpired {
		t.Errorf("Expected type %s, got %s", MessageTypeTokenExpired, msg.Type)
	}
	if msg.Payload["expired_at"] == nil {
		t.Error("Expected expired_at to be present")
	}
}
