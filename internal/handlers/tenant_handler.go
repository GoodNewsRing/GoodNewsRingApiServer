package handlers

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/gin-gonic/gin"
)

// TenantHandler 管理员侧的租户管理接口。
//
// 说明：本系统以产品为数据边界，租户只是给「产品 / 用户」打归属标签，
// 因此这里不提供「把租户数据整块迁走」的能力，只有租户的增删改查。
type TenantHandler struct{}

func NewTenantHandler() *TenantHandler { return &TenantHandler{} }

// ListTenants 返回全部租户。
func (h *TenantHandler) ListTenants(c *gin.Context) {
	var tenants []models.Tenant
	if err := database.DB.Order("id ASC").Find(&tenants).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取租户列表失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"tenants": tenants})
}

// CreateTenant 新建租户。
func (h *TenantHandler) CreateTenant(c *gin.Context) {
	var req struct {
		Name string `json:"name" binding:"required"`
		Slug string `json:"slug"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "租户名称不能为空"})
		return
	}
	t := models.Tenant{Name: req.Name, Slug: strings.TrimSpace(req.Slug), Status: models.TenantStatusActive}
	if t.Slug == "" {
		t.Slug = req.Name
	}
	if err := database.DB.Create(&t).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "创建租户失败"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"tenant": t})
}

// UpdateTenantStatus 启用 / 停用租户。停用后该租户用户无法登录（见登录链路）。
func (h *TenantHandler) UpdateTenantStatus(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("tenant_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的租户 ID"})
		return
	}
	var req struct {
		Status string `json:"status" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	status := strings.ToLower(strings.TrimSpace(req.Status))
	if status != models.TenantStatusActive && status != "disabled" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "status 只能为 active 或 disabled"})
		return
	}
	if err := database.DB.Model(&models.Tenant{}).Where("id = ?", id).Update("status", status).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新租户状态失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "租户状态已更新"})
}
