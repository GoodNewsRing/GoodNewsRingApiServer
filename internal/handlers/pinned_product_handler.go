package handlers

import (
	"net/http"
	"strconv"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

type PinnedProductHandler struct {
	pinnedProductService *services.PinnedProductService
	productService       *services.ProductService
}

func NewPinnedProductHandler() *PinnedProductHandler {
	return &PinnedProductHandler{
		pinnedProductService: services.NewPinnedProductService(),
		productService:       services.NewProductService(),
	}
}

// PinProduct pin一个产品到导航栏
func (h *PinnedProductHandler) PinProduct(c *gin.Context) {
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

	// 获取当前用户信息
	userInterface, exists := c.Get("user")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	user, ok := userInterface.(models.User)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "用户信息格式错误"})
		return
	}

	// 检查用户是否有权限访问该产品（管理员可以访问所有产品）
	if !user.IsAdmin &&
		!h.productService.IsUserProductMember(uint(productID), userID.(uint)) &&
		!h.productService.IsUserProductOwner(uint(productID), userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	// Pin产品
	if err := h.pinnedProductService.PinProduct(userID.(uint), uint(productID)); err != nil {
		if err.Error() == "product already pinned" {
			c.JSON(http.StatusConflict, gin.H{"error": "Product already pinned"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to pin product"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Product pinned successfully"})
}

// UnpinProduct 取消pin一个产品
func (h *PinnedProductHandler) UnpinProduct(c *gin.Context) {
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

	// 取消pin产品
	if err := h.pinnedProductService.UnpinProduct(userID.(uint), uint(productID)); err != nil {
		if err.Error() == "product not pinned" {
			c.JSON(http.StatusNotFound, gin.H{"error": "Product not pinned"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to unpin product"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Product unpinned successfully"})
}

// GetPinnedProducts 获取用户pin的产品列表
func (h *PinnedProductHandler) GetPinnedProducts(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	pinnedProducts, err := h.pinnedProductService.GetUserPinnedProducts(userID.(uint))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get pinned products"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"pinned_products": pinnedProducts})
}

// UpdatePinnedProductsOrder 更新pin产品的顺序
func (h *PinnedProductHandler) UpdatePinnedProductsOrder(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	var orderData struct {
		ProductOrders []struct {
			ProductID uint `json:"product_id"`
			Order     int  `json:"order"`
		} `json:"product_orders"`
	}

	if err := c.ShouldBindJSON(&orderData); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 更新顺序
	if err := h.pinnedProductService.UpdatePinnedProductsOrder(userID.(uint), orderData.ProductOrders); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update order: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Order updated successfully"})
}

// UpdatePinnedProductDisplay 更新 pin 的展示设置（简称 / 图标 / 颜色）
func (h *PinnedProductHandler) UpdatePinnedProductDisplay(c *gin.Context) {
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

	var display services.PinnedProductDisplay
	if err := c.ShouldBindJSON(&display); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if err := h.pinnedProductService.UpdatePinnedProductDisplay(userID.(uint), uint(productID), display); err != nil {
		if err.Error() == "product not pinned" {
			c.JSON(http.StatusNotFound, gin.H{"error": "Product not pinned"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update pin display"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Pin display updated successfully"})
}

// CheckPinStatus 检查产品是否被pin
func (h *PinnedProductHandler) CheckPinStatus(c *gin.Context) {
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

	isPinned := h.pinnedProductService.IsProductPinned(userID.(uint), uint(productID))
	c.JSON(http.StatusOK, gin.H{"is_pinned": isPinned})
}
