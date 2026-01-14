package main

import (
	"log"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

func main() {
	// 初始化数据库连接
	database.InitDB()

	log.Println("迁移 product_dashboard_user_settings 表，添加背景图片字段...")

	db := database.GetDB()

	// 检查表是否存在
	if !db.Migrator().HasTable(&models.ProductDashboardUserSettings{}) {
		log.Println("product_dashboard_user_settings 表不存在，创建表...")
		if err := db.AutoMigrate(&models.ProductDashboardUserSettings{}); err != nil {
			log.Fatalf("创建表失败: %v", err)
		}
		log.Println("表创建成功")
		return
	}

	// 检查并添加 background_image_url 字段
	if !db.Migrator().HasColumn(&models.ProductDashboardUserSettings{}, "background_image_url") {
		log.Println("添加 background_image_url 字段...")
		if err := db.Exec("ALTER TABLE product_dashboard_user_settings ADD COLUMN background_image_url TEXT DEFAULT ''").Error; err != nil {
			log.Fatalf("添加 background_image_url 字段失败: %v", err)
		}
	} else {
		log.Println("background_image_url 字段已存在")
	}

	// 检查并添加 background_image_enabled 字段
	if !db.Migrator().HasColumn(&models.ProductDashboardUserSettings{}, "background_image_enabled") {
		log.Println("添加 background_image_enabled 字段...")
		if err := db.Exec("ALTER TABLE product_dashboard_user_settings ADD COLUMN background_image_enabled BOOLEAN DEFAULT FALSE").Error; err != nil {
			log.Fatalf("添加 background_image_enabled 字段失败: %v", err)
		}
	} else {
		log.Println("background_image_enabled 字段已存在")
	}

	// 检查并添加 background_opacity 字段
	if !db.Migrator().HasColumn(&models.ProductDashboardUserSettings{}, "background_opacity") {
		log.Println("添加 background_opacity 字段...")
		if err := db.Exec("ALTER TABLE product_dashboard_user_settings ADD COLUMN background_opacity DECIMAL(3,2) DEFAULT 0.30").Error; err != nil {
			log.Fatalf("添加 background_opacity 字段失败: %v", err)
		}
	} else {
		log.Println("background_opacity 字段已存在")
	}

	log.Println("数据库迁移完成！")
}
