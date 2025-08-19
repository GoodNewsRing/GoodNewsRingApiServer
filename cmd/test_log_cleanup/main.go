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
	log.Println("执行日志清理...")

	// 使用反射调用私有方法进行测试
	// 这里我们直接调用清理逻辑
	testCleanupOldLogs(executor)

	log.Println("日志清理测试完成")
}

// testCleanupOldLogs 测试日志清理功能
func testCleanupOldLogs(executor *services.TaskExecutorService) {
	// 调用公共的清理方法
	executor.CleanupOldLogsPublic()
}
