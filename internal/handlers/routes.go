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
	wsHandler := NewWebSocketHandler()
	githubHandler := NewGitHubHandler()
	screenEventHandler := NewScreenEventHandler()
	pinnedProductHandler := NewPinnedProductHandler()
	dashboardHandler := NewDashboardHandler()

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

		// 仪表板相关
		authenticated.GET("/dashboard/stats", dashboardHandler.GetDashboardStats)

		// 产品相关
		authenticated.POST("/products", productHandler.CreateProduct)
		authenticated.GET("/products", productHandler.GetUserProducts)
		authenticated.GET("/products/:id", productHandler.GetProduct)
		authenticated.PUT("/products/:id", productHandler.UpdateProduct)
		authenticated.POST("/products/:id/members", productHandler.AddMember)
		authenticated.DELETE("/products/:id/members/:member_id", productHandler.RemoveMember)

		// Pin产品相关
		authenticated.POST("/products/:id/pin", pinnedProductHandler.PinProduct)
		authenticated.DELETE("/products/:id/pin", pinnedProductHandler.UnpinProduct)
		authenticated.GET("/products/:id/pin-status", pinnedProductHandler.CheckPinStatus)
		authenticated.GET("/pinned-products", pinnedProductHandler.GetPinnedProducts)
		authenticated.PUT("/pinned-products/order", pinnedProductHandler.UpdatePinnedProductsOrder)

		// 指标相关
		authenticated.POST("/products/:id/metrics", metricHandler.CreateMetric)
		authenticated.GET("/products/:id/metrics", metricHandler.GetProductMetrics)
		authenticated.POST("/metrics/:metric_id/report", metricHandler.ReportMetric)
		authenticated.GET("/metrics/:metric_id/history", metricHandler.GetMetricHistory)
		authenticated.GET("/products/:id/metrics/history", metricHandler.GetProductMetricsHistory)

		// GitHub相关
		authenticated.POST("/github/fetch", githubHandler.FetchRepoInfo)
		authenticated.POST("/github/refresh", githubHandler.RefreshRepoInfo)
		authenticated.POST("/github/batch-fetch", githubHandler.BatchFetchRepos)
		authenticated.GET("/github/repos/by-name/:full_name", githubHandler.GetRepoByFullName)
		authenticated.GET("/github/repos/by-id/:repo_id/history", githubHandler.GetRepoHistory)
		authenticated.POST("/github/trigger-update", githubHandler.TriggerRepoUpdate)

		// 大屏事件相关
		authenticated.GET("/screen-events/products/:product_id/unread", screenEventHandler.GetUnreadEvents)
		authenticated.GET("/screen-events/products/:product_id/recent", screenEventHandler.GetRecentEvents)
		authenticated.GET("/screen-events/products/:product_id/stats", screenEventHandler.GetEventStats)
		authenticated.GET("/screen-events/products/:product_id/range", screenEventHandler.GetEventsByDateRange)
		authenticated.GET("/screen-events/products/:product_id/type/:event_type", screenEventHandler.GetEventsByType)
		authenticated.PUT("/screen-events/:event_id/read", screenEventHandler.MarkEventAsRead)
		authenticated.PUT("/screen-events/products/:product_id/read-all", screenEventHandler.MarkAllEventsAsRead)
		authenticated.DELETE("/screen-events/:event_id", screenEventHandler.DeleteEvent)
		authenticated.GET("/screen-events/:event_id", screenEventHandler.GetEventByID)
		authenticated.GET("/screen-events/metrics/:metric_id", screenEventHandler.GetEventsByMetric)
		authenticated.POST("/screen-events/products/:product_id/test", screenEventHandler.CreateTestEvent)
	}

	// API Token认证的路由
	apiToken := api.Group("/api-token")
	apiToken.Use(middleware.ApiTokenMiddleware())
	{
		apiToken.POST("/metrics/:metric_id/report", metricHandler.ReportMetricByApiToken)
	}

	// WebSocket路由（不需要中间件，在handler中验证token）
	r.GET("/ws/products/:id", wsHandler.HandleProductWebSocket)

	// WebSocket管理路由
	wsApi := api.Group("/ws")
	wsApi.Use(middleware.AuthMiddleware())
	{
		wsApi.POST("/products/:id/simulate", wsHandler.SimulateMetricUpdate)
		wsApi.GET("/status", wsHandler.GetConnectionStatus)
	}
}
