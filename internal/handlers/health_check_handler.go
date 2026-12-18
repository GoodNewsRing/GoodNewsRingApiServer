package handlers

import (
	"net/http"
	"strconv"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

// HealthCheckHandler 暴露配置体检接口。
type HealthCheckHandler struct {
	health  *services.HealthCheckService
	product *services.ProductService
}

func NewHealthCheckHandler() *HealthCheckHandler {
	return &HealthCheckHandler{
		health:  services.NewHealthCheckService(),
		product: services.NewProductService(),
	}
}

// GetUserHealth 对当前用户所有产品做体检。
// GET /api/health-check
func (h *HealthCheckHandler) GetUserHealth(c *gin.Context) {
	user, err := currentJWTUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	report, err := h.health.CheckUser(user.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "体检失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"report": report})
}

// GetProductHealth 对单个产品做体检。
// GET /api/products/:id/health-check
func (h *HealthCheckHandler) GetProductHealth(c *gin.Context) {
	user, err := currentJWTUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	productID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || productID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的产品 ID"})
		return
	}
	if !h.product.IsUserProductOwner(uint(productID), user.ID) &&
		!h.product.IsUserProductMember(uint(productID), user.ID) {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权访问该产品"})
		return
	}
	report, err := h.health.CheckProduct(uint(productID), user.ID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"report": report})
}
