package services

import (
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// EventType 事件类型
type EventType string

const (
	EventTypeGitHubRepoUpdate   EventType = "github_repo_update"
	EventTypeMetricUpdate       EventType = "metric_update"
	EventTypeWebSocketBroadcast EventType = "websocket_broadcast"
	EventTypeCustom             EventType = "custom"
)

// Event 事件数据结构
type Event struct {
	Type      EventType              `json:"type"`
	Data      map[string]interface{} `json:"data"`
	Timestamp time.Time              `json:"timestamp"`
	Source    string                 `json:"source"`
}

// EventHandler 事件处理器函数类型
type EventHandler func(event Event) error

// WebSocketBroadcaster WebSocket广播器接口
type WebSocketBroadcaster func(productID uint, message interface{})

// 全局WebSocket广播器
var GlobalWebSocketBroadcaster WebSocketBroadcaster

// EventService 事件服务
type EventService struct {
	handlers map[EventType][]EventHandler
	mutex    sync.RWMutex
}

// NewEventService 创建新的事件服务
func NewEventService() *EventService {
	return &EventService{
		handlers: make(map[EventType][]EventHandler),
	}
}

// Subscribe 订阅事件
func (s *EventService) Subscribe(eventType EventType, handler EventHandler) {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	s.handlers[eventType] = append(s.handlers[eventType], handler)
	log.Printf("订阅事件: %s", eventType)
}

// Publish 发布事件
func (s *EventService) Publish(event Event) {
	s.mutex.RLock()
	handlers := s.handlers[event.Type]
	s.mutex.RUnlock()

	log.Printf("发布事件: %s, 处理器数量: %d", event.Type, len(handlers))

	for _, handler := range handlers {
		go func(h EventHandler) {
			if err := h(event); err != nil {
				log.Printf("事件处理失败: %v", err)
			}
		}(handler)
	}
}

// PublishGitHubRepoUpdate 发布GitHub仓库更新事件
func (s *EventService) PublishGitHubRepoUpdate(repo *models.GitHubRepo, oldRepo *models.GitHubRepo) {
	data := map[string]interface{}{
		"repo_id":   repo.ID,
		"full_name": repo.FullName,
		"owner":     repo.Owner,
		"name":      repo.Name,
		"current": map[string]interface{}{
			"stars":     repo.Stars,
			"forks":     repo.Forks,
			"watchers":  repo.Watchers,
			"issues":    repo.Issues,
			"pull_reqs": repo.PullReqs,
		},
	}

	if oldRepo != nil {
		data["previous"] = map[string]interface{}{
			"stars":     oldRepo.Stars,
			"forks":     oldRepo.Forks,
			"watchers":  oldRepo.Watchers,
			"issues":    oldRepo.Issues,
			"pull_reqs": oldRepo.PullReqs,
		}

		data["changes"] = map[string]interface{}{
			"stars":     repo.Stars - oldRepo.Stars,
			"forks":     repo.Forks - oldRepo.Forks,
			"watchers":  repo.Watchers - oldRepo.Watchers,
			"issues":    repo.Issues - oldRepo.Issues,
			"pull_reqs": repo.PullReqs - oldRepo.PullReqs,
		}
	}

	event := Event{
		Type:      EventTypeGitHubRepoUpdate,
		Data:      data,
		Timestamp: time.Now(),
		Source:    "github_service",
	}

	s.Publish(event)
}

// GitHubRepoUpdateHandler GitHub仓库更新事件处理器。
// 它把仓库数值变化翻译成指标上报，再交给统一的「事件 → 动作」分发，
// 因此手动点「同步 GitHub」也会命中提醒配置（阈值、视觉、通知都一样）。
type GitHubRepoUpdateHandler struct {
	productService *ProductService
	metricService  *MetricService
}

// NewGitHubRepoUpdateHandler 创建GitHub仓库更新事件处理器
func NewGitHubRepoUpdateHandler() *GitHubRepoUpdateHandler {
	return &GitHubRepoUpdateHandler{
		productService: NewProductService(),
		metricService:  NewMetricService(),
	}
}

// Handle 处理GitHub仓库更新事件
func (h *GitHubRepoUpdateHandler) Handle(event Event) error {
	log.Printf("处理GitHub仓库更新事件: %+v", event.Data)

	// 提取事件数据
	fullName, ok := event.Data["full_name"].(string)
	if !ok {
		return fmt.Errorf("无效的仓库名称")
	}

	current, ok := event.Data["current"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("无效的当前数据")
	}

	changes, hasChanges := event.Data["changes"].(map[string]interface{})

	// 查找关联的产品
	products, err := h.findProductsByRepo(fullName)
	if err != nil {
		return fmt.Errorf("查找关联产品失败: %v", err)
	}

	if len(products) == 0 {
		log.Printf("没有找到关联的产品: %s", fullName)
		return nil
	}

	// 为每个产品处理指标更新
	for _, product := range products {
		if err := h.processProductMetrics(product, current, changes, hasChanges); err != nil {
			log.Printf("处理产品 %d 的指标失败: %v", product.ID, err)
		}
	}

	return nil
}

// findProductsByRepo 根据仓库名称查找关联的产品
func (h *GitHubRepoUpdateHandler) findProductsByRepo(fullName string) ([]models.Product, error) {
	var products []models.Product

	// 查找github_repo字段包含该仓库的产品
	err := database.DB.Where("github_repo LIKE ?", "%"+fullName+"%").Find(&products).Error
	if err != nil {
		return nil, err
	}

	return products, nil
}

// processProductMetrics 处理产品的GitHub相关指标
func (h *GitHubRepoUpdateHandler) processProductMetrics(product models.Product, current map[string]interface{}, changes map[string]interface{}, hasChanges bool) error {
	// 获取产品的所有指标
	metrics, err := h.metricService.GetProductMetrics(product.ID)
	if err != nil {
		return fmt.Errorf("获取产品指标失败: %v", err)
	}

	// 处理每个GitHub相关的指标
	for _, metric := range metrics {
		if err := h.processMetric(product, metric, current, changes, hasChanges); err != nil {
			log.Printf("处理指标 %d 失败: %v", metric.ID, err)
		}
	}

	return nil
}

// processMetric 处理单个指标
func (h *GitHubRepoUpdateHandler) processMetric(product models.Product, metric models.Metric, current map[string]interface{}, changes map[string]interface{}, hasChanges bool) error {
	var currentValue float64
	var change float64
	var metricName string

	// 根据指标类型获取对应的值
	switch metric.Type {
	case "github_star":
		if stars, ok := current["stars"].(float64); ok {
			currentValue = stars
			metricName = "GitHub Stars"
		}
		if hasChanges {
			if starChange, ok := changes["stars"].(float64); ok {
				change = starChange
			}
		}
	case "github_fork":
		if forks, ok := current["forks"].(float64); ok {
			currentValue = forks
			metricName = "GitHub Forks"
		}
		if hasChanges {
			if forkChange, ok := changes["forks"].(float64); ok {
				change = forkChange
			}
		}
	case "github_watch":
		if watchers, ok := current["watchers"].(float64); ok {
			currentValue = watchers
			metricName = "GitHub Watchers"
		}
		if hasChanges {
			if watchChange, ok := changes["watchers"].(float64); ok {
				change = watchChange
			}
		}
	case "github_issue":
		if issues, ok := current["issues"].(float64); ok {
			currentValue = issues
			metricName = "GitHub Issues"
		}
		if hasChanges {
			if issueChange, ok := changes["issues"].(float64); ok {
				change = issueChange
			}
		}
	case "github_pr":
		if pullReqs, ok := current["pull_reqs"].(float64); ok {
			currentValue = pullReqs
			metricName = "GitHub Pull Requests"
		}
		if hasChanges {
			if prChange, ok := changes["pull_reqs"].(float64); ok {
				change = prChange
			}
		}
	default:
		// 不是GitHub相关的指标，跳过
		return nil
	}

	// 如果有变化，上报指标并交给统一分发（命中提醒、广播事件）。
	// current 里的值是「本轮同步后的当前值」，change 是相对上一轮的差值。
	//
	// 注意必须先把报告落库再分发：DispatchMetricReport 只负责「建事件 → 广播 → 通知」，
	// 不会写 metric_reports。此前手动同步只分发不落库，下一轮同步读到的仍是旧报告，
	// 变化量会被重复计算（同一次增长每次都响），历史曲线也永远是空的。
	if hasChanges && change != 0 {
		report := &models.MetricReport{
			MetricID:  metric.ID,
			ProductID: product.ID,
			UserID:    ReportUserIDForProduct(product.ID),
			Value:     currentValue,
			Change:    change,
			Message:   "手动同步 GitHub",
		}
		if err := database.DB.Create(report).Error; err != nil {
			return fmt.Errorf("保存指标报告失败: %v", err)
		}
		h.metricService.DispatchMetricReport(&metric, report)
		log.Printf("同步生成事件: %s %s %v", product.Name, metricName, change)
	}

	return nil
}

// WebSocketBroadcastHandler WebSocket广播事件处理器
type WebSocketBroadcastHandler struct{}

// NewWebSocketBroadcastHandler 创建WebSocket广播事件处理器
func NewWebSocketBroadcastHandler() *WebSocketBroadcastHandler {
	return &WebSocketBroadcastHandler{}
}

// Handle 处理WebSocket广播事件
func (h *WebSocketBroadcastHandler) Handle(event Event) error {
	productID, ok := event.Data["product_id"].(uint)
	if !ok {
		// 尝试从float64转换
		if productIDFloat, ok := event.Data["product_id"].(float64); ok {
			productID = uint(productIDFloat)
		} else {
			return fmt.Errorf("无效的产品ID")
		}
	}

	message, ok := event.Data["message"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("无效的消息数据")
	}

	log.Printf("处理WebSocket广播事件: 产品ID %d", productID)

	// 调用WebSocket连接管理器广播消息
	if GlobalWebSocketBroadcaster != nil {
		GlobalWebSocketBroadcaster(productID, message)
	} else {
		log.Printf("WebSocket广播器未初始化")
	}

	return nil
}

// 全局事件服务实例
var GlobalEventService = NewEventService()

// 初始化事件处理器
func init() {
	// 注册GitHub仓库更新事件处理器
	githubHandler := NewGitHubRepoUpdateHandler()
	GlobalEventService.Subscribe(EventTypeGitHubRepoUpdate, githubHandler.Handle)

	// 注册WebSocket广播事件处理器
	wsHandler := NewWebSocketBroadcastHandler()
	GlobalEventService.Subscribe(EventTypeWebSocketBroadcast, wsHandler.Handle)
}
