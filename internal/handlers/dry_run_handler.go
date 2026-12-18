package handlers

import (
	"net/http"
	"strconv"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

// DryRunHandler 暴露「试响」接口：在真实增长到来之前，告诉用户会发生什么。
//
// 它回答的是产品侧最关键的疑问「我配的这一套，真的会响吗？」。
// 语义见 services.DryRunService：只求值、不落库、不占静默期；外部通知默认只渲染不发。
type DryRunHandler struct {
	dryRun *services.DryRunService
	metric *services.MetricService
	product *services.ProductService
}

func NewDryRunHandler() *DryRunHandler {
	return &DryRunHandler{
		dryRun:  services.NewDryRunService(),
		metric:  services.NewMetricService(),
		product: services.NewProductService(),
	}
}

// DryRunMetric 对某个指标的当前配置做一次试响。
//
// POST /api/metrics/:metric_id/dry-run
// 权限：与「上报指标」同语义——产品成员或所有者；管理员不放行到别的租户。
func (h *DryRunHandler) DryRunMetric(c *gin.Context) {
	user, err := currentJWTUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	metricID, err := strconv.ParseUint(c.Param("metric_id"), 10, 32)
	if err != nil || metricID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的指标 ID"})
		return
	}
	metric, err := h.metric.GetMetricByID(uint(metricID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "指标不存在"})
		return
	}
	// 写链归属：只认产品成员/所有者，与 AI 助手一致（管理员不绕过归属）。
	if !h.product.IsUserProductOwner(metric.ProductID, user.ID) &&
		!h.product.IsUserProductMember(metric.ProductID, user.ID) {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权访问该指标"})
		return
	}

	var req struct {
		OldValue          float64 `json:"old_value"`
		NewValue          float64 `json:"new_value"`
		SendNotifications bool    `json:"send_notifications"`
	}
	// 允许空 body：默认按「最近值 +1」构造一次增长。
	_ = c.ShouldBindJSON(&req)

	result, err := h.dryRun.DryRun(services.DryRunRequest{
		MetricID:          uint(metricID),
		HasExplicitValues: req.OldValue != 0 || req.NewValue != 0,
		OldValue:          req.OldValue,
		NewValue:          req.NewValue,
		SendNotifications: req.SendNotifications,
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"dry_run": result})
}

// DryRunProduct 对产品的每个启用指标各做一次试响，用于「一键体检」入口。
//
// POST /api/products/:id/dry-run
func (h *DryRunHandler) DryRunProduct(c *gin.Context) {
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

	var req struct {
		SendNotifications bool `json:"send_notifications"`
	}
	_ = c.ShouldBindJSON(&req)

	metrics, err := h.metric.GetProductMetrics(uint(productID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取指标失败"})
		return
	}
	results := make([]*services.DryRunResult, 0, len(metrics))
	for _, m := range metrics {
		if !m.Enabled {
			continue
		}
		r, err := h.dryRun.DryRun(services.DryRunRequest{
			MetricID:          m.ID,
			SendNotifications: req.SendNotifications,
		})
		if err != nil {
			// 单个指标失败不影响其它指标：体检要能列出「哪些配坏了」。
			continue
		}
		results = append(results, r)
	}
	c.JSON(http.StatusOK, gin.H{"dry_runs": results, "metric_count": len(results)})
}
