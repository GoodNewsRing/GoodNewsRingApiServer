package handlers

// 进阶清单的接口：上手检查表回答「怎么让锣响第一次」，这张回答「响过之后怎么让它更聪明」。
//
// 与上手检查表同一个门：只认 JWT，归属完全由 token 里的 user_id 决定，
// 不接受客户端传 product_id，也就没有越权入口。

import (
	"net/http"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

// AdvanceChecklistHandler 暴露进阶清单接口。
type AdvanceChecklistHandler struct {
	advance *services.AdvanceChecklistService
}

func NewAdvanceChecklistHandler() *AdvanceChecklistHandler {
	return &AdvanceChecklistHandler{advance: services.NewAdvanceChecklistService()}
}

// GetChecklist 返回当前用户的进阶清单。
// GET /api/onboarding/advanced
//
// 四步固定顺序；一次只给一个下一步（next_step/next_path），全部完成时
// code=all_configured 而不是空数组。
func (h *AdvanceChecklistHandler) GetChecklist(c *gin.Context) {
	user, err := currentJWTUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	checklist := h.advance.Build(user.ID, time.Now())
	c.JSON(http.StatusOK, gin.H{"advanced": checklist})
}
