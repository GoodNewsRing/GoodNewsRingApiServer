package main

import (
	"fmt"
	"log"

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

	// 初始化数据库
	database.InitDB()

	// 初始化默认定时任务
	taskService := services.NewScheduledTaskService()
	if err := taskService.InitializeDefaultTasks(); err != nil {
		log.Printf("Failed to initialize default tasks: %v", err)
	}

	// 创建Gin引擎
	r := gin.Default()

	// 添加CORS中间件
	r.Use(middleware.CORSMiddleware())

	// 设置路由
	handlers.SetupRoutes(r)

	// 健康检查端点
	r.GET("/health", func(c *gin.Context) {
		c.JSON(200, gin.H{"status": "ok"})
	})

	// 启动服务器
	port := fmt.Sprintf(":%d", config.AppConfig.ServerPort)
	log.Printf("Server starting on port %s", port)
	if err := r.Run(port); err != nil {
		log.Fatal("Failed to start server:", err)
	}
}
