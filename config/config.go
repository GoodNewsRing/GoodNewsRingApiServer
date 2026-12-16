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
	LogRetentionDays int  // 日志保留天数，默认30天
	GuestModeEnabled bool // 是否启用游客模式，默认false

	// SSO / OIDC —— 平台级（单部署单租户）的身份提供方配置。
	// OIDCProvidersJSON 是 provider 列表的 JSON（支持多个），格式见 docs/SSO_OIDC.md。
	OIDCProvidersJSON string
	// OIDCAllowEmailLinking 允许把 IdP 身份自动绑定到「同邮箱的既有账号」。
	// 默认关闭：开启后只要任一 IdP 声称某邮箱，就能接管该邮箱账号。
	OIDCAllowEmailLinking bool
	// OIDCGroupAdminClaim 从 ID Token 中取组/角色列表的 claim 名（默认 groups）。
	OIDCGroupAdminClaim string
	// OIDCAdminGroups 命中任一组的用户登录时自动获得 is_admin（逗号分隔）。
	OIDCAdminGroups string
	// FrontendURL 登录成功后前端回跳地址基址；空则按请求 Host 推断。
	FrontendURL string
	// PublicBaseURL 本服务对外地址（拼 OAuth redirect_uri 用）；空则按请求推断。
	PublicBaseURL string
	// GithubOAuthCallbackURL 覆盖 GitHub OAuth 的 redirect_uri。GitHub OAuth App 只允许
	// 一个已登记的 callback URL，且只能在网页设置里改；部署时若必须与登记值一致，用这个
	// 变量显式指定，而不是逼着把服务搬到别的域名上。空则用 PublicBaseURL+默认路径。
	GithubOAuthCallbackURL string
	// CookieSecure 认证用 state/nonce cookie 是否加 Secure 标记（HTTPS 部署必须为 true）。
	CookieSecure bool
	// AIGatewayBaseURL 是 AI 助手回调自身 /api 的内网基址。空则用
	// http://127.0.0.1:<SERVER_PORT>。AI 以「用户本人的 JWT」走这条内部通道
	// 调用平台 API，权限由 API 中间件裁决（见 internal/services/ai_gateway.go）。
	AIGatewayBaseURL string
	// DefaultTenantID 是新用户（含 SSO 用户）默认落入的租户 ID。
	// 单租户部署保持 0（历史默认租户）；多客户部署给不同客户起不同实例，
	// 各自配置自己的租户 ID 即可在共享库里互不可见。
	DefaultTenantID uint
}

var AppConfig *Config

func LoadConfig() {
	err := godotenv.Load()
	if err != nil {
		log.Println("Warning: .env file not found, using environment variables")
	}

	AppConfig = &Config{
		DBHost:           getEnv("DB_HOST", "127.0.0.1"),
		DBPort:           getEnvAsInt("DB_PORT", 3306),
		DBUser:           getEnv("DB_USER", "root"),
		DBPassword:       getEnv("DB_PASSWORD", ""),
		DBName:           getEnv("DB_NAME", "goodnewsring"),
		JWTSecret:        getEnv("JWT_SECRET", "your-secret-key-here"),
		JWTExpireHours:   getEnvAsInt("JWT_EXPIRE_HOURS", 720), // 30天 = 30 * 24 = 720小时
		GithubClientID:   getEnv("GITHUB_CLIENT_ID", ""),
		GithubSecret:     getEnv("GITHUB_CLIENT_SECRET", ""),
		GithubAPIToken:   getEnv("GITHUB_API_TOKEN", ""),
		ServerPort:       getEnvAsInt("SERVER_PORT", 58306),
		CorsOrigin:       getEnv("CORS_ORIGIN", "http://localhost:58307"),
		LogRetentionDays: getEnvAsInt("LOG_RETENTION_DAYS", 30), // 默认保留30天

		OIDCProvidersJSON:     getEnv("OIDC_PROVIDERS", ""),
		OIDCAllowEmailLinking: getEnvAsBool("OIDC_ALLOW_EMAIL_LINKING", false),
		OIDCGroupAdminClaim:   getEnv("OIDC_GROUP_ADMIN_CLAIM", "groups"),
		OIDCAdminGroups:       getEnv("OIDC_ADMIN_GROUPS", ""),
		FrontendURL:           getEnv("FRONTEND_URL", ""),
		PublicBaseURL:         getEnv("PUBLIC_BASE_URL", ""),
		GithubOAuthCallbackURL: getEnv("GITHUB_OAUTH_CALLBACK_URL", ""),
		CookieSecure:          getEnvAsBool("COOKIE_SECURE", true),
		AIGatewayBaseURL:      getEnv("AI_GATEWAY_BASE_URL", ""),
		DefaultTenantID:       uint(getEnvAsInt("DEFAULT_TENANT_ID", 0)),

		// 默认关闭：游客账号是匿名可用的长期凭证，只在显式开启时才允许。
		// 本地开发在 .env / start.sh 里显式设 GUEST_MODE_ENABLED=true 即可。
		GuestModeEnabled: getEnvAsBool("GUEST_MODE_ENABLED", false),
	}
}

func getEnv(key, defaultValue string) string {
	if value, ok := os.LookupEnv(key); ok {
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
