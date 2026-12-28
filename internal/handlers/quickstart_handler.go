package handlers

// 「90 秒上手」入口与徽章（badge）。
//
// 安全边界：Start 是认证接口，产品归属取自 JWT 上下文（cookie/token 都由
// AuthMiddleware 解析），不信任 body 里的任何归属字段；badge 是无状态只读
// SVG，任何人都能嵌入，因此只输出「产品名 + 当前值」两项，且产品不存在时
// 返回 404 而不是 500，避免把内部错误细节暴露给外部页面。

import (
	"net/http"
	"strconv"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// QuickstartHandler 处理「一次调用建好全部」与 badge 渲染。
type QuickstartHandler struct {
	db  *gorm.DB
	svc *services.QuickstartService
}

// NewQuickstartHandler 用全局数据库创建。
func NewQuickstartHandler() *QuickstartHandler {
	return NewQuickstartHandlerWithDB(database.DB)
}

// NewQuickstartHandlerWithDB 用指定数据库创建（测试用）。
func NewQuickstartHandlerWithDB(db *gorm.DB) *QuickstartHandler {
	return &QuickstartHandler{db: db, svc: services.NewQuickstartServiceWithDB(db)}
}

func (h *QuickstartHandler) dbOrGlobal() *gorm.DB {
	if h.db != nil {
		return h.db
	}
	return database.DB
}

// Start 处理 POST /api/quickstart。
// body 只需要 name 与 value；其余（产品归属、租户、Token、提醒、渠道）全部由这里决定。
func (h *QuickstartHandler) Start(c *gin.Context) {
	userID, _ := currentUserID(c)
	if userID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	var req services.QuickstartRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	// value 缺失时按 0 处理：body 里只有 name 也要能跑通（0 是合法数值）。
	res, err := services.NewQuickstartServiceWithDB(h.dbOrGlobal()).Start(userID, req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 前端要能在结果页直接「拿这个链接去分享」，这里补齐前端可达的地址。
	c.JSON(http.StatusOK, gin.H{"quickstart": res})
}

// GetBadge 处理 GET /api/products/:id/share/badge.svg（公开，免登录）。
func (h *QuickstartHandler) GetBadge(c *gin.Context) {
	idStr := c.Param("id")
	productID, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil || productID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid product id"})
		return
	}

	db := h.dbOrGlobal()
	svg, err := services.NewQuickstartServiceWithDB(db).Badge(uint(productID))
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			c.JSON(http.StatusNotFound, gin.H{"error": "product not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to render badge"})
		return
	}

	// SVG 里只有产品名与数值，没有用户/成员/密钥；短缓存让嵌入页不至于每次回源。
	c.Header("Content-Type", "image/svg+xml; charset=utf-8")
	c.Header("Cache-Control", "public, max-age=60")
	c.String(http.StatusOK, svg)
}

// currentUserID 取 AuthMiddleware 放进上下文的用户 ID。
//
// 兼容两种写法（user_id 与 user.ID）：历史上不同中间件分别写过这两个键，
// 只读一个会在大屏/游客等路径上误判成未登录。
func currentUserID(c *gin.Context) (uint, bool) {
	if v, ok := c.Get("user_id"); ok {
		switch id := v.(type) {
		case uint:
			return id, id != 0
		case int:
			// 负数/零都不合法；转成 uint 前先挡掉。
			if id > 0 {
				return uint(id), true
			}
			return 0, false
		case float64:
			if id > 0 {
				return uint(id), true
			}
			return 0, false
		}
	}
	if v, ok := c.Get("user"); ok {
		if u, ok := v.(models.User); ok && u.ID != 0 {
			return u.ID, true
		}
	}
	return 0, false
}
