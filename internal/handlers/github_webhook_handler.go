package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

// GitHubWebhookHandler GitHub Webhook处理器
type GitHubWebhookHandler struct {
	eventService *services.EventService
}

// NewGitHubWebhookHandler 创建新的GitHub Webhook处理器
func NewGitHubWebhookHandler() *GitHubWebhookHandler {
	return &GitHubWebhookHandler{
		eventService: services.GlobalEventService,
	}
}

// HandleWebhook 处理GitHub webhook事件
func (h *GitHubWebhookHandler) HandleWebhook(c *gin.Context) {
	webhookToken := c.Param("token")
	if webhookToken == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Missing webhook token"})
		return
	}

	// 根据webhook token查找对应的产品
	var product models.Product
	if err := database.DB.Where("webhook_token = ?", webhookToken).First(&product).Error; err != nil {
		log.Printf("Invalid webhook token: %s", webhookToken)
		c.JSON(http.StatusNotFound, gin.H{"error": "Invalid webhook token"})
		return
	}

	// 读取请求体
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		log.Printf("Failed to read webhook body: %v", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": "Failed to read request body"})
		return
	}

	// 获取GitHub事件类型
	eventType := c.GetHeader("X-GitHub-Event")
	if eventType == "" {
		log.Printf("Missing X-GitHub-Event header")
		c.JSON(http.StatusBadRequest, gin.H{"error": "Missing X-GitHub-Event header"})
		return
	}

	// 验证webhook签名（如果配置了secret）
	signature := c.GetHeader("X-Hub-Signature-256")
	if signature != "" {
		// 这里可以添加secret验证逻辑，暂时跳过
		// TODO: 实现webhook secret验证
	}

	// 解析JSON payload
	var payload map[string]interface{}
	if err := json.Unmarshal(body, &payload); err != nil {
		log.Printf("Failed to parse webhook JSON: %v", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid JSON payload"})
		return
	}

	log.Printf("Received GitHub webhook: event=%s, product_id=%d, repo=%s",
		eventType, product.ID, product.GithubRepo)

	// 处理不同类型的GitHub事件
	if err := h.processGitHubEvent(eventType, payload, &product); err != nil {
		log.Printf("Failed to process GitHub event: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to process event"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Webhook processed successfully"})
}

// processGitHubEvent 处理GitHub事件
func (h *GitHubWebhookHandler) processGitHubEvent(eventType string, payload map[string]interface{}, product *models.Product) error {
	switch eventType {
	case "star":
		return h.handleStarEvent(payload, product)
	case "fork":
		return h.handleForkEvent(payload, product)
	case "issues":
		return h.handleIssuesEvent(payload, product)
	case "pull_request":
		return h.handlePullRequestEvent(payload, product)
	case "push":
		return h.handlePushEvent(payload, product)
	case "ping":
		return h.handlePingEvent(payload, product)
	default:
		log.Printf("Unsupported GitHub event type: %s", eventType)
		return nil // 不支持的事件类型，但不返回错误
	}
}

// handleStarEvent 处理star事件
func (h *GitHubWebhookHandler) handleStarEvent(payload map[string]interface{}, product *models.Product) error {
	action, ok := payload["action"].(string)
	if !ok {
		return fmt.Errorf("missing action in star event")
	}

	// 获取仓库信息
	repo, ok := payload["repository"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("missing repository in star event")
	}

	starCount, ok := repo["stargazers_count"].(float64)
	if !ok {
		return fmt.Errorf("missing stargazers_count in repository")
	}

	log.Printf("Star event: action=%s, stars=%d", action, int(starCount))

	// 查找GitHub Stars指标
	var metric models.Metric
	if err := database.DB.Where("product_id = ? AND type = ?", product.ID, "github_star").First(&metric).Error; err != nil {
		log.Printf("GitHub Stars metric not found for product %d", product.ID)
		return nil // 指标不存在，跳过处理
	}

	// 获取之前的值
	var previousReport models.MetricReport
	var oldValue float64 = 0
	if err := database.DB.Where("metric_id = ?", metric.ID).Order("created_at DESC").First(&previousReport).Error; err == nil {
		oldValue = previousReport.Value
	}

	// 计算变化
	newValue := float64(starCount)
	change := newValue - oldValue

	// 创建指标报告
	report := models.MetricReport{
		MetricID:  metric.ID,
		ProductID: product.ID,
		UserID:    product.OwnerID, // 使用产品所有者作为报告者
		Value:     newValue,
		Change:    change,
		Message:   fmt.Sprintf("GitHub webhook: %s", action),
	}

	if err := database.DB.Create(&report).Error; err != nil {
		return fmt.Errorf("failed to create metric report: %v", err)
	}

	// 如果有变化，创建大屏事件
	if change != 0 {
		eventTitle := fmt.Sprintf("GitHub Stars %s", getChangeDescription(change))
		eventMessage := fmt.Sprintf("仓库 %s 的 Stars 从 %.0f 变为 %.0f，%s %.0f",
			product.GithubRepo, oldValue, newValue, getChangeVerb(change), change)

		screenEvent := models.ScreenEvent{
			ProductID: product.ID,
			MetricID:  metric.ID,
			EventType: "github_star",
			Title:     eventTitle,
			Message:   eventMessage,
			OldValue:  oldValue,
			NewValue:  newValue,
			Change:    change,
		}

		if err := database.DB.Create(&screenEvent).Error; err != nil {
			log.Printf("Failed to create screen event: %v", err)
		} else {
			// 发布WebSocket事件
			h.eventService.Publish(services.Event{
				Type: services.EventTypeWebSocketBroadcast,
				Data: map[string]interface{}{
					"product_id": product.ID,
					"message": map[string]interface{}{
						"type":       "screen_event",
						"product_id": product.ID,
						"event_id":   screenEvent.ID,
						"title":      screenEvent.Title,
						"message":    screenEvent.Message,
						"old_value":  screenEvent.OldValue,
						"new_value":  screenEvent.NewValue,
						"change":     screenEvent.Change,
						"created_at": screenEvent.CreatedAt,
					},
				},
			})
		}
	}

	return nil
}

// handleForkEvent 处理fork事件
func (h *GitHubWebhookHandler) handleForkEvent(payload map[string]interface{}, product *models.Product) error {
	// 获取仓库信息
	repo, ok := payload["repository"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("missing repository in fork event")
	}

	forkCount, ok := repo["forks_count"].(float64)
	if !ok {
		return fmt.Errorf("missing forks_count in repository")
	}

	log.Printf("Fork event: forks=%d", int(forkCount))

	// 查找GitHub Forks指标
	var metric models.Metric
	if err := database.DB.Where("product_id = ? AND type = ?", product.ID, "github_fork").First(&metric).Error; err != nil {
		log.Printf("GitHub Forks metric not found for product %d", product.ID)
		return nil
	}

	// 获取之前的值
	var previousReport models.MetricReport
	var oldValue float64 = 0
	if err := database.DB.Where("metric_id = ?", metric.ID).Order("created_at DESC").First(&previousReport).Error; err == nil {
		oldValue = previousReport.Value
	}

	// 计算变化
	newValue := float64(forkCount)
	change := newValue - oldValue

	// 创建指标报告
	report := models.MetricReport{
		MetricID:  metric.ID,
		ProductID: product.ID,
		UserID:    product.OwnerID,
		Value:     newValue,
		Change:    change,
		Message:   "GitHub webhook: fork",
	}

	if err := database.DB.Create(&report).Error; err != nil {
		return fmt.Errorf("failed to create metric report: %v", err)
	}

	// 如果有变化，创建大屏事件
	if change != 0 {
		eventTitle := fmt.Sprintf("GitHub Forks %s", getChangeDescription(change))
		eventMessage := fmt.Sprintf("仓库 %s 的 Forks 从 %.0f 变为 %.0f，%s %.0f",
			product.GithubRepo, oldValue, newValue, getChangeVerb(change), change)

		screenEvent := models.ScreenEvent{
			ProductID: product.ID,
			MetricID:  metric.ID,
			EventType: "github_fork",
			Title:     eventTitle,
			Message:   eventMessage,
			OldValue:  oldValue,
			NewValue:  newValue,
			Change:    change,
		}

		if err := database.DB.Create(&screenEvent).Error; err != nil {
			log.Printf("Failed to create screen event: %v", err)
		} else {
			// 发布WebSocket事件
			h.eventService.Publish(services.Event{
				Type: services.EventTypeWebSocketBroadcast,
				Data: map[string]interface{}{
					"product_id": product.ID,
					"message": map[string]interface{}{
						"type":       "screen_event",
						"product_id": product.ID,
						"event_id":   screenEvent.ID,
						"title":      screenEvent.Title,
						"message":    screenEvent.Message,
						"old_value":  screenEvent.OldValue,
						"new_value":  screenEvent.NewValue,
						"change":     screenEvent.Change,
						"created_at": screenEvent.CreatedAt,
					},
				},
			})
		}
	}

	return nil
}

// handlePingEvent 处理ping事件（webhook测试）
func (h *GitHubWebhookHandler) handlePingEvent(payload map[string]interface{}, product *models.Product) error {
	log.Printf("Received ping event for product %d", product.ID)
	return nil
}

// getChangeDescription 获取变化描述
func getChangeDescription(change float64) string {
	if change > 0 {
		return "增长"
	} else if change < 0 {
		return "减少"
	}
	return "无变化"
}

// getChangeVerb 获取变化动词
func getChangeVerb(change float64) string {
	if change > 0 {
		return "增加了"
	} else if change < 0 {
		return "减少了"
	}
	return "无变化"
}

// handleIssuesEvent 处理issues事件
func (h *GitHubWebhookHandler) handleIssuesEvent(payload map[string]interface{}, product *models.Product) error {
	action, ok := payload["action"].(string)
	if !ok {
		return fmt.Errorf("missing action in issues event")
	}

	// 获取仓库信息
	repo, ok := payload["repository"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("missing repository in issues event")
	}

	openIssuesCount, ok := repo["open_issues_count"].(float64)
	if !ok {
		return fmt.Errorf("missing open_issues_count in repository")
	}

	log.Printf("Issues event: action=%s, open_issues=%d", action, int(openIssuesCount))

	// 查找GitHub Issues指标
	var metric models.Metric
	if err := database.DB.Where("product_id = ? AND type = ?", product.ID, "github_issue").First(&metric).Error; err != nil {
		log.Printf("GitHub Issues metric not found for product %d", product.ID)
		return nil
	}

	// 获取之前的值
	var previousReport models.MetricReport
	var oldValue float64 = 0
	if err := database.DB.Where("metric_id = ?", metric.ID).Order("created_at DESC").First(&previousReport).Error; err == nil {
		oldValue = previousReport.Value
	}

	// 计算变化
	newValue := float64(openIssuesCount)
	change := newValue - oldValue

	// 创建指标报告
	report := models.MetricReport{
		MetricID:  metric.ID,
		ProductID: product.ID,
		UserID:    product.OwnerID,
		Value:     newValue,
		Change:    change,
		Message:   fmt.Sprintf("GitHub webhook: issues %s", action),
	}

	if err := database.DB.Create(&report).Error; err != nil {
		return fmt.Errorf("failed to create metric report: %v", err)
	}

	// 如果有变化，创建大屏事件
	if change != 0 {
		eventTitle := fmt.Sprintf("GitHub Issues %s", getChangeDescription(change))
		eventMessage := fmt.Sprintf("仓库 %s 的开放 Issues 从 %.0f 变为 %.0f，%s %.0f",
			product.GithubRepo, oldValue, newValue, getChangeVerb(change), change)

		screenEvent := models.ScreenEvent{
			ProductID: product.ID,
			MetricID:  metric.ID,
			EventType: "github_issue",
			Title:     eventTitle,
			Message:   eventMessage,
			OldValue:  oldValue,
			NewValue:  newValue,
			Change:    change,
		}

		if err := database.DB.Create(&screenEvent).Error; err != nil {
			log.Printf("Failed to create screen event: %v", err)
		} else {
			// 发布WebSocket事件
			h.eventService.Publish(services.Event{
				Type: services.EventTypeWebSocketBroadcast,
				Data: map[string]interface{}{
					"product_id": product.ID,
					"message": map[string]interface{}{
						"type":       "screen_event",
						"product_id": product.ID,
						"event_id":   screenEvent.ID,
						"title":      screenEvent.Title,
						"message":    screenEvent.Message,
						"old_value":  screenEvent.OldValue,
						"new_value":  screenEvent.NewValue,
						"change":     screenEvent.Change,
						"created_at": screenEvent.CreatedAt,
					},
				},
			})
		}
	}

	return nil
}

// handlePullRequestEvent 处理pull_request事件
func (h *GitHubWebhookHandler) handlePullRequestEvent(payload map[string]interface{}, product *models.Product) error {
	action, ok := payload["action"].(string)
	if !ok {
		return fmt.Errorf("missing action in pull_request event")
	}

	// 获取仓库信息
	repo, ok := payload["repository"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("missing repository in pull_request event")
	}

	openIssuesCount, ok := repo["open_issues_count"].(float64)
	if !ok {
		return fmt.Errorf("missing open_issues_count in repository")
	}

	log.Printf("Pull request event: action=%s, open_issues=%d", action, int(openIssuesCount))

	// 查找GitHub Pull Requests指标
	var metric models.Metric
	if err := database.DB.Where("product_id = ? AND type = ?", product.ID, "github_pr").First(&metric).Error; err != nil {
		log.Printf("GitHub Pull Requests metric not found for product %d", product.ID)
		return nil
	}

	// 获取之前的值
	var previousReport models.MetricReport
	var oldValue float64 = 0
	if err := database.DB.Where("metric_id = ?", metric.ID).Order("created_at DESC").First(&previousReport).Error; err == nil {
		oldValue = previousReport.Value
	}

	// 计算变化（GitHub API中open_issues_count包含了PRs）
	// 这里简化处理，实际应该调用GitHub API获取准确的PR数量
	newValue := float64(openIssuesCount)
	change := newValue - oldValue

	// 创建指标报告
	report := models.MetricReport{
		MetricID:  metric.ID,
		ProductID: product.ID,
		UserID:    product.OwnerID,
		Value:     newValue,
		Change:    change,
		Message:   fmt.Sprintf("GitHub webhook: pull_request %s", action),
	}

	if err := database.DB.Create(&report).Error; err != nil {
		return fmt.Errorf("failed to create metric report: %v", err)
	}

	// 如果有变化，创建大屏事件
	if change != 0 {
		eventTitle := fmt.Sprintf("GitHub Pull Requests %s", getChangeDescription(change))
		eventMessage := fmt.Sprintf("仓库 %s 的开放 Pull Requests 从 %.0f 变为 %.0f，%s %.0f",
			product.GithubRepo, oldValue, newValue, getChangeVerb(change), change)

		screenEvent := models.ScreenEvent{
			ProductID: product.ID,
			MetricID:  metric.ID,
			EventType: "github_pr",
			Title:     eventTitle,
			Message:   eventMessage,
			OldValue:  oldValue,
			NewValue:  newValue,
			Change:    change,
		}

		if err := database.DB.Create(&screenEvent).Error; err != nil {
			log.Printf("Failed to create screen event: %v", err)
		} else {
			// 发布WebSocket事件
			h.eventService.Publish(services.Event{
				Type: services.EventTypeWebSocketBroadcast,
				Data: map[string]interface{}{
					"product_id": product.ID,
					"message": map[string]interface{}{
						"type":       "screen_event",
						"product_id": product.ID,
						"event_id":   screenEvent.ID,
						"title":      screenEvent.Title,
						"message":    screenEvent.Message,
						"old_value":  screenEvent.OldValue,
						"new_value":  screenEvent.NewValue,
						"change":     screenEvent.Change,
						"created_at": screenEvent.CreatedAt,
					},
				},
			})
		}
	}

	return nil
}

// handlePushEvent 处理push事件
func (h *GitHubWebhookHandler) handlePushEvent(payload map[string]interface{}, product *models.Product) error {
	// push事件通常不直接影响我们跟踪的指标，但可以记录日志
	ref, _ := payload["ref"].(string)
	log.Printf("Push event: ref=%s, product_id=%d", ref, product.ID)
	return nil
}
