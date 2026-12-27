package handlers

// 日报一键开启：建议卡上的 digest_off 行点一下就调这里。
//
// 为什么单独一个接口而不是让前端调 PUT /notifications/:id 多次：
//   - 一次操作要让该产品**所有**启用渠道都开摘要，前端循环调 N 次既慢又可能半途失败；
//   - 「默认几点发」是产品决策（09:00），集中在服务层一处，前端不重复这个常量；
//   - 幂等由服务层保证（已开的渠道不覆盖用户自定的时间）。

import (
	"net/http"
	"strconv"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

// DigestHandler 处理日报相关的一次性动作。
type DigestHandler struct {
	service       *services.DigestService
	notifications *services.ProductNotificationService
}

func NewDigestHandler() *DigestHandler {
	return &DigestHandler{
		service:       services.NewDigestService(),
		notifications: services.NewProductNotificationService(),
	}
}

// EnableDigest POST /api/products/:id/digest/enable
//
// 归属复用通知列表的校验：能读该产品通知配置的人，才能一键开摘要。
func (h *DigestHandler) EnableDigest(c *gin.Context) {
	productIDStr := c.Param("id")
	productID, err := strconv.ParseUint(productIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的产品ID"})
		return
	}
	// 只认 JWT：API token 身份不能改产品的通知设置（它代表机器调用，不是坐在界面前的用户）。
	user, err := currentJWTUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	if _, err := h.notifications.GetProductNotifications(uint(productID), user.ID); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}

	res, err := h.service.EnableDigest(uint(productID), time.Now())
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"digest": res})
}
