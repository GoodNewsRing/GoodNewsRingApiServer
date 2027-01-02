package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

type ProductHandler struct {
	productService *services.ProductService
	metricService  *services.MetricService
	githubService  *services.GitHubService
}

func NewProductHandler() *ProductHandler {
	return &ProductHandler{
		productService: services.NewProductService(),
		metricService:  services.NewMetricService(),
		githubService:  services.NewGitHubService(""),
	}
}

// 创建产品
func (h *ProductHandler) CreateProduct(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	var product models.Product
	if err := c.ShouldBindJSON(&product); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	product.OwnerID = userID.(uint)
	// 产品归属创建者所在租户，后续所有访问校验都以该字段为准。
	if userVal, ok := c.Get("user"); ok {
		if u, ok := userVal.(models.User); ok {
			product.TenantID = u.TenantID
		}
	}

	if err := h.productService.CreateProduct(&product); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create product"})
		return
	}

	// 自动将创建者添加为团队成员
	if err := h.productService.AddProductMember(product.ID, userID.(uint), "owner"); err != nil {
		// 记录错误但不影响产品创建
		// TODO: 可以考虑添加日志记录
	}

	// 如果配置了GitHub仓库，自动创建GitHub相关指标
	if product.GithubRepo != "" {
		if err := h.createGitHubMetrics(&product); err != nil {
			// 记录错误但不影响产品创建
			// TODO: 可以考虑添加日志记录
		}
	}

	c.JSON(http.StatusCreated, gin.H{"product": product})
}

// 获取用户的产品列表
func (h *ProductHandler) GetUserProducts(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	products, err := h.productService.GetUserProducts(userID.(uint))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get products"})
		return
	}

	// 为每个产品添加GitHub仓库信息（使用缓存数据，避免同步API调用）
	productsWithGitHub := make([]map[string]interface{}, len(products))
	for i, product := range products {
		productMap := map[string]interface{}{
			"id":           product.ID,
			"name":         product.Name,
			"description":  product.Description,
			"owner_id":     product.OwnerID,
			"github_repo":  product.GithubRepo,
			"homepage_url": product.HomepageURL,
			"created_at":   product.CreatedAt,
			"updated_at":   product.UpdatedAt,
			"owner":        product.Owner,
			"members":      product.Members,
			"metrics":      product.Metrics,
		}

		// 从缓存的GitHub仓库数据获取Star数，避免同步API调用
		if product.GithubRepo != "" {
			if stars := h.getCachedGitHubStars(product.GithubRepo); stars >= 0 {
				productMap["github_stars"] = stars
			} else {
				productMap["github_stars"] = 0
			}
		} else {
			productMap["github_stars"] = 0
		}

		productsWithGitHub[i] = productMap
	}

	c.JSON(http.StatusOK, gin.H{"products": productsWithGitHub})
}

// 获取产品详情
func (h *ProductHandler) GetProduct(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	productID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	// 获取当前用户信息
	userInterface, exists := c.Get("user")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	user, ok := userInterface.(models.User)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "用户信息格式错误"})
		return
	}

	// 检查用户是否有权限访问该产品（管理员可以访问所有产品）
	if !user.IsAdmin &&
		!h.productService.IsUserProductMember(uint(productID), userID.(uint)) &&
		!h.productService.IsUserProductOwner(uint(productID), userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	product, err := h.productService.GetProductByID(uint(productID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Product not found"})
		return
	}

	// 为每个指标添加当前值
	productWithCurrentValues := h.addCurrentValuesToProduct(product)

	c.JSON(http.StatusOK, gin.H{"product": productWithCurrentValues})
}

// 更新产品
func (h *ProductHandler) UpdateProduct(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	productID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	// 检查用户是否是产品所有者
	if !h.productService.IsUserProductOwner(uint(productID), userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only product owner can update product"})
		return
	}

	var updateData struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		GithubRepo  string `json:"github_repo"`
		HomepageURL string `json:"homepage_url"`
		// 指针：老客户端与 AI 助手不带这个字段时保持不变，而不是被零值悄悄关掉大屏。
		PublicDashboard *bool `json:"public_dashboard"`
	}

	if err := c.ShouldBindJSON(&updateData); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if err := h.productService.UpdateProduct(uint(productID), updateData.Name, updateData.Description, updateData.GithubRepo, updateData.HomepageURL); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update product"})
		return
	}

	// 显式给了才改：省略等于「别动我现在的设置」。
	if updateData.PublicDashboard != nil {
		if err := h.productService.UpdateProductVisibility(uint(productID), *updateData.PublicDashboard); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update dashboard visibility"})
			return
		}
	}

	// 获取更新后的产品信息
	product, err := h.productService.GetProductByID(uint(productID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get updated product"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"product": product})
}

// 添加产品成员
func (h *ProductHandler) AddMember(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	productID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	// 检查用户是否是产品所有者
	if !h.productService.IsUserProductOwner(uint(productID), userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only product owner can add members"})
		return
	}

	var req struct {
		UserID uint   `json:"user_id"`
		Role   string `json:"role"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if err := h.productService.AddMember(uint(productID), req.UserID, req.Role); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to add member"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Member added successfully"})
}

// 移除产品成员
func (h *ProductHandler) RemoveMember(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	productID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	memberID, err := strconv.ParseUint(c.Param("member_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid member ID"})
		return
	}

	// 检查用户是否是产品所有者
	if !h.productService.IsUserProductOwner(uint(productID), userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only product owner can remove members"})
		return
	}

	if err := h.productService.RemoveMember(uint(productID), uint(memberID)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to remove member"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Member removed successfully"})
}

// GetProductMembers 获取产品成员列表
func (h *ProductHandler) GetProductMembers(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	productID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	// 检查用户是否有权限查看成员列表（产品owner或成员）
	if !h.productService.IsUserProductOwner(uint(productID), userID.(uint)) &&
		!h.productService.IsUserProductMember(uint(productID), userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Permission denied"})
		return
	}

	members, err := h.productService.GetProductMembers(uint(productID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get product members"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"members": members})
}

// 删除产品
func (h *ProductHandler) DeleteProduct(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	productID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	// 检查用户是否是产品所有者
	if !h.productService.IsUserProductOwner(uint(productID), userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only product owner can delete product"})
		return
	}

	// 删除产品
	if err := h.productService.DeleteProduct(uint(productID)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete product"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Product deleted successfully"})
}

// addCurrentValuesToProduct 为产品的指标添加当前值
func (h *ProductHandler) addCurrentValuesToProduct(product *models.Product) map[string]interface{} {
	productMap := map[string]interface{}{
		"id":           product.ID,
		"name":         product.Name,
		"description":  product.Description,
		"owner_id":     product.OwnerID,
		"github_repo":  product.GithubRepo,
		"homepage_url": product.HomepageURL,
		"created_at":   product.CreatedAt,
		"updated_at":   product.UpdatedAt,
		"owner":        product.Owner,
		"members":      product.Members,
		// 详情页要回答「这个产品的 webhook 有签名校验吗」。只给布尔与设置时间，
		// 明文 secret 永远不经过这条响应（模型字段本身也是 json:"-"）。
		"webhook_secret_set":        strings.TrimSpace(product.WebhookSecret) != "",
		"webhook_secret_updated_at": product.WebhookSecretUpdatedAt,
	}

	// 为每个指标添加当前值
	if len(product.Metrics) > 0 {
		metricsWithCurrentValue := make([]map[string]interface{}, len(product.Metrics))
		for i, metric := range product.Metrics {
			metricMap := map[string]interface{}{
				"id":           metric.ID,
				"name":         metric.Name,
				"description":  metric.Description,
				"unit":         metric.Unit,
				"type":         metric.Type,
				"enabled":      metric.Enabled,
				"config":       metric.Config,
				"target_value": metric.TargetValue,
				"target_date":  metric.TargetDate,
				"created_at":   metric.CreatedAt,
				"updated_at":   metric.UpdatedAt,
			}

			// 获取最新的指标报告来获取当前值；同时算进度，前端不必自己重复实现
			// 「除以目标」的口径（除零、超过 100% 的处理都在一处）。
			var latestReport models.MetricReport
			current := float64(0)
			if err := database.DB.Where("metric_id = ?", metric.ID).
				Order("created_at DESC, id DESC").
				First(&latestReport).Error; err == nil {
				current = latestReport.Value
			}
			metricMap["current_value"] = current
			if metric.TargetValue > 0 {
				metricMap["progress_percent"] = calculateTargetProgress(current, metric.TargetValue)
				metricMap["remaining"] = metric.TargetValue - current
			}

			metricsWithCurrentValue[i] = metricMap
		}
		productMap["metrics"] = metricsWithCurrentValue
	} else {
		productMap["metrics"] = []interface{}{}
	}

	return productMap
}

// getCachedGitHubStars 从缓存的GitHub仓库数据获取Star数，避免同步API调用
func (h *ProductHandler) getCachedGitHubStars(repoURL string) int {
	// 解析GitHub仓库URL
	// 支持格式：https://github.com/owner/repo 或 github.com/owner/repo
	repoURL = strings.TrimPrefix(repoURL, "https://")
	repoURL = strings.TrimPrefix(repoURL, "http://")
	repoURL = strings.TrimPrefix(repoURL, "github.com/")

	parts := strings.Split(repoURL, "/")
	if len(parts) < 2 {
		return -1
	}

	owner := parts[0]
	repoName := parts[1]
	fullName := fmt.Sprintf("%s/%s", owner, repoName)

	// 查询缓存的GitHub仓库数据
	var existingRepo models.GitHubRepo
	if err := database.DB.Where("full_name = ?", fullName).First(&existingRepo).Error; err == nil {
		return existingRepo.Stars
	}

	// 如果没有缓存数据，返回-1表示未知
	return -1
}

// createGitHubMetrics 为产品自动创建GitHub相关指标
func (h *ProductHandler) createGitHubMetrics(product *models.Product) error {
	// 定义GitHub相关指标
	githubMetrics := []struct {
		Name        string
		Type        string
		Unit        string
		Description string
	}{
		{
			Name:        "GitHub Stars",
			Type:        "github_star",
			Unit:        "个",
			Description: "GitHub仓库的Star数量",
		},
		{
			Name:        "GitHub Forks",
			Type:        "github_fork",
			Unit:        "个",
			Description: "GitHub仓库的Fork数量",
		},
		{
			Name:        "GitHub Issues",
			Type:        "github_issue",
			Unit:        "个",
			Description: "GitHub仓库的开放Issue数量",
		},
		{
			Name:        "GitHub Pull Requests",
			Type:        "github_pr",
			Unit:        "个",
			Description: "GitHub仓库的开放Pull Request数量",
		},
		{
			Name:        "GitHub Watchers",
			Type:        "github_watch",
			Unit:        "个",
			Description: "GitHub仓库的Watcher数量",
		},
	}

	// 指标 Config 必须写成 {"repositoryUrl": ...}：手动同步（SyncGitHubData）、
	// 提醒变量里的 ${repo_name}、AI 助手的同步动作都按这个字段名解析。
	// 历史实现存的是裸 URL，导致「手动同步」一直报「GitHub repository URL not configured」。
	configBytes, _ := json.Marshal(map[string]string{"repositoryUrl": product.GithubRepo})
	configJSON := string(configBytes)

	// 为每个指标创建记录
	for _, metricDef := range githubMetrics {
		metric := models.Metric{
			ProductID:   product.ID,
			Name:        metricDef.Name,
			Type:        metricDef.Type,
			Unit:        metricDef.Unit,
			Description: metricDef.Description,
			Enabled:     true,
			Config:      configJSON, // {"repositoryUrl": "https://github.com/owner/repo"}
		}

		if err := h.metricService.CreateMetric(&metric); err != nil {
			return err
		}
	}

	return nil
}

// GetWebhookURL 获取产品的GitHub webhook URL
func (h *ProductHandler) GetWebhookURL(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	productID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	// 检查用户是否有权限访问该产品
	if !h.productService.IsUserProductMember(uint(productID), userID.(uint)) &&
		!h.productService.IsUserProductOwner(uint(productID), userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	product, err := h.productService.GetProductByID(uint(productID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Product not found"})
		return
	}

	// 构建webhook URL
	// 格式：http://your-domain.com/api/webhooks/github/{webhook_token}
	webhookURL := fmt.Sprintf("%s/api/webhooks/github/%s", getBaseURL(c), product.WebhookToken)

	// secret 明文绝不回显：这是要贴到 GitHub 的第二把钥匙。这里只回答「设没设」，
	// 前端据此决定显示「已开启签名校验」还是「还没配，URL 泄露就能被伪造」。
	secretSet := strings.TrimSpace(product.WebhookSecret) != ""

	c.JSON(http.StatusOK, gin.H{
		"webhook_url":               webhookURL,
		"webhook_token":             product.WebhookToken,
		"webhook_secret_set":        secretSet,
		"webhook_secret_updated_at": product.WebhookSecretUpdatedAt,
		"instructions":              "将此URL配置到您的GitHub仓库的Webhook设置中，Content type 选择'application/json'。已接入的事件：star（新增/取消分开标注）、fork、issues、pull_request、release（按 tag 累计发布次数，需先在指标里建 GitHub Releases）、ping（自检）、push（明确跳过）。其它事件会返回 ignored 说明而不是假装处理成功；每次投递的响应体都带 event/action/inserted，可直接在 GitHub 的 Recent Deliveries 里核对。请把 Secret 填成这里生成的签名密钥，否则任何人都能伪造事件。",
	})
}

// SetWebhookSecret 设置（或生成）产品的 webhook secret。
// 入参 secret 留空表示由服务端生成一个；无论哪种，明文只在这一次响应里出现一次，
// 供用户复制到 GitHub 仓库设置——之后任何接口都不会再回显它。
func (h *ProductHandler) SetWebhookSecret(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	productID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}
	// 写操作只允许所有者：成员能看 URL，但不该替所有者改「谁能往这条曲线的数据里写」。
	if !h.productService.IsUserProductOwner(uint(productID), userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only product owner can change webhook secret"})
		return
	}

	var req struct {
		Secret string `json:"secret"`
	}
	// 空 body 也合法（等价于「帮我生成一个」），所以绑定失败不打断，只当作没填。
	_ = c.ShouldBindJSON(&req)

	secret, err := h.productService.SetProductWebhookSecret(uint(productID), req.Secret)
	if err != nil {
		if errors.Is(err, services.ErrWebhookSecretTooShort) || errors.Is(err, services.ErrWebhookSecretTooLong) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save webhook secret"})
		return
	}

	// 明文只在此处出现一次；调用方复制走即可。
	c.JSON(http.StatusOK, gin.H{
		"webhook_secret": secret,
		"secret_set":     true,
		"message":        "请把同一个值填到 GitHub 仓库 Webhook 设置的 Secret 里；这个值以后不会再显示。",
	})
}

// ClearWebhookSecret 清除产品的 webhook secret，回到「不校验签名」的老行为。
func (h *ProductHandler) ClearWebhookSecret(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	productID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}
	if !h.productService.IsUserProductOwner(uint(productID), userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only product owner can change webhook secret"})
		return
	}

	if err := h.productService.ClearProductWebhookSecret(uint(productID)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to clear webhook secret"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"secret_set": false,
		"warning":    "已关闭签名校验：现在拿到这条 URL 的人都能伪造事件，建议重新配置 secret。",
	})
}

// getBaseURL 获取基础URL
func getBaseURL(c *gin.Context) string {
	// 优先使用配置的前端URL作为基础URL
	if frontendURL := c.GetHeader("X-Frontend-URL"); frontendURL != "" {
		return frontendURL
	}

	// 从请求头获取
	scheme := "http"
	if c.GetHeader("X-Forwarded-Proto") == "https" || c.Request.TLS != nil {
		scheme = "https"
	}

	host := c.GetHeader("X-Forwarded-Host")
	if host == "" {
		host = c.Request.Host
	}

	return fmt.Sprintf("%s://%s", scheme, host)
}

// calculateTargetProgress 计算目标进度百分比。
// 口径固定在一处：目标 <= 0 视为未设目标（返回 0）；超过目标时封顶 100，
// 但 remaining 仍可能为负——前端据此显示「已超目标」而不是把进度条撑爆。
func calculateTargetProgress(current, target float64) float64 {
	if target <= 0 {
		return 0
	}
	p := (current / target) * 100
	if p > 100 {
		return 100
	}
	if p < 0 {
		return 0
	}
	return p
}
