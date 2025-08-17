package main

import (
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func main() {
	// 使用默认的JWT密钥
	jwtSecret := "your-secret-key-here-change-in-production"
	
	// 创建token claims
	claims := jwt.MapClaims{
		"user_id":  1,
		"username": "CC11001100",
		"email":    "CC11001100@qq.com",
		"is_admin": true,
		"exp":      time.Now().Add(24 * time.Hour).Unix(),
		"iat":      time.Now().Unix(),
	}

	// 创建token
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	
	// 签名token
	tokenString, err := token.SignedString([]byte(jwtSecret))
	if err != nil {
		fmt.Printf("Error creating token: %v\n", err)
		return
	}

	fmt.Printf("Generated JWT Token:\n%s\n", tokenString)
	fmt.Printf("\nYou can use this token for testing by setting it in localStorage:\n")
	fmt.Printf("localStorage.setItem('token', '%s');\n", tokenString)
}
