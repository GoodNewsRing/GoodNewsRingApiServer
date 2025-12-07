package handlers

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

type MetricHandler struct {
	metricService   *services.MetricService
	productService  *services.ProductService
	githubService   *services.GitHubService
	httpPullService *services.HttpPullService
}

func NewMetricHandler() *MetricHandler {
	return &MetricHandler{
		metricService:   services.NewMetricService(),
		productService:  services.NewProductService(),
		githubService:   services.NewGitHubService(""),
		httpPullService: services.NewHttpPullService(),
	}
}

// 创建指标
func (h *MetricHandler) CreateMetric(c *gin.Context) {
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

	// 检查用户是否有权限在该产品中创建指标（管理员可以在所有产品中创建指标）
	if !user.IsAdmin &&
		!h.productService.IsUserProductMember(uint(productID), userID.(uint)) &&
		!h.productService.IsUserProductOwner(uint(productID), userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var metric models.Metric
	if err := c.ShouldBindJSON(&metric); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	metric.ProductID = uint(productID)

	if err := h.metricService.CreateMetric(&metric); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create metric"})
		return
	}

	c.JSON(http.StatusCreated, gin.H{"metric": metric})
}

// 获取产品指标列表
func (h *MetricHandler) GetProductMetrics(c *gin.Context) {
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

	metrics, err := h.metricService.GetProductMetrics(uint(productID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get metrics"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"metrics": metrics})
}

// 获取产品大屏监控数据
func (h *MetricHandler) GetProductDashboardMetrics(c *gin.Context) {
	productID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	// 验证产品是否存在
	product, err := h.productService.GetProductByID(uint(productID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Product not found"})
		return
	}

	// 获取产品指标及其最新数据
	metrics, err := h.metricService.GetProductMetricsWithLatestData(uint(productID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get dashboard metrics"})
		return
	}

	// 转换为大屏监控需要的格式
	dashboardMetrics := make([]map[string]interface{}, 0)
	for _, metric := range metrics {
		dashboardMetric := map[string]interface{}{
			"id":   metric.ID,
			"name": metric.Name,
			"unit": metric.Unit,
			"type": metric.Type,
		}

		// 如果有最新报告数据，添加数值和变化信息
		if len(metric.Reports) > 0 {
			latestReport := metric.Reports[0]
			dashboardMetric["value"] = latestReport.Value
			dashboardMetric["change"] = latestReport.Change
			if latestReport.Change > 0 {
				dashboardMetric["changeType"] = "increase"
			} else if latestReport.Change < 0 {
				dashboardMetric["changeType"] = "decrease"
			} else {
				dashboardMetric["changeType"] = "increase" // 默认为increase
			}
		} else {
			// 如果没有数据，设置默认值
			dashboardMetric["value"] = 0
			dashboardMetric["change"] = 0
			dashboardMetric["changeType"] = "increase"
		}

		dashboardMetrics = append(dashboardMetrics, dashboardMetric)
	}

	c.JSON(http.StatusOK, gin.H{
		"product": map[string]interface{}{
			"id":          product.ID,
			"name":        product.Name,
			"description": product.Description,
			"github_repo": product.GithubRepo,
		},
		"metrics": dashboardMetrics,
	})
}

// 上报指标数据
func (h *MetricHandler) ReportMetric(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	metricID, err := strconv.ParseUint(c.Param("metric_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid metric ID"})
		return
	}

	// 获取指标信息
	metric, err := h.metricService.GetMetricByID(uint(metricID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Metric not found"})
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

	// 检查用户是否有权限上报该指标（管理员可以上报所有指标）
	if !user.IsAdmin &&
		!h.productService.IsUserProductMember(metric.ProductID, userID.(uint)) &&
		!h.productService.IsUserProductOwner(metric.ProductID, userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var report models.MetricReport
	if err := c.ShouldBindJSON(&report); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	report.MetricID = uint(metricID)
	report.ProductID = metric.ProductID
	report.UserID = userID.(uint)

	if err := h.metricService.ReportMetric(&report); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to report metric"})
		return
	}

	c.JSON(http.StatusCreated, gin.H{"report": report})
}

// API Token方式上报指标数据
func (h *MetricHandler) ReportMetricByApiToken(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	metricID, err := strconv.ParseUint(c.Param("metric_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid metric ID"})
		return
	}

	// 获取指标信息
	metric, err := h.metricService.GetMetricByID(uint(metricID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Metric not found"})
		return
	}

	// 多级别Token权限检查
	tokenType, _ := c.Get("token_type")
	switch tokenType {
	case "metric":
		// 指标级别Token：只能访问指定的指标
		tokenMetricID, exists := c.Get("metric_id")
		if !exists || tokenMetricID.(uint) != uint(metricID) {
			c.JSON(http.StatusForbidden, gin.H{"error": "Token does not have permission for this metric"})
			return
		}
	case "product":
		// 产品级别Token：只能访问指定产品的指标
		tokenProductID, exists := c.Get("product_id")
		if !exists || tokenProductID.(uint) != metric.ProductID {
			c.JSON(http.StatusForbidden, gin.H{"error": "Token does not have permission for this product"})
			return
		}
	case "user":
		// 用户级别Token：检查用户是否有权限上报该指标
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

		// 检查用户是否有权限上报该指标（管理员可以上报所有指标）
		if !user.IsAdmin &&
			!h.productService.IsUserProductMember(metric.ProductID, userID.(uint)) &&
			!h.productService.IsUserProductOwner(metric.ProductID, userID.(uint)) {
			c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
			return
		}
	default:
		c.JSON(http.StatusForbidden, gin.H{"error": "Invalid token type"})
		return
	}

	var req struct {
		Value   float64 `json:"value" binding:"required"`
		Message string  `json:"message"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	report := &models.MetricReport{
		MetricID:  uint(metricID),
		ProductID: metric.ProductID,
		UserID:    userID.(uint),
		Value:     req.Value,
		Message:   req.Message,
	}

	if err := h.metricService.ReportMetric(report); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to report metric"})
		return
	}

	c.JSON(http.StatusCreated, gin.H{"report": report})
}

// 获取指标历史数据
func (h *MetricHandler) GetMetricHistory(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	metricID, err := strconv.ParseUint(c.Param("metric_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid metric ID"})
		return
	}

	daysStr := c.DefaultQuery("days", "30")
	days, err := strconv.Atoi(daysStr)
	if err != nil {
		days = 30
	}

	// 获取指标信息
	metric, err := h.metricService.GetMetricByID(uint(metricID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Metric not found"})
		return
	}

	// 检查用户是否有权限访问该指标
	if !h.productService.IsUserProductMember(metric.ProductID, userID.(uint)) &&
		!h.productService.IsUserProductOwner(metric.ProductID, userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	history, err := h.metricService.GetMetricHistory(uint(metricID), days)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get metric history"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"history": history})
}

// 获取产品所有指标的历史数据
func (h *MetricHandler) GetProductMetricsHistory(c *gin.Context) {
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

	daysStr := c.DefaultQuery("days", "30")
	days, err := strconv.Atoi(daysStr)
	if err != nil {
		days = 30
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

	history, err := h.metricService.GetProductMetricsHistory(uint(productID), days)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get metrics history"})
		return
	}

	// 转换数据格式为前端期望的格式
	var historyData []map[string]interface{}
	for metricID, reports := range history {
		for _, report := range reports {
			historyData = append(historyData, map[string]interface{}{
				"metric_id": metricID,
				"date":      report.CreatedAt.Format("2006-01-02"),
				"value":     report.Value,
				"change":    report.Change,
			})
		}
	}

	c.JSON(http.StatusOK, gin.H{"history": historyData})
}

// 获取单个指标详情
func (h *MetricHandler) GetMetric(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	metricID, err := strconv.ParseUint(c.Param("metric_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid metric ID"})
		return
	}

	// 获取指标信息
	metric, err := h.metricService.GetMetricByID(uint(metricID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Metric not found"})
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

	// 检查用户是否有权限访问该指标（管理员可以访问所有指标）
	if !user.IsAdmin &&
		!h.productService.IsUserProductMember(metric.ProductID, userID.(uint)) &&
		!h.productService.IsUserProductOwner(metric.ProductID, userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"metric": metric})
}

// 更新指标
func (h *MetricHandler) UpdateMetric(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	metricID, err := strconv.ParseUint(c.Param("metric_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid metric ID"})
		return
	}

	// 获取指标信息
	existingMetric, err := h.metricService.GetMetricByID(uint(metricID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Metric not found"})
		return
	}

	// 检查用户是否有权限更新该指标
	if !h.productService.IsUserProductMember(existingMetric.ProductID, userID.(uint)) &&
		!h.productService.IsUserProductOwner(existingMetric.ProductID, userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var metric models.Metric
	if err := c.ShouldBindJSON(&metric); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 不允许修改ProductID
	metric.ProductID = existingMetric.ProductID

	if err := h.metricService.UpdateMetric(uint(metricID), &metric); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update metric"})
		return
	}

	// 获取更新后的指标信息
	updatedMetric, err := h.metricService.GetMetricByID(uint(metricID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get updated metric"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"metric": updatedMetric})
}

// 删除指标
func (h *MetricHandler) DeleteMetric(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	metricID, err := strconv.ParseUint(c.Param("metric_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid metric ID"})
		return
	}

	// 获取指标信息
	metric, err := h.metricService.GetMetricByID(uint(metricID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Metric not found"})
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

	// 检查用户是否有权限删除该指标（管理员可以删除所有指标）
	if !user.IsAdmin &&
		!h.productService.IsUserProductMember(metric.ProductID, userID.(uint)) &&
		!h.productService.IsUserProductOwner(metric.ProductID, userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	if err := h.metricService.DeleteMetric(uint(metricID)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete metric"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Metric deleted successfully"})
}

// 切换指标状态
func (h *MetricHandler) ToggleMetricStatus(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	metricID, err := strconv.ParseUint(c.Param("metric_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid metric ID"})
		return
	}

	// 获取指标信息
	metric, err := h.metricService.GetMetricByID(uint(metricID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Metric not found"})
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

	// 检查用户是否有权限修改该指标（管理员可以修改所有指标）
	if !user.IsAdmin &&
		!h.productService.IsUserProductMember(metric.ProductID, userID.(uint)) &&
		!h.productService.IsUserProductOwner(metric.ProductID, userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var req struct {
		Enabled bool `json:"enabled"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if err := h.metricService.ToggleMetricStatus(uint(metricID), req.Enabled); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to toggle metric status"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Metric status updated successfully"})
}

// 同步GitHub数据到指标
func (h *MetricHandler) SyncGitHubData(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	metricID, err := strconv.ParseUint(c.Param("metric_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid metric ID"})
		return
	}

	// 获取指标信息
	metric, err := h.metricService.GetMetricByID(uint(metricID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Metric not found"})
		return
	}

	// 检查用户是否有权限操作该指标
	if !h.productService.IsUserProductMember(metric.ProductID, userID.(uint)) &&
		!h.productService.IsUserProductOwner(metric.ProductID, userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	// 检查是否是GitHub类型的指标
	if !isGitHubMetricType(metric.Type) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "This metric is not a GitHub metric type"})
		return
	}

	// 检查配置信息中是否有GitHub仓库URL
	if metric.Config == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "GitHub repository URL not configured"})
		return
	}

	// 解析配置，提取仓库URL
	var config struct {
		RepositoryUrl string `json:"repositoryUrl"`
	}
	if err := json.Unmarshal([]byte(metric.Config), &config); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid metric configuration"})
		return
	}

	if config.RepositoryUrl == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "GitHub repository URL not configured"})
		return
	}

	// 从GitHub获取仓库信息，使用产品owner的GitHub API Token
	repo, err := h.githubService.FetchRepoInfoWithUserToken(config.RepositoryUrl, metric.ProductID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch GitHub data: " + err.Error()})
		return
	}

	// 根据指标类型获取对应的数值
	var value float64
	switch metric.Type {
	case "github_star":
		value = float64(repo.Stars)
	case "github_fork":
		value = float64(repo.Forks)
	case "github_watch":
		value = float64(repo.Watchers)
	case "github_issue":
		value = float64(repo.Issues)
	case "github_pr":
		value = float64(repo.PullReqs)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "Unsupported GitHub metric type"})
		return
	}

	// 创建指标报告
	report := &models.MetricReport{
		MetricID:  uint(metricID),
		ProductID: metric.ProductID,
		UserID:    userID.(uint),
		Value:     value,
		Message:   "Synced from GitHub",
	}

	if err := h.metricService.ReportMetric(report); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save metric data"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "GitHub data synced successfully",
		"report":  report,
		"repo":    repo,
	})
}

// 检查是否是GitHub指标类型
func isGitHubMetricType(metricType string) bool {
	githubTypes := []string{"github_star", "github_fork", "github_watch", "github_issue", "github_pr"}
	for _, t := range githubTypes {
		if t == metricType {
			return true
		}
	}
	return false
}

// 手动触发HTTP Pull指标拉取
func (h *MetricHandler) TriggerHttpPull(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	metricID, err := strconv.ParseUint(c.Param("metric_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid metric ID"})
		return
	}

	// 获取指标信息
	metric, err := h.metricService.GetMetricByID(uint(metricID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Metric not found"})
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

	// 检查用户是否有权限操作该指标（管理员可以操作所有指标）
	if !user.IsAdmin &&
		!h.productService.IsUserProductMember(metric.ProductID, userID.(uint)) &&
		!h.productService.IsUserProductOwner(metric.ProductID, userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	// 检查是否是HTTP API类型的指标
	if metric.Type != "http_api" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "This metric is not an HTTP API type"})
		return
	}

	// 检查配置信息
	if metric.Config == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "HTTP API configuration not found"})
		return
	}

	// 解析配置检查是否为pull模式
	var config struct {
		Mode string `json:"mode"`
	}
	if err := json.Unmarshal([]byte(metric.Config), &config); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid metric configuration"})
		return
	}

	if config.Mode != "pull" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "This metric is not in pull mode"})
		return
	}

	// 触发拉取
	if err := h.httpPullService.PullMetricData(uint(metricID)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to pull metric data: " + err.Error()})
		return
	}

	// 获取最新的报告数据
	reports, err := h.metricService.GetMetricHistory(uint(metricID), 1)
	if err == nil && len(reports) > 0 {
		c.JSON(http.StatusOK, gin.H{
			"message": "Metric data pulled successfully",
			"report":  reports[0],
		})
	} else {
		c.JSON(http.StatusOK, gin.H{
			"message": "Metric data pulled successfully",
		})
	}
}
