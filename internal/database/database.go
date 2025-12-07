package database

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var DB *gorm.DB

func InitDB() {
	var err error

	// 只使用MySQL数据库
	log.Println("Connecting to MySQL database...")

	// 先连接到MySQL服务器（不指定数据库），检查并创建数据库
	dsnWithoutDB := fmt.Sprintf("%s:%s@tcp(%s:%d)/?charset=utf8mb4&parseTime=True&loc=Local",
		config.AppConfig.DBUser,
		config.AppConfig.DBPassword,
		config.AppConfig.DBHost,
		config.AppConfig.DBPort,
	)

	tempDB, err := gorm.Open(mysql.Open(dsnWithoutDB), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		log.Fatal("Failed to connect to MySQL server:", err)
	}

	// 自动创建数据库（如果不存在）
	createDBSQL := fmt.Sprintf("CREATE DATABASE IF NOT EXISTS `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci", config.AppConfig.DBName)
	if err := tempDB.Exec(createDBSQL).Error; err != nil {
		log.Printf("Warning: Failed to create database (may already exist or lack permissions): %v", err)
	} else {
		log.Printf("✅ Database '%s' ensured to exist", config.AppConfig.DBName)
	}

	// 关闭临时连接
	sqlDB, _ := tempDB.DB()
	if sqlDB != nil {
		sqlDB.Close()
	}

	// 现在连接到指定的数据库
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
		log.Fatal("Failed to connect to MySQL database:", err)
	}
	log.Println("MySQL database connected successfully")

	// 自动迁移数据库表
	err = DB.AutoMigrate(models.GetAllModels()...)
	if err != nil {
		log.Printf("Database migration warning: %v", err)
		// 不要因为迁移错误而停止应用，继续运行
	}

	// 强制创建GitHub API Token相关表
	if !DB.Migrator().HasTable(&models.GitHubApiToken{}) {
		log.Println("Creating github_api_tokens table...")
		err = DB.Migrator().CreateTable(&models.GitHubApiToken{})
		if err != nil {
			log.Printf("Failed to create github_api_tokens table: %v", err)
		} else {
			log.Println("github_api_tokens table created successfully")
		}
	}

	if !DB.Migrator().HasTable(&models.GitHubApiTokenUsageLog{}) {
		log.Println("Creating github_api_token_usage_logs table...")
		err = DB.Migrator().CreateTable(&models.GitHubApiTokenUsageLog{})
		if err != nil {
			log.Printf("Failed to create github_api_token_usage_logs table: %v", err)
		} else {
			log.Println("github_api_token_usage_logs table created successfully")
		}
	}

	// 强制创建ProductNotification表
	if !DB.Migrator().HasTable(&models.ProductNotification{}) {
		log.Println("Creating product_notifications table...")
		err = DB.Migrator().CreateTable(&models.ProductNotification{})
		if err != nil {
			log.Printf("Failed to create product_notifications table: %v", err)
		} else {
			log.Println("product_notifications table created successfully")
		}
	}

	// 初始化Guest用户（如果启用了游客模式）
	if config.AppConfig.GuestModeEnabled {
		initGuestUser()
	}

	log.Println("Database connected and migrated successfully")
}

// initGuestUser 初始化Guest游客用户
func initGuestUser() {
	var existingUser models.User

	// 检查Guest用户是否已存在
	err := DB.Where("username = ?", "Guest").First(&existingUser).Error
	if err == nil {
		log.Println("Guest user already exists, skipping initialization")
		return
	}

	// 生成API Token
	apiToken, err := generateApiToken()
	if err != nil {
		log.Printf("Failed to generate API token for Guest user: %v", err)
		return
	}

	now := time.Now()
	guestUser := &models.User{
		Username:    "Guest",
		Email:       "guest@goodnewsring.local",
		Avatar:      "",
		GithubID:    "",
		ApiToken:    apiToken,
		IsAdmin:     false,
		IsBanned:    false,
		LastLoginAt: &now,
	}

	if err := DB.Create(guestUser).Error; err != nil {
		log.Printf("Failed to create Guest user: %v", err)
		return
	}

	log.Println("✅ Guest user created successfully for guest mode")
}

// generateApiToken 生成随机的API Token
func generateApiToken() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	// 添加 goodnewsring- 前缀，便于识别和管理
	return "goodnewsring-" + hex.EncodeToString(bytes), nil
}

func GetDB() *gorm.DB {
	return DB
}
