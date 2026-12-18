package main

import (
	"fmt"
	"log"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"gorm.io/gorm"
)

func main() {
	log.Println("开始测试GitHub同步详细日志记录...")

	// 加载配置
	config.LoadConfig()

	// 初始化数据库
	database.InitDB()

	// 执行测试
	if err := runGitHubSyncTest(database.DB, services.NewTaskExecutorService()); err != nil {
		log.Fatalf("%v", err)
	}

	log.Println("GitHub同步测试完成，请查看数据库中的详细日志记录")
}

// runGitHubSyncTest 查找 GitHub 同步任务并执行，返回查找/执行阶段的致命错误。
// 执行失败只记录日志不返回错误（与原始行为一致）。
func runGitHubSyncTest(db *gorm.DB, executor *services.TaskExecutorService) error {
	// 获取GitHub同步任务
	var task models.ScheduledTask
	if err := db.Where("type = ?", models.TaskTypeGitHubSync).First(&task).Error; err != nil {
		return fmt.Errorf("获取GitHub同步任务失败: %v", err)
	}

	log.Printf("找到GitHub同步任务: %s (ID: %d)", task.Name, task.ID)

	// 执行GitHub同步任务
	log.Println("执行GitHub同步任务...")
	if err := executor.ExecuteTask(&task); err != nil {
		log.Printf("任务执行失败: %v", err)
	} else {
		log.Println("任务执行成功")
	}

	return nil
}
