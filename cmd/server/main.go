package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/handlers"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/middleware"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/auth"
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
	var stopEventCleanup func()

	if !setupMode {
		// 拒绝以默认占位 JWT 密钥启动：否则任何人都能伪造有效 token。
		if err := auth.ValidateSecret(config.AppConfig.JWTSecret); err != nil {
			log.Fatalf("安全配置错误: %v", err)
		}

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

		// 上报接口不再同步等待外部通知渠道（每个渠道最多 10s 超时），
		// 通知扇出放后台执行，失败由 retry_worker 重试。
		services.EnableAsyncNotificationDispatch()

		// 启动通知重试工作器
		services.StartRetryWorker()
		log.Println("Notification retry worker started successfully")

		// 大屏事件保留 30 天，按天清理一次
		stopEventCleanup = services.StartScreenEventCleanup(24 * time.Hour)
		log.Println("Screen event cleanup started successfully")
	}

	// 设置优雅关闭
	// 关闭时先停事件清理，再停调度器/重试工作器
	registerShutdownHook(stopEventCleanup)
	setupGracefulShutdown(scheduler, nil)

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
	r.NoRoute(spaNoRouteHandler)

	// 启动服务器
	runServer(r)
}

func requiresSetupMode() bool {
	// 容器/云环境不挂 .env，配置全部由环境变量注入。此时若仍以「没有 .env」进入
	// setup 模式，服务会一直停在引导页、数据库永远不初始化。因此只要关键配置已由
	// 环境变量提供，就按正常模式启动。
	if envConfigSupplied() {
		return false
	}
	return requiresSetupModeIn(".")
}

// envConfigSupplied 判断运行所需的最小配置是否都已由进程环境变量提供。
func envConfigSupplied() bool {
	required := []string{"DB_HOST", "DB_USER", "DB_NAME", "JWT_SECRET"}
	for _, key := range required {
		if strings.TrimSpace(os.Getenv(key)) == "" {
			return false
		}
	}
	return true
}

// requiresSetupModeIn 检查指定目录下是否存在 .env 文件；不存在则需要进入 setup 模式。
func requiresSetupModeIn(dir string) bool {
	if _, err := os.Stat(dir + "/.env"); err != nil {
		return true
	}
	return false
}

// exitProcess 进程退出函数，测试中可替换。
var exitProcess = os.Exit

// setupGracefulShutdown 设置优雅关闭。
// sigChan 为 nil 时使用 os/signal 监听 SIGINT/SIGTERM，否则监听传入通道（便于测试）。
// exitFunc 为 nil 时使用 os.Exit(0)，否则调用传入函数（便于测试）。
// shutdownHooks 优雅关闭时先于主流程执行的一次性回调（清理循环等）。
var shutdownHooks []func()

// registerShutdownHook 注册关闭回调；nil 直接忽略。
func registerShutdownHook(stop func()) {
	if stop != nil {
		shutdownHooks = append(shutdownHooks, stop)
	}
}

func setupGracefulShutdown(scheduler *services.TaskSchedulerService, sigChan <-chan os.Signal) {
	if sigChan == nil {
		realSigChan := make(chan os.Signal, 1)
		signal.Notify(realSigChan, syscall.SIGINT, syscall.SIGTERM)
		sigChan = realSigChan
	}

	go func() {
		<-sigChan

		log.Println("Shutting down gracefully...")

		for _, stop := range shutdownHooks {
			stop()
		}

		// 停止通知重试工作器
		services.StopRetryWorker()

		// 停止定时任务调度器
		if scheduler != nil {
			scheduler.Stop()
		}

		log.Println("Shutdown complete")
		exitProcess(0)
	}()
}

// spaNoRouteHandler 处理 SPA 前端路由：API/WS 返回 404，静态资源返回 404，其余返回 index.html。
func spaNoRouteHandler(c *gin.Context) {
	path := c.Request.URL.Path
	// 如果是API请求，返回404
	if (len(path) >= 4 && path[:4] == "/api") || (len(path) >= 3 && path[:3] == "/ws") {
		c.JSON(http.StatusNotFound, gin.H{"error": "Not found"})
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
			c.Status(http.StatusNotFound)
			return
		}
	}
	// 否则返回前端页面
	c.File("./static/index.html")
}

// runServer 启动 HTTP 服务（可被测试替换 gin engine 的 Run 行为）。
func runServer(r *gin.Engine) {
	port := fmt.Sprintf(":%d", config.AppConfig.ServerPort)
	log.Printf("Server starting on port %s", port)
	if err := r.Run(port); err != nil {
		log.Fatal("Failed to start server:", err)
	}
}
