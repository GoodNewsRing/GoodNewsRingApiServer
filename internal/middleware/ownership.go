package middleware

import (
	"net/http"
	"strconv"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/gin-gonic/gin"
)

// ObjectOwnerFunc 解析某个实体归属的产品 ID。返回 ok=false 表示实体不存在。
type ObjectOwnerFunc func(entityID uint) (productID uint, ok bool)

// ResolveNotificationOwner 返回通知配置所属产品。
func ResolveNotificationOwner(id uint) (uint, bool) {
	var n models.ProductNotification
	if err := database.DB.Select("id", "product_id").First(&n, id).Error; err != nil {
		return 0, false
	}
	return n.ProductID, true
}

// ResolveNotificationRecordOwner 返回通知记录所属产品（经由其通知配置）。
func ResolveNotificationRecordOwner(id uint) (uint, bool) {
	var rec models.NotificationRecord
	if err := database.DB.Select("id", "notification_config_id").First(&rec, id).Error; err != nil {
		return 0, false
	}
	var n models.ProductNotification
	if err := database.DB.Select("id", "product_id").First(&n, rec.NotificationConfigID).Error; err != nil {
		return 0, false
	}
	return n.ProductID, true
}

// ResolveScreenEventOwner 返回大屏事件所属产品。
func ResolveScreenEventOwner(id uint) (uint, bool) {
	var e models.ScreenEvent
	if err := database.DB.Select("id", "product_id").First(&e, id).Error; err != nil {
		return 0, false
	}
	return e.ProductID, true
}

// ResolveMetricOwner 返回指标所属产品。
func ResolveMetricOwner(id uint) (uint, bool) {
	var m models.Metric
	if err := database.DB.Select("id", "product_id").First(&m, id).Error; err != nil {
		return 0, false
	}
	return m.ProductID, true
}

// ResolveAlertOwner 返回提醒配置所属产品（经由其指标）。
func ResolveAlertOwner(id uint) (uint, bool) {
	var a models.MetricAlert
	if err := database.DB.Select("id", "metric_id").First(&a, id).Error; err != nil {
		return 0, false
	}
	return ResolveMetricOwner(a.MetricID)
}

// CanAccessProduct 判断当前请求身份是否有权访问指定产品。
// JWT 用户按产品成员/所有者判断，管理员放行；API Token 按 token 范围判断。
func CanAccessProduct(c *gin.Context, productID uint) bool {
	authType, _ := c.Get("auth_type")

	if authType == "jwt" {
		userVal, _ := c.Get("user")
		user, _ := userVal.(models.User)
		if user.IsAdmin {
			return true
		}
		// 租户隔离：产品必须与用户同租户，否则即使有成员记录也拒绝
		// （成员记录可能与租户迁移不一致，这里以产品归属为准）。
		var product models.Product
		if err := database.DB.Select("id", "tenant_id").First(&product, productID).Error; err != nil {
			return false
		}
		if product.TenantID != user.TenantID {
			return false
		}
		var count int64
		database.DB.Model(&models.ProductMember{}).
			Where("product_id = ? AND user_id = ?", productID, user.ID).Count(&count)
		if count > 0 {
			return true
		}
		var owned int64
		database.DB.Model(&models.Product{}).
			Where("id = ? AND owner_id = ?", productID, user.ID).Count(&owned)
		return owned > 0
	}

	// API Token：按 token 级别与归属判断
	tokenTypeVal, _ := c.Get("token_type")
	switch tokenTypeVal {
	case "user":
		return true
	case "product":
		pid, ok := c.Get("product_id")
		if !ok {
			return false
		}
		_, present := pid.(uint)
		return present && pid.(uint) == productID
	case "metric":
		mid, ok := c.Get("metric_id")
		if !ok {
			return false
		}
		owner, ok := ResolveMetricOwner(mid.(uint))
		return ok && owner == productID
	default:
		// 旧版 users.api_token 回退：没有 token 范围，等同于用户级
		userVal, _ := c.Get("user")
		if user, ok := userVal.(models.User); ok && user.ID != 0 {
			return true
		}
		return false
	}
}

// requireObjectAccess 校验 URL 中的实体归属并决定放行或拒绝。
// 实体不存在返回 404，越权返回 403。
func requireObjectAccess(c *gin.Context, paramKey string, resolve ObjectOwnerFunc) {
	userPresent := false
	if _, ok := c.Get("user_id"); ok {
		userPresent = true
	}
	if !userPresent {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		c.Abort()
		return
	}

	idStr := c.Param(paramKey)
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		c.Abort()
		return
	}

	productID, ok := resolve(uint(id))
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "object not found"})
		c.Abort()
		return
	}
	if !CanAccessProduct(c, productID) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		c.Abort()
		return
	}
	c.Next()
}

// RequireNotificationAccess 校验 :id 指向的通知配置的访问权限。
func RequireNotificationAccess() gin.HandlerFunc {
	return func(c *gin.Context) { requireObjectAccess(c, "id", ResolveNotificationOwner) }
}

// RequireNotificationRecordAccess 校验 :id 指向的通知记录的访问权限。
func RequireNotificationRecordAccess() gin.HandlerFunc {
	return func(c *gin.Context) { requireObjectAccess(c, "id", ResolveNotificationRecordOwner) }
}

// RequireScreenEventAccess 校验 :event_id 指向的大屏事件的访问权限。
func RequireScreenEventAccess() gin.HandlerFunc {
	return func(c *gin.Context) { requireObjectAccess(c, "event_id", ResolveScreenEventOwner) }
}

// RequireMetricParamAccess 校验 URL 中 :metric_id 指向的指标所属产品。
func RequireMetricParamAccess() gin.HandlerFunc {
	return func(c *gin.Context) { requireObjectAccess(c, "metric_id", ResolveMetricOwner) }
}

// RequireAlertAccess 校验 :alert_id 指向的提醒配置的访问权限。
func RequireAlertAccess() gin.HandlerFunc {
	return func(c *gin.Context) { requireObjectAccess(c, "alert_id", ResolveAlertOwner) }
}
