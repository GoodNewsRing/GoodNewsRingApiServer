package database

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"strings"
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

	// 模型里的唯一性使用 `unique` 列标签而不是 `uniqueIndex`：
	// GORM 的 MigrateColumnUnique 在 MySQL 上会把 uniqueIndex 误判成
	// 「列级唯一约束」，用 ALTER TABLE ... DROP FOREIGN KEY 去删除同名索引，
	// 报 Error 1091 并中断整表迁移，导致后续新表（通知相关表）不创建。
	// `unique` 由建表语句直接生成 UNIQUE 约束，GORM 二次迁移能正确识别。
	DB, err = gorm.Open(mysql.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Info),
	})
	if err != nil {
		log.Fatal("Failed to connect to MySQL database:", err)
	}
	log.Println("MySQL database connected successfully")

	// 自动迁移数据库表。
	// 逐个模型迁移而不是一次 AutoMigrate 全部：任一模型的索引/列变更失败
	// （例如历史索引名不一致）会让整批中止，排在后面的新表永远不会被创建。
	for _, model := range models.GetAllModels() {
		if err := DB.AutoMigrate(model); err != nil {
			log.Printf("Database migration warning (%T): %v", model, err)
		}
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

	// 身份键迁移：老库的 users.github_id 上有唯一索引，且空串会让第二个无 GitHub
	// 账号的用户（如 SSO 用户、Guest）直接插入失败。这里删掉旧索引并把历史 GitHub
	// 账号回填为 provider='github' + subject=github_id，之后认人只看 (provider, subject)。
	if err := migrateUserIdentity(); err != nil {
		log.Printf("用户身份键迁移警告: %v", err)
	}

	// 租户骨架：没有 Tenant 时补一个默认租户（历史数据默认落在 0 号租户，不迁移也可以）。
	if err := ensureDefaultTenant(); err != nil {
		log.Printf("租户初始化警告: %v", err)
	}

	// 初始化Guest用户（如果启用了游客模式）
	if config.AppConfig.GuestModeEnabled {
		initGuestUser()
	}

	log.Println("Database connected and migrated successfully")
}

// migrateUserIdentity 把 users 表的历史身份字段迁移到 (provider, subject) 模型。
// 幂等：可重复执行。
func migrateUserIdentity() error {
	m := DB.Migrator()

	// 1) 删除 github_id 上的旧唯一索引（名字由 GORM 生成，逐个匹配名字里含 github_id 的索引）。
	if m.HasTable(&models.User{}) {
		indexes, err := m.GetIndexes(&models.User{})
		if err != nil {
			return err
		}
		for _, idx := range indexes {
			unique, _ := idx.Unique()
			if unique && strings.Contains(idx.Name(), "github_id") {
				if err := m.DropIndex(&models.User{}, idx.Name()); err != nil {
					return err
				}
				log.Printf("已删除 users.github_id 旧唯一索引 %q", idx.Name())
			}
		}
	}

	// 2) 回填历史 GitHub 账号：provider/subject 为空且 github_id 非空的行。
	if m.HasTable(&models.User{}) && m.HasColumn(&models.User{}, "provider") {
		res := DB.Exec("UPDATE users SET provider = ?, subject = github_id "+
			"WHERE (provider IS NULL OR provider = '') AND github_id IS NOT NULL AND github_id <> ''",
			models.IdentityProviderGitHub)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected > 0 {
			log.Printf("已回填 %d 个历史 GitHub 账号的 provider/subject", res.RowsAffected)
		}
	}
	return nil
}

// ensureDefaultTenant 保证至少有一个可用的租户记录，供多租户部署引用。
// 单租户部署（DEFAULT_TENANT_ID=0）不会自动创建租户，保持历史行为。
func ensureDefaultTenant() error {
	configured := uint(0)
	if config.AppConfig != nil {
		configured = config.AppConfig.DefaultTenantID
	}
	if configured == 0 {
		return nil
	}
	var count int64
	if err := DB.Model(&models.Tenant{}).Where("id = ?", configured).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	return DB.Create(&models.Tenant{
		ID:     configured,
		Name:   fmt.Sprintf("tenant-%d", configured),
		Slug:   fmt.Sprintf("tenant-%d", configured),
		Status: models.TenantStatusActive,
	}).Error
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
