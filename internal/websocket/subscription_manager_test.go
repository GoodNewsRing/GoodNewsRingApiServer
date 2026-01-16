package websocket

import (
	"sync"
	"testing"
)

func TestNewSubscriptionManager(t *testing.T) {
	sm := NewSubscriptionManager()
	if sm == nil {
		t.Fatal("SubscriptionManager should not be nil")
	}
	if sm.GetSubscriptionCount() != 0 {
		t.Errorf("Expected 0 subscriptions, got %d", sm.GetSubscriptionCount())
	}
}

func TestSubscribe(t *testing.T) {
	sm := NewSubscriptionManager()

	sub, err := sm.Subscribe("conn-1", SubTypeProduct, 1)
	if err != nil {
		t.Fatalf("Failed to subscribe: %v", err)
	}

	if sub == nil {
		t.Fatal("Subscription should not be nil")
	}
	if sub.ConnectionID != "conn-1" {
		t.Errorf("Expected ConnectionID 'conn-1', got %s", sub.ConnectionID)
	}
	if sub.Type != SubTypeProduct {
		t.Errorf("Expected Type 'product', got %s", sub.Type)
	}
	if sub.TargetID != 1 {
		t.Errorf("Expected TargetID 1, got %d", sub.TargetID)
	}
}

func TestSubscribeDuplicate(t *testing.T) {
	sm := NewSubscriptionManager()

	sub1, _ := sm.Subscribe("conn-1", SubTypeProduct, 1)
	sub2, _ := sm.Subscribe("conn-1", SubTypeProduct, 1)

	// 重复订阅应该返回相同的订阅
	if sub1.ID != sub2.ID {
		t.Error("Duplicate subscription should return same subscription")
	}

	// 订阅数应该是1
	if sm.GetSubscriptionCount() != 1 {
		t.Errorf("Expected 1 subscription, got %d", sm.GetSubscriptionCount())
	}
}

func TestUnsubscribe(t *testing.T) {
	sm := NewSubscriptionManager()

	sub, _ := sm.Subscribe("conn-1", SubTypeProduct, 1)
	
	err := sm.Unsubscribe(sub.ID)
	if err != nil {
		t.Fatalf("Failed to unsubscribe: %v", err)
	}

	// 订阅应该被移除
	if sm.GetSubscription(sub.ID) != nil {
		t.Error("Subscription should be removed after unsubscribe")
	}
}

func TestUnsubscribeNonExistent(t *testing.T) {
	sm := NewSubscriptionManager()

	err := sm.Unsubscribe("non-existent")
	if err == nil {
		t.Error("Expected error for non-existent subscription")
	}
}

func TestGetSubscribers(t *testing.T) {
	sm := NewSubscriptionManager()

	// 多个连接订阅同一个产品
	sm.Subscribe("conn-1", SubTypeProduct, 1)
	sm.Subscribe("conn-2", SubTypeProduct, 1)
	sm.Subscribe("conn-3", SubTypeProduct, 2)

	// 获取产品1的订阅者
	subscribers := sm.GetSubscribers(SubTypeProduct, 1)
	if len(subscribers) != 2 {
		t.Errorf("Expected 2 subscribers for product 1, got %d", len(subscribers))
	}

	// 获取产品2的订阅者
	subscribers = sm.GetSubscribers(SubTypeProduct, 2)
	if len(subscribers) != 1 {
		t.Errorf("Expected 1 subscriber for product 2, got %d", len(subscribers))
	}

	// 获取不存在产品的订阅者
	subscribers = sm.GetSubscribers(SubTypeProduct, 999)
	if len(subscribers) != 0 {
		t.Errorf("Expected 0 subscribers for product 999, got %d", len(subscribers))
	}
}

func TestGetConnectionSubscriptions(t *testing.T) {
	sm := NewSubscriptionManager()

	// 一个连接订阅多个目标
	sm.Subscribe("conn-1", SubTypeProduct, 1)
	sm.Subscribe("conn-1", SubTypeMetric, 1)
	sm.Subscribe("conn-1", SubTypeScreenEvent, 1)

	subs := sm.GetConnectionSubscriptions("conn-1")
	if len(subs) != 3 {
		t.Errorf("Expected 3 subscriptions for conn-1, got %d", len(subs))
	}

	// 获取不存在连接的订阅
	subs = sm.GetConnectionSubscriptions("non-existent")
	if len(subs) != 0 {
		t.Errorf("Expected 0 subscriptions for non-existent connection, got %d", len(subs))
	}
}

func TestCleanupConnection(t *testing.T) {
	sm := NewSubscriptionManager()

	// 创建多个订阅
	sm.Subscribe("conn-1", SubTypeProduct, 1)
	sm.Subscribe("conn-1", SubTypeMetric, 1)
	sm.Subscribe("conn-2", SubTypeProduct, 1)

	// 清理 conn-1
	sm.CleanupConnection("conn-1")

	// conn-1 的订阅应该被清理
	subs := sm.GetConnectionSubscriptions("conn-1")
	if len(subs) != 0 {
		t.Errorf("Expected 0 subscriptions for conn-1 after cleanup, got %d", len(subs))
	}

	// conn-2 的订阅应该保留
	subs = sm.GetConnectionSubscriptions("conn-2")
	if len(subs) != 1 {
		t.Errorf("Expected 1 subscription for conn-2, got %d", len(subs))
	}

	// 产品1的订阅者应该只有 conn-2
	subscribers := sm.GetSubscribers(SubTypeProduct, 1)
	if len(subscribers) != 1 {
		t.Errorf("Expected 1 subscriber for product 1, got %d", len(subscribers))
	}
}

func TestCleanupNonExistentConnection(t *testing.T) {
	sm := NewSubscriptionManager()

	// 清理不存在的连接不应该 panic
	sm.CleanupConnection("non-existent")
}

func TestConcurrentSubscriptions(t *testing.T) {
	sm := NewSubscriptionManager()

	var wg sync.WaitGroup
	numGoroutines := 10
	subsPerGoroutine := 10

	// 并发订阅
	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func(goroutineID int) {
			defer wg.Done()
			for j := 0; j < subsPerGoroutine; j++ {
				connID := "conn-" + string(rune('A'+goroutineID))
				sm.Subscribe(connID, SubTypeProduct, uint(j))
			}
		}(i)
	}

	wg.Wait()

	// 验证订阅数
	expectedSubs := numGoroutines * subsPerGoroutine
	if sm.GetSubscriptionCount() != expectedSubs {
		t.Errorf("Expected %d subscriptions, got %d", expectedSubs, sm.GetSubscriptionCount())
	}
}

func TestSubscriptionTypes(t *testing.T) {
	sm := NewSubscriptionManager()

	// 测试所有订阅类型
	types := []SubscriptionType{SubTypeProduct, SubTypeMetric, SubTypeScreenEvent}
	for _, subType := range types {
		sub, err := sm.Subscribe("conn-1", subType, 1)
		if err != nil {
			t.Fatalf("Failed to subscribe with type %s: %v", subType, err)
		}
		if sub.Type != subType {
			t.Errorf("Expected type %s, got %s", subType, sub.Type)
		}
	}

	// 应该有3个订阅
	if sm.GetSubscriptionCount() != 3 {
		t.Errorf("Expected 3 subscriptions, got %d", sm.GetSubscriptionCount())
	}
}
