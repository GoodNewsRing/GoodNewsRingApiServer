package handlers

import (
	"net/http"
	"os"

	"github.com/gin-gonic/gin"
)

type ConfigHandler struct{}

func NewConfigHandler() *ConfigHandler {
	return &ConfigHandler{}
}

// GetGuestModeStatus 获取游客模式状态
func (h *ConfigHandler) GetGuestModeStatus(c *gin.Context) {
	guestModeEnabled := os.Getenv("GUEST_MODE_ENABLED")
	enabled := guestModeEnabled == "true" || guestModeEnabled == "1"

	c.JSON(http.StatusOK, gin.H{
		"enabled": enabled,
	})
}
