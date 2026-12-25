package handlers

// 新手上手检查表的接口：把「还差几步才能听到第一声锣」一次返回给首页。

import (
	"net/http"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

// OnboardingHandler 暴露新手检查表接口。
type OnboardingHandler struct {
	onboarding *services.OnboardingService
}

func NewOnboardingHandler() *OnboardingHandler {
	return &OnboardingHandler{onboarding: services.NewOnboardingService()}
}

// GetChecklist 返回当前用户的上手检查表。
// GET /api/onboarding/checklist
//
// 只读、无参数。归属完全由 JWT 里的 user_id 决定，不接受客户端传 product_id，
// 也就没有越权的入口。新用户（零产品）返回完整 5 步全未完成，而不是空响应。
func (h *OnboardingHandler) GetChecklist(c *gin.Context) {
	user, err := currentJWTUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}

	checklist := h.onboarding.BuildChecklist(user.ID)
	c.JSON(http.StatusOK, gin.H{"checklist": checklist})
}
