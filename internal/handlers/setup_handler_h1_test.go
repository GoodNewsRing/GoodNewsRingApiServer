package handlers

import (
	"net"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// h1SetupTestDBPort 返回一个当前没有监听的本地端口，用于让 MySQL 连接失败。
func h1SetupTestDBPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return port
}

func h1LocalContext(method, target, remoteAddr string, jsonBody string) (*gin.Context, *httptest.ResponseRecorder) {
	c, w := h1NewJSONContext(method, target, jsonBody)
	c.Request.RemoteAddr = remoteAddr
	return c, w
}

func h1ValidSetupBody(port int) string {
	return `{"db_host":"127.0.0.1","db_port":` + h1Itoa(uint(port)) +
		`,"db_user":"root","db_password":"","db_name":"h1_setup_test","jwt_secret":"secret"}`
}

// ---------- GetSetupStatus ----------

func TestH1GetSetupStatus(t *testing.T) {
	setupTestDBForH1(t)

	handler := NewSetupHandler(true)
	c, w := h1NewContext("GET", "/api/setup/status", nil)
	handler.GetSetupStatus(c)
	h1ExpectStatus(t, w, 200)
	body := h1Decode(t, w)
	if body["setup_mode"] != true || body["initialized"] != false {
		t.Fatalf("unexpected: %v", body)
	}

	handler = NewSetupHandler(false)
	c, w = h1NewContext("GET", "/api/setup/status", nil)
	handler.GetSetupStatus(c)
	body = h1Decode(t, w)
	if body["setup_mode"] != false || body["initialized"] != true {
		t.Fatalf("unexpected: %v", body)
	}
}

// ---------- TestDatabase ----------

func TestH1TestDatabaseAlreadyInitialized(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewSetupHandler(false)
	c, w := h1LocalContext("POST", "/api/setup/test-db", "127.0.0.1:9999", `{}`)
	handler.TestDatabase(c)
	h1ExpectStatus(t, w, 400)
	if body := h1Decode(t, w); body["error"] != "Service already initialized" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1TestDatabaseRemoteForbidden(t *testing.T) {
	setupTestDBForH1(t)
	t.Setenv("ALLOW_REMOTE_SETUP", "")
	handler := NewSetupHandler(true)
	c, w := h1LocalContext("POST", "/api/setup/test-db", "10.0.0.8:5000", `{}`)
	handler.TestDatabase(c)
	h1ExpectStatus(t, w, 403)
}

func TestH1TestDatabaseRemoteAllowed(t *testing.T) {
	setupTestDBForH1(t)
	t.Setenv("ALLOW_REMOTE_SETUP", "true")
	handler := NewSetupHandler(true)
	port := h1SetupTestDBPort(t)
	c, w := h1LocalContext("POST", "/api/setup/test-db", "10.0.0.8:5000", h1ValidSetupBody(port))
	handler.TestDatabase(c)
	h1ExpectStatus(t, w, 400)
	body := h1Decode(t, w)
	if body["ok"] != false {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1TestDatabaseBadJSON(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewSetupHandler(true)
	c, w := h1LocalContext("POST", "/api/setup/test-db", "127.0.0.1:9999", `{`)
	handler.TestDatabase(c)
	h1ExpectStatus(t, w, 400)
}

func TestH1TestDatabaseInvalidPort(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewSetupHandler(true)
	// db_port 带 required 校验，0 会在 binding 阶段被拒绝；这里验证绑定失败返回 400。
	c, w := h1LocalContext("POST", "/api/setup/test-db", "127.0.0.1:9999",
		`{"db_host":"127.0.0.1","db_port":0,"db_user":"root","db_name":"x","jwt_secret":"s"}`)
	handler.TestDatabase(c)
	h1ExpectStatus(t, w, 400)
}

func TestH1TestDatabaseNonPositivePortBranch(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewSetupHandler(true)
	// 直接调用内部校验逻辑等价分支：JSON 里 db_port 为负数时，binding required 仍能满足，
	// 随后 req.DBPort <= 0 分支返回 "invalid db_port"。
	c, w := h1LocalContext("POST", "/api/setup/test-db", "127.0.0.1:9999",
		`{"db_host":"127.0.0.1","db_port":-1,"db_user":"root","db_name":"x","jwt_secret":"s"}`)
	handler.TestDatabase(c)
	h1ExpectStatus(t, w, 400)
	if body := h1Decode(t, w); body["error"] != "invalid db_port" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1TestDatabaseConnectFail(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewSetupHandler(true)
	port := h1SetupTestDBPort(t)
	c, w := h1LocalContext("POST", "/api/setup/test-db", "127.0.0.1:9999", h1ValidSetupBody(port))
	handler.TestDatabase(c)
	h1ExpectStatus(t, w, 400)
	body := h1Decode(t, w)
	if body["ok"] != false || !strings.Contains(body["error"].(string), "failed to connect mysql server") {
		t.Fatalf("unexpected: %v", body)
	}
}

// TestH1TestDatabaseSuccess 需要真实的 MySQL（临时实例监听在 127.0.0.1:33069）。
func TestH1TestDatabaseSuccess(t *testing.T) {
	port := h1MysqlPort()
	if _, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port)); err != nil {
		t.Skip("no local MySQL on", port)
	}
	setupTestDBForH1(t)
	handler := NewSetupHandler(true)
	c, w := h1LocalContext("POST", "/api/setup/test-db", "127.0.0.1:9999",
		`{"db_host":"127.0.0.1","db_port":`+strconv.Itoa(port)+`,"db_user":"root","db_password":"","db_name":"h1_setup_probe","jwt_secret":"s"}`)
	handler.TestDatabase(c)
	h1ExpectStatus(t, w, 200)
	if body := h1Decode(t, w); body["ok"] != true {
		t.Fatalf("unexpected: %v", body)
	}
}

// ---------- Initialize ----------

func TestH1InitializeAlreadyInitialized(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewSetupHandler(false)
	c, w := h1LocalContext("POST", "/api/setup/initialize", "127.0.0.1:9999", `{}`)
	handler.Initialize(c)
	h1ExpectStatus(t, w, 400)
}

func TestH1InitializeRemoteForbidden(t *testing.T) {
	setupTestDBForH1(t)
	t.Setenv("ALLOW_REMOTE_SETUP", "")
	handler := NewSetupHandler(true)
	c, w := h1LocalContext("POST", "/api/setup/initialize", "10.0.0.8:5000", `{}`)
	handler.Initialize(c)
	h1ExpectStatus(t, w, 403)
}

func TestH1InitializeBadJSON(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewSetupHandler(true)
	c, w := h1LocalContext("POST", "/api/setup/initialize", "127.0.0.1:9999", `{`)
	handler.Initialize(c)
	h1ExpectStatus(t, w, 400)
}

func TestH1InitializeInvalidPort(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewSetupHandler(true)
	c, w := h1LocalContext("POST", "/api/setup/initialize", "127.0.0.1:9999",
		`{"db_host":"127.0.0.1","db_port":-1,"db_user":"root","db_name":"x","jwt_secret":"s"}`)
	handler.Initialize(c)
	h1ExpectStatus(t, w, 400)
}

func TestH1InitializeConnectFail(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewSetupHandler(true)
	port := h1SetupTestDBPort(t)
	c, w := h1LocalContext("POST", "/api/setup/initialize", "127.0.0.1:9999", h1ValidSetupBody(port))
	handler.Initialize(c)
	h1ExpectStatus(t, w, 400)
}

// TestH1InitializeWriteEnvError 验证写 .env 失败时的 500 分支。
func TestH1InitializeWriteEnvError(t *testing.T) {
	if _, err := net.Dial("tcp", "127.0.0.1:33069"); err != nil {
		t.Skip("no local MySQL on 33069")
	}
	setupTestDBForH1(t)

	// 把"."替换成只读目录，使 os.WriteFile(".env") 失败。
	readOnlyDir := t.TempDir()
	if err := os.Chmod(readOnlyDir, 0o555); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(readOnlyDir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(readOnlyDir, 0o755)
		_ = os.Chdir(wd)
	})

	handler := NewSetupHandler(true)
	c, w := h1LocalContext("POST", "/api/setup/initialize", "127.0.0.1:9999",
		`{"db_host":"127.0.0.1","db_port":33069,"db_user":"root","db_password":"","db_name":"h1_setup_write","jwt_secret":"s"}`)
	handler.Initialize(c)
	if w.Code != 500 {
		t.Fatalf("status = %d, want 500, body=%s", w.Code, w.Body.String())
	}
	if body := h1Decode(t, w); !strings.Contains(body["error"].(string), "failed to write .env") {
		t.Fatalf("unexpected: %v", body)
	}
}

// TestH1InitializeSuccess 验证完整初始化（写 .env + 自动重启响应）。
// Initialize 在返回响应后会启动一个 1.2s 后 os.Exit(0) 的 goroutine；go test 默认带
// test.paniconexit0，把它转成 panic 并结束测试二进制，因此在 H1_INIT_CHILD=1 的子进程里执行，
// 并接受「子进程以 os.Exit(0) 结束」这一预期结果（见 h1_testmain_test.go 的 TestMain）。
func TestH1InitializeSuccess(t *testing.T) {
	if os.Getenv("H1_INIT_CHILD") != "1" {
		t.Skip("runs in child process only")
	}

	c, w := h1LocalContext("POST", "/api/setup/initialize", "127.0.0.1:9999",
		`{"db_host":"127.0.0.1","db_port":33069,"db_user":"root","db_password":"","db_name":"h1_setup_success","jwt_secret":"s","cors_origin":""}`)
	handler := NewSetupHandler(true)
	handler.Initialize(c)
	if w.Code != 200 {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}
	body := h1Decode(t, w)
	if body["ok"] != true || body["auto_restart"] != true {
		t.Fatalf("unexpected: %v", body)
	}

	data, err := os.ReadFile(".env")
	if err != nil {
		t.Fatalf("read .env: %v", err)
	}
	if !strings.Contains(string(data), "SETUP_COMPLETED=true") || !strings.Contains(string(data), "DB_PORT=33069") {
		t.Fatalf("unexpected env: %s", data)
	}

	// 等待 handler 内部的 os.Exit(0) 触发（约 1.2s）；进程退出即通过。
	time.Sleep(3 * time.Second)
	t.Fatalf("expected process exit via os.Exit(0)")
}

// ---------- 纯函数 ----------

func TestH1BuildEnvContent(t *testing.T) {
	req := SetupRequest{
		DBHost:             "db.local",
		DBPort:             3306,
		DBUser:             "u",
		DBPassword:         "p",
		DBName:             "n",
		JWTSecret:          "j",
		GithubClientID:     "cid",
		GithubClientSecret: "csec",
		CorsOrigin:         "http://c",
		GuestModeEnabled:   true,
	}
	content := buildEnvContent(req)
	for _, want := range []string{"DB_HOST=db.local", "DB_PORT=3306", "GUEST_MODE_ENABLED=true", "SETUP_COMPLETED=true"} {
		if !strings.Contains(content, want) {
			t.Fatalf("missing %q in %s", want, content)
		}
	}
	if !strings.HasSuffix(content, "\n") {
		t.Fatalf("expected trailing newline")
	}
}

func TestH1SanitizeEnvValue(t *testing.T) {
	if got := sanitizeEnvValue("  a\nb\r "); got != "ab" {
		t.Fatalf("unexpected: %q", got)
	}
}

func TestH1IsLocalRequest(t *testing.T) {
	cases := []struct {
		addr string
		want bool
	}{
		{"127.0.0.1:1234", true},
		{"[::1]:1234", true},
		{"localhost:1234", true},
		{"10.0.0.1:1234", false},
		{"garbage", false},
	}
	for _, tc := range cases {
		c, _ := h1NewContext("GET", "/", nil)
		c.Request.RemoteAddr = tc.addr
		if got := isLocalRequest(c); got != tc.want {
			t.Fatalf("isLocalRequest(%q) = %v, want %v", tc.addr, got, tc.want)
		}
	}
}

func TestH1CanAccessSetup(t *testing.T) {
	t.Setenv("ALLOW_REMOTE_SETUP", "true")
	c, _ := h1NewContext("GET", "/", nil)
	c.Request.RemoteAddr = "10.0.0.1:1234"
	if !canAccessSetup(c) {
		t.Fatalf("expected remote allowed")
	}

	t.Setenv("ALLOW_REMOTE_SETUP", "")
	c2, _ := h1NewContext("GET", "/", nil)
	c2.Request.RemoteAddr = "10.0.0.1:1234"
	if canAccessSetup(c2) {
		t.Fatalf("expected remote denied")
	}

	c3, _ := h1NewContext("GET", "/", nil)
	c3.Request.RemoteAddr = "127.0.0.1:1234"
	if !canAccessSetup(c3) {
		t.Fatalf("expected local allowed")
	}
}

func TestH1VerifyDatabaseOpenFail(t *testing.T) {
	// 非法端口 -> DSN 里的 tcp 地址解析失败，Ping 返回错误。
	req := SetupRequest{DBHost: "127.0.0.1", DBPort: -1, DBUser: "u", DBName: "n"}
	err := verifyDatabase(req)
	if err == nil {
		t.Fatalf("expected error")
	}
}

func TestH1VerifyDatabaseConnRefused(t *testing.T) {
	port := h1SetupTestDBPort(t)
	req := SetupRequest{DBHost: "127.0.0.1", DBPort: port, DBUser: "u", DBName: "n"}
	err := verifyDatabase(req)
	if err == nil || !strings.Contains(err.Error(), "failed to connect mysql server") {
		t.Fatalf("unexpected: %v", err)
	}
}

// TestH1VerifyDatabaseWithDBOpenFail 通过含 "/" 的数据库名使第二个 DSN 解析失败。
func TestH1VerifyDatabaseWithDBOpenFail(t *testing.T) {
	port := h1MysqlPort()
	if _, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port)); err != nil {
		t.Skip("no local MySQL on", port)
	}
	req := SetupRequest{DBHost: "127.0.0.1", DBPort: port, DBUser: "root", DBName: "bad/name"}
	err := verifyDatabase(req)
	if err == nil || !strings.Contains(err.Error(), "failed to open mysql database connection") {
		t.Fatalf("unexpected: %v", err)
	}
}

// h1MysqlPort 返回可用的本地 MySQL 端口：优先 GNR_TEST_MYSQL_PORT，否则 33069。
func h1MysqlPort() int {
	if p := os.Getenv("GNR_TEST_MYSQL_PORT"); p != "" {
		if n, err := strconv.Atoi(p); err == nil {
			return n
		}
	}
	return 33069
}

// TestH1VerifyDatabaseSuccess 覆盖 verifyDatabase 的完整成功路径（连服务器、建库、
// 连目标库）。需要可达 MySQL。
func TestH1VerifyDatabaseSuccess(t *testing.T) {
	port := h1MysqlPort()
	if _, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port)); err != nil {
		t.Skip("no local MySQL on ", port)
	}
	req := SetupRequest{DBHost: "127.0.0.1", DBPort: port, DBUser: "root", DBName: "h1_verify_ok"}
	if err := verifyDatabase(req); err != nil {
		t.Fatalf("verifyDatabase success path failed: %v", err)
	}
}
