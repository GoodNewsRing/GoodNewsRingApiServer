package handlers

import (
	"net/http"
	"os"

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
