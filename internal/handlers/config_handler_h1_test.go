package handlers

import (
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
)

// setGuestMode 设置全局配置的游客模式，并在测试结束后还原，避免影响同包其它用例。
func setGuestMode(t *testing.T, enabled bool) {
	t.Helper()
	prev := config.AppConfig
	config.AppConfig = &config.Config{GuestModeEnabled: enabled}
	t.Cleanup(func() { config.AppConfig = prev })
}

// TestH1ConfigGetGuestModeStatus 覆盖游客模式的状态查询，以全局配置为准。
func TestH1ConfigGetGuestModeStatus(t *testing.T) {
	for _, tc := range []struct {
		name string
		on   bool
	}{{"enabled", true}, {"disabled", false}} {
		t.Run(tc.name, func(t *testing.T) {
			setGuestMode(t, tc.on)
			handler := NewConfigHandler()
			c, w := h1NewContext("GET", "/api/config/guest-mode", nil)
			handler.GetGuestModeStatus(c)
			h1ExpectStatus(t, w, 200)
			body := h1Decode(t, w)
			if body["enabled"] != tc.on {
				t.Fatalf("enabled = %v, want %v", body["enabled"], tc.on)
			}
		})
	}
}

// TestH1ConfigGuestModeNilAppConfig 确认 AppConfig 为 nil 时按未启用处理，不 panic。
func TestH1ConfigGuestModeNilAppConfig(t *testing.T) {
	prev := config.AppConfig
	config.AppConfig = nil
	t.Cleanup(func() { config.AppConfig = prev })

	handler := NewConfigHandler()
	c, w := h1NewContext("GET", "/", nil)
	handler.GetGuestModeStatus(c)
	if body := h1Decode(t, w); body["enabled"] != false {
		t.Fatalf("unexpected: %v", body)
	}
}
