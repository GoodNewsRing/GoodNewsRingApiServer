package handlers

import (
	"net/http"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/gin-gonic/gin"
)

type ConfigHandler struct{}

func NewConfigHandler() *ConfigHandler {
	return &ConfigHandler{}
}

// GetGuestModeStatus 获取游客模式状态
func (h *ConfigHandler) GetGuestModeStatus(c *gin.Context) {
	// 与 GuestLogin / 建库逻辑同源，避免只读环境变量导致三处不一致。
	enabled := config.AppConfig != nil && config.AppConfig.GuestModeEnabled

	c.JSON(http.StatusOK, gin.H{
		"enabled": enabled,
	})
}
