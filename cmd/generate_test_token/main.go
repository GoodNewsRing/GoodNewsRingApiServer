package main

import (
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// defaultJWTSecret 是开发测试用的默认 JWT 密钥
const defaultJWTSecret = "your-secret-key-here-change-in-production"

func main() {
	tokenString, err := generateTestToken(defaultJWTSecret)
	if err != nil {
		fmt.Printf("Error creating token: %v\n", err)
		return
	}

	printTokenUsage(tokenString)
}

// generateTestToken 生成用于测试的 JWT token
func generateTestToken(jwtSecret string) (string, error) {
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
	return token.SignedString([]byte(jwtSecret))
}

// printTokenUsage 打印 token 及使用提示。
func printTokenUsage(tokenString string) {
	fmt.Printf("Generated JWT Token:\n%s\n", tokenString)
	fmt.Printf("\nYou can use this token for testing by setting it in localStorage:\n")
	fmt.Printf("localStorage.setItem('token', '%s');\n", tokenString)
}
