package main

import (
	"log"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
)

func main() {
	log.Println("开始测试GitHub同步详细日志记录...")

	// 加载配置
	config.LoadConfig()

	// 初始化数据库
	database.InitDB()

	// 获取GitHub同步任务
	var task models.ScheduledTask
	if err := database.DB.Where("type = ?", models.TaskTypeGitHubSync).First(&task).Error; err != nil {
		log.Fatalf("获取GitHub同步任务失败: %v", err)
	}

	log.Printf("找到GitHub同步任务: %s (ID: %d)", task.Name, task.ID)

	// 创建任务执行器服务
	executor := services.NewTaskExecutorService()

	// 执行GitHub同步任务
	log.Println("执行GitHub同步任务...")
	if err := executor.ExecuteTask(&task); err != nil {
		log.Printf("任务执行失败: %v", err)
	} else {
		log.Println("任务执行成功")
	}

	log.Println("GitHub同步测试完成，请查看数据库中的详细日志记录")
}
