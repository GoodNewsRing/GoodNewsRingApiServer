package middleware

import (
	"net/http"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/auth"
	"github.com/gin-gonic/gin"
)

func AuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		authHeader := c.GetHeader("Authorization")

		// 优先尝试 JWT 认证
		if strings.HasPrefix(authHeader, "Bearer ") {
			tokenString := strings.TrimPrefix(authHeader, "Bearer ")
			claims, err := auth.ParseToken(tokenString)
			if err == nil {
				var user models.User
				if err := database.DB.First(&user, claims.UserID).Error; err != nil {
					c.JSON(http.StatusUnauthorized, gin.H{"error": "User not found"})
					c.Abort()
					return
				}
				if user.IsBanned {
					c.JSON(http.StatusForbidden, gin.H{"error": "User has been banned"})
					c.Abort()
					return
				}
				c.Set("user", user)
				c.Set("user_id", user.ID)
				c.Set("auth_type", "jwt")
				// 保留本次请求的原始 Bearer 凭证。AI 助手用它「以用户身份」回调
				// /api/* 做真正的读写，见 internal/services/ai_gateway.go。
				c.Set("raw_token", tokenString)
				c.Next()
				return
			}
		}

		// JWT 失败，尝试 API Token 认证
		apiToken := c.GetHeader("X-API-Token")
		if apiToken == "" && authHeader != "" {
			apiToken = strings.TrimPrefix(authHeader, "Bearer ")
		}
		if apiToken == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Authorization required"})
			c.Abort()
			return
		}

		// 查找多级 API Token
		var token models.ApiToken
		if err := database.DB.Where("token = ? AND is_active = ?", apiToken, true).
			Preload("User").Preload("Product").Preload("Metric").First(&token).Error; err == nil {

			if token.IsExpired() {
				c.JSON(http.StatusUnauthorized, gin.H{"error": "API token expired"})
				c.Abort()
				return
			}
			if token.User.IsBanned {
				c.JSON(http.StatusForbidden, gin.H{"error": "User has been banned"})
				c.Abort()
				return
			}

			database.DB.Model(&token).Update("last_used_at", time.Now())

			c.Set("api_token", token)
			c.Set("user", token.User)
			c.Set("user_id", token.User.ID)
			c.Set("token_type", string(token.Type))
			c.Set("auth_type", "api_token")
			if token.ProductID != nil {
				c.Set("product_id", *token.ProductID)
			}
			if token.MetricID != nil {
				c.Set("metric_id", *token.MetricID)
			}
			c.Next()
			return
		}

		// 回退到旧版 user.api_token
		var user models.User
		if err := database.DB.Where("api_token = ?", apiToken).First(&user).Error; err == nil {
			if user.IsBanned {
				c.JSON(http.StatusForbidden, gin.H{"error": "User has been banned"})
				c.Abort()
				return
			}
			c.Set("user", user)
			c.Set("user_id", user.ID)
			c.Set("token_type", "user")
			c.Set("auth_type", "api_token")
			c.Next()
			return
		}

		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid credentials"})
		c.Abort()
	}
}

// Deprecated: Use AuthMiddleware instead, which now supports both JWT and API Token auth.
func ApiTokenMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		apiToken := c.GetHeader("X-API-Token")
		if apiToken == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "API token required"})
			c.Abort()
			return
		}

		var user models.User
		if err := database.DB.Where("api_token = ?", apiToken).First(&user).Error; err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid API token"})
			c.Abort()
			return
		}

		// 检查用户是否被封禁
		if user.IsBanned {
			c.JSON(http.StatusForbidden, gin.H{"error": "User has been banned"})
			c.Abort()
			return
		}

		c.Set("user", user)
		c.Set("user_id", user.ID)
		c.Next()
	}
}

// Deprecated: Use AuthMiddleware instead, which now supports both JWT and API Token auth.
// MultiLevelApiTokenMiddleware is kept for backward compatibility but should not be used in new routes.
// MultiLevelApiTokenMiddleware 多级别API Token鉴权中间件
func MultiLevelApiTokenMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		// 支持两种格式：X-API-Token 头和 Authorization Bearer 头
		apiToken := c.GetHeader("X-API-Token")
		if apiToken == "" {
			authHeader := c.GetHeader("Authorization")
			if strings.HasPrefix(authHeader, "Bearer ") {
				apiToken = strings.TrimPrefix(authHeader, "Bearer ")
			}
		}

		if apiToken == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "API token required"})
			c.Abort()
			return
		}

		// 首先尝试新的多级别Token系统
		var token models.ApiToken
		if err := database.DB.Where("token = ? AND is_active = ?", apiToken, true).
			Preload("User").
			Preload("Product").
			Preload("Metric").
			First(&token).Error; err == nil {

			// 检查Token是否过期
			if token.IsExpired() {
				c.JSON(http.StatusUnauthorized, gin.H{"error": "API token expired"})
				c.Abort()
				return
			}

			// 检查用户是否被封禁
			if token.User.IsBanned {
				c.JSON(http.StatusForbidden, gin.H{"error": "User has been banned"})
				c.Abort()
				return
			}

			// 更新最后使用时间
			now := time.Now()
			database.DB.Model(&token).Update("last_used_at", now)

			// 设置上下文信息
			c.Set("api_token", token)
			c.Set("user", token.User)
			c.Set("user_id", token.User.ID)
			c.Set("token_type", string(token.Type))

			if token.ProductID != nil {
				c.Set("product_id", *token.ProductID)
			}
			if token.MetricID != nil {
				c.Set("metric_id", *token.MetricID)
			}

			c.Next()
			return
		}

		// 如果新系统找不到，回退到旧的用户级别Token系统
		var user models.User
		if err := database.DB.Where("api_token = ?", apiToken).First(&user).Error; err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid API token"})
			c.Abort()
			return
		}

		// 检查用户是否被封禁
		if user.IsBanned {
			c.JSON(http.StatusForbidden, gin.H{"error": "User has been banned"})
			c.Abort()
			return
		}

		c.Set("user", user)
		c.Set("user_id", user.ID)
		c.Set("token_type", "user")
		c.Next()
	}
}
