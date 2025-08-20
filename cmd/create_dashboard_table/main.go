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

	log.Println("连接数据库...")
	database.InitDB()

	log.Println("创建 product_dashboard_user_settings 表...")

	// 检查表是否存在
	if database.GetDB().Migrator().HasTable(&models.ProductDashboardUserSettings{}) {
		log.Println("product_dashboard_user_settings 表已存在")
		return
	}

	// 手动创建表
	err := database.GetDB().AutoMigrate(&models.ProductDashboardUserSettings{})
	if err != nil {
		log.Fatalf("创建表失败: %v", err)
	}

	log.Println("表创建成功！")
}
