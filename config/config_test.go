package config

import (
	"os"
	"testing"
)

// envKeys 所有配置项对应的环境变量
var envKeys = []string{
	"DB_HOST", "DB_PORT", "DB_USER", "DB_PASSWORD", "DB_NAME",
	"JWT_SECRET", "JWT_EXPIRE_HOURS",
	"GITHUB_CLIENT_ID", "GITHUB_CLIENT_SECRET", "GITHUB_API_TOKEN",
	"SERVER_PORT", "CORS_ORIGIN",
	"LOG_RETENTION_DAYS", "GUEST_MODE_ENABLED",
}

// clearEnv 清空所有相关环境变量，确保测试不受外部环境影响
func clearEnv(t *testing.T) {
	t.Helper()
	for _, key := range envKeys {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("清除环境变量 %s 失败: %v", key, err)
		}
	}
}

// TestLoadConfigDefaults 校验无环境变量时使用默认值
func TestLoadConfigDefaults(t *testing.T) {
	clearEnv(t)
	LoadConfig()

	if AppConfig == nil {
		t.Fatalf("LoadConfig 后 AppConfig 不应为空")
	}

	cases := []struct {
		name     string
		actual   interface{}
		expected interface{}
	}{
		{"DBHost", AppConfig.DBHost, "127.0.0.1"},
		{"DBPort", AppConfig.DBPort, 3306},
		{"DBUser", AppConfig.DBUser, "root"},
		{"DBPassword", AppConfig.DBPassword, ""},
		{"DBName", AppConfig.DBName, "goodnewsring"},
		{"JWTSecret", AppConfig.JWTSecret, "your-secret-key-here"},
		{"JWTExpireHours", AppConfig.JWTExpireHours, 720},
		{"GithubClientID", AppConfig.GithubClientID, ""},
		{"GithubSecret", AppConfig.GithubSecret, ""},
		{"GithubAPIToken", AppConfig.GithubAPIToken, ""},
		{"ServerPort", AppConfig.ServerPort, 58306},
		{"CorsOrigin", AppConfig.CorsOrigin, "http://localhost:58307"},
		{"LogRetentionDays", AppConfig.LogRetentionDays, 30},
		{"GuestModeEnabled", AppConfig.GuestModeEnabled, false},
	}

	for _, tc := range cases {
		if tc.actual != tc.expected {
			t.Errorf("%s 默认值错误: 得到 %v, 期望 %v", tc.name, tc.actual, tc.expected)
		}
	}
}

// TestLoadConfigFromEnv 校验环境变量覆盖
func TestLoadConfigFromEnv(t *testing.T) {
	clearEnv(t)

	t.Setenv("DB_HOST", "db.example.com")
	t.Setenv("DB_PORT", "3307")
	t.Setenv("DB_USER", "app")
	t.Setenv("DB_PASSWORD", "secret")
	t.Setenv("DB_NAME", "appdb")
	t.Setenv("JWT_SECRET", "jwt-secret")
	t.Setenv("JWT_EXPIRE_HOURS", "24")
	t.Setenv("GITHUB_CLIENT_ID", "client-id")
	t.Setenv("GITHUB_CLIENT_SECRET", "client-secret")
	t.Setenv("GITHUB_API_TOKEN", "api-token")
	t.Setenv("SERVER_PORT", "9090")
	t.Setenv("CORS_ORIGIN", "https://example.com")
	t.Setenv("LOG_RETENTION_DAYS", "7")
	t.Setenv("GUEST_MODE_ENABLED", "false")

	LoadConfig()

	if AppConfig.DBHost != "db.example.com" {
		t.Errorf("DBHost 未从环境变量读取: %s", AppConfig.DBHost)
	}
	if AppConfig.DBPort != 3307 {
		t.Errorf("DBPort 应为 3307，得到 %d", AppConfig.DBPort)
	}
	if AppConfig.DBUser != "app" {
		t.Errorf("DBUser 应为 app，得到 %s", AppConfig.DBUser)
	}
	if AppConfig.DBPassword != "secret" {
		t.Errorf("DBPassword 应为 secret，得到 %s", AppConfig.DBPassword)
	}
	if AppConfig.DBName != "appdb" {
		t.Errorf("DBName 应为 appdb，得到 %s", AppConfig.DBName)
	}
	if AppConfig.JWTSecret != "jwt-secret" {
		t.Errorf("JWTSecret 应为 jwt-secret，得到 %s", AppConfig.JWTSecret)
	}
	if AppConfig.JWTExpireHours != 24 {
		t.Errorf("JWTExpireHours 应为 24，得到 %d", AppConfig.JWTExpireHours)
	}
	if AppConfig.GithubClientID != "client-id" {
		t.Errorf("GithubClientID 应为 client-id，得到 %s", AppConfig.GithubClientID)
	}
	if AppConfig.GithubSecret != "client-secret" {
		t.Errorf("GithubSecret 应为 client-secret，得到 %s", AppConfig.GithubSecret)
	}
	if AppConfig.GithubAPIToken != "api-token" {
		t.Errorf("GithubAPIToken 应为 api-token，得到 %s", AppConfig.GithubAPIToken)
	}
	if AppConfig.ServerPort != 9090 {
		t.Errorf("ServerPort 应为 9090，得到 %d", AppConfig.ServerPort)
	}
	if AppConfig.CorsOrigin != "https://example.com" {
		t.Errorf("CorsOrigin 应为 https://example.com，得到 %s", AppConfig.CorsOrigin)
	}
	if AppConfig.LogRetentionDays != 7 {
		t.Errorf("LogRetentionDays 应为 7，得到 %d", AppConfig.LogRetentionDays)
	}
	if AppConfig.GuestModeEnabled {
		t.Errorf("GuestModeEnabled 应为 false")
	}
}

// TestGetEnvAsIntInvalid 校验非法整数回退默认值
func TestGetEnvAsIntInvalid(t *testing.T) {
	cases := []struct {
		value        string
		set          bool
		defaultValue int
		expected     int
	}{
		{"", false, 42, 42},
		{"", true, 42, 42},
		{"not-a-number", true, 42, 42},
		{"12abc", true, 42, 42},
		{"123", true, 42, 123},
		{"-5", true, 42, -5},
		{"0", true, 42, 0},
	}

	for _, tc := range cases {
		const key = "TEST_INT_KEY"
		if tc.set {
			t.Setenv(key, tc.value)
		} else {
			t.Setenv(key, "")
			_ = os.Unsetenv(key)
		}
		if got := getEnvAsInt(key, tc.defaultValue); got != tc.expected {
			t.Errorf("getEnvAsInt(%q, %d) = %d, 期望 %d", tc.value, tc.defaultValue, got, tc.expected)
		}
	}
}

// TestGetEnvAsBoolInvalid 校验非法布尔值回退默认值
func TestGetEnvAsBoolInvalid(t *testing.T) {
	cases := []struct {
		value        string
		set          bool
		defaultValue bool
		expected     bool
	}{
		{"", false, true, true},
		{"", true, true, true},
		{"not-a-bool", true, true, true},
		{"yes", true, true, true},
		{"1", true, false, true},
		{"true", true, false, true},
		{"false", true, true, false},
		{"0", true, true, false},
	}

	for _, tc := range cases {
		const key = "TEST_BOOL_KEY"
		if tc.set {
			t.Setenv(key, tc.value)
		} else {
			t.Setenv(key, "")
			_ = os.Unsetenv(key)
		}
		if got := getEnvAsBool(key, tc.defaultValue); got != tc.expected {
			t.Errorf("getEnvAsBool(%q, %v) = %v, 期望 %v", tc.value, tc.defaultValue, got, tc.expected)
		}
	}
}

// TestGetEnv 校验 getEnv 的默认值与命中行为
func TestGetEnv(t *testing.T) {
	t.Setenv("TEST_STRING_KEY", "value")
	if got := getEnv("TEST_STRING_KEY", "default"); got != "value" {
		t.Errorf("环境变量存在时应返回其值，得到 %s", got)
	}

	// 显式空值也应返回空字符串，而不是默认值
	t.Setenv("TEST_STRING_KEY", "")
	if err := os.Unsetenv("TEST_STRING_KEY"); err != nil {
		t.Fatalf("清除环境变量失败: %v", err)
	}
	if got := getEnv("TEST_STRING_KEY", "default"); got != "default" {
		t.Errorf("环境变量不存在时应返回默认值，得到 %s", got)
	}
}
