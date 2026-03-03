package main

import (
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/handlers"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/middleware"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

func main() {
	// 加载配置
	config.LoadConfig()

	// 首次启动引导模式：未检测到 .env 时进入 setup 模式
	setupMode := requiresSetupMode()
	if setupMode {
		log.Println("Setup mode enabled: .env not found, skipping database initialization")
	}

	var scheduler *services.TaskSchedulerService

	if !setupMode {
		// 初始化数据库
		database.InitDB()

		// 初始化默认定时任务
		taskService := services.NewScheduledTaskService()
		if err := taskService.InitializeDefaultTasks(); err != nil {
			log.Printf("Failed to initialize default tasks: %v", err)
		}

		// 启动定时任务调度器
		scheduler = services.NewTaskSchedulerService()
		if err := scheduler.Start(); err != nil {
			log.Printf("Failed to start task scheduler: %v", err)
		} else {
			log.Println("Task scheduler started successfully")
		}

		// 设置全局调度器实例
		services.SetGlobalScheduler(scheduler)

		// 启动通知重试工作器
		services.StartRetryWorker()
		log.Println("Notification retry worker started successfully")
	}

	// 设置优雅关闭
	setupGracefulShutdown(scheduler)

	// 创建Gin引擎
	r := gin.Default()

	// 添加CORS中间件
	r.Use(middleware.CORSMiddleware())

	// 设置路由
	handlers.SetupRoutes(r, setupMode)

	// 静态文件服务（前端页面）
	r.Static("/static", "./static")
	r.Static("/assets", "./static/assets") // 添加assets目录的静态文件服务
	r.StaticFile("/favicon.ico", "./static/favicon.ico")
	r.StaticFile("/logo.png", "./static/logo.png") // 添加logo文件

	// 前端路由处理（SPA支持）
	r.NoRoute(func(c *gin.Context) {
		path := c.Request.URL.Path
		// 如果是API请求，返回404
		if (len(path) >= 4 && path[:4] == "/api") || (len(path) >= 3 && path[:3] == "/ws") {
			c.JSON(404, gin.H{"error": "Not found"})
			return
		}
		// 如果是静态资源文件（js, css, 图片等），返回404而不是index.html
		if len(path) > 3 {
			// 检查文件扩展名
			if (len(path) >= 3 && path[len(path)-3:] == ".js") ||
				(len(path) >= 4 && path[len(path)-4:] == ".css") ||
				(len(path) >= 4 && path[len(path)-4:] == ".png") ||
				(len(path) >= 4 && path[len(path)-4:] == ".jpg") ||
				(len(path) >= 5 && path[len(path)-5:] == ".jpeg") ||
				(len(path) >= 4 && path[len(path)-4:] == ".gif") ||
				(len(path) >= 4 && path[len(path)-4:] == ".ico") ||
				(len(path) >= 4 && path[len(path)-4:] == ".svg") ||
				(len(path) >= 5 && path[len(path)-5:] == ".woff") ||
				(len(path) >= 6 && path[len(path)-6:] == ".woff2") ||
				(len(path) >= 4 && path[len(path)-4:] == ".ttf") ||
				(len(path) >= 4 && path[len(path)-4:] == ".eot") {
				c.Status(404)
				return
			}
		}
		// 否则返回前端页面
		c.File("./static/index.html")
	})

	// 启动服务器
	port := fmt.Sprintf(":%d", config.AppConfig.ServerPort)
	log.Printf("Server starting on port %s", port)
	if err := r.Run(port); err != nil {
		log.Fatal("Failed to start server:", err)
	}
}

func requiresSetupMode() bool {
	if _, err := os.Stat(".env"); err != nil {
		return true
	}
	return false
}

// setupGracefulShutdown 设置优雅关闭
func setupGracefulShutdown(scheduler *services.TaskSchedulerService) {
	go func() {
		sigChan := make(chan os.Signal, 1)
		signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
		<-sigChan

		log.Println("Shutting down gracefully...")

		// 停止通知重试工作器
		services.StopRetryWorker()

		// 停止定时任务调度器
		if scheduler != nil {
			scheduler.Stop()
		}

		log.Println("Shutdown complete")
		os.Exit(0)
	}()
}
