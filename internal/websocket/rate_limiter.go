package websocket

import (
	"sync"
	"time"
)

// RateLimiterConfig 速率限制器配置
type RateLimiterConfig struct {
	MaxConnectionsPerMinute int           // 每分钟最大连接数，默认 10
	WindowDuration          time.Duration // 时间窗口，默认 1 分钟
}

// DefaultRateLimiterConfig 默认速率限制器配置
func DefaultRateLimiterConfig() RateLimiterConfig {
	return RateLimiterConfig{
		MaxConnectionsPerMinute: 10,
		WindowDuration:          time.Minute,
	}
}

// connectionAttempt 连接尝试记录
type connectionAttempt struct {
	timestamp time.Time
}

// RateLimiter IP 速率限制器
type RateLimiter struct {
	attempts map[string][]connectionAttempt // IP -> attempts
	config   RateLimiterConfig
	mutex    sync.RWMutex
}

// NewRateLimiter 创建速率限制器
func NewRateLimiter(config RateLimiterConfig) *RateLimiter {
	rl := &RateLimiter{
		attempts: make(map[string][]connectionAttempt),
		config:   config,
	}
	return rl
}

// Allow 检查是否允许连接
func (rl *RateLimiter) Allow(ip string) bool {
	rl.mutex.Lock()
	defer rl.mutex.Unlock()

	now := time.Now()
	windowStart := now.Add(-rl.config.WindowDuration)

	// 获取该 IP 的尝试记录
	attempts, exists := rl.attempts[ip]
	if !exists {
		attempts = make([]connectionAttempt, 0)
	}

	// 过滤掉窗口外的尝试
	validAttempts := make([]connectionAttempt, 0, len(attempts))
	for _, attempt := range attempts {
		if attempt.timestamp.After(windowStart) {
			validAttempts = append(validAttempts, attempt)
		}
	}

	// 检查是否超过限制
	if len(validAttempts) >= rl.config.MaxConnectionsPerMinute {
		rl.attempts[ip] = validAttempts
		return false
	}

	// 记录新的尝试
	validAttempts = append(validAttempts, connectionAttempt{timestamp: now})
	rl.attempts[ip] = validAttempts

	return true
}

// GetAttemptCount 获取 IP 的尝试次数
func (rl *RateLimiter) GetAttemptCount(ip string) int {
	rl.mutex.RLock()
	defer rl.mutex.RUnlock()

	now := time.Now()
	windowStart := now.Add(-rl.config.WindowDuration)

	attempts, exists := rl.attempts[ip]
	if !exists {
		return 0
	}

	count := 0
	for _, attempt := range attempts {
		if attempt.timestamp.After(windowStart) {
			count++
		}
	}
	return count
}

// Reset 重置 IP 的尝试记录
func (rl *RateLimiter) Reset(ip string) {
	rl.mutex.Lock()
	defer rl.mutex.Unlock()
	delete(rl.attempts, ip)
}

// Cleanup 清理过期的尝试记录
func (rl *RateLimiter) Cleanup() {
	rl.mutex.Lock()
	defer rl.mutex.Unlock()

	now := time.Now()
	windowStart := now.Add(-rl.config.WindowDuration)

	for ip, attempts := range rl.attempts {
		validAttempts := make([]connectionAttempt, 0, len(attempts))
		for _, attempt := range attempts {
			if attempt.timestamp.After(windowStart) {
				validAttempts = append(validAttempts, attempt)
			}
		}

		if len(validAttempts) == 0 {
			delete(rl.attempts, ip)
		} else {
			rl.attempts[ip] = validAttempts
		}
	}
}

// GetRemainingAttempts 获取 IP 剩余的尝试次数
func (rl *RateLimiter) GetRemainingAttempts(ip string) int {
	count := rl.GetAttemptCount(ip)
	remaining := rl.config.MaxConnectionsPerMinute - count
	if remaining < 0 {
		return 0
	}
	return remaining
}

// GetResetTime 获取 IP 的重置时间
func (rl *RateLimiter) GetResetTime(ip string) time.Time {
	rl.mutex.RLock()
	defer rl.mutex.RUnlock()

	attempts, exists := rl.attempts[ip]
	if !exists || len(attempts) == 0 {
		return time.Now()
	}

	// 找到最早的尝试
	earliest := attempts[0].timestamp
	for _, attempt := range attempts[1:] {
		if attempt.timestamp.Before(earliest) {
			earliest = attempt.timestamp
		}
	}

	return earliest.Add(rl.config.WindowDuration)
}
