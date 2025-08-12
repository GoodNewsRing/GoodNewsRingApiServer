package handlers

import (
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/middleware"
	"github.com/gin-gonic/gin"
)

func SetupRoutes(r *gin.Engine) {
	// 创建处理器
	userHandler := NewUserHandler()
	productHandler := NewProductHandler()
	metricHandler := NewMetricHandler()

	// 公开路由
	api := r.Group("/api")
	{
		// GitHub OAuth
		api.GET("/auth/github/callback", userHandler.GitHubCallback)
	}

	// 需要JWT认证的路由
	authenticated := api.Group("/")
	authenticated.Use(middleware.AuthMiddleware())
	{
		// 用户相关
		authenticated.GET("/user", userHandler.GetCurrentUser)
		authenticated.POST("/user/renew-token", userHandler.RenewApiToken)

		// 产品相关
		authenticated.POST("/products", productHandler.CreateProduct)
		authenticated.GET("/products", productHandler.GetUserProducts)
		authenticated.GET("/products/:id", productHandler.GetProduct)
		authenticated.POST("/products/:id/members", productHandler.AddMember)
		authenticated.DELETE("/products/:id/members/:member_id", productHandler.RemoveMember)

		// 指标相关
		authenticated.POST("/products/:product_id/metrics", metricHandler.CreateMetric)
		authenticated.GET("/products/:product_id/metrics", metricHandler.GetProductMetrics)
		authenticated.POST("/metrics/:metric_id/report", metricHandler.ReportMetric)
		authenticated.GET("/metrics/:metric_id/history", metricHandler.GetMetricHistory)
		authenticated.GET("/products/:product_id/metrics/history", metricHandler.GetProductMetricsHistory)
	}

	// API Token认证的路由
	apiToken := api.Group("/api-token")
	apiToken.Use(middleware.ApiTokenMiddleware())
	{
		apiToken.POST("/metrics/:metric_id/report", metricHandler.ReportMetricByApiToken)
	}
} 