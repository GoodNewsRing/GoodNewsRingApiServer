package middleware

import (
	"net/http"
	"strconv"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/gin-gonic/gin"
)

// RequireUserToken 确保认证为 user 级别（JWT 或 user-level API Token）
func RequireUserToken() gin.HandlerFunc {
	return func(c *gin.Context) {
		authType, _ := c.Get("auth_type")
		if authType == "jwt" {
			c.Next()
			return
		}
		tokenType, _ := c.Get("token_type")
		if tokenType == "user" {
			c.Next()
			return
		}
		c.JSON(http.StatusForbidden, gin.H{"error": "This operation requires a user-level API token"})
		c.Abort()
	}
}

// RequireProductAccess 确保有权限访问 URL 中的 :product_id 或 :id 参数指定的产品
func RequireProductAccess() gin.HandlerFunc {
	return func(c *gin.Context) {
		authType, _ := c.Get("auth_type")
		if authType == "jwt" {
			c.Next()
			return
		}

		tokenType, _ := c.Get("token_type")
		switch tokenType {
		case "user":
			c.Next()
			return
		case "product":
			productIDStr := c.Param("product_id")
			if productIDStr == "" {
				productIDStr = c.Param("id")
			}
			tokenProductID, exists := c.Get("product_id")
			if exists && productIDStr != "" {
				paramID, err := strconv.ParseUint(productIDStr, 10, 32)
				if err == nil && uint(paramID) == tokenProductID.(uint) {
					c.Next()
					return
				}
			}
			c.JSON(http.StatusForbidden, gin.H{"error": "API token does not have access to this product"})
			c.Abort()
			return
		default:
			c.JSON(http.StatusForbidden, gin.H{"error": "API token scope insufficient for product access"})
			c.Abort()
			return
		}
	}
}

// RequireMetricAccess 确保有权限访问 URL 中的 :metric_id 参数指定的指标
func RequireMetricAccess() gin.HandlerFunc {
	return func(c *gin.Context) {
		authType, _ := c.Get("auth_type")
		if authType == "jwt" {
			c.Next()
			return
		}

		tokenType, _ := c.Get("token_type")
		switch tokenType {
		case "user":
			c.Next()
			return
		case "product":
			// 产品级 Token 只能访问归属于该产品的指标。此前这里直接 c.Next()，
			// 使一个产品级 Token 可以读写任意产品的任意指标（越权）。
			metricIDStr := c.Param("metric_id")
			if metricIDStr == "" {
				metricIDStr = c.Param("id")
			}
			paramID, err := strconv.ParseUint(metricIDStr, 10, 32)
			if err != nil || !metricBelongsToProduct(uint(paramID), c.GetUint("product_id")) {
				c.JSON(http.StatusForbidden, gin.H{"error": "API token does not have access to this metric"})
				c.Abort()
				return
			}
			c.Next()
			return
		case "metric":
			metricIDStr := c.Param("metric_id")
			if metricIDStr == "" {
				metricIDStr = c.Param("id")
			}
			tokenMetricID, exists := c.Get("metric_id")
			if exists && metricIDStr != "" {
				paramID, err := strconv.ParseUint(metricIDStr, 10, 32)
				if err == nil && uint(paramID) == tokenMetricID.(uint) {
					c.Next()
					return
				}
			}
			c.JSON(http.StatusForbidden, gin.H{"error": "API token does not have access to this metric"})
			c.Abort()
			return
		default:
			c.JSON(http.StatusForbidden, gin.H{"error": "API token scope insufficient"})
			c.Abort()
			return
		}
	}
}

// metricBelongsToProduct 判断指标是否归属于给定产品。查不到归属时一律返回 false，
// 让越权/异常都落到拒绝分支。
func metricBelongsToProduct(metricID, productID uint) bool {
	var metric models.Metric
	if err := database.DB.Select("id", "product_id").First(&metric, metricID).Error; err != nil {
		return false
	}
	return metric.ProductID == productID
}

// IsApiTokenAuth 检查当前请求是否通过 API Token 认证
func IsApiTokenAuth(c *gin.Context) bool {
	authType, _ := c.Get("auth_type")
	return authType == "api_token"
}

// GetTokenType 获取当前 token 类型
func GetTokenType(c *gin.Context) string {
	tokenType, _ := c.Get("token_type")
	if t, ok := tokenType.(string); ok {
		return t
	}
	return ""
}

// GetApiToken 获取当前 API Token 对象
func GetApiToken(c *gin.Context) *models.ApiToken {
	token, exists := c.Get("api_token")
	if !exists {
		return nil
	}
	if t, ok := token.(models.ApiToken); ok {
		return &t
	}
	return nil
}
