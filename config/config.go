package config

import (
	"log"
	"os"
	"strconv"

	"github.com/joho/godotenv"
)

type Config struct {
	DBHost           string
	DBPort           int
	DBUser           string
	DBPassword       string
	DBName           string
	JWTSecret        string
	JWTExpireHours   int
	GithubClientID   string
	GithubSecret     string
	GithubAPIToken   string
	ServerPort       int
	CorsOrigin       string
	AudioFilesPath   string
	LogRetentionDays int  // 日志保留天数，默认30天
	GuestModeEnabled bool // 是否启用游客模式，默认false
}

var AppConfig *Config

func LoadConfig() {
	err := godotenv.Load()
	if err != nil {
		log.Println("Warning: .env file not found, using environment variables")
	}

	AppConfig = &Config{
		DBHost:           getEnv("DB_HOST", "localhost"),
		DBPort:           getEnvAsInt("DB_PORT", 3306),
		DBUser:           getEnv("DB_USER", "root"),
		DBPassword:       getEnv("DB_PASSWORD", "password"),
		DBName:           getEnv("DB_NAME", "goodnewsring"),
		JWTSecret:        getEnv("JWT_SECRET", "your-secret-key-here"),
		JWTExpireHours:   getEnvAsInt("JWT_EXPIRE_HOURS", 720), // 30天 = 30 * 24 = 720小时
		GithubClientID:   getEnv("GITHUB_CLIENT_ID", ""),
		GithubSecret:     getEnv("GITHUB_CLIENT_SECRET", ""),
		GithubAPIToken:   getEnv("GITHUB_API_TOKEN", ""),
		ServerPort:       getEnvAsInt("SERVER_PORT", 58306),
		CorsOrigin:       getEnv("CORS_ORIGIN", "http://localhost:58307"),
		AudioFilesPath:   getEnv("AUDIO_FILES_PATH", "./audio"),
		LogRetentionDays: getEnvAsInt("LOG_RETENTION_DAYS", 30),    // 默认保留30天
		GuestModeEnabled: getEnvAsBool("GUEST_MODE_ENABLED", true), // 默认启用游客模式（方便本地开发）
	}
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func getEnvAsInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		if intValue, err := strconv.Atoi(value); err == nil {
			return intValue
		}
	}
	return defaultValue
}

func getEnvAsBool(key string, defaultValue bool) bool {
	if value := os.Getenv(key); value != "" {
		if boolValue, err := strconv.ParseBool(value); err == nil {
			return boolValue
		}
	}
	return defaultValue
}
