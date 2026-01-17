package handlers

import (
	"net/http"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

type DashboardHandler struct {
	productService *services.ProductService
	metricService  *services.MetricService
	userService    *services.UserService
}

func NewDashboardHandler() *DashboardHandler {
	return &DashboardHandler{
		productService: services.NewProductService(),
		metricService:  services.NewMetricService(),
		userService:    services.NewUserService(),
	}
}

// DashboardStats 仪表板统计数据结构
type DashboardStats struct {
	MyProducts     int                  `json:"my_products"`     // 我的产品数量
	ActiveMetrics  int                  `json:"active_metrics"`  // 活跃指标数量
	TeamMembers    int                  `json:"team_members"`    // 团队成员数量
	MonthlyGrowth  float64              `json:"monthly_growth"`  // 本月增长百分比
	RecentActivity []RecentActivityItem `json:"recent_activity"` // 最近活动
}

// RecentActivityItem 最近活动项
type RecentActivityItem struct {
	ID          uint      `json:"id"`
	Type        string    `json:"type"`         // 活动类型：product_created, metric_created, metric_reported
	Title       string    `json:"title"`        // 活动标题
	Description string    `json:"description"`  // 活动描述
	ProductName string    `json:"product_name"` // 关联产品名称
	CreatedAt   time.Time `json:"created_at"`   // 创建时间
}

// GetDashboardStats 获取仪表板统计数据
func (h *DashboardHandler) GetDashboardStats(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	uid := userID.(uint)

	// 获取用户的产品数量
	products, err := h.productService.GetUserProducts(uid)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get user products"})
		return
	}

	// 计算活跃指标数量（有数据上报的指标）
	activeMetrics, err := h.metricService.GetUserActiveMetricsCount(uid)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get active metrics count"})
		return
	}

	// 计算团队成员数量（用户参与的所有产品的成员总数，去重）
	teamMembers, err := h.productService.GetUserTeamMembersCount(uid)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get team members count"})
		return
	}

	// 计算本月增长百分比（基于指标数据）
	monthlyGrowth, err := h.metricService.GetUserMonthlyGrowth(uid)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get monthly growth"})
		return
	}

	// 获取最近活动
	recentActivity, err := h.getRecentActivity(uid)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get recent activity"})
		return
	}

	stats := DashboardStats{
		MyProducts:     len(products),
		ActiveMetrics:  activeMetrics,
		TeamMembers:    teamMembers,
		MonthlyGrowth:  monthlyGrowth,
		RecentActivity: recentActivity,
	}

	c.JSON(http.StatusOK, gin.H{"stats": stats})
}

// getRecentActivity 获取最近活动数据
func (h *DashboardHandler) getRecentActivity(userID uint) ([]RecentActivityItem, error) {
	// 这里可以从多个表中获取最近的活动数据
	// 为了简化，我们先返回一些基本的活动数据
	activities := []RecentActivityItem{}

	// 获取最近创建的产品
	recentProducts, err := h.productService.GetUserRecentProducts(userID, 5)
	if err == nil {
		for _, product := range recentProducts {
			activities = append(activities, RecentActivityItem{
				ID:          product.ID,
				Type:        "product_created",
				Title:       "activity.productCreated",
				Description: product.Description,
				ProductName: product.Name,
				CreatedAt:   product.CreatedAt,
			})
		}
	}

	// 获取最近创建的指标
	recentMetrics, err := h.metricService.GetUserRecentMetrics(userID, 5)
	if err == nil {
		for _, metric := range recentMetrics {
			activities = append(activities, RecentActivityItem{
				ID:          metric.ID,
				Type:        "metric_created",
				Title:       "activity.metricCreated",
				Description: metric.Description,
				ProductName: metric.Product.Name,
				CreatedAt:   metric.CreatedAt,
			})
		}
	}

	// 获取最近的指标报告
	recentReports, err := h.metricService.GetUserRecentReports(userID, 5)
	if err == nil {
		for _, report := range recentReports {
			activities = append(activities, RecentActivityItem{
				ID:          report.ID,
				Type:        "metric_reported",
				Title:       "activity.metricReported",
				Description: report.Message,
				ProductName: "", // 需要通过关联查询获取
				CreatedAt:   report.CreatedAt,
			})
		}
	}

	// 按时间排序，最新的在前面
	// 这里简化处理，实际应该对activities按CreatedAt排序

	return activities, nil
}
