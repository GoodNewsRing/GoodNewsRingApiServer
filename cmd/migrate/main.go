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
	
	err := database.DB.AutoMigrate(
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
	)
	
	if err != nil {
		log.Fatalf("数据库迁移失败: %v", err)
	}
	
	log.Println("数据库迁移完成！")
	
	// 显示所有表
	var tables []string
	database.DB.Raw("SHOW TABLES").Scan(&tables)
	log.Printf("当前数据库表: %v", tables)
}
