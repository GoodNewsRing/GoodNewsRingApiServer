package handlers

import (
	"net/http"
	"os"
	"strings"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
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

// GitHub登录回调
func (h *UserHandler) GitHubCallback(c *gin.Context) {
	code := c.Query("code")
	if code == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Authorization code is required"})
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
		// 重定向到前端并携带错误信息
		frontendURL := os.Getenv("FRONTEND_URL")
		if frontendURL == "" {
			if c.Request.Host == "api.goodnewsring.online" || c.Request.Host == "goodnewsring.online" {
				frontendURL = "https://goodnewsring.online"
			} else {
				frontendURL = "http://localhost:58307"
			}
		}
		redirectURL := frontendURL + "/login?error=user_banned"
		c.Redirect(http.StatusFound, redirectURL)
		return
	}

	// 生成JWT token
	token, err := auth.GenerateToken(user.ID, user.Username)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to generate token"})
		return
	}

	// 重定向到前端并携带token
	frontendURL := os.Getenv("FRONTEND_URL")
	if frontendURL == "" {
		// 根据请求的Host动态确定前端URL
		if c.Request.Host == "api.goodnewsring.online" || c.Request.Host == "goodnewsring.online" {
			frontendURL = "https://goodnewsring.online"
		} else {
			frontendURL = "http://localhost:58307" // 开发环境默认值
		}
	}
	redirectURL := frontendURL + "/login?token=" + token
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
	// 检查是否启用了游客模式
	guestModeEnabled := os.Getenv("GUEST_MODE_ENABLED")
	if guestModeEnabled != "true" && guestModeEnabled != "1" {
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
