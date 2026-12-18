package handlers

import (
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ===== handlers-2 片 helper（统一 h2 前缀，避免与 h1/wsH 等命名冲突） =====

// h2MigrateModels 是 handlers-2 片使用的迁移模型集合；
// 用 models.GetAllModels 而不是手写子集，避免漏表。
func h2MigrateModels() []interface{} {
	return models.GetAllModels()
}

// setupTestDBForH2 建立临时文件 SQLite 测试库并设为全局 database.DB。
// 使用临时文件（非 :memory:）让 handler 内的多次查询共享数据。
func setupTestDBForH2(t *testing.T) *gorm.DB {
	t.Helper()

	dbPath := filepath.Join(t.TempDir(), "h2.db")
	db, err := gorm.Open(sqlite.Open(dbPath+"?_busy_timeout=5000"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("connect sqlite: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(4)

	if err := db.AutoMigrate(h2MigrateModels()...); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	prevDB := database.DB
	prevCfg := config.AppConfig
	database.DB = db
	config.AppConfig = &config.Config{
		JWTSecret:      "h2-test-secret",
		JWTExpireHours: 24,
		ServerPort:     58306,
		CorsOrigin:     "http://localhost:58307",
	}
	gin.SetMode(gin.TestMode)

	t.Cleanup(func() {
		_ = sqlDB.Close()
		// 不把 database.DB 还原为 nil：GitHubApiTokenService.CreateToken 会启动异步
		// goroutine 读 database.DB，nil 会导致 panic。保留已关闭的 db，异步调用只会
		// 得到 "database is closed" 错误。非 nil 时仍可还原到调用方（例如 h1 的 db）。
		if prevDB != nil {
			database.DB = prevDB
		}
		config.AppConfig = prevCfg
	})

	return db
}

// h2NewContext 构造 gin 测试上下文（无 body）。
func h2NewContext(method, target string) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, target, http.NoBody)
	return c, w
}

// h2NewJSONContext 构造带 JSON body 的 gin 测试上下文。
func h2NewJSONContext(method, target, jsonBody string) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, target, strings.NewReader(jsonBody))
	c.Request.Header.Set("Content-Type", "application/json")
	return c, w
}

// h2NewBodyContext 构造带任意 body 的上下文，用于非 JSON 请求。
func h2NewBodyContext(method, target string, body io.Reader) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	if body == nil {
		body = http.NoBody
	}
	c.Request = httptest.NewRequest(method, target, body)
	return c, w
}

// h2SetParams 设置路径参数。
func h2SetParams(c *gin.Context, kv ...string) {
	for i := 0; i+1 < len(kv); i += 2 {
		c.Params = append(c.Params, gin.Param{Key: kv[i], Value: kv[i+1]})
	}
}

// h2SetUser 写入 JWT 认证上下文（与 AuthMiddleware 行为一致）。
func h2SetUser(c *gin.Context, user models.User) {
	c.Set("user_id", user.ID)
	c.Set("user", user)
	c.Set("auth_type", "jwt")
}

// h2SetAPIToken 写入 API Token 认证上下文。
func h2SetAPIToken(c *gin.Context, userID uint, tokenType string, metricID, productID *uint) {
	c.Set("user_id", userID)
	c.Set("auth_type", "api_token")
	c.Set("token_type", tokenType)
	if metricID != nil {
		c.Set("metric_id", *metricID)
	}
	if productID != nil {
		c.Set("product_id", *productID)
	}
}

// h2Decode 解码 JSON 响应体。
func h2Decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
	return body
}

// h2ExpectStatus 断言响应状态码。
func h2ExpectStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d, body = %s", rec.Code, want, rec.Body.String())
	}
}

// h2DropTable 删除表模拟数据库错误。
func h2DropTable(t *testing.T, db *gorm.DB, table string) {
	t.Helper()
	if err := db.Exec("DROP TABLE " + table).Error; err != nil {
		t.Fatalf("drop table %s: %v", table, err)
	}
}

// h2AbortTrigger 在指定表的 INSERT/UPDATE/DELETE 上建一个 RAISE(ABORT) 触发器，
// 用于在“前置读取已成功、后续写操作才失败”的场景制造数据库错误。
func h2AbortTrigger(t *testing.T, db *gorm.DB, table, event string) {
	t.Helper()
	triggerName := table + "_h2_abort_" + event
	stmt := "CREATE TRIGGER " + triggerName + " BEFORE " + event + " ON " + table +
		" BEGIN SELECT RAISE(ABORT, 'h2 forced db error'); END;"
	if err := db.Exec(stmt).Error; err != nil {
		t.Fatalf("create abort trigger on %s/%s: %v", table, event, err)
	}
}

// h2CreateUser 创建测试用户。
func h2CreateUser(t *testing.T, db *gorm.DB, username, email string) models.User {
	t.Helper()
	user := models.User{
		Username: username,
		Email:    email,
		ApiToken: "h2-api-" + username,
		GithubID: "h2-gh-" + username,
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	return user
}

// h2CreateProduct 创建测试产品。
func h2CreateProduct(t *testing.T, db *gorm.DB, owner models.User, name string) models.Product {
	t.Helper()
	product := models.Product{
		Name:         name,
		OwnerID:      owner.ID,
		WebhookToken: "h2-wh-" + name,
	}
	if err := db.Create(&product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}
	return product
}

// h2AddMember 直接在数据库中加产品成员。
func h2AddMember(t *testing.T, db *gorm.DB, productID, userID uint) models.ProductMember {
	t.Helper()
	member := models.ProductMember{ProductID: productID, UserID: userID, Role: "member"}
	if err := db.Create(&member).Error; err != nil {
		t.Fatalf("add member: %v", err)
	}
	return member
}

// h2CreateMetric 创建测试指标。
func h2CreateMetric(t *testing.T, db *gorm.DB, productID uint, name, metricType, config string) models.Metric {
	t.Helper()
	metric := models.Metric{
		ProductID: productID,
		Name:      name,
		Type:      metricType,
		Config:    config,
		Enabled:   true,
	}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	return metric
}

// h2CreateAlert 创建测试提醒配置。
func h2CreateAlert(t *testing.T, db *gorm.DB, metricID uint, name, alertType string) models.MetricAlert {
	t.Helper()
	alert := models.MetricAlert{
		MetricID:         metricID,
		Name:             name,
		AlertType:        alertType,
		Enabled:          true,
		TriggerCondition: `{"type":"any"}`,
	}
	if alertType == "audio" {
		alert.AudioType = "builtin"
		alert.AudioFile = "/audios/bell.mp3"
	}
	if alertType == "speech" {
		alert.SpeechText = "${metric_name} 当前 ${current_value}"
	}
	if err := db.Create(&alert).Error; err != nil {
		t.Fatalf("create alert: %v", err)
	}
	return alert
}

// h2CreateNotification 创建测试通知配置。
func h2CreateNotification(t *testing.T, db *gorm.DB, productID uint, name string) models.ProductNotification {
	t.Helper()
	n := models.ProductNotification{
		ProductID: productID,
		Name:      name,
		Type:      models.NotificationTypeWorkWechat,
		Enabled:   true,
		Config:    `{"webhook_url":"http://example.invalid/webhook"}`,
	}
	if err := db.Create(&n).Error; err != nil {
		t.Fatalf("create notification: %v", err)
	}
	return n
}

// h2CreateNotificationRecord 创建测试通知发送记录。
func h2CreateNotificationRecord(t *testing.T, db *gorm.DB, configID, metricID uint, status string) models.NotificationRecord {
	t.Helper()
	rec := models.NotificationRecord{
		NotificationConfigID: configID,
		MetricID:             metricID,
		Status:               status,
	}
	if err := db.Create(&rec).Error; err != nil {
		t.Fatalf("create record: %v", err)
	}
	return rec
}

// h2CreateScreenEvent 创建测试大屏事件。
func h2CreateScreenEvent(t *testing.T, db *gorm.DB, productID, metricID uint, eventType string, isRead bool) models.ScreenEvent {
	t.Helper()
	event := models.ScreenEvent{
		ProductID: productID,
		MetricID:  metricID,
		EventType: eventType,
		Title:     "h2 event",
		Message:   "h2 event message",
		OldValue:  1,
		NewValue:  2,
		Change:    1,
		IsRead:    isRead,
	}
	if err := db.Create(&event).Error; err != nil {
		t.Fatalf("create screen event: %v", err)
	}
	return event
}

// h2CreateScheduledTask 创建测试定时任务。
func h2CreateScheduledTask(t *testing.T, db *gorm.DB, name string, taskType models.ScheduledTaskType, status models.ScheduledTaskStatus) models.ScheduledTask {
	t.Helper()
	task := models.ScheduledTask{
		Name:     name,
		Type:     taskType,
		CronExpr: "0 0 * * * *",
		Status:   status,
	}
	if err := db.Create(&task).Error; err != nil {
		t.Fatalf("create task: %v", err)
	}
	return task
}

// h2CreateTaskLog 创建测试任务日志。
func h2CreateTaskLog(t *testing.T, db *gorm.DB, taskID uint, status string) models.ScheduledTaskLog {
	t.Helper()
	now := time.Now()
	log := models.ScheduledTaskLog{
		TaskID:    taskID,
		Status:    status,
		StartTime: now,
		EndTime:   now,
	}
	if err := db.Create(&log).Error; err != nil {
		t.Fatalf("create task log: %v", err)
	}
	return log
}

// h2CreateGitHubRepo 创建测试 GitHub 仓库记录。
func h2CreateGitHubRepo(t *testing.T, db *gorm.DB, fullName string, stars, forks, watchers, issues, prs int) models.GitHubRepo {
	t.Helper()
	repo := models.GitHubRepo{
		Owner:    "owner",
		Name:     "repo",
		FullName: fullName,
		Stars:    stars,
		Forks:    forks,
		Watchers: watchers,
		Issues:   issues,
		PullReqs: prs,
	}
	if err := db.Create(&repo).Error; err != nil {
		t.Fatalf("create repo: %v", err)
	}
	return repo
}

// h2CreateHistory 创建测试 GitHub 仓库历史记录。
func h2CreateHistory(t *testing.T, db *gorm.DB, repoID uint, stars int) models.GitHubRepoHistory {
	t.Helper()
	h := models.GitHubRepoHistory{RepoID: repoID, Stars: stars}
	if err := db.Create(&h).Error; err != nil {
		t.Fatalf("create history: %v", err)
	}
	return h
}

// h2UintStr 把 uint 转成路径参数字符串。
func h2UintStr(v uint) string {
	return strconv.FormatUint(uint64(v), 10)
}

// h2MultipartFile 构造 multipart 请求 body 与 content-type，用于 FormFile 测试。
func h2MultipartFile(t *testing.T, fieldName, filename string, content []byte) (io.Reader, string) {
	t.Helper()
	var buf strings.Builder
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile(fieldName, filename)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("write part: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}
	return strings.NewReader(buf.String()), writer.FormDataContentType()
}

// h2ChdirTemp 切到临时目录，避免 handler 把 uploads 写进仓库。
func h2ChdirTemp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
	return dir
}

// h2BlockUploadsDir 在 cwd 下创建一个名为 uploads 的普通文件，
// 使 handler 里的 os.MkdirAll("uploads/audios") 失败（覆盖 500 分支）。
func h2BlockUploadsDir(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "uploads"), []byte("blocked"), 0o644); err != nil {
		t.Fatalf("create blocking uploads file: %v", err)
	}
}

// h2PNGBytes 返回一个最小的合法 PNG 文件字节，用于图片上传测试。
func h2PNGBytes() []byte {
	return []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
		0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4,
		0x89, 0x00, 0x00, 0x00, 0x0A, 0x49, 0x44, 0x41,
		0x54, 0x78, 0x9C, 0x63, 0x00, 0x01, 0x00, 0x00,
		0x05, 0x00, 0x01, 0x0D, 0x0A, 0x2D, 0xB4, 0x00,
		0x00, 0x00, 0x00, 0x49, 0x45, 0x4E, 0x44, 0xAE,
		0x42, 0x60, 0x82,
	}
}

// newReadCloser 把字符串包装成 io.ReadCloser，供 handler 读取请求体。
func newReadCloser(s string) io.ReadCloser {
	return io.NopCloser(strings.NewReader(s))
}

// errorReader 是一个读取即返回错误的 io.ReadCloser，用于覆盖 body 读取失败分支。
type errorReader struct{}

func (errorReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
func (errorReader) Close() error             { return nil }

// h2HTTPResponse 构造一个内存中的 HTTP 响应，供自定义 RoundTripper 使用。
func h2HTTPResponse(t *testing.T, status int, body string) *http.Response {
	t.Helper()
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"text/html"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

// h2RoundTripFunc 把函数适配为 http.RoundTripper。
type h2RoundTripFunc func(*http.Request) (*http.Response, error)

func (f h2RoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

// h2OverrideTransport 临时替换 http.DefaultTransport，拦截 GitHub API 等硬编码外呼。
// 由于 GitHubClient 的 http.Client 未显式设置 Transport，会走 http.DefaultTransport。
func h2OverrideTransport(t *testing.T, rt http.RoundTripper) {
	t.Helper()
	old := http.DefaultTransport
	http.DefaultTransport = rt
	t.Cleanup(func() { http.DefaultTransport = old })
}

// h2GitHubAPITransport 返回一个模拟 GitHub API 的 RoundTripper：
// /search/issues 返回 total_count，其余（仓库信息）返回仓库计数。
func h2GitHubAPITransport(stars, forks, watchers, issues, prs int) http.RoundTripper {
	return h2RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		body := ""
		if strings.Contains(req.URL.Path, "/search/issues") {
			count := issues
			if strings.Contains(req.URL.RawQuery, "type:pr") {
				count = prs
			}
			body = `{"total_count":` + strconv.Itoa(count) + `}`
		} else {
			body = `{"stargazers_count":` + strconv.Itoa(stars) +
				`,"forks_count":` + strconv.Itoa(forks) +
				`,"watchers_count":` + strconv.Itoa(watchers) +
				`,"size":1,"description":"d","language":"Go","default_branch":"main",` +
				`"private":false,"fork":false,"archived":false,` +
				`"created_at":"2020-01-01T00:00:00Z","updated_at":"2020-01-01T00:00:00Z"}`
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header: http.Header{
				"Content-Type":          []string{"application/json"},
				"X-RateLimit-Limit":     []string{"5000"},
				"X-RateLimit-Remaining": []string{"4999"},
				"X-RateLimit-Reset":     []string{"0"},
				"X-RateLimit-Used":      []string{"1"},
			},
			Body: io.NopCloser(strings.NewReader(body)),
		}, nil
	})
}
