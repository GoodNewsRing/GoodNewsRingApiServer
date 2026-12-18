package handlers

import (
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/sso"
)

// identityKeys 把 sso.Identity 映射成 (provider, subject)。
// provider 需要带 IdP 配置的 ID（如 oidc:corp-okta），否则同一个 subject 在
// 不同 IdP 之间会碰撞；subject 用 OIDC 的 sub。
func identityKeys(providerID string, ident *sso.Identity) (string, string) {
	return "oidc:" + providerID, ident.Subject
}

func identityUsername(ident *sso.Identity) string {
	if ident.PreferredName != "" {
		return ident.PreferredName
	}
	return ident.Name
}

// userServiceLogin 把已验证的 OIDC 身份落到本地账号。
func userServiceLogin(providerID string, ident *sso.Identity) (*services.LoginResult, error) {
	provider, subject := identityKeys(providerID, ident)
	return services.NewUserService().LoginExternal(&services.ExternalIdentity{
		Provider:      provider,
		Subject:       subject,
		Username:      identityUsername(ident),
		Email:         ident.Email,
		EmailVerified: ident.EmailVerified,
		Avatar:        ident.Picture,
		Groups:        ident.Groups,
	})
}
