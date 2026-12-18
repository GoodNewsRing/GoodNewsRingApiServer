package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/auth"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func init() {
	gin.SetMode(gin.TestMode)
}

// setupTestDB 创建内存数据库并迁移认证相关表
func setupTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("连接测试数据库失败: %v", err)
	}
	if err := db.AutoMigrate(
		&models.User{},
		&models.Product{},
		&models.Metric{},
		&models.ApiToken{},
	); err != nil {
		t.Fatalf("迁移测试表失败: %v", err)
	}
	database.DB = db
	return db
}

// setupAuthConfig 初始化 JWT 配置
func setupAuthConfig() {
	config.AppConfig = &config.Config{
		JWTSecret:      "middleware-test-secret",
		JWTExpireHours: 1,
		CorsOrigin:     "http://localhost:3000",
	}
}

// newJSONRequest 构造 JSON 请求
func newJSONRequest(method, target, body string, headers map[string]string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return req
}

// ---- admin.go ----

// TestAdminMiddleware 覆盖管理员中间件的所有分支
func TestAdminMiddleware(t *testing.T) {
	cases := []struct {
		name         string
		userValue    interface{}
		setUser      bool
		expectStatus int
		expectNext   bool
	}{
		{"未登录", nil, false, http.StatusUnauthorized, false},
		{"用户信息类型错误", "not-a-user", true, http.StatusInternalServerError, false},
		{"非管理员", models.User{ID: 1, IsAdmin: false}, true, http.StatusForbidden, false},
		{"管理员", models.User{ID: 1, IsAdmin: true}, true, http.StatusOK, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			router := gin.New()
			var nextCalled bool
			router.Use(func(c *gin.Context) {
				if tc.setUser {
					c.Set("user", tc.userValue)
				}
			})
			router.Use(AdminMiddleware())
			router.GET("/admin", func(c *gin.Context) {
				nextCalled = true
				c.String(http.StatusOK, "ok")
			})

			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest("GET", "/admin", nil))

			if w.Code != tc.expectStatus {
				t.Errorf("状态码 = %d, 期望 %d", w.Code, tc.expectStatus)
			}
			if nextCalled != tc.expectNext {
				t.Errorf("后续处理器调用 = %v, 期望 %v", nextCalled, tc.expectNext)
			}
		})
	}
}

// ---- cors.go ----

// TestCORSMiddleware 校验预检请求响应头
func TestCORSMiddleware(t *testing.T) {
	setupAuthConfig()
	router := gin.New()
	router.Use(CORSMiddleware())
	router.GET("/ping", func(c *gin.Context) { c.String(http.StatusOK, "pong") })

	t.Run("预检请求", func(t *testing.T) {
		req := httptest.NewRequest("OPTIONS", "/ping", nil)
		req.Header.Set("Origin", "http://localhost:3000")
		req.Header.Set("Access-Control-Request-Method", "GET")
		req.Header.Set("Access-Control-Request-Headers", "Authorization")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Header().Get("Access-Control-Allow-Origin") != "http://localhost:3000" {
			t.Errorf("缺少允许的 Origin 响应头: %v", w.Header())
		}
		if w.Header().Get("Access-Control-Allow-Credentials") != "true" {
			t.Errorf("缺少允许凭据响应头")
		}
	})

	t.Run("普通请求", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/ping", nil)
		req.Header.Set("Origin", "http://localhost:3000")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusOK || w.Body.String() != "pong" {
			t.Errorf("普通请求应返回 pong，得到 %d %s", w.Code, w.Body.String())
		}
		if w.Header().Get("Access-Control-Allow-Origin") != "http://localhost:3000" {
			t.Errorf("普通跨域请求缺少允许 Origin")
		}
	})
}

// ---- scope.go ----

// TestRequireUserToken 覆盖用户级 token 校验
func TestRequireUserToken(t *testing.T) {
	cases := []struct {
		name         string
		authType     string
		tokenType    string
		hasTokenType bool
		expectStatus int
	}{
		{"JWT 认证", "jwt", "", false, http.StatusOK},
		{"用户级 token", "api_token", "user", true, http.StatusOK},
		{"产品级 token", "api_token", "product", true, http.StatusForbidden},
		{"指标级 token", "api_token", "metric", true, http.StatusForbidden},
		{"无认证类型", "", "", false, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			if tc.authType != "" {
				c.Set("auth_type", tc.authType)
			}
			if tc.hasTokenType {
				c.Set("token_type", tc.tokenType)
			}
			RequireUserToken()(c)
			if w.Code != tc.expectStatus {
				t.Errorf("状态码 = %d, 期望 %d", w.Code, tc.expectStatus)
			}
		})
	}
}

// TestRequireProductAccess 覆盖产品级访问控制
func TestRequireProductAccess(t *testing.T) {
	cases := []struct {
		name         string
		authType     string
		tokenType    string
		paramName    string
		paramValue   string
		productID    *uint
		expectStatus int
	}{
		{"JWT 放行", "jwt", "", "", "", nil, http.StatusOK},
		{"用户级放行", "api_token", "user", "", "", nil, http.StatusOK},
		{"产品级匹配 product_id", "api_token", "product", "product_id", "5", uintPtr(5), http.StatusOK},
		{"产品级匹配 id", "api_token", "product", "id", "5", uintPtr(5), http.StatusOK},
		{"产品级不匹配", "api_token", "product", "product_id", "6", uintPtr(5), http.StatusForbidden},
		{"产品级无上下文 ID", "api_token", "product", "product_id", "5", nil, http.StatusForbidden},
		{"产品级参数缺失", "api_token", "product", "product_id", "", uintPtr(5), http.StatusForbidden},
		{"产品级参数非数字", "api_token", "product", "product_id", "abc", uintPtr(5), http.StatusForbidden},
		{"指标级 token", "api_token", "metric", "product_id", "5", nil, http.StatusForbidden},
		{name: "未知 token 类型", expectStatus: http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			if tc.authType != "" {
				c.Set("auth_type", tc.authType)
			}
			if tc.tokenType != "" {
				c.Set("token_type", tc.tokenType)
			}
			if tc.productID != nil {
				c.Set("product_id", *tc.productID)
			}
			if tc.productID != nil {
				c.Set("product_id", *tc.productID)
			}
			if tc.paramName != "" {
				c.Params = gin.Params{{Key: tc.paramName, Value: tc.paramValue}}
			}
			c.Request = httptest.NewRequest("GET", "/products/"+tc.paramValue, nil)
			RequireProductAccess()(c)
			if w.Code != tc.expectStatus {
				t.Errorf("状态码 = %d, 期望 %d", w.Code, tc.expectStatus)
			}
		})
	}
}

// TestRequireMetricAccess 覆盖指标级访问控制
func TestRequireMetricAccess(t *testing.T) {
	// 产品级分支现在需要查库确认指标归属，准备一个内存库与两个指标。
	setupMetricDBForScope(t, 9, 7)

	cases := []struct {
		name         string
		authType     string
		tokenType    string
		paramName    string
		paramValue   string
		metricID     *uint
		productID    *uint
		expectStatus int
	}{
		{name: "JWT 放行", authType: "jwt", expectStatus: http.StatusOK},
		{name: "用户级放行", authType: "api_token", tokenType: "user", expectStatus: http.StatusOK},
		{name: "产品级指标归属匹配放行", authType: "api_token", tokenType: "product", paramName: "metric_id", paramValue: "9", productID: uintPtr(7), expectStatus: http.StatusOK},
		{name: "产品级指标不属该产品拒绝", authType: "api_token", tokenType: "product", paramName: "metric_id", paramValue: "9", productID: uintPtr(8), expectStatus: http.StatusForbidden},
		{name: "产品级未指定指标拒绝", authType: "api_token", tokenType: "product", paramName: "metric_id", paramValue: "", expectStatus: http.StatusForbidden},
		{name: "指标级匹配 metric_id", authType: "api_token", tokenType: "metric", paramName: "metric_id", paramValue: "9", metricID: uintPtr(9), expectStatus: http.StatusOK},
		{name: "指标级匹配 id", authType: "api_token", tokenType: "metric", paramName: "id", paramValue: "9", metricID: uintPtr(9), expectStatus: http.StatusOK},
		{name: "指标级不匹配", authType: "api_token", tokenType: "metric", paramName: "metric_id", paramValue: "8", metricID: uintPtr(9), expectStatus: http.StatusForbidden},
		{name: "指标级无上下文 ID", authType: "api_token", tokenType: "metric", paramName: "metric_id", paramValue: "9", metricID: nil, expectStatus: http.StatusForbidden},
		{name: "指标级参数缺失", authType: "api_token", tokenType: "metric", paramName: "metric_id", paramValue: "", metricID: uintPtr(9), expectStatus: http.StatusForbidden},
		{name: "指标级参数非数字", authType: "api_token", tokenType: "metric", paramName: "metric_id", paramValue: "x", metricID: uintPtr(9), expectStatus: http.StatusForbidden},
		{name: "未知 token 类型", expectStatus: http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			if tc.authType != "" {
				c.Set("auth_type", tc.authType)
			}
			if tc.tokenType != "" {
				c.Set("token_type", tc.tokenType)
			}
			if tc.metricID != nil {
				c.Set("metric_id", *tc.metricID)
			}
			if tc.productID != nil {
				c.Set("product_id", *tc.productID)
			}
			if tc.paramName != "" {
				c.Params = gin.Params{{Key: tc.paramName, Value: tc.paramValue}}
			}
			c.Request = httptest.NewRequest("GET", "/metrics/"+tc.paramValue, nil)
			RequireMetricAccess()(c)
			if w.Code != tc.expectStatus {
				t.Errorf("状态码 = %d, 期望 %d", w.Code, tc.expectStatus)
			}
		})
	}
}

// TestIsApiTokenAuth 校验认证方式判断
func TestIsApiTokenAuth(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("auth_type", "api_token")
	if !IsApiTokenAuth(c) {
		t.Errorf("api_token 应返回 true")
	}
	c.Set("auth_type", "jwt")
	if IsApiTokenAuth(c) {
		t.Errorf("jwt 应返回 false")
	}
	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	if IsApiTokenAuth(c2) {
		t.Errorf("无认证信息应返回 false")
	}
}

// TestGetTokenType 校验 token 类型读取
func TestGetTokenType(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("token_type", "product")
	if got := GetTokenType(c); got != "product" {
		t.Errorf("token 类型 = %s, 期望 product", got)
	}

	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	if got := GetTokenType(c2); got != "" {
		t.Errorf("无 token 类型应返回空，得到 %s", got)
	}

	c3, _ := gin.CreateTestContext(httptest.NewRecorder())
	c3.Set("token_type", 123)
	if got := GetTokenType(c3); got != "" {
		t.Errorf("非字符串 token 类型应返回空，得到 %s", got)
	}
}

// TestGetApiToken 校验 API Token 对象读取
func TestGetApiToken(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("api_token", models.ApiToken{ID: 1, Token: "t"})
	token := GetApiToken(c)
	if token == nil || token.ID != 1 {
		t.Errorf("应返回设置的 token")
	}

	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	if GetApiToken(c2) != nil {
		t.Errorf("无 api_token 应返回 nil")
	}

	c3, _ := gin.CreateTestContext(httptest.NewRecorder())
	c3.Set("api_token", "not-a-token")
	if GetApiToken(c3) != nil {
		t.Errorf("类型错误应返回 nil")
	}
}

// ---- auth.go ----

// TestAuthMiddlewareJWT 覆盖 JWT 认证路径
func TestAuthMiddlewareJWT(t *testing.T) {
	db := setupTestDB(t)
	setupAuthConfig()

	user := models.User{Username: "jwt-user", Email: "jwt@example.com", GithubID: "gh-jwt-user", ApiToken: "legacy-jwt-user"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("创建用户失败: %v", err)
	}

	token, err := auth.GenerateToken(user.ID, user.Username)
	if err != nil {
		t.Fatalf("生成 token 失败: %v", err)
	}

	t.Run("有效 JWT", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/protected", nil)
		c.Request.Header.Set("Authorization", "Bearer "+token)
		AuthMiddleware()(c)
		if w.Code != http.StatusOK {
			t.Errorf("有效 JWT 应放行，得到 %d", w.Code)
		}
		if _, ok := c.Get("user"); !ok {
			t.Errorf("应设置 user 上下文")
		}
		if v, _ := c.Get("auth_type"); v != "jwt" {
			t.Errorf("auth_type 应为 jwt，得到 %v", v)
		}
	})

	t.Run("JWT 用户不存在", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/protected", nil)
		deleteToken, _ := auth.GenerateToken(9999, "ghost")
		c.Request.Header.Set("Authorization", "Bearer "+deleteToken)
		AuthMiddleware()(c)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("用户不存在应返回 401，得到 %d", w.Code)
		}
	})

	t.Run("JWT 用户被封禁", func(t *testing.T) {
		bannedUser := models.User{Username: "banned-jwt", Email: "banned-jwt@example.com", GithubID: "gh-banned-jwt", ApiToken: "legacy-banned-jwt", IsBanned: true}
		db.Create(&bannedUser)
		bannedToken, _ := auth.GenerateToken(bannedUser.ID, bannedUser.Username)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/protected", nil)
		c.Request.Header.Set("Authorization", "Bearer "+bannedToken)
		AuthMiddleware()(c)
		if w.Code != http.StatusForbidden {
			t.Errorf("封禁用户应返回 403，得到 %d", w.Code)
		}
	})
}

// TestAuthMiddlewareApiToken 覆盖多级 API Token 认证路径
func TestAuthMiddlewareApiToken(t *testing.T) {
	db := setupTestDB(t)
	setupAuthConfig()

	user := models.User{Username: "token-user", Email: "token@example.com", GithubID: "gh-token-user", ApiToken: "legacy-token-user"}
	db.Create(&user)

	product := models.Product{Name: "测试产品", OwnerID: user.ID}
	db.Create(&product)

	metric := models.Metric{ProductID: product.ID, Name: "测试指标", Type: "custom"}
	db.Create(&metric)

	productID := product.ID
	metricID := metric.ID
	baseToken := models.ApiToken{
		Token:     "product-token",
		Type:      models.ApiTokenTypeProduct,
		Name:      "产品 token",
		UserID:    user.ID,
		ProductID: &productID,
		IsActive:  true,
	}
	db.Create(&baseToken)

	t.Run("产品级 token", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/protected", nil)
		c.Request.Header.Set("X-API-Token", "product-token")
		AuthMiddleware()(c)
		if w.Code != http.StatusOK {
			t.Errorf("有效产品 token 应放行，得到 %d", w.Code)
		}
		if v, _ := c.Get("product_id"); v != product.ID {
			t.Errorf("product_id 应为 %d，得到 %v", product.ID, v)
		}
		if v, _ := c.Get("auth_type"); v != "api_token" {
			t.Errorf("auth_type 应为 api_token，得到 %v", v)
		}
		// 校验 last_used_at 被更新
		var updated models.ApiToken
		db.First(&updated, baseToken.ID)
		if updated.LastUsedAt == nil {
			t.Errorf("应更新 last_used_at")
		}
	})

	t.Run("指标级 token", func(t *testing.T) {
		metricToken := models.ApiToken{
			Token:    "metric-token",
			Type:     models.ApiTokenTypeMetric,
			Name:     "指标 token",
			UserID:   user.ID,
			MetricID: &metricID,
			IsActive: true,
		}
		db.Create(&metricToken)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/protected", nil)
		c.Request.Header.Set("Authorization", "Bearer metric-token")
		AuthMiddleware()(c)
		if w.Code != http.StatusOK {
			t.Errorf("有效指标 token 应放行，得到 %d", w.Code)
		}
		if v, _ := c.Get("metric_id"); v != metric.ID {
			t.Errorf("metric_id 应为 %d，得到 %v", metric.ID, v)
		}
	})

	t.Run("过期 token", func(t *testing.T) {
		past := time.Now().Add(-time.Hour)
		expired := models.ApiToken{
			Token:     "expired-token",
			Type:      models.ApiTokenTypeUser,
			Name:      "过期 token",
			UserID:    user.ID,
			ExpiresAt: &past,
			IsActive:  true,
		}
		db.Create(&expired)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/protected", nil)
		c.Request.Header.Set("X-API-Token", "expired-token")
		AuthMiddleware()(c)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("过期 token 应返回 401，得到 %d", w.Code)
		}
	})

	t.Run("token 所属用户被封禁", func(t *testing.T) {
		bannedUser := models.User{Username: "banned-token-user", Email: "banned-token@example.com", GithubID: "gh-banned-token-user", ApiToken: "legacy-banned-token-user", IsBanned: true}
		db.Create(&bannedUser)
		bannedTok := models.ApiToken{
			Token:    "banned-token",
			Type:     models.ApiTokenTypeUser,
			Name:     "封禁 token",
			UserID:   bannedUser.ID,
			IsActive: true,
		}
		db.Create(&bannedTok)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/protected", nil)
		c.Request.Header.Set("X-API-Token", "banned-token")
		AuthMiddleware()(c)
		if w.Code != http.StatusForbidden {
			t.Errorf("封禁用户 token 应返回 403，得到 %d", w.Code)
		}
	})

	t.Run("未激活 token 回退旧版", func(t *testing.T) {
		// is_active 为 false 的新 token 不会被查到
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/protected", nil)
		c.Request.Header.Set("X-API-Token", "unknown-token")
		AuthMiddleware()(c)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("未知 token 应返回 401，得到 %d", w.Code)
		}
	})
}

// TestAuthMiddlewareLegacyToken 覆盖旧版 user.api_token 回退
func TestAuthMiddlewareLegacyToken(t *testing.T) {
	db := setupTestDB(t)
	setupAuthConfig()

	user := models.User{Username: "legacy", Email: "legacy@example.com", GithubID: "gh-legacy", ApiToken: "legacy-token"}
	db.Create(&user)

	t.Run("旧版 token 认证成功", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/protected", nil)
		c.Request.Header.Set("X-API-Token", "legacy-token")
		AuthMiddleware()(c)
		if w.Code != http.StatusOK {
			t.Errorf("旧版 token 应放行，得到 %d", w.Code)
		}
		if v, _ := c.Get("token_type"); v != "user" {
			t.Errorf("token_type 应为 user，得到 %v", v)
		}
	})

	t.Run("旧版 token 用户被封禁", func(t *testing.T) {
		banned := models.User{Username: "legacy-banned", Email: "legacy-banned@example.com", GithubID: "gh-legacy-banned", ApiToken: "legacy-banned-token", IsBanned: true}
		db.Create(&banned)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/protected", nil)
		c.Request.Header.Set("X-API-Token", "legacy-banned-token")
		AuthMiddleware()(c)
		if w.Code != http.StatusForbidden {
			t.Errorf("封禁用户旧版 token 应返回 403，得到 %d", w.Code)
		}
	})
}

// TestAuthMiddlewareNoCredentials 覆盖缺少凭据
func TestAuthMiddlewareNoCredentials(t *testing.T) {
	setupTestDB(t)
	setupAuthConfig()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/protected", nil)
	AuthMiddleware()(c)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("无凭据应返回 401，得到 %d", w.Code)
	}
}

// TestAuthMiddlewareInvalidBearerFallsBackToApiToken 覆盖非法 Bearer 回退为 API Token
func TestAuthMiddlewareInvalidBearerFallsBackToApiToken(t *testing.T) {
	db := setupTestDB(t)
	setupAuthConfig()

	user := models.User{Username: "bearer-fallback", Email: "bearer@example.com", GithubID: "gh-bearer-fallback", ApiToken: "bearer-fallback-token"}
	db.Create(&user)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/protected", nil)
	// 无法解析为 JWT，回退时会被 TrimPrefix 成 API Token
	c.Request.Header.Set("Authorization", "Bearer bearer-fallback-token")
	AuthMiddleware()(c)
	if w.Code != http.StatusOK {
		t.Errorf("Bearer 中的旧版 token 应可通过 API Token 认证，得到 %d", w.Code)
	}
}

// TestApiTokenMiddleware 覆盖已废弃的 ApiTokenMiddleware
func TestApiTokenMiddleware(t *testing.T) {
	db := setupTestDB(t)

	user := models.User{Username: "api-token-middleware", Email: "atm@example.com", GithubID: "gh-atm", ApiToken: "atm-token"}
	db.Create(&user)

	cases := []struct {
		name         string
		token        string
		expectStatus int
	}{
		{"缺少 token", "", http.StatusUnauthorized},
		{"无效 token", "invalid", http.StatusUnauthorized},
		{"有效 token", "atm-token", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("GET", "/protected", nil)
			if tc.token != "" {
				c.Request.Header.Set("X-API-Token", tc.token)
			}
			ApiTokenMiddleware()(c)
			if w.Code != tc.expectStatus {
				t.Errorf("状态码 = %d, 期望 %d", w.Code, tc.expectStatus)
			}
		})
	}

	t.Run("封禁用户", func(t *testing.T) {
		banned := models.User{Username: "atm-banned", Email: "atm-banned@example.com", GithubID: "gh-atm-banned", ApiToken: "atm-banned-token", IsBanned: true}
		db.Create(&banned)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/protected", nil)
		c.Request.Header.Set("X-API-Token", "atm-banned-token")
		ApiTokenMiddleware()(c)
		if w.Code != http.StatusForbidden {
			t.Errorf("封禁用户应返回 403，得到 %d", w.Code)
		}
	})
}

// TestMultiLevelApiTokenMiddleware 覆盖多级 token 中间件
func TestMultiLevelApiTokenMiddleware(t *testing.T) {
	db := setupTestDB(t)

	user := models.User{Username: "ml", Email: "ml@example.com", GithubID: "gh-ml", ApiToken: "ml-legacy-token"}
	db.Create(&user)

	product := models.Product{Name: "ML 产品", OwnerID: user.ID}
	db.Create(&product)
	metric := models.Metric{ProductID: product.ID, Name: "ML 指标", Type: "custom"}
	db.Create(&metric)

	productID := product.ID
	metricID := metric.ID
	mlProductToken := models.ApiToken{
		Token:     "ml-product-token",
		Type:      models.ApiTokenTypeProduct,
		Name:      "ML 产品 token",
		UserID:    user.ID,
		ProductID: &productID,
		IsActive:  true,
	}
	db.Create(&mlProductToken)

	cases := []struct {
		name         string
		xToken       string
		authHeader   string
		expectStatus int
		check        func(c *gin.Context) bool
	}{
		{
			name: "缺少 token", expectStatus: http.StatusUnauthorized,
		},
		{
			name: "X-API-Token 多级 token", xToken: "ml-product-token", expectStatus: http.StatusOK,
			check: func(c *gin.Context) bool {
				v, _ := c.Get("product_id")
				return v == product.ID
			},
		},
		{
			name: "Bearer 多级 token", authHeader: "Bearer ml-product-token", expectStatus: http.StatusOK,
		},
		{
			name: "旧版用户 token 回退", xToken: "ml-legacy-token", expectStatus: http.StatusOK,
			check: func(c *gin.Context) bool {
				v, _ := c.Get("token_type")
				return v == "user"
			},
		},
		{
			name: "无效 token", xToken: "no-such-token", expectStatus: http.StatusUnauthorized,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("GET", "/protected", nil)
			if tc.xToken != "" {
				c.Request.Header.Set("X-API-Token", tc.xToken)
			}
			if tc.authHeader != "" {
				c.Request.Header.Set("Authorization", tc.authHeader)
			}
			MultiLevelApiTokenMiddleware()(c)
			if w.Code != tc.expectStatus {
				t.Errorf("状态码 = %d, 期望 %d", w.Code, tc.expectStatus)
			}
			if tc.check != nil && tc.expectStatus == http.StatusOK && !tc.check(c) {
				t.Errorf("上下文校验失败")
			}
		})
	}

	t.Run("过期多级 token", func(t *testing.T) {
		past := time.Now().Add(-time.Hour)
		expired := models.ApiToken{
			Token:     "ml-expired",
			Type:      models.ApiTokenTypeUser,
			Name:      "过期",
			UserID:    user.ID,
			ExpiresAt: &past,
			IsActive:  true,
		}
		db.Create(&expired)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/protected", nil)
		c.Request.Header.Set("X-API-Token", "ml-expired")
		MultiLevelApiTokenMiddleware()(c)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("过期 token 应返回 401，得到 %d", w.Code)
		}
	})

	t.Run("多级 token 用户被封禁", func(t *testing.T) {
		banned := models.User{Username: "ml-banned", Email: "ml-banned@example.com", GithubID: "gh-ml-banned", ApiToken: "legacy-ml-banned", IsBanned: true}
		db.Create(&banned)
		bannedTok := models.ApiToken{
			Token:    "ml-banned-token",
			Type:     models.ApiTokenTypeUser,
			Name:     "封禁",
			UserID:   banned.ID,
			IsActive: true,
		}
		db.Create(&bannedTok)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/protected", nil)
		c.Request.Header.Set("X-API-Token", "ml-banned-token")
		MultiLevelApiTokenMiddleware()(c)
		if w.Code != http.StatusForbidden {
			t.Errorf("封禁用户应返回 403，得到 %d", w.Code)
		}
	})

	t.Run("旧版用户被封禁", func(t *testing.T) {
		banned := models.User{Username: "ml-legacy-banned", Email: "ml-legacy-banned@example.com", GithubID: "gh-ml-legacy-banned", ApiToken: "ml-legacy-banned-token", IsBanned: true}
		db.Create(&banned)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/protected", nil)
		c.Request.Header.Set("X-API-Token", "ml-legacy-banned-token")
		MultiLevelApiTokenMiddleware()(c)
		if w.Code != http.StatusForbidden {
			t.Errorf("封禁用户旧版 token 应返回 403，得到 %d", w.Code)
		}
	})

	t.Run("指标级 token 设置 metric_id", func(t *testing.T) {
		metricToken := models.ApiToken{
			Token:    "ml-metric-token",
			Type:     models.ApiTokenTypeMetric,
			Name:     "指标",
			UserID:   user.ID,
			MetricID: &metricID,
			IsActive: true,
		}
		db.Create(&metricToken)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/protected", nil)
		c.Request.Header.Set("X-API-Token", "ml-metric-token")
		MultiLevelApiTokenMiddleware()(c)
		if w.Code != http.StatusOK {
			t.Errorf("有效指标 token 应放行，得到 %d", w.Code)
		}
		if v, _ := c.Get("metric_id"); v != metric.ID {
			t.Errorf("metric_id 应为 %d，得到 %v", metric.ID, v)
		}
	})
}

func uintPtr(v uint) *uint { return &v }

// setupMetricDBForScope 迁移指标表并写入一个 id=metricID、product_id=productID 的指标，
// 供 RequireMetricAccess 的「产品级 Token」归属校验使用。
func setupMetricDBForScope(t *testing.T, metricID, productID uint) {
	t.Helper()
	db := setupTestDB(t)
	metric := models.Metric{Name: "scope-metric"}
	metric.ID = metricID
	metric.ProductID = productID
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("创建测试指标失败: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Migrator().DropTable(&models.Metric{})
	})
}
