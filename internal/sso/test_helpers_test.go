package sso

import "github.com/GoodNewsRing/GoodNewsRingApiServer/config"

// testOverrideAdminGroups 临时改写 OIDC_ADMIN_GROUPS，返回还原函数。
func testOverrideAdminGroups(v string) func() {
	prev := config.AppConfig
	cfg := &config.Config{OIDCAdminGroups: v}
	if prev != nil {
		cfg = prev
		cfg.OIDCAdminGroups = v
	}
	config.AppConfig = cfg
	return func() { config.AppConfig = prev }
}
