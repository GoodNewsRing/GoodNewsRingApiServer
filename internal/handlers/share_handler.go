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

// GetSharePage 服务端渲染分享页的 HTML（带 og/twitter 社交卡片）。
//
// 对外入口 GET /share/:id：一个链接贴到微信/Slack/X 里，抓取器看到的是标题、
// 描述与 badge 配图，而不是一个空 SPA 壳。前端 /share/:productId 仍是完整交互页；
// 这种「同一份内容、两种渲染」分工请保持：不要在这里塞进需要登录的东西。
func (h *ShareHandler) GetSharePage(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		c.Header("Content-Type", "text/html; charset=utf-8")
		c.String(http.StatusNotFound, services.RenderSharePage(services.SharePageData{}))
		return
	}

	snap, err := h.shareService.BuildSnapshot(uint(id))
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			// 404 也要有 og 标签：分享链接失效时，预览里至少能看懂发生了什么。
			c.Header("Content-Type", "text/html; charset=utf-8")
			c.String(http.StatusNotFound, services.RenderSharePage(services.SharePageData{}))
			return
		}
		c.Header("Content-Type", "text/html; charset=utf-8")
		c.String(http.StatusInternalServerError, services.RenderSharePage(services.SharePageData{}))
		return
	}

	// 显式声明 charset：中文产品名在部分抓取器里会因为没有 charset 变成乱码。
	c.Header("Content-Type", "text/html; charset=utf-8")
	// 抓取器缓存过久会让「已经变好的数字」一直停在旧值。
	c.Header("Cache-Control", "public, max-age=300")
	if snap.Product.Name == "" {
		// 理论上到不了这里（BuildSnapshot 不会返回空名），但空名会渲染出一张没有标题的卡片。
		c.Header("X-GNR-Share-Page", "degraded")
	}
	c.String(http.StatusOK, services.RenderSharePage(services.SharePageData{
		ProductID:    snap.Product.ID,
		ProductName:  snap.Product.Name,
		Snapshot:     snap,
		CanonicalURL: services.SharePageCanonicalURL(snap.Product.ID),
		ImageURL:     services.SharePageBadgeURL(snap.Product.ID),
		EntryURL:     services.SharePageEntryURL(),
		FrontendURL:  services.SharePageFrontendURL(snap.Product.ID),
	}))
}
