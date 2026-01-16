package websocket

import "errors"

// WebSocket 错误定义
var (
	ErrConnectionClosed     = errors.New("connection is closed")
	ErrSendBufferFull       = errors.New("send buffer is full")
	ErrConnectionLimitReached = errors.New("connection limit reached for product")
	ErrConnectionNotFound   = errors.New("connection not found")
	ErrInvalidToken         = errors.New("invalid token")
	ErrTokenExpired         = errors.New("token expired")
	ErrPermissionDenied     = errors.New("permission denied")
	ErrRateLimitExceeded    = errors.New("rate limit exceeded")
	ErrInvalidMessage       = errors.New("invalid message format")
	ErrSubscriptionFailed   = errors.New("subscription failed")
	ErrProductNotFound      = errors.New("product not found")
)
