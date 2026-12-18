package services

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/github"
	"gorm.io/gorm"
)

// ErrEmailConflict 表示本次登录的邮箱已被另一个身份（其他 provider）占用。
// 这是「不按邮箱自动合并账号」的安全设计的直接结果：宁可让用户找管理员，
// 也不能让任意 IdP 声称某邮箱就能接管既有账号。
var ErrEmailConflict = errors.New("该邮箱已绑定其他登录方式")

type UserService struct{}

func NewUserService() *UserService {
	return &UserService{}
}

// ExternalIdentity 是一次外部登录（GitHub / OIDC）归一后的身份。
// 认人只看 (Provider, Subject)，邮箱/用户名只是资料。
type ExternalIdentity struct {
	Provider      string
	Subject       string
	Username      string
	Email         string
	EmailVerified bool
	Avatar        string
	Groups        []string
}

// LoginResult 登录结果：用户 + 是否新建 + 是否管理员（由组映射推导）。
type LoginResult struct {
	User      *models.User
	IsNew     bool
	AdminFrom string // 命中的管理员组，空表示未命中
}

// ErrTenantDisabled 表示该用户所属租户已被停用，禁止登录。
var ErrTenantDisabled = errors.New("该租户已停用")

// ErrTenantNotFound 表示配置的租户不存在（部署配置错误）。
var ErrTenantNotFound = errors.New("租户不存在")

// CreateUserFromGitHub 兼容旧调用入口：内部转为 ExternalIdentity 并走统一的登录逻辑。
func (s *UserService) CreateUserFromGitHub(githubUser *github.GitHubUser) (*models.User, error) {
	res, err := s.LoginExternal(&ExternalIdentity{
		Provider: models.IdentityProviderGitHub,
		Subject:  fmt.Sprintf("%d", githubUser.ID),
		Username: githubUser.Login,
		Email:    githubUser.Email,
		Avatar:   githubUser.AvatarURL,
	})
	if err != nil {
		return nil, err
	}
	return res.User, nil
}

// LoginExternal 按外部身份登录：以 (provider, subject) 为唯一键认人。
//
// 安全约束：
//   - 绝不按邮箱或用户名合并账号。旧的 email=OR=username 合并在邮箱未经
//     验证时等于「任何 IdP 声称某邮箱即可接管账号」。
//   - 只有在 OIDC_ALLOW_EMAIL_LINKING=true 且本次身份邮箱 verified 时，
//     才允许把外部身份绑定到一个同邮箱且未绑定其它 provider 的既有账号。
//   - GithubID 仅作为历史展示字段同步，不再参与身份判定。
func (s *UserService) LoginExternal(ident *ExternalIdentity) (*LoginResult, error) {
	if ident == nil || ident.Provider == "" || ident.Subject == "" {
		return nil, fmt.Errorf("外部身份缺少 provider/subject")
	}
	now := time.Now()

	email := ident.Email
	if email == "" {
		// GitHub 的 /user 不返回私有邮箱时用占位符；OIDC 缺 email 时同理。
		email = fmt.Sprintf("%s_%s@login.local", ident.Provider, sanitizeEmailLocal(ident.Subject))
	}

	// 1) 按身份键认人
	var existing models.User
	if err := database.DB.Where("provider = ? AND subject = ?", ident.Provider, ident.Subject).First(&existing).Error; err == nil {
		return s.refreshExisting(&existing, ident, email, now), nil
	} else if !isNotFound(err) {
		return nil, err
	}

	// 1b) 兼容尚未回填 provider/subject 的历史账号：旧 GitHub 用户 github_id 即 subject。
	if ident.Provider == models.IdentityProviderGitHub {
		if err := database.DB.Where("provider = '' AND github_id = ?", ident.Subject).First(&existing).Error; err == nil {
			existing.Provider = models.IdentityProviderGitHub
			existing.Subject = ident.Subject
			return s.refreshExisting(&existing, ident, email, now), nil
		} else if !isNotFound(err) {
			return nil, err
		}
	}

	// 2) 可选：显式开启且邮箱已验证时，才绑定同邮箱的既有未绑定账号。
	if config.AppConfig != nil && config.AppConfig.OIDCAllowEmailLinking && ident.EmailVerified && ident.Email != "" {
		var candidate models.User
		if err := database.DB.Where("email = ? AND provider = ''", ident.Email).First(&candidate).Error; err == nil {
			candidate.Provider = ident.Provider
			candidate.Subject = ident.Subject
			return s.refreshExisting(&candidate, ident, email, now), nil
		} else if !isNotFound(err) {
			return nil, err
		}
	}

	// 2b) 邮箱已被其他身份占用：明确报错，不静默合并。
	var taken models.User
	if err := database.DB.Where("email = ?", email).First(&taken).Error; err == nil {
		if taken.Provider != ident.Provider || taken.Subject != ident.Subject {
			return nil, fmt.Errorf("%w（现有身份: %s）", ErrEmailConflict, taken.Provider)
		}
	} else if !isNotFound(err) {
		return nil, err
	}

	// 租户停用则拒绝登录（无论新老账号）。
	if err := ensureTenantActive(defaultTenantID()); err != nil {
		return nil, err
	}

	// 3) 新建账号
	apiToken, err := generateApiToken()
	if err != nil {
		return nil, err
	}
	user := &models.User{
		Username:       uniqueUsername(ident.Username, ident.Subject),
		Email:          email,
		EmailVerified:  ident.EmailVerified,
		Avatar:         ident.Avatar,
		GithubID:       githubIDField(ident),
		Provider:       ident.Provider,
		Subject:        ident.Subject,
		ExternalGroups: groupsJSON(ident.Groups),
		ApiToken:       apiToken,
		LastLoginAt:    &now,
		TenantID:       defaultTenantID(),
	}
	if ident.Username == "" {
		user.Username = "user_" + sanitizeEmailLocal(ident.Subject)
	}
	applyAdminGroups(user, ident)
	if err := database.DB.Create(user).Error; err != nil {
		return nil, err
	}
	return &LoginResult{User: user, IsNew: true, AdminFrom: matchedAdminGroup(ident.Groups)}, nil
}

// ensureTenantActive 检查租户状态。租户 0 表示历史单租户模式，不做校验。
func ensureTenantActive(tenantID uint) error {
	if tenantID == 0 {
		return nil
	}
	var tenant models.Tenant
	if err := database.DB.Select("id", "status").First(&tenant, tenantID).Error; err != nil {
		// 租户记录不存在：配置错误，拒绝登录比放行更安全。
		if isNotFound(err) {
			return fmt.Errorf("%w（id=%d）", ErrTenantNotFound, tenantID)
		}
		return err
	}
	if tenant.Status != models.TenantStatusActive {
		return ErrTenantDisabled
	}
	return nil
}

// defaultTenantID 返回新用户默认租户。配置缺失时为 0（单租户历史默认）。
func defaultTenantID() uint {
	if config.AppConfig == nil {
		return 0
	}
	return config.AppConfig.DefaultTenantID
}

// refreshExisting 更新已存在账号的资料，不改变身份键与管理员的既有状态
// （admin 只由组映射「提升」，不会因组消失而被自动降级，避免误伤手工设置的管理员）。
func (s *UserService) refreshExisting(user *models.User, ident *ExternalIdentity, email string, now time.Time) *LoginResult {
	user.Username, user.Email, user.EmailVerified, user.Avatar = ident.Username, email, ident.EmailVerified, ident.Avatar
	user.GithubID = githubIDField(ident)
	user.ExternalGroups = groupsJSON(ident.Groups)
	user.LastLoginAt = &now
	if user.TenantID == 0 && defaultTenantID() != 0 {
		user.TenantID = defaultTenantID()
	}
	if user.Username == "" {
		user.Username = "user_" + sanitizeEmailLocal(user.Subject)
	}
	res := &LoginResult{User: user, IsNew: false, AdminFrom: matchedAdminGroup(ident.Groups)}
	if res.AdminFrom != "" && !user.IsAdmin {
		user.IsAdmin = true
	}
	if err := database.DB.Save(user).Error; err != nil {
		return res
	}
	return res
}

func applyAdminGroups(user *models.User, ident *ExternalIdentity) {
	if matchedAdminGroup(ident.Groups) != "" {
		user.IsAdmin = true
	}
}

func isNotFound(err error) bool {
	return err == gorm.ErrRecordNotFound
}

func githubIDField(ident *ExternalIdentity) string {
	if ident.Provider == models.IdentityProviderGitHub {
		return ident.Subject
	}
	return ""
}

func matchedAdminGroup(groups []string) string {
	raw := ""
	if config.AppConfig != nil {
		raw = strings.TrimSpace(config.AppConfig.OIDCAdminGroups)
	}
	if raw == "" {
		return ""
	}
	allowed := map[string]struct{}{}
	for _, g := range strings.Split(raw, ",") {
		if g = strings.TrimSpace(g); g != "" {
			allowed[g] = struct{}{}
		}
	}
	for _, g := range groups {
		if _, ok := allowed[g]; ok {
			return g
		}
	}
	return ""
}

func groupsJSON(groups []string) string {
	if len(groups) == 0 {
		return ""
	}
	b, err := json.Marshal(groups)
	if err != nil {
		return ""
	}
	return string(b)
}

func sanitizeEmailLocal(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "anon"
	}
	return b.String()
}

// uniqueUsername 保证用户名唯一；冲突时追加 subject 片段。
func uniqueUsername(preferred, subject string) string {
	preferred = strings.TrimSpace(preferred)
	if preferred == "" {
		preferred = "user_" + sanitizeEmailLocal(subject)
	}
	var count int64
	database.DB.Model(&models.User{}).Where("username = ?", preferred).Count(&count)
	if count == 0 {
		return preferred
	}
	suffix := sanitizeEmailLocal(subject)
	if len(suffix) > 8 {
		suffix = suffix[len(suffix)-8:]
	}
	candidate := preferred + "_" + suffix
	for i := 1; i < 50; i++ {
		count = 0
		database.DB.Model(&models.User{}).Where("username = ?", candidate).Count(&count)
		if count == 0 {
			return candidate
		}
		candidate = fmt.Sprintf("%s_%s_%d", preferred, suffix, i)
	}
	return fmt.Sprintf("%s_%s_%d", preferred, suffix, time.Now().UnixNano())
}

func (s *UserService) GetUserByID(userID uint) (*models.User, error) {
	var user models.User
	if err := database.DB.First(&user, userID).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

func (s *UserService) GetUserByApiToken(apiToken string) (*models.User, error) {
	var user models.User
	if err := database.DB.Where("api_token = ?", apiToken).First(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

func (s *UserService) GetUserByUsername(username string) (*models.User, error) {
	var user models.User
	if err := database.DB.Where("username = ?", username).First(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

// RenewApiToken 重新生成API Token（生成全新的Token）
func (s *UserService) RenewApiToken(userID uint) (string, error) {
	apiToken, err := generateApiToken()
	if err != nil {
		return "", err
	}

	if err := database.DB.Model(&models.User{}).Where("id = ?", userID).Update("api_token", apiToken).Error; err != nil {
		return "", err
	}

	return apiToken, nil
}

func generateApiToken() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	// 添加 goodnewsring- 前缀，便于识别和管理
	return "goodnewsring-" + hex.EncodeToString(bytes), nil
}
