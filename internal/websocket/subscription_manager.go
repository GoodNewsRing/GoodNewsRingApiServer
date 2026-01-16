package websocket

import (
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
)

// SubscriptionType 订阅类型
type SubscriptionType string

const (
	SubTypeProduct     SubscriptionType = "product"
	SubTypeMetric      SubscriptionType = "metric"
	SubTypeScreenEvent SubscriptionType = "screen_event"
)

// Subscription 订阅信息
type Subscription struct {
	ID           string           `json:"subscription_id"`
	ConnectionID string           `json:"connection_id"`
	Type         SubscriptionType `json:"type"`
	TargetID     uint             `json:"target_id"`
	CreatedAt    time.Time        `json:"created_at"`
}

// SubscriptionManager 订阅管理器
type SubscriptionManager struct {
	subscriptions map[string]*Subscription  // subscriptionID -> Subscription
	connSubs      map[string][]string       // connectionID -> subscriptionIDs
	targetSubs    map[string][]string       // "type:targetID" -> subscriptionIDs
	mutex         sync.RWMutex
}

// NewSubscriptionManager 创建订阅管理器
func NewSubscriptionManager() *SubscriptionManager {
	return &SubscriptionManager{
		subscriptions: make(map[string]*Subscription),
		connSubs:      make(map[string][]string),
		targetSubs:    make(map[string][]string),
	}
}

// generateSubscriptionID 生成订阅ID
func generateSubscriptionID() string {
	return fmt.Sprintf("sub-%s", uuid.New().String())
}

// makeTargetKey 生成目标键
func makeTargetKey(subType SubscriptionType, targetID uint) string {
	return fmt.Sprintf("%s:%d", subType, targetID)
}

// Subscribe 创建订阅
func (sm *SubscriptionManager) Subscribe(connID string, subType SubscriptionType, targetID uint) (*Subscription, error) {
	sm.mutex.Lock()
	defer sm.mutex.Unlock()

	// 检查是否已经订阅
	targetKey := makeTargetKey(subType, targetID)
	if existingSubs, exists := sm.connSubs[connID]; exists {
		for _, subID := range existingSubs {
			if sub, ok := sm.subscriptions[subID]; ok {
				if sub.Type == subType && sub.TargetID == targetID {
					// 已经订阅，返回现有订阅
					return sub, nil
				}
			}
		}
	}

	// 创建新订阅
	subscription := &Subscription{
		ID:           generateSubscriptionID(),
		ConnectionID: connID,
		Type:         subType,
		TargetID:     targetID,
		CreatedAt:    time.Now(),
	}

	// 存储订阅
	sm.subscriptions[subscription.ID] = subscription

	// 更新连接订阅映射
	sm.connSubs[connID] = append(sm.connSubs[connID], subscription.ID)

	// 更新目标订阅映射
	sm.targetSubs[targetKey] = append(sm.targetSubs[targetKey], subscription.ID)

	return subscription, nil
}

// Unsubscribe 取消订阅
func (sm *SubscriptionManager) Unsubscribe(subscriptionID string) error {
	sm.mutex.Lock()
	defer sm.mutex.Unlock()

	subscription, exists := sm.subscriptions[subscriptionID]
	if !exists {
		return fmt.Errorf("subscription not found: %s", subscriptionID)
	}

	// 从连接订阅映射中移除
	connID := subscription.ConnectionID
	if subs, exists := sm.connSubs[connID]; exists {
		sm.connSubs[connID] = removeFromSlice(subs, subscriptionID)
		if len(sm.connSubs[connID]) == 0 {
			delete(sm.connSubs, connID)
		}
	}

	// 从目标订阅映射中移除
	targetKey := makeTargetKey(subscription.Type, subscription.TargetID)
	if subs, exists := sm.targetSubs[targetKey]; exists {
		sm.targetSubs[targetKey] = removeFromSlice(subs, subscriptionID)
		if len(sm.targetSubs[targetKey]) == 0 {
			delete(sm.targetSubs, targetKey)
		}
	}

	// 删除订阅
	delete(sm.subscriptions, subscriptionID)

	return nil
}

// GetSubscribers 获取订阅特定目标的所有连接ID
func (sm *SubscriptionManager) GetSubscribers(subType SubscriptionType, targetID uint) []string {
	sm.mutex.RLock()
	defer sm.mutex.RUnlock()

	targetKey := makeTargetKey(subType, targetID)
	subIDs, exists := sm.targetSubs[targetKey]
	if !exists {
		return nil
	}

	// 收集所有连接ID（去重）
	connIDSet := make(map[string]bool)
	for _, subID := range subIDs {
		if sub, exists := sm.subscriptions[subID]; exists {
			connIDSet[sub.ConnectionID] = true
		}
	}

	connIDs := make([]string, 0, len(connIDSet))
	for connID := range connIDSet {
		connIDs = append(connIDs, connID)
	}
	return connIDs
}

// GetConnectionSubscriptions 获取连接的所有订阅
func (sm *SubscriptionManager) GetConnectionSubscriptions(connID string) []*Subscription {
	sm.mutex.RLock()
	defer sm.mutex.RUnlock()

	subIDs, exists := sm.connSubs[connID]
	if !exists {
		return nil
	}

	subscriptions := make([]*Subscription, 0, len(subIDs))
	for _, subID := range subIDs {
		if sub, exists := sm.subscriptions[subID]; exists {
			subscriptions = append(subscriptions, sub)
		}
	}
	return subscriptions
}

// CleanupConnection 清理连接的所有订阅
func (sm *SubscriptionManager) CleanupConnection(connectionID string) {
	sm.mutex.Lock()
	defer sm.mutex.Unlock()

	subIDs, exists := sm.connSubs[connectionID]
	if !exists {
		return
	}

	// 复制一份以避免在迭代时修改
	subIDsCopy := make([]string, len(subIDs))
	copy(subIDsCopy, subIDs)

	for _, subID := range subIDsCopy {
		subscription, exists := sm.subscriptions[subID]
		if !exists {
			continue
		}

		// 从目标订阅映射中移除
		targetKey := makeTargetKey(subscription.Type, subscription.TargetID)
		if subs, exists := sm.targetSubs[targetKey]; exists {
			sm.targetSubs[targetKey] = removeFromSlice(subs, subID)
			if len(sm.targetSubs[targetKey]) == 0 {
				delete(sm.targetSubs, targetKey)
			}
		}

		// 删除订阅
		delete(sm.subscriptions, subID)
	}

	// 删除连接订阅映射
	delete(sm.connSubs, connectionID)
}

// GetSubscription 获取订阅信息
func (sm *SubscriptionManager) GetSubscription(subscriptionID string) *Subscription {
	sm.mutex.RLock()
	defer sm.mutex.RUnlock()
	return sm.subscriptions[subscriptionID]
}

// GetSubscriptionCount 获取订阅总数
func (sm *SubscriptionManager) GetSubscriptionCount() int {
	sm.mutex.RLock()
	defer sm.mutex.RUnlock()
	return len(sm.subscriptions)
}

// removeFromSlice 从切片中移除元素
func removeFromSlice(slice []string, item string) []string {
	for i, v := range slice {
		if v == item {
			return append(slice[:i], slice[i+1:]...)
		}
	}
	return slice
}
