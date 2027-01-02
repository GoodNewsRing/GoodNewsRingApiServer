package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"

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

	// 验证 webhook 签名。产品配了 secret 就必须验：签名缺失与签名错误一律 401，
	// 且读到校验通过为止不碰任何指标/报告/事件——伪造的请求连一条记录都不该落下。
	// 没配 secret 的产品保持老行为（可直发），但响应里带提示，催用户去配。
	//
	// 注意这里用的是上面 io.ReadAll 读到的**原始字节**。若改成 c.ShouldBindJSON
	// 再拿结构体重新序列化去算 HMAC，键序与空白都会变，GitHub 的签名永远对不上。
	secretConfigured := strings.TrimSpace(product.WebhookSecret) != ""
	if secretConfigured {
		signature := c.GetHeader("X-Hub-Signature-256")
		if signature == "" {
			log.Printf("Rejected GitHub webhook without signature: product_id=%d, event=%s", product.ID, eventType)
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Missing X-Hub-Signature-256: this product has a webhook secret configured",
			})
			return
		}
		if !services.VerifyGitHubWebhookSignature(product.WebhookSecret, body, signature) {
			// 只记产品与事件，不记签名值本身（它虽然是派生值，但没有必要出现在日志里）。
			log.Printf("Rejected GitHub webhook with invalid signature: product_id=%d, event=%s", product.ID, eventType)
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Invalid X-Hub-Signature-256",
			})
			return
		}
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

	// 处理不同类型的GitHub事件。处理结果是一个结构化的 outcome，
	// 而不是「成功/失败」二元——被明确跳过的事件（不支持的 event、不支持的 action、
	// 没建指标）既不是成功也不是失败，用户需要知道是哪一种。
	outcome := &webhookOutcome{EventType: eventType}
	if err := h.processGitHubEvent(eventType, payload, &product, outcome); err != nil {
		log.Printf("Failed to process GitHub event: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to process event"})
		return
	}

	if outcome.Ignored {
		log.Printf("GitHub webhook ignored: event=%s, action=%s, reason=%s, product_id=%d",
			eventType, outcome.Action, outcome.Reason, product.ID)
	}

	// 这段 body 就是用户在 GitHub 仓库设置 → Recent Deliveries 里点开看到的内容。
	// 带出 event/action/inserted/ignored/reason，失败或跳过时不用翻服务端日志
	// 也能判断「是我发错事件了，还是产品里没建这个指标」。
	c.JSON(http.StatusOK, gin.H{
		"message":            "Webhook processed successfully",
		"event":              outcome.EventType,
		"action":             outcome.Action,
		"inserted":           outcome.Inserted,
		"ignored":            outcome.Ignored,
		"reason":             outcome.Reason,
		"metric_type":        outcome.MetricType,
		"value":              outcome.Value,
		"change":             outcome.Change,
		"report_id":          outcome.ReportID,
		"signature_verified": secretConfigured,
		"secret_set":         secretConfigured,
		// 未配置签名时显式提示一次：这条 URL 看得见的人都能往你的曲线上写数，
		// 回一句「建议配置 secret」比让用户永远不知道要便宜得多。
		"warning": webhookSecretWarning(secretConfigured),
	})
}

// webhookOutcome 记录一次 webhook 投递实际做了什么。
//
// 存在的理由：老实现里「不认识这个事件」「这个 action 不计数」「产品没建对应指标」
// 三件事全都表现为 200 + 一句 "Webhook processed successfully"，用户在 GitHub 的
// Recent Deliveries 里看不出任何区别，只能怀疑是自己的 webhook 配错了。
type webhookOutcome struct {
	EventType  string
	Action     string
	Inserted   bool
	Ignored    bool
	Reason     string
	MetricType string
	Value      float64
	Change     float64
	ReportID   uint
}

// 跳过原因。写成常量是因为它们会出现在用户能看到的响应与日志里，
// 拼错一个字母就等于给用户一句看不懂的英文。
const (
	reasonUnsupportedEvent    = "unsupported_event"
	reasonUnsupportedAction   = "unsupported_action"
	reasonNoopEvent           = "noop_event"
	reasonPing                = "ping"
	reasonMetricNotConfigured = "metric_not_configured"
	reasonDuplicateRelease    = "duplicate_release"
)

// webhookSecretWarning 在未配置 secret 时给出那句提醒；配了就不需要重复说。
func webhookSecretWarning(secretConfigured bool) string {
	if secretConfigured {
		return ""
	}
	return "webhook_secret_not_configured: 这个产品的 webhook 没有配置 secret，任何拿到 URL 的人都能伪造事件；建议在仓库设置里填一个 secret 并在产品详情页填入同一个值"
}

// processGitHubEvent 处理GitHub事件。
//
// 每个分支都把处理结果写进 outcome：写没写库（Inserted）、有没有被明确跳过
// （Ignored + Reason）。「不认识这个事件」不再是静默的 return nil，
// 而是 ignored=unsupported_event，用户在 Recent Deliveries 里能直接读到。
func (h *GitHubWebhookHandler) processGitHubEvent(eventType string, payload map[string]interface{}, product *models.Product, outcome *webhookOutcome) error {
	// action 先取出来放到 outcome：即使后面处理不了，用户也知道 GitHub 发的 action 是什么。
	if action, ok := payload["action"].(string); ok {
		outcome.Action = action
	}

	switch eventType {
	case "star":
		return h.handleStarEvent(payload, product, outcome)
	case "fork":
		return h.handleForkEvent(payload, product, outcome)
	case "issues":
		return h.handleIssuesEvent(payload, product, outcome)
	case "pull_request":
		return h.handlePullRequestEvent(payload, product, outcome)
	case "release":
		return h.handleReleaseEvent(payload, product, outcome)
	case "push":
		// 推送本身不改任何计数：明确告诉用户「这条是正常跳过的」，不是程序出错。
		outcome.Ignored = true
		outcome.Reason = reasonNoopEvent
		ref, _ := payload["ref"].(string)
		log.Printf("Push event: ref=%s, product_id=%d", ref, product.ID)
		return nil
	case "ping":
		// ping 是配置 webhook 时 GitHub 发的自检事件，本来就不该写数。
		outcome.Ignored = true
		outcome.Reason = reasonPing
		log.Printf("Received ping event for product %d", product.ID)
		return nil
	default:
		outcome.Ignored = true
		outcome.Reason = reasonUnsupportedEvent
		log.Printf("Unsupported GitHub event type: %s", eventType)
		return nil
	}
}

// handleStarEvent 处理star事件。
//
// created 与 deleted 都写 github_star 的当前总数快照（曲线连续，取消 star 会让它掉下来），
// 但 Message 必须分开：老实现一律写 "GitHub webhook: <action>"，用户在曲线上
// 看到 -1 却不知道是有人取消 star 还是自己误删了数据。
func (h *GitHubWebhookHandler) handleStarEvent(payload map[string]interface{}, product *models.Product, outcome *webhookOutcome) error {
	action, ok := outcome.Action, outcome.Action != ""
	if !ok {
		return fmt.Errorf("missing action in star event")
	}

	// created/deleted 之外（edited 等）不改变 star 数，明确跳过而不是照样写一条。
	if action != "created" && action != "deleted" {
		outcome.Ignored = true
		outcome.Reason = reasonUnsupportedAction
		log.Printf("Star event with unsupported action ignored: action=%s", action)
		return nil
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

	label := "新增 star"
	if action == "deleted" {
		label = "取消 star"
	}
	message := fmt.Sprintf("GitHub webhook: %s（当前 %d）", label, int(starCount))
	return h.recordWebhookMetric(product, "github_star", float64(starCount), message, outcome)
}

// handleForkEvent 处理fork事件
func (h *GitHubWebhookHandler) handleForkEvent(payload map[string]interface{}, product *models.Product, outcome *webhookOutcome) error {
	repo, ok := payload["repository"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("missing repository in fork event")
	}

	forkCount, ok := repo["forks_count"].(float64)
	if !ok {
		return fmt.Errorf("missing forks_count in repository")
	}

	log.Printf("Fork event: forks=%d", int(forkCount))

	message := "GitHub webhook: fork"
	if outcome.Action != "" {
		message = fmt.Sprintf("GitHub webhook: fork %s（当前 %d）", outcome.Action, int(forkCount))
	}
	return h.recordWebhookMetric(product, "github_fork", float64(forkCount), message, outcome)
}

// handleIssuesEvent 处理issues事件
func (h *GitHubWebhookHandler) handleIssuesEvent(payload map[string]interface{}, product *models.Product, outcome *webhookOutcome) error {
	action, ok := outcome.Action, outcome.Action != ""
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
		fmt.Sprintf("GitHub webhook: issues %s", action), outcome)
}

// handlePullRequestEvent 处理pull_request事件
func (h *GitHubWebhookHandler) handlePullRequestEvent(payload map[string]interface{}, product *models.Product, outcome *webhookOutcome) error {
	action, ok := outcome.Action, outcome.Action != ""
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
		fmt.Sprintf("GitHub webhook: pull_request %s", action), outcome)
}

// recordWebhookMetric 是 GitHub webhook 各事件共用的落库与分发入口：
// 找到产品下对应类型的指标 → 计算变化 → 写入报告 → 复用统一的
// 「事件 → 动作」分发（提醒/动作/大屏事件/通知），不再各自手搓 ScreenEvent。
//
// 指标不存在时不算错误（用户可能没建这个指标），但要记成 ignored，
// 让响应能区分「写进去了」和「产品里根本没有这个指标」。
func (h *GitHubWebhookHandler) recordWebhookMetric(product *models.Product, metricType string, newValue float64, message string, outcome *webhookOutcome) error {
	outcome.MetricType = metricType
	outcome.Value = newValue

	var metric models.Metric
	if err := database.DB.Where("product_id = ? AND type = ?", product.ID, metricType).First(&metric).Error; err != nil {
		outcome.Ignored = true
		outcome.Reason = reasonMetricNotConfigured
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

	outcome.Inserted = true
	outcome.Reason = ""
	outcome.Change = report.Change
	outcome.ReportID = report.ID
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
