package handlers

import (
	"database/sql"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	_ "github.com/go-sql-driver/mysql"
)

type SetupHandler struct {
	setupMode bool
}

type SetupRequest struct {
	DBHost             string `json:"db_host" binding:"required"`
	DBPort             int    `json:"db_port" binding:"required"`
	DBUser             string `json:"db_user" binding:"required"`
	DBPassword         string `json:"db_password"`
	DBName             string `json:"db_name" binding:"required"`
	JWTSecret          string `json:"jwt_secret" binding:"required"`
	GithubClientID     string `json:"github_client_id"`
	GithubClientSecret string `json:"github_client_secret"`
	CorsOrigin         string `json:"cors_origin"`
	GuestModeEnabled   bool   `json:"guest_mode_enabled"`
}

func NewSetupHandler(setupMode bool) *SetupHandler {
	return &SetupHandler{
		setupMode: setupMode,
	}
}

func (h *SetupHandler) GetSetupStatus(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"initialized": !h.setupMode,
		"setup_mode":  h.setupMode,
	})
}

func (h *SetupHandler) TestDatabase(c *gin.Context) {
	if !h.setupMode {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Service already initialized"})
		return
	}
	if !canAccessSetup(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Setup can only be accessed from localhost unless ALLOW_REMOTE_SETUP=true"})
		return
	}

	var req SetupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.DBPort <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid db_port"})
		return
	}

	if err := verifyDatabase(req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"ok": false, "error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"ok": true, "message": "Database connection successful"})
}

func (h *SetupHandler) Initialize(c *gin.Context) {
	if !h.setupMode {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Service already initialized"})
		return
	}
	if !canAccessSetup(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Setup can only be accessed from localhost unless ALLOW_REMOTE_SETUP=true"})
		return
	}

	var req SetupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.DBPort <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid db_port"})
		return
	}
	if strings.TrimSpace(req.CorsOrigin) == "" {
		req.CorsOrigin = "http://localhost:58307"
	}

	if err := verifyDatabase(req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	envContent := buildEnvContent(req)
	if err := os.WriteFile(".env", []byte(envContent), 0o600); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("failed to write .env: %v", err)})
		return
	}

	// 返回响应后触发进程退出，配合 PM2 自动拉起即可完成无感重启
	go func() {
		time.Sleep(1200 * time.Millisecond)
		os.Exit(0)
	}()

	c.JSON(http.StatusOK, gin.H{
		"ok":               true,
		"message":          "Setup completed. Backend is restarting automatically.",
		"restart_required": true,
		"auto_restart":     true,
	})
}

func verifyDatabase(req SetupRequest) error {
	dsnNoDB := fmt.Sprintf("%s:%s@tcp(%s:%d)/?charset=utf8mb4&parseTime=True&loc=Local",
		req.DBUser, req.DBPassword, req.DBHost, req.DBPort)
	dbNoDB, err := sql.Open("mysql", dsnNoDB)
	if err != nil {
		return fmt.Errorf("failed to open mysql connection: %v", err)
	}
	defer dbNoDB.Close()
	if err := dbNoDB.Ping(); err != nil {
		return fmt.Errorf("failed to connect mysql server: %v", err)
	}

	createDBSQL := fmt.Sprintf("CREATE DATABASE IF NOT EXISTS `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci", req.DBName)
	if _, err := dbNoDB.Exec(createDBSQL); err != nil {
		return fmt.Errorf("failed to ensure database exists: %v", err)
	}

	dsnWithDB := fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=utf8mb4&parseTime=True&loc=Local",
		req.DBUser, req.DBPassword, req.DBHost, req.DBPort, req.DBName)
	dbWithDB, err := sql.Open("mysql", dsnWithDB)
	if err != nil {
		return fmt.Errorf("failed to open mysql database connection: %v", err)
	}
	defer dbWithDB.Close()
	if err := dbWithDB.Ping(); err != nil {
		return fmt.Errorf("failed to connect target database: %v", err)
	}

	return nil
}

func buildEnvContent(req SetupRequest) string {
	lines := []string{
		"DB_HOST=" + sanitizeEnvValue(req.DBHost),
		"DB_PORT=" + strconv.Itoa(req.DBPort),
		"DB_USER=" + sanitizeEnvValue(req.DBUser),
		"DB_PASSWORD=" + sanitizeEnvValue(req.DBPassword),
		"DB_NAME=" + sanitizeEnvValue(req.DBName),
		"JWT_SECRET=" + sanitizeEnvValue(req.JWTSecret),
		"GITHUB_CLIENT_ID=" + sanitizeEnvValue(req.GithubClientID),
		"GITHUB_CLIENT_SECRET=" + sanitizeEnvValue(req.GithubClientSecret),
		"SERVER_PORT=58306",
		"CORS_ORIGIN=" + sanitizeEnvValue(req.CorsOrigin),
		"GUEST_MODE_ENABLED=" + strconv.FormatBool(req.GuestModeEnabled),
		"SETUP_COMPLETED=true",
	}

	return strings.Join(lines, "\n") + "\n"
}

func sanitizeEnvValue(v string) string {
	replacer := strings.NewReplacer("\n", "", "\r", "")
	return replacer.Replace(strings.TrimSpace(v))
}

func isLocalRequest(c *gin.Context) bool {
	host, _, err := net.SplitHostPort(c.Request.RemoteAddr)
	if err != nil {
		host = c.Request.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return strings.EqualFold(host, "localhost")
	}
	return ip.IsLoopback()
}

func canAccessSetup(c *gin.Context) bool {
	if isLocalRequest(c) {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(os.Getenv("ALLOW_REMOTE_SETUP")), "true")
}
