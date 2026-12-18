package main

import (
	"log"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
)

func main() {
	log.Println("开始测试日志清理功能...")

	// 加载配置
	config.LoadConfig()

	// 初始化数据库
	database.InitDB()

	// 创建任务执行器服务
	executor := services.NewTaskExecutorService()

	// 测试日志清理功能
	runLogCleanupTest(executor)

	log.Println("日志清理测试完成")
}

// runLogCleanupTest 执行一次日志清理测试。
func runLogCleanupTest(executor *services.TaskExecutorService) {
	log.Println("执行日志清理...")
	testCleanupOldLogs(executor)
}

// testCleanupOldLogs 测试日志清理功能
func testCleanupOldLogs(executor *services.TaskExecutorService) {
	// 调用公共的清理方法
	executor.CleanupOldLogsPublic()
}
