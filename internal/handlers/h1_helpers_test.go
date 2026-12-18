package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/sso"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// setupTestDBForH1 为 handlers-1 片建立的独立测试数据库。
// 使用临时文件 sqlite，保证事务内、事务外的查询共享同一份数据且可并发使用连接。
func setupTestDBForH1(t *testing.T) *gorm.DB {
	t.Helper()

	dbPath := filepath.Join(t.TempDir(), "h1.db")
	db, err := gorm.Open(sqlite.Open(dbPath+"?_busy_timeout=5000"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("failed to connect database: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("failed to get sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	if err := db.AutoMigrate(
		&models.User{},
		&models.Product{},
		&models.ProductMember{},
		&models.Metric{},
		&models.MetricReport{},
		&models.MetricAlert{}, // 删除产品/指标会连带软删除提醒
		&models.Message{},
		&models.ProductInvitation{},
		&models.PinnedProduct{},
		&models.ApiToken{},
		&models.GitHubRepo{},
	); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	database.DB = db
	config.AppConfig = &config.Config{
		JWTSecret:      "h1-test-secret",
		JWTExpireHours: 24,
	}
	gin.SetMode(gin.TestMode)

	t.Cleanup(func() {
		_ = sqlDB.Close()
	})

	return db
}

// h1NewContext 构造 gin 测试上下文，不注册路由。
func h1NewContext(method, target string, body io.Reader) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	if body == nil {
		body = http.NoBody
	}
	c.Request = httptest.NewRequest(method, target, body)
	return c, w
}

// h1NewJSONContext 构造带 JSON body 的 gin 测试上下文。
func h1NewJSONContext(method, target, jsonBody string) (*gin.Context, *httptest.ResponseRecorder) {
	c, w := h1NewContext(method, target, strings.NewReader(jsonBody))
	c.Request.Header.Set("Content-Type", "application/json")
	return c, w
}

// h1SetParams 设置路径参数。
func h1SetParams(c *gin.Context, kv ...string) {
	for i := 0; i+1 < len(kv); i += 2 {
		c.Params = append(c.Params, gin.Param{Key: kv[i], Value: kv[i+1]})
	}
}

// h1SetUser 按 AuthMiddleware 行为写入认证上下文。
func h1SetUser(c *gin.Context, user models.User) {
	c.Set("user_id", user.ID)
	c.Set("user", user)
	c.Set("auth_type", "jwt")
}

func h1CreateUser(t *testing.T, db *gorm.DB, username, email string) models.User {
	t.Helper()
	user := models.User{
		Username: username,
		Email:    email,
		ApiToken: "tok-" + username,
		GithubID: "gh-" + username,
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user %s: %v", username, err)
	}
	return user
}

func h1CreateProduct(t *testing.T, db *gorm.DB, owner models.User, name string) models.Product {
	t.Helper()
	product := models.Product{Name: name, OwnerID: owner.ID, WebhookToken: "wh-" + name}
	if err := db.Create(&product).Error; err != nil {
		t.Fatalf("create product %s: %v", name, err)
	}
	return product
}

// h1AddMember 直接把成员记录写入数据库（绕过 service）。
func h1AddMember(t *testing.T, db *gorm.DB, productID, userID uint) models.ProductMember {
	t.Helper()
	member := models.ProductMember{ProductID: productID, UserID: userID, Role: "member"}
	if err := db.Create(&member).Error; err != nil {
		t.Fatalf("add member: %v", err)
	}
	return member
}

func h1Decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
	return body
}

func h1ExpectStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d, body = %s", rec.Code, want, rec.Body.String())
	}
}

// h1Itoa 把 uint 转成十进制字符串，供路径参数使用。
func h1Itoa(v uint) string {
	return strconv.FormatUint(uint64(v), 10)
}

// h1DropTable 模拟数据库错误：删除表让后续查询失败。
func h1DropTable(t *testing.T, db *gorm.DB, table string) {
	t.Helper()
	if err := db.Exec("DROP TABLE " + table).Error; err != nil {
		t.Fatalf("drop table %s: %v", table, err)
	}
}

// h1RoundTripFunc 把函数适配为 http.RoundTripper。
type h1RoundTripFunc func(*http.Request) (*http.Response, error)

func (f h1RoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

// h1OverrideTransport 临时替换 http.DefaultTransport，用于拦截硬编码外呼（如 GitHub OAuth）。
func h1OverrideTransport(t *testing.T, rt http.RoundTripper) {
	t.Helper()
	old := http.DefaultTransport
	http.DefaultTransport = rt
	t.Cleanup(func() { http.DefaultTransport = old })
}

// h1HTTPResponse 构造一个内存中的 HTTP 响应。
func h1HTTPResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

// h1WithGitHubState 给回调请求附上匹配的（已签名、未过期）state cookie 与查询参数，
// 用于覆盖 GitHubCallback 的 state 校验分支。
func h1WithGitHubState(c *gin.Context, state string) {
	payload := state + "|" + strconv.FormatInt(time.Now().Add(time.Minute).Unix(), 10)
	sealed, err := sso.SealState([]byte(payload))
	if err != nil {
		panic(err)
	}
	c.Request.AddCookie(&http.Cookie{Name: githubStateCookie, Value: sealed})
	q := c.Request.URL.Query()
	q.Set("state", state)
	c.Request.URL.RawQuery = q.Encode()
}
