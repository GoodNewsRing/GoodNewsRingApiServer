package handlers

// 每日可执行建议入口。
//
// 只认 JWT：建议是根据当前用户自己的产品/指标/渠道算出来的，
// 用 API token 或匿名身份调用会拿到一份不属于他的建议。与其它只读业务接口
// （体检、检查表、AI）保持同一道门。

import (
	"net/http"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

type AdviceHandler struct {
	advice *services.AdviceService
}

func NewAdviceHandler() *AdviceHandler {
	return &AdviceHandler{advice: services.NewAdviceService()}
}

// GetToday 返回当前用户今天最该做的事。
// GET /api/advice/today
func (h *AdviceHandler) GetToday(c *gin.Context) {
	user, err := currentJWTUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	out := h.advice.BuildToday(user.ID, time.Now())
	c.JSON(http.StatusOK, gin.H{"advice": out})
}
