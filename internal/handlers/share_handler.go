package handlers

// 对外分享接口（免登录只读）。
//
// 安全边界：这里返回的内容会被任何人（包括搜索引擎爬虫）看到。
// 因此 handler 只转出 ShareService 的白名单结构，不把 models.Product
// 或任何成员/密钥信息透出去；写操作、成员列表、通知配置一律不在此暴露。

import (
	"net/http"
	"strconv"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type ShareHandler struct {
	shareService *services.ShareService
}

func NewShareHandler() *ShareHandler {
	return &ShareHandler{shareService: services.NewShareService()}
}

// GetProductShareSnapshot 返回产品的公开只读快照。
// GET /api/products/:id/share
func (h *ShareHandler) GetProductShareSnapshot(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid product id"})
		return
	}

	snapshot, err := h.shareService.BuildSnapshot(uint(id))
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			c.JSON(http.StatusNotFound, gin.H{"error": "product not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to build share snapshot"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"snapshot": snapshot})
}
