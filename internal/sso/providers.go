package sso

import (
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
)

// ProviderKind 身份提供方类型。目前只实现 OIDC；GitHub 走原有 OAuth 链路，
// 在 /api/auth/providers 里作为内置项列出，以便前端统一渲染。
type ProviderKind string

const (
	KindOIDC   ProviderKind = "oidc"
	KindGitHub ProviderKind = "github"
)

// Provider 是一个可登录的 OIDC 提供方。
type Provider struct {
	ID           string `json:"id"`
	Kind         ProviderKind
	DisplayName  string `json:"display_name"`
	Issuer       string `json:"issuer"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"-"`
	// Scopes 默认 openid profile email；部分 IdP 需要额外的 groups 等 scope。
	Scopes string `json:"-"`
}

// Providers 返回当前可达的 OIDC provider 列表（按 ID 排序稳定）。
// 配置解析失败时只记日志并返回空列表，不影响 GitHub 登录。
func Providers() []Provider {
	cfg, err := loadProviders(config.AppConfig.OIDCProvidersJSON)
	if err != nil {
		log.Printf("SSO: OIDC_PROVIDERS 解析失败，OIDC 登录将不可用: %v", err)
		return nil
	}
	return cfg
}

func loadProviders(raw string) ([]Provider, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var list []Provider
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil, fmt.Errorf("解析 OIDC_PROVIDERS 失败: %w", err)
	}
	out := make([]Provider, 0, len(list))
	for _, p := range list {
		p.ID = strings.TrimSpace(p.ID)
		p.Issuer = strings.TrimSpace(p.Issuer)
		if p.Kind == "" {
			p.Kind = KindOIDC
		}
		if p.ID == "" || p.Issuer == "" || p.ClientID == "" {
			return nil, fmt.Errorf("OIDC provider 配置缺少 id/issuer/client_id: %+v", p)
		}
		if p.DisplayName == "" {
			p.DisplayName = p.ID
		}
		if p.Scopes == "" {
			p.Scopes = "openid profile email"
		}
		out = append(out, p)
	}
	return out, nil
}

// GetProvider 按 ID 取一个 OIDC provider。
func GetProvider(id string) (Provider, bool) {
	for _, p := range Providers() {
		if p.ID == id {
			return p, true
		}
	}
	return Provider{}, false
}

// RedirectURL 计算某个 provider 的 OAuth 回调地址（必须在 IdP 侧登记过）。
func (p Provider) RedirectURL(baseURL string) string {
	return strings.TrimRight(baseURL, "/") + "/api/auth/oidc/" + url.PathEscape(p.ID) + "/callback"
}

// 已登记给前端的登录入口描述。
type ProviderSummary struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	DisplayName string `json:"display_name"`
	LoginURL    string `json:"login_url"`
}

// Summarize 生成前端展示用的 provider 列表（不含任何密钥）。
func Summarize() []ProviderSummary {
	out := make([]ProviderSummary, 0, len(Providers())+1)
	if id := strings.TrimSpace(config.AppConfig.GithubClientID); id != "" {
		out = append(out, ProviderSummary{
			ID:          "github",
			Kind:        string(KindGitHub),
			DisplayName: "GitHub",
			LoginURL:    "https://github.com/login/oauth/authorize?client_id=" + url.QueryEscape(id) + "&scope=user:email",
		})
	}
	for _, p := range Providers() {
		out = append(out, ProviderSummary{
			ID:          p.ID,
			Kind:        string(p.Kind),
			DisplayName: p.DisplayName,
			LoginURL:    "/api/auth/oidc/" + url.PathEscape(p.ID) + "/login",
		})
	}
	return out
}

// FrontendURL 解析登录成功后前端回跳的基址：
//  1. 显式配置 FRONTEND_URL；
//  2. 线上 API 域名固定回跳到官网（历史行为，避免生产回跳地址漂移）；
//  3. 开发环境回跳到 localhost:58307；
//  4. 其余情况按请求 Host 推断（例如本地测试的其他端口）。
func FrontendURL(needHTTPS bool, host string) string {
	// 先看进程环境变量（与旧实现一致，便于测试和运维临时覆盖），再看配置文件。
	if u := strings.TrimSpace(os.Getenv("FRONTEND_URL")); u != "" {
		return strings.TrimRight(u, "/")
	}
	if config.AppConfig != nil {
		if u := strings.TrimSpace(config.AppConfig.FrontendURL); u != "" {
			return strings.TrimRight(u, "/")
		}
	}
	if strings.Contains(host, "goodnewsring.online") {
		return "https://goodnewsring.online"
	}
	if strings.HasPrefix(host, "localhost") || strings.HasPrefix(host, "127.0.0.1") {
		return "http://localhost:58307"
	}
	scheme := "http"
	if needHTTPS {
		scheme = "https"
	}
	return scheme + "://" + host
}

// AdminsFromGroups 判断组列表是否命中 OIDC_ADMIN_GROUPS（逗号分隔），
// 命中即视为管理员。
func AdminsFromGroups(groups []string) bool {
	raw := strings.TrimSpace(config.AppConfig.OIDCAdminGroups)
	if raw == "" || len(groups) == 0 {
		return false
	}
	allowed := make(map[string]struct{})
	for _, g := range strings.Split(raw, ",") {
		if g = strings.TrimSpace(g); g != "" {
			allowed[g] = struct{}{}
		}
	}
	for _, g := range groups {
		if _, ok := allowed[g]; ok {
			return true
		}
	}
	return false
}

// StateTTL state/nonce cookie 的有效期。
const StateTTL = 10 * time.Minute
