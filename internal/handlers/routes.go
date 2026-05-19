package handlers

import (
	"net/http"
	"sync"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/middleware"
	"github.com/gin-gonic/gin"
)

var (
	routesSetupOnce       sync.Once
	healthRouteRegistered bool
)

func SetupRoutes(r *gin.Engine, setupMode bool) {
	// 静态文件服务
	r.Static("/uploads", "./uploads")
	setupHandler := NewSetupHandler(setupMode)

	// 健康检查端点（公开访问）
	// 使用 sync.Once 确保只注册一次，避免重复注册的问题
	if !healthRouteRegistered {
		r.GET("/health", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{
				"status":    "ok",
				"service":   "GoodNewsRingApiServer",
				"timestamp": time.Now().Unix(),
			})
		})
		healthRouteRegistered = true
	}

	// 公开路由
	api := r.Group("/api")
	{
		// 首次启动引导相关（公开访问）
		api.GET("/setup/status", setupHandler.GetSetupStatus)
		api.POST("/setup/test-db", setupHandler.TestDatabase)
		api.POST("/setup/initialize", setupHandler.Initialize)
	}

	if setupMode {
		return
	}

	// 创建处理器（仅在非 setup 模式创建）
	userHandler := NewUserHandler()
	productHandler := NewProductHandler()
	messageHandler := NewMessageHandler()
	invitationHandler := NewProductInvitationHandler()
	metricHandler := NewMetricHandler()
	metricAlertHandler := NewMetricAlertHandler()
	wsHandler := NewWebSocketHandler()
	githubHandler := NewGitHubHandler()
	githubWebhookHandler := NewGitHubWebhookHandler()
	webhookHandler := NewWebhookHandler()
	githubApiTokenHandler := NewGitHubApiTokenHandler()
	screenEventHandler := NewScreenEventHandler()
	pinnedProductHandler := NewPinnedProductHandler()
	dashboardHandler := NewDashboardHandler()
	apiTokenHandler := NewApiTokenHandler()
	adminHandler := NewAdminHandler()
	scheduledTaskHandler := NewScheduledTaskHandler()
	productNotificationHandler := NewProductNotificationHandler()
	notificationRecordHandler := NewNotificationRecordHandler()
	productDashboardUserSettingsHandler := NewProductDashboardUserSettingsHandler()
	configHandler := NewConfigHandler()
	scraperHandler := NewScraperHandler()

	{
		// GitHub OAuth
		api.GET("/auth/github/callback", userHandler.GitHubCallback)

		// JWT刷新接口（公开访问，但需要有效的token）
		api.POST("/auth/refresh", userHandler.RefreshJWTToken)

		// 游客模式登录（公开访问）
		api.POST("/auth/guest/login", userHandler.GuestLogin)

		// 配置相关（公开访问）
		api.GET("/config/guest-mode", configHandler.GetGuestModeStatus)

		// 大屏监控数据（公开访问）
		api.GET("/products/:id/dashboard-metrics", metricHandler.GetProductDashboardMetrics)

		// GitHub Webhook（公开访问，通过token验证）
		api.POST("/webhooks/github/:token", githubWebhookHandler.HandleWebhook)

		// 指标推送Webhook（公开访问，通过token验证）
		api.POST("/webhooks/metrics/:token", webhookHandler.HandleMetricWebhook)
		api.GET("/webhooks/metrics/:token", webhookHandler.HandleMetricWebhook)
	}

	// 需要JWT认证的路由
	authenticated := api.Group("/")
	authenticated.Use(middleware.AuthMiddleware())
	{
		// 用户相关
		authenticated.GET("/user", userHandler.GetCurrentUser)
		authenticated.POST("/user/renew-token", userHandler.RenewApiToken)

		// API Token管理
		authenticated.GET("/api-tokens", apiTokenHandler.GetUserTokens)
		authenticated.POST("/api-tokens/user", apiTokenHandler.CreateUserToken)
		authenticated.POST("/api-tokens/product/:product_id", apiTokenHandler.CreateProductToken)
		authenticated.POST("/api-tokens/metric/:metric_id", apiTokenHandler.CreateMetricToken)
		authenticated.POST("/api-tokens/:token_id/renew", apiTokenHandler.RenewToken)
		authenticated.POST("/api-tokens/:token_id/deactivate", apiTokenHandler.DeactivateToken)
		authenticated.DELETE("/api-tokens/:token_id", apiTokenHandler.DeleteToken)

		// 仪表板相关
		authenticated.GET("/dashboard/stats", dashboardHandler.GetDashboardStats)

		// 产品相关
		authenticated.POST("/products", middleware.RequireUserToken(), productHandler.CreateProduct)
		authenticated.GET("/products", productHandler.GetUserProducts)
		authenticated.GET("/products/:id", middleware.RequireProductAccess(), productHandler.GetProduct)
		authenticated.PUT("/products/:id", middleware.RequireProductAccess(), productHandler.UpdateProduct)
		authenticated.DELETE("/products/:id", middleware.RequireProductAccess(), productHandler.DeleteProduct)
		authenticated.GET("/products/:id/members", middleware.RequireProductAccess(), productHandler.GetProductMembers)
		authenticated.POST("/products/:id/members", middleware.RequireProductAccess(), productHandler.AddMember)
		authenticated.DELETE("/products/:id/members/:member_id", middleware.RequireProductAccess(), productHandler.RemoveMember)
		authenticated.GET("/products/:id/webhook-url", middleware.RequireProductAccess(), productHandler.GetWebhookURL)

		// 产品大屏用户设置相关
		authenticated.GET("/products/:id/dashboard/settings", middleware.RequireProductAccess(), productDashboardUserSettingsHandler.GetUserSettings)
		authenticated.PUT("/products/:id/dashboard/settings", middleware.RequireProductAccess(), productDashboardUserSettingsHandler.UpdateUserSettings)
		authenticated.POST("/products/:id/dashboard/settings/reset", middleware.RequireProductAccess(), productDashboardUserSettingsHandler.ResetUserSettings)
		// 大屏背景图片相关
		authenticated.POST("/products/:id/dashboard/background-image", middleware.RequireProductAccess(), productDashboardUserSettingsHandler.UploadBackgroundImage)
		authenticated.DELETE("/products/:id/dashboard/background-image", middleware.RequireProductAccess(), productDashboardUserSettingsHandler.DeleteBackgroundImage)

		// 产品通知相关
		authenticated.GET("/products/:id/notifications", middleware.RequireProductAccess(), productNotificationHandler.GetProductNotifications)
		authenticated.POST("/products/:id/notifications", middleware.RequireProductAccess(), productNotificationHandler.CreateNotification)
		authenticated.GET("/notifications/:id", productNotificationHandler.GetNotificationByID)
		authenticated.PUT("/notifications/:id", productNotificationHandler.UpdateNotification)
		authenticated.DELETE("/notifications/:id", productNotificationHandler.DeleteNotification)
		authenticated.POST("/notifications/:id/test", productNotificationHandler.TestNotification)
		authenticated.POST("/notifications/test-config", productNotificationHandler.TestNotificationConfig)
		authenticated.POST("/notifications/test-template", productNotificationHandler.TestTemplate)

		// 通知记录相关
		authenticated.GET("/notifications/:id/records", notificationRecordHandler.GetNotificationRecords)
		authenticated.GET("/notifications/:id/stats", notificationRecordHandler.GetNotificationStats)
		authenticated.GET("/notification-records/:id", notificationRecordHandler.GetRecordByID)

		// HTML 采集调试相关
		authenticated.POST("/scraper/debug", scraperHandler.DebugScraper)

		// 安全验证相关
		authenticated.POST("/security/validate-url", middleware.ValidateURLHandler)

		// 产品邀请相关
		authenticated.POST("/products/:id/invitations", middleware.RequireProductAccess(), invitationHandler.CreateInvitation)
		authenticated.GET("/products/:id/invitations", middleware.RequireProductAccess(), invitationHandler.GetProductInvitations)
		authenticated.GET("/invitations/:uuid", invitationHandler.GetInvitationByUUID)
		authenticated.POST("/invitations/:uuid/accept", invitationHandler.AcceptInvitation)
		authenticated.POST("/invitations/:uuid/reject", invitationHandler.RejectInvitation)
		authenticated.DELETE("/invitations/:invitation_id", invitationHandler.CancelInvitation)

		// 消息相关
		authenticated.GET("/messages", messageHandler.GetUserMessages)
		authenticated.GET("/messages/unread-count", messageHandler.GetUnreadMessageCount)
		authenticated.GET("/messages/:id", messageHandler.GetMessageByID)
		authenticated.PUT("/messages/:id/read", messageHandler.MarkMessageAsRead)
		authenticated.PUT("/messages/read-all", messageHandler.MarkAllMessagesAsRead)
		authenticated.DELETE("/messages/:id", messageHandler.DeleteMessage)

		// Pin产品相关
		authenticated.POST("/products/:id/pin", middleware.RequireProductAccess(), pinnedProductHandler.PinProduct)
		authenticated.DELETE("/products/:id/pin", middleware.RequireProductAccess(), pinnedProductHandler.UnpinProduct)
		authenticated.GET("/products/:id/pin-status", middleware.RequireProductAccess(), pinnedProductHandler.CheckPinStatus)
		authenticated.GET("/pinned-products", pinnedProductHandler.GetPinnedProducts)
		authenticated.PUT("/pinned-products/order", pinnedProductHandler.UpdatePinnedProductsOrder)

		// 指标相关
		authenticated.POST("/products/:id/metrics", middleware.RequireProductAccess(), metricHandler.CreateMetric)
		authenticated.GET("/products/:id/metrics", middleware.RequireProductAccess(), metricHandler.GetProductMetrics)
		authenticated.GET("/metrics/:metric_id", middleware.RequireMetricAccess(), metricHandler.GetMetric)
		authenticated.PUT("/metrics/:metric_id", middleware.RequireMetricAccess(), metricHandler.UpdateMetric)
		authenticated.DELETE("/metrics/:metric_id", middleware.RequireMetricAccess(), metricHandler.DeleteMetric)
		authenticated.PATCH("/metrics/:metric_id/status", middleware.RequireMetricAccess(), metricHandler.ToggleMetricStatus)
		authenticated.POST("/metrics/:metric_id/report", middleware.RequireMetricAccess(), metricHandler.ReportMetric)
		authenticated.POST("/metrics/:metric_id/sync-github", middleware.RequireMetricAccess(), metricHandler.SyncGitHubData)
		authenticated.POST("/metrics/:metric_id/trigger-pull", middleware.RequireMetricAccess(), metricHandler.TriggerHttpPull)
		authenticated.GET("/metrics/:metric_id/history", middleware.RequireMetricAccess(), metricHandler.GetMetricHistory)
		authenticated.GET("/products/:id/metrics/history", middleware.RequireProductAccess(), metricHandler.GetProductMetricsHistory)

		// 提醒配置相关
		authenticated.POST("/metrics/:metric_id/alerts", middleware.RequireMetricAccess(), metricAlertHandler.CreateAlert)
		authenticated.GET("/metrics/:metric_id/alerts", middleware.RequireMetricAccess(), metricAlertHandler.GetMetricAlerts)
		authenticated.GET("/alerts/:alert_id", metricAlertHandler.GetAlert)
		authenticated.PUT("/alerts/:alert_id", metricAlertHandler.UpdateAlert)
		authenticated.DELETE("/alerts/:alert_id", metricAlertHandler.DeleteAlert)
		authenticated.PATCH("/alerts/:alert_id/status", metricAlertHandler.ToggleAlertStatus)
		authenticated.POST("/alerts/:alert_id/test", metricAlertHandler.TestAlert)
		authenticated.GET("/builtin-audios", metricAlertHandler.GetBuiltinAudios)
		authenticated.GET("/voice-types", metricAlertHandler.GetBuiltinVoiceTypes)
		authenticated.GET("/speech-templates", metricAlertHandler.GetDefaultSpeechTemplates)
		authenticated.POST("/upload-audio", metricAlertHandler.UploadAudioFile)

		// GitHub相关
		authenticated.POST("/github/fetch", githubHandler.FetchRepoInfo)
		authenticated.POST("/github/refresh", githubHandler.RefreshRepoInfo)
		authenticated.POST("/github/batch-fetch", githubHandler.BatchFetchRepos)
		authenticated.GET("/github/repos/by-name/:full_name", githubHandler.GetRepoByFullName)
		authenticated.GET("/github/repos/by-id/:repo_id/history", githubHandler.GetRepoHistory)
		authenticated.POST("/github/trigger-update", githubHandler.TriggerRepoUpdate)

		// GitHub API Token管理
		authenticated.GET("/github-api-tokens", githubApiTokenHandler.GetTokens)
		authenticated.POST("/github-api-tokens", githubApiTokenHandler.CreateToken)
		authenticated.PUT("/github-api-tokens/:id", githubApiTokenHandler.UpdateToken)
		authenticated.DELETE("/github-api-tokens/:id", githubApiTokenHandler.DeleteToken)
		authenticated.POST("/github-api-tokens/:id/test", githubApiTokenHandler.TestToken)
		authenticated.GET("/github-api-tokens/:id/logs", githubApiTokenHandler.GetTokenUsageLogs)
		authenticated.GET("/github-api-tokens/active", githubApiTokenHandler.GetActiveTokens)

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

	// WebSocket路由（不需要中间件，在handler中验证token）
	r.GET("/ws/products/:id", wsHandler.HandleProductWebSocket)

	// WebSocket管理路由
	wsApi := api.Group("/ws")
	wsApi.Use(middleware.AuthMiddleware())
	{
		wsApi.POST("/products/:id/simulate", wsHandler.SimulateMetricUpdate)
		wsApi.GET("/status", wsHandler.GetConnectionStatus)
		wsApi.GET("/stats", wsHandler.GetWebSocketStats)
	}

	// 管理员路由
	admin := api.Group("/admin")
	admin.Use(middleware.AuthMiddleware())
	admin.Use(middleware.AdminMiddleware())
	{
		// 用户管理
		admin.GET("/users", adminHandler.GetUserList)
		admin.GET("/users/stats", adminHandler.GetUserStats)
		admin.POST("/users/:user_id/ban", adminHandler.BanUser)
		admin.POST("/users/:user_id/unban", adminHandler.UnbanUser)
		admin.POST("/users/:user_id/set-admin", adminHandler.SetUserAdmin)

		// 定时任务管理
		admin.GET("/scheduled-tasks", scheduledTaskHandler.GetTaskList)
		admin.GET("/scheduled-tasks/stats", scheduledTaskHandler.GetTaskStats)
		admin.GET("/scheduled-tasks/github/stats", scheduledTaskHandler.GetGitHubTaskStats)
		admin.GET("/scheduled-tasks/github/logs", scheduledTaskHandler.GetGitHubTaskLogs)
		admin.GET("/scheduled-tasks/:task_id", scheduledTaskHandler.GetTaskByID)
		admin.GET("/scheduled-tasks/:task_id/logs", scheduledTaskHandler.GetTaskLogs)
		admin.PUT("/scheduled-tasks/:task_id/cron", scheduledTaskHandler.UpdateTaskCron)
		admin.DELETE("/scheduled-tasks/:task_id", scheduledTaskHandler.DeleteTask)
		admin.DELETE("/scheduled-tasks/:task_id/logs", scheduledTaskHandler.ClearTaskLogs)
		admin.DELETE("/scheduled-tasks/github/logs", scheduledTaskHandler.ClearAllGitHubTaskLogs)
		admin.POST("/scheduled-tasks/cleanup-old-logs", scheduledTaskHandler.CleanupOldTaskLogs)
	}
}
