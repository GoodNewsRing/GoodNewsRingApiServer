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
	eventService  *services.EventService
	metricService *services.MetricService
}

// NewGitHubWebhookHandler 创建新的GitHub Webhook处理器
func NewGitHubWebhookHandler() *GitHubWebhookHandler {
	return &GitHubWebhookHandler{
		eventService:  services.GlobalEventService,
		metricService: services.NewMetricService(),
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

	repo, ok := payload["repository"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("missing repository in star event")
	}

	starCount, ok := repo["stargazers_count"].(float64)
	if !ok {
		return fmt.Errorf("missing stargazers_count in repository")
	}

	log.Printf("Star event: action=%s, stars=%d", action, int(starCount))

	return h.recordWebhookMetric(product, "github_star", float64(starCount),
		fmt.Sprintf("GitHub webhook: %s", action))
}

// handleForkEvent 处理fork事件
func (h *GitHubWebhookHandler) handleForkEvent(payload map[string]interface{}, product *models.Product) error {
	repo, ok := payload["repository"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("missing repository in fork event")
	}

	forkCount, ok := repo["forks_count"].(float64)
	if !ok {
		return fmt.Errorf("missing forks_count in repository")
	}

	log.Printf("Fork event: forks=%d", int(forkCount))

	return h.recordWebhookMetric(product, "github_fork", float64(forkCount), "GitHub webhook: fork")
}

// handleIssuesEvent 处理issues事件
func (h *GitHubWebhookHandler) handleIssuesEvent(payload map[string]interface{}, product *models.Product) error {
	action, ok := payload["action"].(string)
	if !ok {
		return fmt.Errorf("missing action in issues event")
	}

	repo, ok := payload["repository"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("missing repository in issues event")
	}

	openIssuesCount, ok := repo["open_issues_count"].(float64)
	if !ok {
		return fmt.Errorf("missing open_issues_count in repository")
	}

	log.Printf("Issues event: action=%s, open_issues=%d", action, int(openIssuesCount))

	return h.recordWebhookMetric(product, "github_issue", float64(openIssuesCount),
		fmt.Sprintf("GitHub webhook: issues %s", action))
}

// handlePullRequestEvent 处理pull_request事件
func (h *GitHubWebhookHandler) handlePullRequestEvent(payload map[string]interface{}, product *models.Product) error {
	action, ok := payload["action"].(string)
	if !ok {
		return fmt.Errorf("missing action in pull_request event")
	}

	repo, ok := payload["repository"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("missing repository in pull_request event")
	}

	openIssuesCount, ok := repo["open_issues_count"].(float64)
	if !ok {
		return fmt.Errorf("missing open_issues_count in repository")
	}

	log.Printf("Pull request event: action=%s, open_issues=%d", action, int(openIssuesCount))

	// GitHub API 里 open_issues_count 包含 PRs，这里沿用既有简化口径。
	return h.recordWebhookMetric(product, "github_pr", float64(openIssuesCount),
		fmt.Sprintf("GitHub webhook: pull_request %s", action))
}

// recordWebhookMetric 是 GitHub webhook 各事件共用的落库与分发入口：
// 找到产品下对应类型的指标 → 计算变化 → 写入报告 → 复用统一的
// 「事件 → 动作」分发（提醒/动作/大屏事件/通知），不再各自手搓 ScreenEvent。
func (h *GitHubWebhookHandler) recordWebhookMetric(product *models.Product, metricType string, newValue float64, message string) error {
	var metric models.Metric
	if err := database.DB.Where("product_id = ? AND type = ?", product.ID, metricType).First(&metric).Error; err != nil {
		log.Printf("GitHub %s metric not found for product %d", metricType, product.ID)
		return nil // 指标不存在，跳过处理
	}

	report := models.MetricReport{
		MetricID:  metric.ID,
		ProductID: product.ID,
		UserID:    product.OwnerID, // 使用产品所有者作为报告者
		Value:     newValue,
		Message:   message,
	}

	// 变化量交给 ReportMetric 在写库锁内计算：这里先查旧值再写，会和定时同步并发
	// 读到同一条旧报告，同一次增长被响应两次。ReportMetric 同时负责落库与分发。
	if err := h.metricService.ReportMetric(&report); err != nil {
		return fmt.Errorf("failed to create metric report: %v", err)
	}
	return nil
}

// handlePingEvent 处理ping事件（webhook测试）
func (h *GitHubWebhookHandler) handlePingEvent(payload map[string]interface{}, product *models.Product) error {
	log.Printf("Received ping event for product %d", product.ID)
	return nil
}

// getChangeDescription 获取变化描述（展示层与测试使用）
func getChangeDescription(change float64) string {
	if change > 0 {
		return "增长"
	} else if change < 0 {
		return "减少"
	}
	return "无变化"
}

// getChangeVerb 获取变化动词（展示层与测试使用）
func getChangeVerb(change float64) string {
	if change > 0 {
		return "增加了"
	} else if change < 0 {
		return "减少了"
	}
	return "无变化"
}

// handlePushEvent 处理push事件
func (h *GitHubWebhookHandler) handlePushEvent(payload map[string]interface{}, product *models.Product) error {
	// push事件通常不直接影响我们跟踪的指标，但可以记录日志
	ref, _ := payload["ref"].(string)
	log.Printf("Push event: ref=%s, product_id=%d", ref, product.ID)
	return nil
}
