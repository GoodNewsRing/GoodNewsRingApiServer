package main

import (
	"log"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

func main() {
	// 加载配置
	config.LoadConfig()

	// 初始化数据库
	database.InitDB()

	// 强制迁移所有表
	log.Println("开始数据库迁移...")

	// 检查并创建 metric_alerts 表
	if !database.DB.Migrator().HasTable(&models.MetricAlert{}) {
		log.Println("创建 metric_alerts 表...")
		err := database.DB.Migrator().CreateTable(&models.MetricAlert{})
		if err != nil {
			log.Printf("创建 metric_alerts 表失败: %v", err)
		} else {
			log.Println("metric_alerts 表创建成功！")
		}
	} else {
		log.Println("metric_alerts 表已存在")
	}

	// 逐个迁移表，忽略错误
	models := []interface{}{
		&models.User{},
		&models.Product{},
		&models.ProductMember{},
		&models.Metric{},
		&models.MetricReport{},
		&models.MetricAlert{},
		&models.GitHubRepo{},
		&models.GitHubRepoHistory{},
		&models.ScreenEvent{},
		&models.PinnedProduct{},
		&models.ApiToken{},
		&models.ApiTokenUsageLog{},
		&models.ScheduledTask{},
		&models.ScheduledTaskLog{},
	}

	for _, model := range models {
		err := database.DB.AutoMigrate(model)
		if err != nil {
			log.Printf("迁移表 %T 时出现警告: %v", model, err)
		}
	}

	log.Println("数据库迁移完成！")

	// 显示所有表
	var tables []string
	database.DB.Raw("SHOW TABLES").Scan(&tables)
	log.Printf("当前数据库表: %v", tables)
}
