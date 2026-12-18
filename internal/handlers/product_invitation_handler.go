package handlers

import (
	"net/http"
	"strconv"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

type ProductInvitationHandler struct {
	invitationService *services.ProductInvitationService
	productService    *services.ProductService
}

func NewProductInvitationHandler() *ProductInvitationHandler {
	return &ProductInvitationHandler{
		invitationService: services.NewProductInvitationService(),
		productService:    services.NewProductService(),
	}
}

// CreateInvitationRequest 创建邀请请求结构
type CreateInvitationRequest struct {
	InviteeEmail string `json:"invitee_email" binding:"required,email"`
	Role         string `json:"role" binding:"required"`
	Message      string `json:"message"`
}

// CreateInvitation 创建产品邀请
func (h *ProductInvitationHandler) CreateInvitation(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	productID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	var req CreateInvitationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 验证角色
	if req.Role != "member" && req.Role != "admin" {
		req.Role = "member" // 默认为member
	}

	invitation, err := h.invitationService.CreateInvitation(
		uint(productID),
		userID.(uint),
		req.InviteeEmail,
		req.Role,
		req.Message,
	)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusCreated, gin.H{"invitation": invitation})
}

// GetInvitationByUUID 根据UUID获取邀请详情
func (h *ProductInvitationHandler) GetInvitationByUUID(c *gin.Context) {
	userIDVal, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}
	userID := userIDVal.(uint)

	uuid := c.Param("uuid")
	if uuid == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "UUID is required"})
		return
	}

	invitation, err := h.invitationService.GetInvitationByUUID(uuid)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Invitation not found"})
		return
	}

	// 邀请信息包含被邀请者邮箱与邀请者信息，只应暴露给相关方：
	// 被邀请者本人（邮箱匹配）或该产品的所有者/邀请者。
	userVal, _ := c.Get("user")
	user, _ := userVal.(models.User)
	related := user.IsAdmin ||
		user.Email == invitation.InviteeEmail ||
		invitation.InviterID == userID ||
		h.productService.IsUserProductOwner(invitation.ProductID, userID)
	if !related {
		c.JSON(http.StatusForbidden, gin.H{"error": "Permission denied"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"invitation": invitation})
}

// AcceptInvitation 接受邀请
func (h *ProductInvitationHandler) AcceptInvitation(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	uuid := c.Param("uuid")
	if uuid == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "UUID is required"})
		return
	}

	if err := h.invitationService.AcceptInvitation(uuid, userID.(uint)); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Invitation accepted successfully"})
}

// RejectInvitation 拒绝邀请
func (h *ProductInvitationHandler) RejectInvitation(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	uuid := c.Param("uuid")
	if uuid == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "UUID is required"})
		return
	}

	if err := h.invitationService.RejectInvitation(uuid, userID.(uint)); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Invitation rejected successfully"})
}

// CancelInvitation 取消邀请
func (h *ProductInvitationHandler) CancelInvitation(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	invitationID, err := strconv.ParseUint(c.Param("invitation_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid invitation ID"})
		return
	}

	if err := h.invitationService.CancelInvitation(uint(invitationID), userID.(uint)); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Invitation canceled successfully"})
}

// GetProductInvitations 获取产品邀请列表
func (h *ProductInvitationHandler) GetProductInvitations(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	productID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
		return
	}

	invitations, err := h.invitationService.GetProductInvitations(uint(productID), userID.(uint))
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"invitations": invitations})
}
