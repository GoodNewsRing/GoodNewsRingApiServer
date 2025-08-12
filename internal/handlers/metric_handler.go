package handlers

import (
	"net/http"
	"strconv"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

type MetricHandler struct {
	metricService  *services.MetricService
	productService *services.ProductService
}

func NewMetricHandler() *MetricHandler {
	return &MetricHandler{
		metricService:  services.NewMetricService(),
		productService: services.NewProductService(),
	}
}

// 创建指标
func (h *MetricHandler) CreateMetric(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	productID, err := strconv.ParseUint(c.Param("product_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	// 检查用户是否有权限在该产品中创建指标
	if !h.productService.IsUserProductMember(uint(productID), userID.(uint)) && 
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

	productID, err := strconv.ParseUint(c.Param("product_id"), 10, 32)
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

	metrics, err := h.metricService.GetProductMetrics(uint(productID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get metrics"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"metrics": metrics})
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

	// 检查用户是否有权限上报该指标
	if !h.productService.IsUserProductMember(metric.ProductID, userID.(uint)) && 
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

	// 检查用户是否有权限上报该指标
	if !h.productService.IsUserProductMember(metric.ProductID, userID.(uint)) && 
	   !h.productService.IsUserProductOwner(metric.ProductID, userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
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

	productID, err := strconv.ParseUint(c.Param("product_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	daysStr := c.DefaultQuery("days", "30")
	days, err := strconv.Atoi(daysStr)
	if err != nil {
		days = 30
	}

	// 检查用户是否有权限访问该产品
	if !h.productService.IsUserProductMember(uint(productID), userID.(uint)) && 
	   !h.productService.IsUserProductOwner(uint(productID), userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	history, err := h.metricService.GetProductMetricsHistory(uint(productID), days)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get metrics history"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"history": history})
} 