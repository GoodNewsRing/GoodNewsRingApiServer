package database

import (
	"fmt"
	"log"
	"os"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/driver/mysql"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var DB *gorm.DB

func InitDB() {
	var err error

	// 首先尝试使用SQLite（开发环境）
	sqliteDB := "goodnewsring.db"
	if _, statErr := os.Stat(sqliteDB); os.IsNotExist(statErr) || config.AppConfig.DBHost == "localhost" {
		log.Println("Using SQLite database for development")
		DB, err = gorm.Open(sqlite.Open(sqliteDB), &gorm.Config{
			Logger: logger.Default.LogMode(logger.Info),
		})
		if err == nil {
			log.Println("SQLite database connected successfully")
		}
	}

	// 如果SQLite失败，尝试MySQL
	if err != nil {
		log.Println("SQLite failed, trying MySQL...")
		dsn := fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=utf8mb4&parseTime=True&loc=Local",
			config.AppConfig.DBUser,
			config.AppConfig.DBPassword,
			config.AppConfig.DBHost,
			config.AppConfig.DBPort,
			config.AppConfig.DBName,
		)

		DB, err = gorm.Open(mysql.Open(dsn), &gorm.Config{
			Logger: logger.Default.LogMode(logger.Info),
		})
		if err != nil {
			log.Fatal("Failed to connect to database:", err)
		}
		log.Println("MySQL database connected successfully")
	}

	// 如果两个都失败了
	if err != nil {
		log.Fatal("Failed to connect to database:", err)
	}

	// 自动迁移数据库表
	err = DB.AutoMigrate(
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
		log.Fatal("Failed to migrate database:", err)
	}

	log.Println("Database connected and migrated successfully")
}

func GetDB() *gorm.DB {
	return DB
}
