package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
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

	// 公开大屏的唯一判定点：与 WS /ws/products/:id 共用 services.DashboardAccess，
	// 避免「HTTP 关了、WS 还开着」这种各自为政的漏判。
	switch err := services.DashboardAccess(uint(productID)); {
	case errors.Is(err, services.ErrDashboardNotPublic):
		c.JSON(http.StatusForbidden, gin.H{
			"error": "Public dashboard is closed for this product",
			"code":  "DASHBOARD_NOT_PUBLIC",
		})
		return
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Product not found"})
		return
	case err != nil:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check dashboard access"})
		return
	}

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
	// 同一个响应里所有指标共用一个 now：否则一次请求会出现两个基准时刻，
	// 「3 小时前」和「3.1 小时前」并排出现，看起来像两套口径。
	now := time.Now()
	freshnessItems := make([]services.MetricFreshness, 0, len(metrics))
	for _, metric := range metrics {
		dashboardMetric := map[string]interface{}{
			"id":   metric.ID,
			"name": metric.Name,
			"unit": metric.Unit,
			"type": metric.Type,
			// 目标值是公开大屏也要看到的东西：会议室里最常问的是「离目标还差多少」。
			"target_value": metric.TargetValue,
			"target_date":  metric.TargetDate,
		}

		var lastReportAt *time.Time
		// 如果有最新报告数据，添加数值和变化信息
		if len(metric.Reports) > 0 {
			latestReport := metric.Reports[0]
			dashboardMetric["value"] = latestReport.Value
			dashboardMetric["change"] = latestReport.Change
			at := latestReport.CreatedAt
			lastReportAt = &at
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
		// 时效：这块屏上的数字是不是「现在的」。以前只给值不给时间，
		// 06-22 的数字和刚刚的数字长得一模一样，会议室里的人却以为在看实时。
		// 从未上报时 ComputeFreshness(nil) 直接给出 stale=true / level=never：
		// 一个从没出现过数字的指标，屏上显示的任何值都不是现状。
		freshness := services.ComputeFreshness(lastReportAt, now)
		dashboardMetric["freshness"] = freshness
		freshnessItems = append(freshnessItems, freshness)
		if metric.TargetValue > 0 {
			current, _ := dashboardMetric["value"].(float64)
			dashboardMetric["progress_percent"] = calculateTargetProgress(current, metric.TargetValue)
			dashboardMetric["remaining"] = metric.TargetValue - current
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
		// 整块屏的时效汇总：大屏顶部要一句话说清楚「这块屏上 N 个指标有几个已经 X 天没更新」，
		// 而不是让观众逐个卡片去读小字。
		"freshness": services.SummarizeFreshness(freshnessItems),
	})
}

// 上报指标数据（支持 JWT 和 API Token 双模式认证）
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

	// 权限校验：根据认证类型执行不同检查
	authType, _ := c.Get("auth_type")
	if authType == "api_token" {
		tokenType, _ := c.Get("token_type")
		switch tokenType {
		case "metric":
			tokenMetricID, exists := c.Get("metric_id")
			if !exists || tokenMetricID.(uint) != uint(metricID) {
				c.JSON(http.StatusForbidden, gin.H{"error": "Token does not have permission for this metric"})
				return
			}
		case "product":
			tokenProductID, exists := c.Get("product_id")
			if !exists || tokenProductID.(uint) != metric.ProductID {
				c.JSON(http.StatusForbidden, gin.H{"error": "Token does not have permission for this product"})
				return
			}
		case "user":
			// user-level token 走正常权限检查
		default:
			c.JSON(http.StatusForbidden, gin.H{"error": "Invalid token type"})
			return
		}
	}

	// JWT 和 user-level token 的权限检查
	if authType == "jwt" || (authType == "api_token" && c.GetString("token_type") == "user") {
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

		if !user.IsAdmin &&
			!h.productService.IsUserProductMember(metric.ProductID, userID.(uint)) &&
			!h.productService.IsUserProductOwner(metric.ProductID, userID.(uint)) {
			c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
			return
		}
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

	// 转换数据格式为前端期望的格式。
	//
	// date 必须带时间（RFC3339），不能只给 "2006-01-02"：
	// 前端 MetricChart 按首尾两点的跨度决定标签粒度（≤30 分钟显示 时:分，≤1 天显示 时:00）。
	// 只给日期时，当天所有点都解析成同一个零点，跨度恒为 0，X 轴会整排显示同一个时刻
	//（线上实测全部显示 08:00），曲线看起来像「同一秒内暴涨」。
	var historyData []map[string]interface{}
	for metricID, reports := range history {
		for _, report := range reports {
			historyData = append(historyData, map[string]interface{}{
				"metric_id": metricID,
				"date":      report.CreatedAt.Format(time.RFC3339),
				"value":     report.Value,
				"change":    report.Change,
			})
		}
	}
	// map 遍历顺序随机，按时间排序后再交给图表，否则折线会来回折返。
	sort.Slice(historyData, func(i, j int) bool {
		return historyData[i]["date"].(string) < historyData[j]["date"].(string)
	})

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

	// 检查是否是GitHub类型的指标。
	// github_release 是事件型（由 release webhook 累计），GitHub 快照接口里没有
	// 「历史发布总数」这一项，手动同步取不到数，必须明确拒绝而不是发一条 0。
	if metric.Type == "github_release" {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "GitHub Releases 是事件型指标：只由 release webhook 累计，不能手动同步",
		})
		return
	}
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
	repositoryURL, err := githubRepositoryURL(metric.Config)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid metric configuration"})
		return
	}
	if repositoryURL == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "GitHub repository URL not configured"})
		return
	}

	// 从GitHub获取仓库信息，使用产品owner的GitHub API Token
	repo, err := h.githubService.FetchRepoInfoWithUserToken(repositoryURL, metric.ProductID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch GitHub data: " + err.Error()})
		return
	}

	value, ok := GitHubMetricValue(metric.Type, GitHubRepoCounts{
		Stars:    repo.Stars,
		Forks:    repo.Forks,
		Watchers: repo.Watchers,
		Issues:   repo.Issues,
		PullReqs: repo.PullReqs,
	})
	if !ok {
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

// ImportMetricReports 批量导入该指标的历史上报（POST /api/metrics/:metric_id/reports/import）。
//
// 为什么做这个：用户从别的工具或表格迁徙过来时，历史数据进不来，周对比、月趋势、
// 动量、异常基线、日报就都没有基准——产品值钱的「结论」在空数据上无从谈起。
// 权限校验与 ReportMetric 完全同构（同一套 JWT / API Token 双模式），免得出现
// 「能逐条上报却不能批量导入」或反过来的越权缺口。
func (h *MetricHandler) ImportMetricReports(c *gin.Context) {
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

	metric, err := h.metricService.GetMetricByID(uint(metricID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Metric not found"})
		return
	}

	authType, _ := c.Get("auth_type")
	if authType == "api_token" {
		tokenType, _ := c.Get("token_type")
		switch tokenType {
		case "metric":
			tokenMetricID, exists := c.Get("metric_id")
			if !exists || tokenMetricID.(uint) != uint(metricID) {
				c.JSON(http.StatusForbidden, gin.H{"error": "Token does not have permission for this metric"})
				return
			}
		case "product":
			tokenProductID, exists := c.Get("product_id")
			if !exists || tokenProductID.(uint) != metric.ProductID {
				c.JSON(http.StatusForbidden, gin.H{"error": "Token does not have permission for this product"})
				return
			}
		case "user":
			// user-level token 走正常权限检查
		default:
			c.JSON(http.StatusForbidden, gin.H{"error": "Invalid token type"})
			return
		}
	}

	if authType == "jwt" || (authType == "api_token" && c.GetString("token_type") == "user") {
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
		if !user.IsAdmin &&
			!h.productService.IsUserProductMember(metric.ProductID, userID.(uint)) &&
			!h.productService.IsUserProductOwner(metric.ProductID, userID.(uint)) {
			c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
			return
		}
	}

	// body 两种形态都收：`{"reports":[...]}` 与直接 `[...]`。
	// 用 RawMessage 先判断首字符，而不是连着两次 ShouldBindJSON——gin 的 body
	// 读过一次就空了，第二次必然失败（之前就这么把裸数组当成 400 拒掉了）。
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无法读取请求体"})
		return
	}
	trimmed := bytes.TrimSpace(raw)
	var rows []services.MetricImportRow
	if len(trimmed) > 0 && trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &rows); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	} else {
		var payload struct {
			Reports []services.MetricImportRow `json:"reports"`
		}
		if err := json.Unmarshal(trimmed, &payload); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		rows = payload.Reports
	}

	reportUserID := userID.(uint)
	if reportUserID == 0 {
		reportUserID = services.ReportUserIDForProduct(metric.ProductID)
	}

	result, err := services.NewMetricImportService().ImportReports(metric, metric.ProductID, reportUserID, rows)
	if err != nil {
		if errors.Is(err, services.ErrMetricImportEmpty) || errors.Is(err, services.ErrMetricImportTooLarge) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to import metric reports"})
		return
	}

	c.JSON(http.StatusOK, result)
}

// ExportMetricHistory 把指标历史导出为 CSV（GET /api/metrics/:metric_id/history.csv）。
//
// 为什么做这个：用户要拿数据去汇报、算留存、贴到周报里——没有导出就只能截图。
// 用 CSV 而不是 xlsx：零依赖、Excel/Numbers/Sheets 都能打开，也不会引入新的库。
func (h *MetricHandler) ExportMetricHistory(c *gin.Context) {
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
	metric, err := h.metricService.GetMetricByID(uint(metricID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Metric not found"})
		return
	}
	if !h.productService.IsUserProductMember(metric.ProductID, userID.(uint)) &&
		!h.productService.IsUserProductOwner(metric.ProductID, userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	days := 30
	if v := c.Query("days"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 365 {
			days = n
		}
	}
	history, err := h.metricService.GetMetricHistory(uint(metricID), days)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get metric history"})
		return
	}

	// CSV 里出现的用户可控文本（指标名）必须转义：逗号、引号、换行都会破坏结构。
	unit := metric.Unit
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition",
		fmt.Sprintf(`attachment; filename="metric-%d-history.csv"`, metric.ID))
	var b strings.Builder
	// Excel 打开无 BOM 的 UTF-8 CSV 会把中文当乱码（单位列首当其冲）。
	// 加 UTF-8 BOM 是让「双击就能看」成立的最低成本做法。
	b.WriteString("\ufeff")
	b.WriteString("time,value,change,unit\n")
	for _, r := range history {
		b.WriteString(fmt.Sprintf("%s,%s,%s,%s\n",
			r.CreatedAt.Format("2006-01-02 15:04:05"),
			formatCSVNumber(r.Value), formatCSVNumber(r.Change), csvQuote(unit)))
	}
	c.String(http.StatusOK, b.String())
}

// formatCSVNumber 数字原样输出（不千分位），方便表格工具直接当数值列解析。
func formatCSVNumber(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// csvQuote 按 RFC 4180 转义：含逗号/引号/换行的字段要整体加引号并把引号翻倍。
func csvQuote(s string) string {
	if !strings.ContainsAny(s, ",\"\n\r") {
		return s
	}
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}
