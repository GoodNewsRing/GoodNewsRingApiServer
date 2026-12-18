package main

import (
	"fmt"
	"log"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

func main() {
	// 加载配置
	config.LoadConfig()

	log.Println("连接数据库...")
	database.InitDB()

	if err := ensureDashboardTable(database.GetDB()); err != nil {
		log.Fatal(err)
	}
}

// ensureDashboardTable 确保 product_dashboard_user_settings 表存在（不存在则创建）。
func ensureDashboardTable(db *gorm.DB) error {
	log.Println("创建 product_dashboard_user_settings 表...")

	// 检查表是否存在
	if db.Migrator().HasTable(&models.ProductDashboardUserSettings{}) {
		log.Println("product_dashboard_user_settings 表已存在")
		return nil
	}

	// 手动创建表
	if err := db.AutoMigrate(&models.ProductDashboardUserSettings{}); err != nil {
		return fmt.Errorf("创建表失败: %v", err)
	}

	log.Println("表创建成功！")
	return nil
}
