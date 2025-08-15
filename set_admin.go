package main

import (
	"fmt"
	"log"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type User struct {
	ID       uint   `json:"id" gorm:"primaryKey"`
	Username string `json:"username" gorm:"type:varchar(255);uniqueIndex;not null"`
	Email    string `json:"email" gorm:"type:varchar(255);uniqueIndex;not null"`
	IsAdmin  bool   `json:"is_admin" gorm:"default:false"`
	IsBanned bool   `json:"is_banned" gorm:"default:false"`
}

func main() {
	// 连接数据库
	db, err := gorm.Open(sqlite.Open("goodnewsring.db"), &gorm.Config{})
	if err != nil {
		log.Fatal("Failed to connect to database:", err)
	}

	// 查找用户
	var user User
	if err := db.Where("username = ?", "todo-for-ai-login-application-account").First(&user).Error; err != nil {
		log.Fatal("Failed to find user:", err)
	}

	fmt.Printf("Found user: ID=%d, Username=%s, IsAdmin=%t\n", user.ID, user.Username, user.IsAdmin)

	// 设置为管理员
	if err := db.Model(&user).Update("is_admin", true).Error; err != nil {
		log.Fatal("Failed to update user:", err)
	}

	// 验证更新
	if err := db.Where("username = ?", "todo-for-ai-login-application-account").First(&user).Error; err != nil {
		log.Fatal("Failed to verify update:", err)
	}

	fmt.Printf("Updated user: ID=%d, Username=%s, IsAdmin=%t\n", user.ID, user.Username, user.IsAdmin)
	fmt.Println("User successfully set as admin!")
}
