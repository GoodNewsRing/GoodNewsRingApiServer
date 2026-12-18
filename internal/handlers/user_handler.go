package handlers

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/sso"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/auth"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/github"
	"github.com/gin-gonic/gin"
)

type UserHandler struct {
	userService *services.UserService
}

func NewUserHandler() *UserHandler {
	return &UserHandler{
		userService: services.NewUserService(),
	}
}

// GitHub登录回调。前端点击登录时先请求 /api/auth/github/login 拿 state 并写进
// HttpOnly cookie，回调时逐值比对，避免「把攻击者授权码塞给受害者」的登录 CSRF。
func (h *UserHandler) GitHubCallback(c *gin.Context) {
	code := c.Query("code")
	if code == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Authorization code is required"})
		return
	}
	if !h.validateGitHubState(c) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid or missing OAuth state"})
		return
	}

	// 获取GitHub用户信息
	githubUser, err := github.GetGitHubUserInfo(code)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get GitHub user info"})
		return
	}

	// 创建或更新用户
	user, err := h.userService.CreateUserFromGitHub(githubUser)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create user"})
		return
	}

	// 检查用户是否被封禁
	if user.IsBanned {
		redirectLoginError(c, "user_banned")
		return
	}

	// 生成JWT token
	token, err := auth.GenerateToken(user.ID, user.Username)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to generate token"})
		return
	}

	// 重定向到前端并携带token（前端地址解析与 SSO 共用同一套逻辑）
	redirectURL := sso.FrontendURL(requestIsHTTPS(c), c.Request.Host) + "/login?token=" + url.QueryEscape(token)
	c.Redirect(http.StatusFound, redirectURL)
}

// 获取当前用户信息
func (h *UserHandler) GetCurrentUser(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	user, err := h.userService.GetUserByID(userID.(uint))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"user": user})
}

// 重新生成API Token
func (h *UserHandler) RenewApiToken(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	newToken, err := h.userService.RenewApiToken(userID.(uint))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to regenerate API token"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"api_token": newToken})
}

// 刷新JWT Token
func (h *UserHandler) RefreshJWTToken(c *gin.Context) {
	authHeader := c.GetHeader("Authorization")
	if authHeader == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authorization header required"})
		return
	}

	tokenString := strings.TrimPrefix(authHeader, "Bearer ")
	if tokenString == authHeader {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Bearer token required"})
		return
	}

	// 使用专门的刷新解析函数，允许过期的token
	claims, err := auth.ParseTokenForRefresh(tokenString)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid or expired token"})
		return
	}

	// 验证用户是否仍然存在
	user, err := h.userService.GetUserByID(claims.UserID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not found"})
		return
	}

	// 检查用户是否被封禁
	if user.IsBanned {
		c.JSON(http.StatusForbidden, gin.H{"error": "User has been banned"})
		return
	}

	// 生成新的JWT token
	newToken, err := auth.GenerateToken(user.ID, user.Username)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to generate new token"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"token": newToken,
		"user":  user,
	})
}

// 游客模式登录
func (h *UserHandler) GuestLogin(c *gin.Context) {
	// 检查是否启用了游客模式。以 config.AppConfig 为准，保证与建库时是否创建
	// Guest 用户、以及 GET /config/guest-mode 的判断完全一致；直接读原始环境变量
	// 会与默认值（未设置时为 true）分叉，出现「库里有 Guest 但登录仍被禁」。
	guestModeEnabled := config.AppConfig != nil && config.AppConfig.GuestModeEnabled
	if !guestModeEnabled {
		c.JSON(http.StatusForbidden, gin.H{"error": "Guest mode is not enabled"})
		return
	}

	// 获取Guest用户
	user, err := h.userService.GetUserByUsername("Guest")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Guest user not found, please restart the server"})
		return
	}

	// 检查Guest用户是否被封禁
	if user.IsBanned {
		c.JSON(http.StatusForbidden, gin.H{"error": "Guest user has been banned"})
		return
	}

	// 生成JWT token
	token, err := auth.GenerateToken(user.ID, user.Username)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to generate token"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"token": token,
		"user":  user,
	})
}
