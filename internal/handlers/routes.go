package handlers

import (
	"net/http"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/middleware"
	"github.com/gin-gonic/gin"
)

func SetupRoutes(r *gin.Engine, setupMode bool) {
	// 静态文件服务
	r.Static("/uploads", "./uploads")
	setupHandler := NewSetupHandler(setupMode)

	// 健康检查端点（公开访问）。
	// 不能按「进程内只注册一次」的全局标记来跳过：SetupRoutes 每拿到一个新的 gin.Engine
	// 都必须注册 /health，否则测试（每次新建 engine）或任何重新构建路由的场景里第一个
	// 之外的实例都会缺这个端点。重复注册到同一个 engine 才需要避免——gin 会 panic，
	// 那属于调用方编程错误。
	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status":    "ok",
			"service":   "GoodNewsRingApiServer",
			"timestamp": time.Now().Unix(),
		})
	})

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
	shareHandler := NewShareHandler()
	quickstartHandler := NewQuickstartHandler()
	pinnedProductHandler := NewPinnedProductHandler()
	dashboardHandler := NewDashboardHandler()
	apiTokenHandler := NewApiTokenHandler()
	adminHandler := NewAdminHandler()
	scheduledTaskHandler := NewScheduledTaskHandler()
	productNotificationHandler := NewProductNotificationHandler()
	digestHandler := NewDigestHandler()
	notificationRecordHandler := NewNotificationRecordHandler()
	productDashboardUserSettingsHandler := NewProductDashboardUserSettingsHandler()
	configHandler := NewConfigHandler()
	scraperHandler := NewScraperHandler()
	tenantHandler := NewTenantHandler()
	ssoHandler := NewSSOHandler()
	scenarioHandler := NewScenarioHandler()
	aiHandler := NewAIHandler()
	workbenchHandler := NewWorkbenchHandler()
	dashboardWidgetHandler := NewDashboardWidgetHandler()
	aiConvHandler := NewAIConversationHandler()
	dryRunHandler := NewDryRunHandler()
	healthCheckHandler := NewHealthCheckHandler()
	onboardingHandler := NewOnboardingHandler()
	advanceChecklistHandler := NewAdvanceChecklistHandler()
	adviceHandler := NewAdviceHandler()

	// AI 配额实例必须挂在 SetupRoutes 之外的生命周期上：每条路由闭包共享同一个
	// 计数器，每次新建 engine（测试、重建路由）都各有一份，互不干扰。
	aiPlanLimiter := middleware.NewAIRateLimiter(middleware.DefaultAIPlanRateLimit)
	aiExecuteLimiter := middleware.NewAIRateLimiter(middleware.DefaultAIExecuteRateLimit)

	{
		// GitHub OAuth（登录入口先生成 state，回调时比对）
		api.GET("/auth/github/login", userHandler.GitHubLogin)
		api.GET("/auth/github/callback", userHandler.GitHubCallback)

		// 登录方式列表（公开访问，前端据此渲染登录按钮）
		api.GET("/auth/providers", ssoHandler.GetProviders)

		// OIDC SSO 登录（公开访问）
		api.GET("/auth/oidc/:provider/login", ssoHandler.StartOIDCLogin)
		api.GET("/auth/oidc/:provider/callback", ssoHandler.OIDCCallback)

		// JWT刷新接口（公开访问，但需要有效的token）
		api.POST("/auth/refresh", userHandler.RefreshJWTToken)

		// 游客模式登录（公开访问）
		api.POST("/auth/guest/login", userHandler.GuestLogin)

		// 配置相关（公开访问）
		api.GET("/config/guest-mode", configHandler.GetGuestModeStatus)

		// AI 助手是否可用（公开；只暴露启用状态与模型名）
		api.GET("/ai/status", aiHandler.GetPublicStatus)

		// 大屏监控数据（公开访问）
		api.GET("/products/:id/dashboard-metrics", metricHandler.GetProductDashboardMetrics)

		// 嵌入用徽章（公开访问）：一个产品名 + 当前值，任意网页都能 <img> 引入。
		// 与分享快照同一条白名单思路，只输出两项、不带成员/密钥。
		api.GET("/products/:id/share/badge.svg", quickstartHandler.GetBadge)

		// 对外分享快照（公开访问，只读、白名单字段）。
		// 分享页要给客户/老板看，必须免登录；内涵盖的信息比大屏少，
		// 只是「产品现在怎么样」的一句话版本。
		api.GET("/products/:id/share", shareHandler.GetProductShareSnapshot)

		// 音频文件读取（公开访问）。大屏免登录，铃声必须能匿名播放；
		// 文件用不可枚举的随机 slug 寻址，不暴露产品与用户。
		api.GET("/audio-files/:slug", metricAlertHandler.GetAudioFile)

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
		// 签发新 Token 必须基于用户级凭证。用产品/指标级 Token 调用 AuthMiddleware
		// 时上下文里的 user_id 是 token 持有者，若不限制，一个受限的上报凭证就能
		// 自签一张用户级 Token，范围授权形同虚设。
		authenticated.POST("/api-tokens/user", middleware.RequireUserToken(), apiTokenHandler.CreateUserToken)
		authenticated.POST("/api-tokens/product/:product_id", middleware.RequireUserToken(), apiTokenHandler.CreateProductToken)
		authenticated.POST("/api-tokens/metric/:metric_id", middleware.RequireUserToken(), apiTokenHandler.CreateMetricToken)
		authenticated.POST("/api-tokens/:token_id/renew", apiTokenHandler.RenewToken)
		authenticated.POST("/api-tokens/:token_id/deactivate", apiTokenHandler.DeactivateToken)
		authenticated.DELETE("/api-tokens/:token_id", apiTokenHandler.DeleteToken)

		// 「90 秒上手」：一次调用建好产品/指标/提醒/渠道，并真实响一次。
		authenticated.POST("/quickstart", quickstartHandler.Start)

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
		// webhook 签名密钥：设置（留空=服务端生成）/ 清空。写操作在 handler 内另限所有者，
		// 这里沿用 RequireUserToken + 产品作用域，避免一个受限的产品上报 token 改掉它。
		authenticated.PUT("/products/:id/webhook-secret", middleware.RequireUserToken(), middleware.RequireProductAccess(), productHandler.SetWebhookSecret)
		authenticated.DELETE("/products/:id/webhook-secret", middleware.RequireUserToken(), middleware.RequireProductAccess(), productHandler.ClearWebhookSecret)

		// 产品大屏用户设置相关
		authenticated.GET("/products/:id/dashboard/settings", middleware.RequireProductAccess(), productDashboardUserSettingsHandler.GetUserSettings)
		authenticated.PUT("/products/:id/dashboard/settings", middleware.RequireProductAccess(), productDashboardUserSettingsHandler.UpdateUserSettings)
		authenticated.POST("/products/:id/dashboard/settings/reset", middleware.RequireProductAccess(), productDashboardUserSettingsHandler.ResetUserSettings)
		// 大屏背景图片相关
		authenticated.POST("/products/:id/dashboard/background-image", middleware.RequireProductAccess(), productDashboardUserSettingsHandler.UploadBackgroundImage)
		authenticated.DELETE("/products/:id/dashboard/background-image", middleware.RequireProductAccess(), productDashboardUserSettingsHandler.DeleteBackgroundImage)

		// 产品通知相关
		authenticated.GET("/products/:id/notifications", middleware.RequireProductAccess(), productNotificationHandler.GetProductNotifications)
		// 每日摘要预览：开启前先看到「昨天的摘要长什么样」，不发送。
		authenticated.GET("/products/:id/digest/preview", middleware.RequireProductAccess(), productNotificationHandler.PreviewDigest)
		// 一键开启日报：建议卡 digest_off 行点一下就调这里（幂等，默认 09:00）。
		authenticated.POST("/products/:id/digest/enable", middleware.RequireProductAccess(), digestHandler.EnableDigest)
		authenticated.POST("/products/:id/notifications", middleware.RequireProductAccess(), productNotificationHandler.CreateNotification)
		authenticated.GET("/notifications/:id", middleware.RequireNotificationAccess(), productNotificationHandler.GetNotificationByID)
		authenticated.PUT("/notifications/:id", middleware.RequireNotificationAccess(), productNotificationHandler.UpdateNotification)
		authenticated.DELETE("/notifications/:id", middleware.RequireNotificationAccess(), productNotificationHandler.DeleteNotification)
		authenticated.POST("/notifications/:id/test", middleware.RequireNotificationAccess(), productNotificationHandler.TestNotification)
		authenticated.POST("/notifications/test-config", productNotificationHandler.TestNotificationConfig)
		authenticated.POST("/products/:id/notifications/test-all", middleware.RequireProductAccess(), productNotificationHandler.TestAllNotifications)
		// 产品级试响：逐指标列出「会发生什么」，用于一键体检。
		authenticated.POST("/products/:id/dry-run", middleware.RequireProductAccess(), dryRunHandler.DryRunProduct)
		authenticated.POST("/notifications/test-template", productNotificationHandler.TestTemplate)

		// 通知记录相关
		authenticated.GET("/notifications/:id/records", middleware.RequireNotificationAccess(), notificationRecordHandler.GetNotificationRecords)
		authenticated.GET("/notifications/:id/stats", middleware.RequireNotificationAccess(), notificationRecordHandler.GetNotificationStats)
		authenticated.GET("/notification-records/:id", middleware.RequireNotificationRecordAccess(), notificationRecordHandler.GetRecordByID)
		// 失败记录手动重发：自动重试是「等外部恢复」，这是「我已经修好了，现在补发」。
		authenticated.POST("/notification-records/:id/retry", middleware.RequireNotificationRecordAccess(), notificationRecordHandler.RetryRecord)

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
		authenticated.PUT("/pinned-products/:id/display", middleware.RequireProductAccess(), pinnedProductHandler.UpdatePinnedProductDisplay)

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
		// 试响：在真实增长到来前验证「配的这一套会不会响」。只求值、不落库、
		// 不占静默期；外部通知默认只渲染不发（send_notifications=true 才真发）。
		authenticated.POST("/metrics/:metric_id/dry-run", middleware.RequireMetricAccess(), dryRunHandler.DryRunMetric)
		authenticated.GET("/metrics/:metric_id/history", middleware.RequireMetricAccess(), metricHandler.GetMetricHistory)
		// 历史导出 CSV：用户要拿数据去汇报/贴周报，没有导出就只能截图。
		authenticated.GET("/metrics/:metric_id/history.csv", middleware.RequireMetricAccess(), metricHandler.ExportMetricHistory)
		// 历史导入：迁徙用户的已有曲线要能接进来，否则所有派生结论都没有基准。
		// 导入的历史行只落库、不触发提醒与外部通知（见 MetricImportService）。
		authenticated.POST("/metrics/:metric_id/reports/import", middleware.RequireMetricAccess(), metricHandler.ImportMetricReports)
		authenticated.GET("/products/:id/metrics/history", middleware.RequireProductAccess(), metricHandler.GetProductMetricsHistory)

		// 提醒配置相关
		authenticated.POST("/metrics/:metric_id/alerts", middleware.RequireMetricAccess(), metricAlertHandler.CreateAlert)
		authenticated.GET("/metrics/:metric_id/alerts", middleware.RequireMetricAccess(), metricAlertHandler.GetMetricAlerts)
		authenticated.GET("/alerts/:alert_id", middleware.RequireAlertAccess(), metricAlertHandler.GetAlert)
		authenticated.PUT("/alerts/:alert_id", middleware.RequireAlertAccess(), metricAlertHandler.UpdateAlert)
		authenticated.DELETE("/alerts/:alert_id", middleware.RequireAlertAccess(), metricAlertHandler.DeleteAlert)
		authenticated.PATCH("/alerts/:alert_id/status", middleware.RequireAlertAccess(), metricAlertHandler.ToggleAlertStatus)
		authenticated.POST("/alerts/:alert_id/test", middleware.RequireAlertAccess(), metricAlertHandler.TestAlert)
		authenticated.GET("/builtin-audios", metricAlertHandler.GetBuiltinAudios)
		authenticated.GET("/voice-types", metricAlertHandler.GetBuiltinVoiceTypes)
		authenticated.GET("/speech-templates", metricAlertHandler.GetDefaultSpeechTemplates)
		authenticated.POST("/upload-audio", metricAlertHandler.UploadAudioFile)
		authenticated.GET("/audio-files", metricAlertHandler.GetAudioFileList)

		// 预设接入场景
		authenticated.GET("/scenarios", scenarioHandler.ListScenarios)
		authenticated.GET("/scenarios/:key", scenarioHandler.GetScenario)
		authenticated.POST("/scenarios/:key/apply", scenarioHandler.ApplyScenario)

		// 桌面聚合数据（仪表盘与产品卡用；单请求返回跨产品摘要，避免前端 N+1）
		authenticated.GET("/workbench/overview", workbenchHandler.GetOverview)

		// 首页看板的自定义卡片（用户级配置，与 PinnedProduct 同一隔离约定）。
		// 全部要求 user 级凭证：product/metric 级 token 不该能改某个用户的首页看板，
		// 它们是给「往某个产品上报/读取数据」用的，与看板偏好无关。
		dashboardWidgetGroup := authenticated.Group("/dashboard/widgets")
		dashboardWidgetGroup.Use(middleware.RequireUserToken())
		dashboardWidgetGroup.GET("", dashboardWidgetHandler.ListWidgets)
		dashboardWidgetGroup.POST("", dashboardWidgetHandler.CreateWidget)
		dashboardWidgetGroup.PUT("/order", dashboardWidgetHandler.ReorderWidgets)
		dashboardWidgetGroup.GET("/catalog", dashboardWidgetHandler.GetCatalog)
		dashboardWidgetGroup.POST("/validate", dashboardWidgetHandler.ValidateWidgets)
		dashboardWidgetGroup.PUT("/:id", dashboardWidgetHandler.UpdateWidget)
		dashboardWidgetGroup.DELETE("/:id", dashboardWidgetHandler.DeleteWidget)

		// 配置体检：把「配了但不会响」变成可解释的问题清单（只读）。
		authenticated.GET("/health-check", healthCheckHandler.GetUserHealth)
		authenticated.GET("/products/:id/health-check", middleware.RequireProductAccess(), healthCheckHandler.GetProductHealth)

		// 新手上手检查表：首页展示「还差几步才能听到第一声锣」（只读，按 JWT 用户归属）。
		authenticated.GET("/onboarding/checklist", onboardingHandler.GetChecklist)
		// 进阶清单：响过之后怎么让提醒更聪明（静默期/里程碑档位/目标值/多指标对比）。
		authenticated.GET("/onboarding/advanced", advanceChecklistHandler.GetChecklist)

		// 每日可执行建议：把体检 / 检查表 / 动量合成「今天先做这几件事」（只读，按 JWT 用户归属）。
		authenticated.GET("/advice/today", adviceHandler.GetToday)

		// AI 对话助手（两阶段：规划 → 授权执行；仅交互式登录用户）
		//
		// 独立配额：plan 每次都会调用大模型（按 token 计费），不能像普通接口一样
		// 裸奔；execute 不调模型但会真实写配置，配额放宽。按 user_id 计数，
		// 避免同办公室/家庭网络下所有人被当成一个人。
		authenticated.POST("/ai/plan", middleware.AIQuotaMiddleware(aiPlanLimiter), aiHandler.Plan)
		authenticated.POST("/ai/execute", middleware.AIQuotaMiddleware(aiExecuteLimiter), aiHandler.Execute)

		// AI 对话的云端持久化与长期记忆（只认 JWT 会话）
		authenticated.GET("/ai/conversations", aiConvHandler.List)
		authenticated.POST("/ai/conversations", aiConvHandler.Create)
		authenticated.GET("/ai/conversations/:id", aiConvHandler.Get)
		authenticated.DELETE("/ai/conversations/:id", aiConvHandler.Delete)
		authenticated.GET("/ai/memories", aiConvHandler.ListMemories)
		authenticated.POST("/ai/memories", aiConvHandler.CreateMemory)
		authenticated.DELETE("/ai/memories/:id", aiConvHandler.DeleteMemory)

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
		// 跨产品收件箱：一进来就知道「今天发生了什么」，不必逐个产品点。
		authenticated.GET("/inbox/events", screenEventHandler.GetMyUnreadEvents)
		authenticated.PUT("/inbox/read-all", screenEventHandler.MarkMyEventsRead)
		authenticated.GET("/screen-events/products/:product_id/unread", middleware.RequireProductAccess(), screenEventHandler.GetUnreadEvents)
		authenticated.GET("/screen-events/products/:product_id/recent", middleware.RequireProductAccess(), screenEventHandler.GetRecentEvents)
		authenticated.GET("/screen-events/products/:product_id/stats", middleware.RequireProductAccess(), screenEventHandler.GetEventStats)
		authenticated.GET("/screen-events/products/:product_id/range", middleware.RequireProductAccess(), screenEventHandler.GetEventsByDateRange)
		authenticated.GET("/screen-events/products/:product_id/type/:event_type", middleware.RequireProductAccess(), screenEventHandler.GetEventsByType)
		authenticated.PUT("/screen-events/:event_id/read", middleware.RequireScreenEventAccess(), screenEventHandler.MarkEventAsRead)
		authenticated.PUT("/screen-events/products/:product_id/read-all", middleware.RequireProductAccess(), screenEventHandler.MarkAllEventsAsRead)
		authenticated.DELETE("/screen-events/:event_id", middleware.RequireScreenEventAccess(), screenEventHandler.DeleteEvent)
		authenticated.GET("/screen-events/:event_id", middleware.RequireScreenEventAccess(), screenEventHandler.GetEventByID)
		authenticated.GET("/screen-events/metrics/:metric_id", middleware.RequireMetricParamAccess(), screenEventHandler.GetEventsByMetric)
		authenticated.POST("/screen-events/products/:product_id/test", middleware.RequireProductAccess(), screenEventHandler.CreateTestEvent)
	}

	// WebSocket路由（不需要中间件，在handler中验证token）
	r.GET("/ws/products/:id", wsHandler.HandleProductWebSocket)

	// 分享页的服务端 HTML（带 og/twitter 社交卡片）。
	// 与 /api/products/:id/share 同一份快照、同一套白名单；职责分工是
	// 「/api 给前端拿数据，/share 给抓取器与路人看卡片」，不在这里暴露登录态内容。
	r.GET("/share/:id", shareHandler.GetSharePage)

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
		// AI 大模型配置
		admin.GET("/ai/setting", aiHandler.AdminGetSetting)
		admin.PUT("/ai/setting", aiHandler.AdminUpdateSetting)
		admin.POST("/ai/setting/test", aiHandler.AdminTestSetting)
		admin.GET("/ai/usage", aiHandler.AdminGetUsage)

		// 租户管理
		admin.GET("/tenants", tenantHandler.ListTenants)
		admin.POST("/tenants", tenantHandler.CreateTenant)
		admin.PATCH("/tenants/:tenant_id/status", tenantHandler.UpdateTenantStatus)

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
