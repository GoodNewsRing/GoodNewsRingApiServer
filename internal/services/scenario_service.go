package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/github"
)

// ScenarioService 提供「预设接入场景」的一键编排。
//
// 用户不必逐个点「建产品 → 建 5 个指标 → 建提醒 → 建通知」；场景把这一串
// 编排成一条可复用的模板。所有落库动作仍复用各自的 service（产品、指标、提醒、
// 通知），场景层只负责顺序与默认值，不绕过任何校验。
type ScenarioService struct {
	productService  *ProductService
	metricService   *MetricService
	alertService    *MetricAlertService
	githubService   *GitHubService
	notificationSvc *ProductNotificationService
}

func NewScenarioService() *ScenarioService {
	return &ScenarioService{
		productService:  NewProductService(),
		metricService:   NewMetricService(),
		alertService:    NewMetricAlertService(),
		githubService:   NewGitHubService(""),
		notificationSvc: NewProductNotificationService(),
	}
}

// ScenarioDefinition 是给前端渲染用的预设描述。
type ScenarioDefinition struct {
	Key         string          `json:"key"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Icon        string          `json:"icon"`
	Fields      []ScenarioField `json:"fields"`
	Steps       []string        `json:"steps"`
	Highlights  []string        `json:"highlights"`
}

// ScenarioField 描述预设场景需要用户填写的输入。
type ScenarioField struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Placeholder string   `json:"placeholder"`
	Required    bool     `json:"required"`
	Type        string   `json:"type"` // text / textarea
	Default     string   `json:"default"`
	Options     []string `json:"options,omitempty"`
}

// ScenarioApplyRequest 是应用场景的输入。
type ScenarioApplyRequest struct {
	// ProductID 非 0 时表示「应用到已有产品」：不新建产品，只补齐指标/提醒/通知。
	// 产品详情页的入口会带上它，避免每次点「一键接入」都多出一个同名产品。
	ProductID   uint   `json:"product_id"`
	ProductName string `json:"product_name"`
	GithubRepo  string `json:"github_repo"`
	HomepageURL string `json:"homepage_url"`
	Description string `json:"description"`
	// 自定义指标场景使用
	MetricName string `json:"metric_name"`
	MetricUnit string `json:"metric_unit"`
	// HTTP 拉取场景使用
	APIURL            string `json:"api_url"`
	ResponseValuePath string `json:"response_value_path"`
	PullInterval      string `json:"pull_interval"`
	AuthHeader        string `json:"auth_header"`
	// 通知场景使用（可选）：留空则只在本平台内播报
	NotifyType   string `json:"notify_type"`
	NotifyConfig string `json:"notify_config"`
	// NotifyOnlyStars 为 true 时通知只绑定 Stars 指标（历史行为默认对全部指标生效）。
	// 「Star 涨了推微信」必须只认 Star，否则 Issue/PR 变化也会被当成好消息推过来。
	NotifyOnlyStars bool `json:"notify_only_stars"`

	// 星标微信场景专用字段（前端表单直接提交）
	NotifyChannel        string `json:"notify_channel"`
	SendKey              string `json:"send_key"`
	StarStep             string `json:"star_step"`
	CooldownMinutesInput string `json:"cooldown_minutes"`
	// 下列两个由 applyWechatScenarioDefaults 由上面的字符串字段归一后填充
	WechatStarStep        float64 `json:"-"`
	WechatCooldownMinutes int     `json:"-"`
	// NotifyName 覆盖场景默认的通知名称
	NotifyName string `json:"-"`
	// starThreshold 供 Github 场景决定提醒阈值（内部字段）
	starThreshold float64 `json:"-"`
	// 是否自动创建 GitHub webhook 接入说明（产品已有 webhook token）
	LaunchDashboard bool `json:"launch_dashboard"`
}

// ScenarioResult 描述应用后的产物，便于前端直接跳转。
type ScenarioResult struct {
	ProductID       uint     `json:"product_id"`
	ProductName     string   `json:"product_name"`
	MetricIDs       []uint   `json:"metric_ids"`
	MetricNames     []string `json:"metric_names"`
	AlertIDs        []uint   `json:"alert_ids"`
	AlertNames      []string `json:"alert_names"`
	NotificationIDs []uint   `json:"notification_ids"`
	WebhookURL      string   `json:"webhook_url"`
	AuthToken       string   `json:"auth_token,omitempty"`
	DashboardURL    string   `json:"dashboard_url"`
	Warnings        []string `json:"warnings,omitempty"`
}

// ScenarioKeys 返回所有可用的预设场景 key。
func ScenarioKeys() []string {
	return []string{
		"github_star_celebrate",
		"github_launch_watch",
		"github_star_wechat",
		"github_issue_sentry",
		"custom_push_celebrate",
		"http_pull_celebrate",
	}
}

// ListScenarios 返回预设场景定义。列表是静态数据，方便前端一次拉取后本地渲染。
func (s *ScenarioService) ListScenarios() []ScenarioDefinition {
	productFields := []ScenarioField{
		{Key: "product_name", Label: "产品名称", Placeholder: "例如：捷音坊", Required: true, Type: "text"},
	}
	return []ScenarioDefinition{
		{
			Key:         "github_star_celebrate",
			Title:       "GitHub 星标庆祝",
			Description: "接入 GitHub 仓库，星星、Fork、Issue、PR 变化时在团队大屏敲锣、播报，并推送通知。",
			Icon:        "star",
			Fields: append(productFields,
				ScenarioField{Key: "github_repo", Label: "GitHub 仓库", Placeholder: "https://github.com/owner/repo", Required: true, Type: "text"},
				ScenarioField{Key: "homepage_url", Label: "产品主页（可选）", Placeholder: "https://example.com", Type: "text"},
				ScenarioField{Key: "description", Label: "产品描述（可选）", Placeholder: "一句话介绍你的产品", Type: "textarea"},
			),
			Steps:      []string{"创建产品并绑定仓库", "自动创建 Stars / Forks / Watchers / Issues / PRs 五个指标", "创建「星标增长」提醒：锣声 + 语音 + 全屏庆祝", "生成 GitHub Webhook 地址（可选配置）"},
			Highlights: []string{"零配置默认动作", "每 5 分钟自动同步", "可随时在指标页调整阈值"},
		},
		{
			Key:         "github_launch_watch",
			Title:       "GitHub 发布日看护",
			Description: "发布新版本时盯住 Star / Issue 曲线：Star 每涨 10 颗敲锣，Issue 增长时提醒团队。",
			Icon:        "rocket",
			Fields: append(productFields,
				ScenarioField{Key: "github_repo", Label: "GitHub 仓库", Placeholder: "https://github.com/owner/repo", Required: true, Type: "text"},
				ScenarioField{Key: "homepage_url", Label: "产品主页（可选）", Placeholder: "https://example.com", Type: "text"},
			),
			Steps:      []string{"创建产品并绑定仓库", "创建 Star 指标与 Issue 指标", "创建阈值提醒（Star +10 / Issue +1）", "配置静默期 30 分钟，避免刷屏"},
			Highlights: []string{"阈值触发而不是抖动", "下降也有提醒", "适合发布窗口"},
		},
		{
			Key:         "github_star_wechat",
			Title:       "星标推送提醒",
			Description: "接入 GitHub 仓库，Star 每涨 N 颗就推一条消息到微信（Server 酱 / PushPlus / PushDeer）或 iPhone（Bark）。只推 Star，Fork/Issue 变化不会打扰你。",
			Icon:        "wechat",
			Fields: append(productFields,
				ScenarioField{Key: "github_repo", Label: "GitHub 仓库", Placeholder: "https://github.com/owner/repo", Required: true, Type: "text"},
				ScenarioField{Key: "notify_channel", Label: "推送渠道", Placeholder: "serverchan / bark", Type: "text", Default: "serverchan"},
				ScenarioField{Key: "send_key", Label: "推送 Key（Server 酱 SendKey / Bark Device Key）", Placeholder: "SCT… / sctp… / Bark device key", Required: true, Type: "text"},
				ScenarioField{Key: "star_step", Label: "每涨多少颗提醒一次", Placeholder: "10", Type: "text", Default: "10"},
				ScenarioField{Key: "cooldown_minutes", Label: "静默期（分钟）", Placeholder: "30", Type: "text", Default: "30"},
			),
			Steps: []string{
				"创建产品并绑定仓库，自动建 5 个 GitHub 指标",
				"创建「Star 每涨 N 颗」的大屏提醒（锣声）",
				"创建只绑定 Stars 指标的推送通知（微信 / iPhone）",
				"每 5 分钟自动同步，实时送达",
			},
			Highlights: []string{"Star 专属，不会被 Issue 打扰", "阈值 + 静默期防刷屏", "Server 酱 / Bark 可选"},
		},
		{
			Key:         "github_issue_sentry",
			Title:       "GitHub 问题哨兵",
			Description: "盯着 Issue 与 PR：新开 Issue 时敲锣提醒、PR 合并后下降也播报，适合长期维护的开源仓库。",
			Icon:        "bell",
			Fields: append(productFields,
				ScenarioField{Key: "github_repo", Label: "GitHub 仓库", Placeholder: "https://github.com/owner/repo", Required: true, Type: "text"},
				ScenarioField{Key: "homepage_url", Label: "产品主页（可选）", Placeholder: "https://example.com", Type: "text"},
				ScenarioField{Key: "cooldown_minutes", Label: "静默期（分钟）", Placeholder: "30", Type: "text", Default: "30"},
			),
			Steps: []string{
				"创建产品并绑定仓库，只建 Issues / Pull Requests 两个指标",
				"创建「新 Issue 敲锣」提醒（内置教堂钟声 + 静默期）",
				"创建「PR 合并播报」提醒（PR 数下降时语音报喜）",
				"每 5 分钟自动同步，不需要 webhook",
			},
			Highlights: []string{"只认 Issue / PR，不被 Star 噪音干扰", "增降双向", "长周期维护首选"},
		},
		{
			Key:         "custom_push_celebrate",
			Title:       "通用 Push 上报庆祝",
			Description: "任何系统都能用一条 HTTP 请求上报指标，涨了就响。适合接入订单、注册、营收。",
			Icon:        "api",
			Fields: []ScenarioField{
				{Key: "product_name", Label: "产品名称", Placeholder: "例如：订单系统", Required: true, Type: "text"},
				ScenarioField{Key: "metric_name", Label: "指标名称", Placeholder: "例如：今日订单", Required: true, Type: "text"},
				ScenarioField{Key: "metric_unit", Label: "单位", Placeholder: "例如：单", Type: "text"},
				ScenarioField{Key: "description", Label: "产品描述（可选）", Placeholder: "一句话介绍", Type: "textarea"},
			},
			Steps:      []string{"创建产品与自定义指标", "生成带鉴权的 Push Webhook", "创建「任意增长」庆祝提醒（内置锣声）", "附上 cURL 示例"},
			Highlights: []string{"复制 cURL 即可接入", "Webhook 自带鉴权 token", "可配合外部通知"},
		},
		{
			Key:         "http_pull_celebrate",
			Title:       "HTTP 拉取监控",
			Description: "平台每 N 分钟主动拉取你的接口（JSON 字段），值涨了敲锣。适合已有只读 API、不方便主动推送的系统。",
			Icon:        "pull",
			Fields: []ScenarioField{
				{Key: "product_name", Label: "产品名称", Placeholder: "例如：公众号后台", Required: true, Type: "text"},
				ScenarioField{Key: "metric_name", Label: "指标名称", Placeholder: "例如：关注人数", Required: true, Type: "text"},
				ScenarioField{Key: "metric_unit", Label: "单位", Placeholder: "例如：人", Type: "text"},
				ScenarioField{Key: "api_url", Label: "接口地址", Placeholder: "https://api.example.com/stats", Required: true, Type: "text"},
				ScenarioField{Key: "response_value_path", Label: "取值字段（点号路径）", Placeholder: "data.followers", Required: true, Type: "text"},
				ScenarioField{Key: "pull_interval", Label: "拉取间隔", Placeholder: "5min", Required: true, Type: "text", Default: "5min"},
				ScenarioField{Key: "auth_header", Label: "鉴权头（可空，形如 Authorization: Bearer xxx）", Placeholder: "Authorization: Bearer xxx", Type: "text"},
				ScenarioField{Key: "description", Label: "产品描述（可选）", Placeholder: "一句话介绍", Type: "textarea"},
			},
			Steps: []string{
				"创建产品与 HTTP 拉取指标（mode=pull）",
				"按间隔注册定时拉取任务",
				"创建「任意增长」庆祝提醒（内置锣声）",
				"保存后可在指标页手动触发一次拉取验证",
			},
			Highlights: []string{"只读接口即可接入", "平台主动拉取", "支持自定义鉴权头"},
		},
	}
}

// ScenarioByKey 查找场景定义。
func ScenarioByKey(key string) (ScenarioDefinition, bool) {
	for _, def := range AllScenarios() {
		if def.Key == key {
			return def, true
		}
	}
	return ScenarioDefinition{}, false
}

// AllScenarios 与 ListScenarios 等价，供没有 service 实例的调用方使用。
func AllScenarios() []ScenarioDefinition {
	return NewScenarioService().ListScenarios()
}

// ApplyScenario 按场景 key 执行编排。调用方必须已校验争用为 user 级凭证。
func (s *ScenarioService) ApplyScenario(userID, tenantID uint, key string, req ScenarioApplyRequest) (*ScenarioResult, error) {
	def, ok := ScenarioByKey(key)
	if !ok {
		return nil, fmt.Errorf("未知的场景: %s", key)
	}

	req.ProductName = strings.TrimSpace(req.ProductName)
	if req.ProductID == 0 && req.ProductName == "" {
		return nil, errors.New("产品名称不能为空")
	}

	switch def.Key {
	case "github_star_celebrate", "github_launch_watch", "github_star_wechat", "github_issue_sentry":
		return s.applyGitHubScenario(userID, tenantID, def.Key, req)
	case "custom_push_celebrate":
		return s.applyCustomPushScenario(userID, tenantID, req)
	case "http_pull_celebrate":
		return s.applyHTTPPullScenario(userID, tenantID, req)
	default:
		return nil, fmt.Errorf("未知的场景: %s", key)
	}
}

// resolveScenarioProduct 返回已有产品（req.ProductID 非 0）或新建一个产品。
func (s *ScenarioService) resolveScenarioProduct(userID, tenantID uint, req ScenarioApplyRequest) (*models.Product, bool, error) {
	if req.ProductID != 0 {
		product, err := s.productService.GetProductByID(req.ProductID)
		if err != nil {
			return nil, false, fmt.Errorf("产品不存在")
		}
		// 权限：所有者或成员。场景会写指标与提醒，必须与手动操作同权。
		// 管理员不在这里额外放行：管理后台的批量操作应当显式走 admin 接口，
		// 否则一个管理员点「一键接入」就能把任意客户产品的提醒改掉。
		if !s.productService.IsUserProductOwner(req.ProductID, userID) &&
			!s.productService.IsUserProductMember(req.ProductID, userID) {
			return nil, false, fmt.Errorf("无权访问该产品")
		}
		return product, false, nil
	}
	product, err := s.createScenarioProduct(userID, tenantID, req)
	return product, true, err
}

// defaultWechatStarStep 是「星标微信提醒」场景在用户没填阈值时使用的步长。
const defaultWechatStarStep = 10

// defaultWechatCooldownMinutes 是默认静默期（分钟）。
const defaultWechatCooldownMinutes = 30

// applyWechatScenarioDefaults 把「星标微信提醒」表单字段折成通知配置与触发参数。
//
// 用户只需要填一个 Server 酱 SendKey；阈值与静默期给出可修改的默认值，
// 避免「一涨就推」把微信刷屏。
func (req *ScenarioApplyRequest) applyWechatScenarioDefaults() error {
	sendKey := strings.TrimSpace(req.SendKey)
	if sendKey == "" {
		return errors.New("推送 Key 不能为空")
	}
	// 只做基本形态校验（长度），避免把明显的错误配置存进去；
	// 真实可达性交给「发送测试消息」按钮。
	if len(sendKey) < 8 {
		return errors.New("推送 Key 格式不正确")
	}

	// 渠道可选：默认 Server 酱（微信），也可选 Bark（iOS 手机）。
	channel := strings.ToLower(strings.TrimSpace(req.NotifyChannel))
	if channel == "" {
		channel = string(models.NotificationTypeServerChan)
	}
	switch channel {
	case string(models.NotificationTypeServerChan):
		configBytes, _ := json.Marshal(models.ServerChanConfig{SendKey: sendKey})
		req.NotifyType = string(models.NotificationTypeServerChan)
		req.NotifyConfig = string(configBytes)
		req.NotifyName = "星标微信推送"
	case string(models.NotificationTypeBark):
		configBytes, _ := json.Marshal(models.BarkConfig{DeviceKey: sendKey})
		req.NotifyType = string(models.NotificationTypeBark)
		req.NotifyConfig = string(configBytes)
		req.NotifyName = "星标手机推送"
	default:
		return errors.New("不支持的推送渠道，只支持 serverchan 或 bark")
	}
	req.NotifyOnlyStars = true

	req.WechatStarStep = defaultWechatStarStep
	if step := strings.TrimSpace(req.StarStep); step != "" {
		if v, err := strconv.ParseFloat(step, 64); err == nil && v > 0 {
			req.WechatStarStep = v
		}
	}

	req.WechatCooldownMinutes = defaultWechatCooldownMinutes
	if cooldown := strings.TrimSpace(req.CooldownMinutesInput); cooldown != "" {
		if v, err := strconv.Atoi(cooldown); err == nil && v >= 0 {
			req.WechatCooldownMinutes = v
		}
	}

	// 微信场景的大屏提醒也用同一个阈值，保证「大屏响」和「微信推」是同一个事件。
	req.starThreshold = req.WechatStarStep
	return nil
}

// createScenarioProduct 创建产品、把创建者加为 owner。
func (s *ScenarioService) createScenarioProduct(userID, tenantID uint, req ScenarioApplyRequest) (*models.Product, error) {
	product := &models.Product{
		Name:        strings.TrimSpace(req.ProductName),
		Description: strings.TrimSpace(req.Description),
		HomepageURL: strings.TrimSpace(req.HomepageURL),
		GithubRepo:  strings.TrimSpace(req.GithubRepo),
		OwnerID:     userID,
		TenantID:    tenantID,
	}
	if err := s.productService.CreateProduct(product); err != nil {
		return nil, fmt.Errorf("创建产品失败: %v", err)
	}
	if err := s.productService.AddProductMember(product.ID, userID, "owner"); err != nil {
		// 产品已经建成，成员关系失败不应中断（与产品创建 handler 行为一致）。
	}
	return product, nil
}

// normalizeGitHubRepo 校验并归一化仓库地址。
// pkg/github.ParseRepoURL 支持 https / git@ / owner/repo 三种写法，
// 但要求带协议时必须是 https，所以这里先补上 github.com/ 前缀再交给它解析。
func normalizeGitHubRepo(repo string) (string, error) {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return "", errors.New("GitHub 仓库地址不能为空")
	}
	if strings.HasPrefix(repo, "github.com/") {
		repo = "https://" + repo
	}
	owner, name, err := github.ParseRepoURL(repo)
	if err != nil || owner == "" || name == "" {
		return "", fmt.Errorf("仓库地址格式不正确，应为 https://github.com/owner/repo")
	}
	return fmt.Sprintf("https://github.com/%s/%s", owner, name), nil
}

// createGitHubMetricSet 为产品创建 GitHub 指标。指标 Config 统一存
// {"repositoryUrl": ...}，与手动同步 / 定时同步 / 提醒变量读取的字段名一致。
// 历史实现创建时存的是裸 URL，导致「手动同步」解析不到仓库。
//
// wantTypes 是本次场景真正需要的指标类型；为空表示全部五类都建。按类型裁剪而不是
// 只留一个布尔开关，是因为不同场景关心的指标子集不同（发布日看 Star/Issue，
// 问题哨兵看 Issue/PR），共用一张全量表会让大屏上出现与场景无关的数字。
func (s *ScenarioService) createGitHubMetricSet(product *models.Product, repoURL string, wantTypes []string) ([]models.Metric, error) {
	configBytes, _ := json.Marshal(map[string]string{"repositoryUrl": repoURL})
	defs := []struct {
		Name        string
		Type        string
		Unit        string
		Description string
	}{
		{Name: "GitHub Stars", Type: "github_star", Unit: "个", Description: "GitHub 仓库的 Star 数量"},
		{Name: "GitHub Forks", Type: "github_fork", Unit: "个", Description: "GitHub 仓库的 Fork 数量"},
		{Name: "GitHub Issues", Type: "github_issue", Unit: "个", Description: "GitHub 仓库的开放 Issue 数量"},
		{Name: "GitHub Pull Requests", Type: "github_pr", Unit: "个", Description: "GitHub 仓库的开放 Pull Request 数量"},
		{Name: "GitHub Watchers", Type: "github_watch", Unit: "个", Description: "GitHub 仓库的 Watcher 数量"},
	}
	if len(wantTypes) > 0 {
		allowed := map[string]bool{}
		for _, t := range wantTypes {
			allowed[t] = true
		}
		kept := defs[:0]
		for _, def := range defs {
			if allowed[def.Type] {
				kept = append(kept, def)
			}
		}
		defs = kept
	}

	// 复用已有产品时只补缺失类型，避免重复点场景产生重复指标。
	var existing []models.Metric
	_ = database.DB.Where("product_id = ? AND type LIKE ?", product.ID, "github_%").Find(&existing).Error
	have := map[string]bool{}
	for _, m := range existing {
		have[m.Type] = true
	}

	metrics := make([]models.Metric, 0, len(defs))
	for _, def := range defs {
		if have[def.Type] {
			continue
		}
		metric := models.Metric{
			ProductID:   product.ID,
			Name:        def.Name,
			Type:        def.Type,
			Unit:        def.Unit,
			Description: def.Description,
			Enabled:     true,
			Config:      string(configBytes),
		}
		if err := s.metricService.CreateMetric(&metric); err != nil {
			return metrics, fmt.Errorf("创建指标 %s 失败: %v", def.Name, err)
		}
		metrics = append(metrics, metric)
	}
	return metrics, nil
}

// createAlert 创建一条提醒配置（复用同一套校验）。
func (s *ScenarioService) createAlert(metricID uint, name, alertType, audioFile, audioType, speechText, voiceType string, condition models.TriggerCondition, cooldown int) (*models.MetricAlert, error) {
	conditionJSON, _ := json.Marshal(condition)
	alert := &models.MetricAlert{
		MetricID:         metricID,
		Name:             name,
		AlertType:        alertType,
		Enabled:          true,
		TriggerCondition: string(conditionJSON),
		SpeechText:       speechText,
		AudioFile:        audioFile,
		AudioType:        audioType,
		VoiceType:        voiceType,
		CooldownMinutes:  cooldown,
	}
	if err := s.alertService.CreateAlert(alert); err != nil {
		return nil, err
	}
	return alert, nil
}

func (s *ScenarioService) applyGitHubScenario(userID, tenantID uint, key string, req ScenarioApplyRequest) (*ScenarioResult, error) {
	// 「星标微信提醒」场景：把 SendKey 折成一条只绑定 Star 指标的 Server 酱通知。
	if key == "github_star_wechat" {
		if err := req.applyWechatScenarioDefaults(); err != nil {
			return nil, err
		}
	}

	repoURL, err := normalizeGitHubRepo(req.GithubRepo)
	if err != nil {
		return nil, err
	}

	product, created, err := s.resolveScenarioProduct(userID, tenantID, req)
	if err != nil {
		return nil, err
	}
	// 复用已有产品时，也要把仓库写回去（用户可能只是先在场景里指定仓库）。
	if !created && strings.TrimSpace(req.GithubRepo) != "" && product.GithubRepo != repoURL {
		if err := s.productService.UpdateProduct(product.ID, product.Name, product.Description, repoURL, product.HomepageURL); err != nil {
			return nil, fmt.Errorf("更新产品仓库失败: %v", err)
		}
		product.GithubRepo = repoURL
	}

	result := &ScenarioResult{ProductID: product.ID, ProductName: product.Name}
	launchWatch := key == "github_launch_watch"
	issueSentry := key == "github_issue_sentry"

	// 「发布日看护」只看 Star 与 Issue；「问题哨兵」只看 Issue 与 PR；其余场景建全套。
	var wantTypes []string
	switch key {
	case "github_launch_watch":
		wantTypes = []string{"github_star", "github_issue"}
	case "github_issue_sentry":
		wantTypes = []string{"github_issue", "github_pr"}
	}
	metrics, err := s.createGitHubMetricSet(product, repoURL, wantTypes)
	if err != nil {
		result.Warnings = append(result.Warnings, err.Error())
		return result, nil
	}
	for _, m := range metrics {
		result.MetricIDs = append(result.MetricIDs, m.ID)
		result.MetricNames = append(result.MetricNames, m.Name)
	}

	var alerts []*models.MetricAlert
	for _, m := range metrics {
		switch m.Type {
		case "github_star":
			condition := models.TriggerCondition{Type: models.TriggerConditionTypeAny}
			cooldown := 0
			name := "星标增长庆祝"
			if launchWatch {
				condition = models.TriggerCondition{Type: models.TriggerConditionTypeAbsolute, Threshold: 10, Description: "Star 每涨 10 颗"}
				cooldown = 30
				name = "Star 每涨 10 颗"
			}
			// 「星标微信提醒」场景让大屏与微信共用同一个阈值与静默期，
			// 这样「大屏响」和「微信推」永远指向同一次增长。
			if key == "github_star_wechat" && req.starThreshold > 0 {
				condition = models.TriggerCondition{
					Type:        models.TriggerConditionTypeAbsolute,
					Threshold:   req.starThreshold,
					Description: fmt.Sprintf("Star 每涨 %s 颗", models.FormatChange(req.starThreshold)),
				}
				cooldown = req.WechatCooldownMinutes
				name = fmt.Sprintf("Star 每涨 %s 颗", models.FormatChange(req.starThreshold))
			}
			audioAlert, err := s.createAlert(m.ID, name, "audio", "builtin:gong", "builtin", "", "zh-CN-XiaoxiaoNeural", condition, cooldown)
			if err == nil {
				alerts = append(alerts, audioAlert)
			}
		case "github_issue":
			if launchWatch {
				alert, err := s.createAlert(m.ID, "Issue 增长提醒", "toast", "", "", "GitHub 新增了 Issue", "zh-CN-XiaoxiaoNeural",
					models.TriggerCondition{Type: models.TriggerConditionTypeDecrease}, 30)
				if err == nil {
					alerts = append(alerts, alert)
				}
			}
			if issueSentry {
				cooldown := parseCooldownMinutes(req.CooldownMinutesInput, 30)
				alert, err := s.createAlert(m.ID, "新 Issue 敲锣", "audio", "builtin:bell_church", "builtin", "", "zh-CN-XiaoxiaoNeural",
					models.TriggerCondition{Type: models.TriggerConditionTypeAny}, cooldown)
				if err == nil {
					alerts = append(alerts, alert)
				}
			}
		case "github_pr":
			if issueSentry {
				cooldown := parseCooldownMinutes(req.CooldownMinutesInput, 30)
				alert, err := s.createAlert(m.ID, "PR 合并播报", "speech", "", "builtin", "开放的 PR 降到 ${current_value}，又合并了一个！", "zh-CN-XiaoxiaoNeural",
					models.TriggerCondition{Type: models.TriggerConditionTypeDecrease}, cooldown)
				if err == nil {
					alerts = append(alerts, alert)
				}
			}
		}
	}

	// 语音播报与庆祝视觉是「星标庆祝」场景的默认动作，单独建成提醒，
	// 保证同一次变化能按「锣声 → 播报 → 庆祝」顺序执行。
	if !launchWatch && key != "github_star_wechat" {
		if starMetric := findMetricByType(metrics, "github_star"); starMetric != nil {
			speech, err := s.createAlert(starMetric.ID, "星标语音播报", "speech", "", "builtin", "${metric_name} 涨到了 ${current_value}，恭喜！", "zh-CN-XiaoxiaoNeural",
				models.TriggerCondition{Type: models.TriggerConditionTypeAny}, 0)
			if err == nil {
				alerts = append(alerts, speech)
			}
			visual, err := s.createAlert(starMetric.ID, "全屏庆祝", "visual", "", "celebrate", "", "zh-CN-XiaoxiaoNeural",
				models.TriggerCondition{Type: models.TriggerConditionTypeAny}, 0)
			if err == nil {
				alerts = append(alerts, visual)
			}
		}
	}

	for _, a := range alerts {
		result.AlertIDs = append(result.AlertIDs, a.ID)
		result.AlertNames = append(result.AlertNames, a.Name)
	}

	// 可选的外部通知：只有用户显式给了类型才创建，避免场景替用户做安全决定。
	if req.NotifyType != "" && req.NotifyConfig != "" {
		notification := &models.ProductNotification{
			ProductID:     product.ID,
			Name:          req.notifyNameOrDefault(),
			Type:          models.NotificationType(req.NotifyType),
			Enabled:       true,
			Config:        req.NotifyConfig,
			TriggerType:   models.TriggerTypeAnyChange,
			MaxRetries:    3,
			RetryInterval: 30,
		}
		if req.NotifyOnlyStars || key == "github_star_wechat" {
			if starMetric := findMetricByType(metrics, "github_star"); starMetric != nil {
				metricID := starMetric.ID
				notification.MetricID = &metricID
			}
			// 「有 Star 就推微信」不需要每条变化都推送，交给用户的静默期与阈值控制。
			notification.CooldownMinutes = req.WechatCooldownMinutes
		}
		if err := s.notificationSvc.CreateNotification(notification, userID); err != nil {
			result.Warnings = append(result.Warnings, "创建外部通知失败: "+err.Error())
		} else {
			result.NotificationIDs = append(result.NotificationIDs, notification.ID)
		}
	}

	result.WebhookURL = "/api/webhooks/github/" + product.WebhookToken
	result.DashboardURL = fmt.Sprintf("/products/%d/dashboard", product.ID)
	return result, nil
}

func (s *ScenarioService) applyCustomPushScenario(userID, tenantID uint, req ScenarioApplyRequest) (*ScenarioResult, error) {
	req.MetricName = strings.TrimSpace(req.MetricName)
	if req.MetricName == "" {
		return nil, errors.New("指标名称不能为空")
	}
	product, _, err := s.resolveScenarioProduct(userID, tenantID, req)
	if err != nil {
		return nil, err
	}
	result := &ScenarioResult{ProductID: product.ID, ProductName: product.Name}

	metricConfig, _ := json.Marshal(map[string]string{
		"mode": "push",
		// valueField 必须写：webhook 处理器按它从 body 里取数值，
		// 缺这个键会恒定返回「Value field not configured」，而场景结果卡片给出的
		// cURL 示例正是 {"value": 100}，两边必须对齐。
		"valueField":  "value",
		"description": "由场景创建的 Push 上报指标",
	})
	metric := &models.Metric{
		ProductID:   product.ID,
		Name:        req.MetricName,
		Type:        "http_api",
		Unit:        strings.TrimSpace(req.MetricUnit),
		Description: "通过 Webhook 推送数据",
		Enabled:     true,
		Config:      string(metricConfig),
	}
	// 走 CreateMetric 而不是直接 Create：push 模式由 service 生成 webhookUrl、
	// authToken 与 webhookToken 并写回 Config，这正是 cURL 示例要用的凭据。
	if err := s.metricService.CreateMetric(metric); err != nil {
		result.Warnings = append(result.Warnings, "创建指标失败: "+err.Error())
		return result, nil
	}
	result.MetricIDs = append(result.MetricIDs, metric.ID)
	result.MetricNames = append(result.MetricNames, metric.Name)

	var metricCfg map[string]interface{}
	if err := json.Unmarshal([]byte(metric.Config), &metricCfg); err == nil {
		if token, ok := metricCfg["webhookToken"].(string); ok {
			result.WebhookURL = "/api/webhooks/metrics/" + token
		}
		if token, ok := metricCfg["authToken"].(string); ok {
			result.AuthToken = token
		}
	}

	alert, err := s.createAlert(metric.ID, "增长庆祝", "audio", "builtin:gong", "builtin", "", "zh-CN-XiaoxiaoNeural",
		models.TriggerCondition{Type: models.TriggerConditionTypeAny}, 0)
	if err == nil {
		result.AlertIDs = append(result.AlertIDs, alert.ID)
		result.AlertNames = append(result.AlertNames, alert.Name)
	}

	result.DashboardURL = fmt.Sprintf("/products/%d/dashboard", product.ID)
	return result, nil
}

// applyHTTPPullScenario 创建「平台主动拉取」指标：指标 Config 为 mode=pull，
// 平台按 pullInterval 周期性请求 apiUrl，按 responseValuePath 取出数值后走统一的
// ReportMetric（因此同样会命中提醒与通知，和 Push 路径行为一致）。
func (s *ScenarioService) applyHTTPPullScenario(userID, tenantID uint, req ScenarioApplyRequest) (*ScenarioResult, error) {
	req.MetricName = strings.TrimSpace(req.MetricName)
	if req.MetricName == "" {
		return nil, errors.New("指标名称不能为空")
	}
	apiURL := strings.TrimSpace(req.APIURL)
	if apiURL == "" {
		return nil, errors.New("接口地址不能为空")
	}
	if !strings.HasPrefix(apiURL, "http://") && !strings.HasPrefix(apiURL, "https://") {
		return nil, errors.New("接口地址必须以 http:// 或 https:// 开头")
	}
	valuePath := strings.TrimSpace(req.ResponseValuePath)
	if valuePath == "" {
		return nil, errors.New("取值字段不能为空")
	}
	interval := normalizePullInterval(req.PullInterval)

	product, _, err := s.resolveScenarioProduct(userID, tenantID, req)
	if err != nil {
		return nil, err
	}
	result := &ScenarioResult{ProductID: product.ID, ProductName: product.Name}

	cfg := map[string]interface{}{
		"mode":              "pull",
		"apiUrl":            apiURL,
		"responseValuePath": valuePath,
		"pullInterval":      interval,
	}
	if header := strings.TrimSpace(req.AuthHeader); header != "" {
		// 形如 "Authorization: Bearer xxx"：只取第一个冒号前的头名，避免把整串当头名。
		name, value, ok := strings.Cut(header, ":")
		if ok && strings.TrimSpace(name) != "" {
			cfg["headers"] = map[string]string{strings.TrimSpace(name): strings.TrimSpace(value)}
		}
	}
	metricConfig, _ := json.Marshal(cfg)
	metric := &models.Metric{
		ProductID:   product.ID,
		Name:        req.MetricName,
		Type:        "http_api",
		Unit:        strings.TrimSpace(req.MetricUnit),
		Description: "由场景创建的 HTTP 拉取指标",
		Enabled:     true,
		Config:      string(metricConfig),
	}
	// CreateMetric 对 mode!=push 的配置只做 SSRF 校验、不生成推送凭据；
	// 定时任务侧由 scheduled_task_service 按 pullInterval 建任务。
	if err := s.metricService.CreateMetric(metric); err != nil {
		result.Warnings = append(result.Warnings, "创建指标失败: "+err.Error())
		return result, nil
	}
	result.MetricIDs = append(result.MetricIDs, metric.ID)
	result.MetricNames = append(result.MetricNames, metric.Name)

	alert, err := s.createAlert(metric.ID, "增长庆祝", "audio", "builtin:chime", "builtin", "", "zh-CN-XiaoxiaoNeural",
		models.TriggerCondition{Type: models.TriggerConditionTypeAny}, 0)
	if err == nil {
		result.AlertIDs = append(result.AlertIDs, alert.ID)
		result.AlertNames = append(result.AlertNames, alert.Name)
	}

	result.DashboardURL = fmt.Sprintf("/products/%d/dashboard", product.ID)
	return result, nil
}

// normalizePullInterval 归一化拉取间隔；无法解析时回落到 5 分钟。
// 这里的形态需要与 HttpPullService.ParsePullInterval 一致（如 5min / 1hour）。
func normalizePullInterval(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "5min"
	}
	if _, err := NewHttpPullService().ParsePullInterval(raw); err != nil {
		return "5min"
	}
	return raw
}

// parseCooldownMinutes 解析「分钟」输入；非法或负数时回落到 fallback。
func parseCooldownMinutes(raw string, fallback int) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 0 {
		return fallback
	}
	return v
}

// notifyNameOrDefault 优先使用调用方指定的名称，否则按渠道给一个默认名。
func (req *ScenarioApplyRequest) notifyNameOrDefault() string {
	if strings.TrimSpace(req.NotifyName) != "" {
		return req.NotifyName
	}
	return scenarioNotificationName(req.NotifyType)
}

// scenarioNotificationName 给场景创建的通知一个能看懂的名字。
func scenarioNotificationName(notifyType string) string {
	switch models.NotificationType(notifyType) {
	case models.NotificationTypeServerChan:
		return "星标微信推送"
	case models.NotificationTypeWorkWechat:
		return "星标企业微信推送"
	case models.NotificationTypeDingTalk:
		return "星标钉钉推送"
	case models.NotificationTypeFeishu:
		return "星标飞书推送"
	default:
		return "星标外部通知"
	}
}

func findMetricByType(metrics []models.Metric, metricType string) *models.Metric {
	for i := range metrics {
		if metrics[i].Type == metricType {
			return &metrics[i]
		}
	}
	return nil
}
