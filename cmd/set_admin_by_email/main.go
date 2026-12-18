package main

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
)

func main() {
	// 定义命令行参数
	email := flag.String("email", "", "用户邮箱地址")
	isAdmin := flag.Bool("admin", true, "是否设置为管理员 (默认: true)")
	createUser := flag.Bool("create", false, "如果用户不存在则创建用户")
	username := flag.String("username", "", "用户名 (创建用户时使用)")
	flag.Parse()

	// 检查必需参数
	if *email == "" {
		printUsage(os.Stdout)
		os.Exit(1)
	}

	// 加载配置
	config.LoadConfig()

	// 初始化数据库
	database.InitDB()

	// 创建管理员服务
	adminService := services.NewAdminService()

	// 检查用户是否存在
	if err := adminService.SetUserAdminByEmail(*email, *isAdmin); err != nil {
		if *createUser && (err.Error() == fmt.Sprintf("邮箱为 %s 的用户不存在", *email)) {
			// 创建用户
			fmt.Printf("用户不存在，正在创建用户...\n")
			if err := createUserIfNotExists(*email, *username, *isAdmin); err != nil {
				log.Fatalf("创建用户失败: %v", err)
			}
			fmt.Printf("✅ 成功创建用户并设置管理员权限\n")
		} else {
			log.Fatalf("设置管理员权限失败: %v", err)
		}
	} else {
		if *isAdmin {
			fmt.Printf("✅ 成功将邮箱 %s 的用户设置为管理员\n", *email)
		} else {
			fmt.Printf("✅ 成功取消邮箱 %s 的用户的管理员权限\n", *email)
		}
	}

	// 验证结果
	fmt.Println("\n验证结果:")
	if err := verifyUserAdmin(*email); err != nil {
		log.Printf("验证失败: %v", err)
	}
}

// printUsage 打印命令行使用说明
func printUsage(w io.Writer) {
	fmt.Fprintln(w, "使用方法:")
	fmt.Fprintln(w, "  go run cmd/set_admin_by_email/main.go -email=user@example.com [-admin=true|false] [-create] [-username=用户名]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "参数:")
	fmt.Fprintln(w, "  -email     用户邮箱地址 (必需)")
	fmt.Fprintln(w, "  -admin     是否设置为管理员，默认为true")
	fmt.Fprintln(w, "  -create    如果用户不存在则创建用户")
	fmt.Fprintln(w, "  -username  用户名 (创建用户时使用，默认使用邮箱前缀)")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "示例:")
	fmt.Fprintln(w, "  go run cmd/set_admin_by_email/main.go -email=CC11001100@qq.com -create")
	fmt.Fprintln(w, "  go run cmd/set_admin_by_email/main.go -email=user@example.com -admin=false")
}

// verifyUserAdmin 验证用户管理员权限
func verifyUserAdmin(email string) error {
	var user struct {
		ID       uint   `json:"id"`
		Username string `json:"username"`
		Email    string `json:"email"`
		IsAdmin  bool   `json:"is_admin"`
	}

	if err := database.DB.Table("users").
		Select("id, username, email, is_admin").
		Where("email = ?", email).
		First(&user).Error; err != nil {
		return fmt.Errorf("查询用户失败: %v", err)
	}

	fmt.Printf("用户ID: %d\n", user.ID)
	fmt.Printf("用户名: %s\n", user.Username)
	fmt.Printf("邮箱: %s\n", user.Email)
	fmt.Printf("管理员权限: %t\n", user.IsAdmin)

	return nil
}

// deriveUsername 根据邮箱推导用户名（取 @ 前缀，没有则用整个邮箱）
func deriveUsername(email string) string {
	if atIndex := strings.Index(email, "@"); atIndex > 0 {
		return email[:atIndex]
	}
	return email
}

// createUserIfNotExists 创建用户如果不存在
func createUserIfNotExists(email, username string, isAdmin bool) error {
	// 如果没有提供用户名，使用邮箱前缀
	if username == "" {
		username = deriveUsername(email)
	}

	// 生成API Token
	apiToken, err := generateApiToken()
	if err != nil {
		return fmt.Errorf("生成API Token失败: %v", err)
	}

	// 创建用户
	user := models.User{
		Username: username,
		Email:    email,
		IsAdmin:  isAdmin,
		IsBanned: false,
		ApiToken: apiToken,
		// 注意：通过命令行创建的用户没有github_id，这是正常的
		// 如果用户后续通过GitHub登录，系统会根据邮箱或用户名进行匹配
	}

	if err := database.DB.Create(&user).Error; err != nil {
		return fmt.Errorf("创建用户失败: %v", err)
	}

	fmt.Printf("用户创建成功: ID=%d, 用户名=%s, 邮箱=%s, 管理员=%t\n",
		user.ID, user.Username, user.Email, user.IsAdmin)

	return nil
}

// generateApiToken 生成API Token
func generateApiToken() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}
