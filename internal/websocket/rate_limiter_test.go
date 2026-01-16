package websocket

import (
	"sync"
	"testing"
	"time"
)

func TestNewRateLimiter(t *testing.T) {
	config := DefaultRateLimiterConfig()
	rl := NewRateLimiter(config)

	if rl == nil {
		t.Fatal("RateLimiter should not be nil")
	}
	if rl.config.MaxConnectionsPerMinute != 10 {
		t.Errorf("Expected MaxConnectionsPerMinute 10, got %d", rl.config.MaxConnectionsPerMinute)
	}
}

func TestAllowWithinLimit(t *testing.T) {
	config := RateLimiterConfig{
		MaxConnectionsPerMinute: 5,
		WindowDuration:          time.Minute,
	}
	rl := NewRateLimiter(config)

	// 前5次应该允许
	for i := 0; i < 5; i++ {
		if !rl.Allow("192.168.1.1") {
			t.Errorf("Attempt %d should be allowed", i+1)
		}
	}
}

func TestAllowExceedsLimit(t *testing.T) {
	config := RateLimiterConfig{
		MaxConnectionsPerMinute: 3,
		WindowDuration:          time.Minute,
	}
	rl := NewRateLimiter(config)

	// 前3次应该允许
	for i := 0; i < 3; i++ {
		if !rl.Allow("192.168.1.1") {
			t.Errorf("Attempt %d should be allowed", i+1)
		}
	}

	// 第4次应该被拒绝
	if rl.Allow("192.168.1.1") {
		t.Error("4th attempt should be denied")
	}
}

func TestAllowDifferentIPs(t *testing.T) {
	config := RateLimiterConfig{
		MaxConnectionsPerMinute: 2,
		WindowDuration:          time.Minute,
	}
	rl := NewRateLimiter(config)

	// IP1 用完配额
	rl.Allow("192.168.1.1")
	rl.Allow("192.168.1.1")
	if rl.Allow("192.168.1.1") {
		t.Error("IP1 should be rate limited")
	}

	// IP2 应该还能连接
	if !rl.Allow("192.168.1.2") {
		t.Error("IP2 should be allowed")
	}
}

func TestAllowAfterWindowExpires(t *testing.T) {
	config := RateLimiterConfig{
		MaxConnectionsPerMinute: 2,
		WindowDuration:          50 * time.Millisecond,
	}
	rl := NewRateLimiter(config)

	// 用完配额
	rl.Allow("192.168.1.1")
	rl.Allow("192.168.1.1")
	if rl.Allow("192.168.1.1") {
		t.Error("Should be rate limited")
	}

	// 等待窗口过期
	time.Sleep(100 * time.Millisecond)

	// 应该可以再次连接
	if !rl.Allow("192.168.1.1") {
		t.Error("Should be allowed after window expires")
	}
}

func TestGetAttemptCount(t *testing.T) {
	config := DefaultRateLimiterConfig()
	rl := NewRateLimiter(config)

	// 初始应该是0
	if rl.GetAttemptCount("192.168.1.1") != 0 {
		t.Error("Initial attempt count should be 0")
	}

	// 添加尝试
	rl.Allow("192.168.1.1")
	rl.Allow("192.168.1.1")

	if rl.GetAttemptCount("192.168.1.1") != 2 {
		t.Errorf("Expected 2 attempts, got %d", rl.GetAttemptCount("192.168.1.1"))
	}
}

func TestReset(t *testing.T) {
	config := RateLimiterConfig{
		MaxConnectionsPerMinute: 2,
		WindowDuration:          time.Minute,
	}
	rl := NewRateLimiter(config)

	// 用完配额
	rl.Allow("192.168.1.1")
	rl.Allow("192.168.1.1")

	// 重置
	rl.Reset("192.168.1.1")

	// 应该可以再次连接
	if !rl.Allow("192.168.1.1") {
		t.Error("Should be allowed after reset")
	}
}

func TestRateLimiterCleanup(t *testing.T) {
	config := RateLimiterConfig{
		MaxConnectionsPerMinute: 10,
		WindowDuration:          50 * time.Millisecond,
	}
	rl := NewRateLimiter(config)

	// 添加尝试
	rl.Allow("192.168.1.1")
	rl.Allow("192.168.1.2")

	// 等待过期
	time.Sleep(100 * time.Millisecond)

	// 清理
	rl.Cleanup()

	// 尝试计数应该是0
	if rl.GetAttemptCount("192.168.1.1") != 0 {
		t.Error("Attempt count should be 0 after cleanup")
	}
}

func TestGetRemainingAttempts(t *testing.T) {
	config := RateLimiterConfig{
		MaxConnectionsPerMinute: 5,
		WindowDuration:          time.Minute,
	}
	rl := NewRateLimiter(config)

	// 初始应该是5
	if rl.GetRemainingAttempts("192.168.1.1") != 5 {
		t.Errorf("Expected 5 remaining, got %d", rl.GetRemainingAttempts("192.168.1.1"))
	}

	// 使用2次
	rl.Allow("192.168.1.1")
	rl.Allow("192.168.1.1")

	// 应该剩3次
	if rl.GetRemainingAttempts("192.168.1.1") != 3 {
		t.Errorf("Expected 3 remaining, got %d", rl.GetRemainingAttempts("192.168.1.1"))
	}
}

func TestRateLimiterConcurrentAccess(t *testing.T) {
	config := RateLimiterConfig{
		MaxConnectionsPerMinute: 100,
		WindowDuration:          time.Minute,
	}
	rl := NewRateLimiter(config)

	var wg sync.WaitGroup
	numGoroutines := 10
	attemptsPerGoroutine := 10

	// 并发访问
	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < attemptsPerGoroutine; j++ {
				rl.Allow("192.168.1.1")
			}
		}()
	}

	wg.Wait()

	// 验证尝试计数
	expectedCount := numGoroutines * attemptsPerGoroutine
	actualCount := rl.GetAttemptCount("192.168.1.1")
	if actualCount != expectedCount {
		t.Errorf("Expected %d attempts, got %d", expectedCount, actualCount)
	}
}

func TestGetResetTime(t *testing.T) {
	config := RateLimiterConfig{
		MaxConnectionsPerMinute: 5,
		WindowDuration:          time.Minute,
	}
	rl := NewRateLimiter(config)

	// 没有尝试时，重置时间应该是现在
	resetTime := rl.GetResetTime("192.168.1.1")
	if time.Since(resetTime) > time.Second {
		t.Error("Reset time should be approximately now for new IP")
	}

	// 添加尝试
	rl.Allow("192.168.1.1")

	// 重置时间应该是大约1分钟后
	resetTime = rl.GetResetTime("192.168.1.1")
	expectedReset := time.Now().Add(time.Minute)
	diff := resetTime.Sub(expectedReset)
	if diff < -time.Second || diff > time.Second {
		t.Errorf("Reset time should be approximately 1 minute from now, diff: %v", diff)
	}
}
