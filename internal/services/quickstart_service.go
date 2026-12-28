package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// QuickstartService 把「第一次接入」压成一次调用。
//
// 为什么需要它：产品已经能把任意数字接进大屏、涨了当场响、坏了会告诉你，
// 但这些能力都埋在「建产品 → 建指标 → 写上报 Token → 建提醒 → 打开大屏」五步里。
// 新用户走完五步仍然听不到任何声音——因为第一步数字还没进来。产品价值在
// 第 5 分钟后才出现，而新用户在 90 秒内就决定了要不要继续。
//
// 所以这里只收两样东西：一个名字、一个数字。一次调用建好
// 产品 + 成员 + 指标 + 提醒 + 浏览器推送渠道，并用**正式上报链路**
// （MetricService.ReportMetric，与 GitHub 同步/webhook 完全同一条路）
// 写进第一条真实数据，于是「第一次响」不是预览，是真实事件、真实落库、真实广播。
//
// 设计取舍：
//   - 不新增第二套「求值 → 建事件 → 广播」实现：全部复用 ReportMetric，
//     保证试响与线上同步的结论永远一致。
//   - 第一次变化用「基准 0 → 当前值」：没有历史数据时 Change 会被算成 0，
//     提醒永远不命中，「第一次响」就落空。基准报告让真实历史里多一个明确的
//     0 起点（曲线上看就是从 0 起），且数值为 0 时自动跳过（0→0 不是变化）。
//   - 浏览器推送渠道只建不连：它的发送动作本来就在前端本地执行，
//     服务端建一条 enabled 的配置即可，不会向任何第三方发出请求。
type QuickstartService struct {
	db *gorm.DB
}

// NewQuickstartService 用全局数据库创建。
func NewQuickstartService() *QuickstartService {
	return NewQuickstartServiceWithDB(database.DB)
}

// NewQuickstartServiceWithDB 用指定数据库创建（测试用）。
func NewQuickstartServiceWithDB(db *gorm.DB) *QuickstartService {
	return &QuickstartService{db: db}
}

// QuickstartRequest 是新用户能提供的最小输入。
type QuickstartRequest struct {
	// Name 会同时用作产品名与指标名（只给一个名字，别再让用户起第二个）。
	Name string `json:"name" binding:"required"`
	// Value 是这一刻的真实数字。0 合法：很多指标从 0 起。
	Value float64 `json:"value"`
}

// QuickstartResult 是一次性建好之后的全部「下一步」。
type QuickstartResult struct {
	ProductID uint `json:"product_id"`
	MetricID  uint `json:"metric_id"`
	AlertID   uint `json:"alert_id"`
	// NotificationID 是自动建的浏览器推送渠道（0 表示创建失败，不阻断主流程）。
	NotificationID uint `json:"notification_id"`
	// WebhookURL / AuthToken 是这台指标的推送入口；用户想接自己的数据源时用它。
	WebhookURL string `json:"webhook_url"`
	AuthToken  string `json:"auth_token"`

	DashboardURL  string `json:"dashboard_url"`
	ShareURL      string `json:"share_url"`
	BadgeURL      string `json:"badge_url"`
	BadgeMarkdown string `json:"badge_markdown"`

	MetricName   string  `json:"metric_name"`
	CurrentValue float64 `json:"current_value"`
	Unit         string  `json:"unit"`

	// Ring 描述「刚刚真响的那一次」。为 nil 表示没能响（仍然建好了全部东西）。
	Ring *QuickstartRing `json:"ring,omitempty"`
	// Warnings 记录不影响主流程的降级（例如没配前端地址时分享链接为空）。
	Warnings []string `json:"warnings,omitempty"`
}

// QuickstartRing 是第一次响的事实，前端据此播声音、显示「刚刚响了一次」。
type QuickstartRing struct {
	AlreadySounded bool `json:"already_sounded"`
	// AlertName 是命中的那条提醒名（与 ScreenEvent.TriggerDetail 里的 fired 一致）。
	AlertName string `json:"alert_name"`
	// EventID 是真实落库的大屏事件 ID，前端可据此查事件详情。
	EventID uint `json:"event_id"`
	// Sound 是本次要播的音频引用（内置音效 ID 或 URL）。
	Sound    string  `json:"sound,omitempty"`
	Speech   string  `json:"speech,omitempty"`
	OldValue float64 `json:"old_value"`
	NewValue float64 `json:"new_value"`
}

// quickstartAlertName 是自动建的提醒名。事件详情/收件箱用它解释「这次为什么响」。
const quickstartAlertName = "数值上涨就响"

// quickstartCooldownMinutes 默认静默期：避免同一指标高频同步时反复响，
// 又不至于让第一次之后的真实增长被憋太久。
const quickstartCooldownMinutes = 10

func (s *QuickstartService) dbOrGlobal() *gorm.DB {
	if s.db != nil {
		return s.db
	}
	return database.DB
}

// Start 一次建好全部东西，并让「第一次响」真实发生。
// 产品与指标在同一事务里落库；「响」在事务之外走正式上报链路，
// 因为上报链路自己会广播与扇出，不应被一个可能回滚的事务包住。
func (s *QuickstartService) Start(userID uint, req QuickstartRequest) (*QuickstartResult, error) {
	db := s.dbOrGlobal()
	if db == nil {
		return nil, errors.New("quickstart: database not ready")
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, errors.New("请给这个数字起个名字")
	}
	// 名字同时当产品名与指标名：太长会把大屏标题撑破，截到 60 字。
	if len([]rune(name)) > 60 {
		name = string([]rune(name)[:60])
	}

	var (
		product models.Product
		metric  models.Metric
		alert   models.MetricAlert
		res     = &QuickstartResult{}
	)

	// 事务里建「结构」：产品 + 成员 + 指标 + 提醒。中途任何一步失败都不留半成品。
	err := db.Transaction(func(tx *gorm.DB) error {
		// 描述留空：它会原样出现在对外分享页的副标题上，「90 秒上手创建」这类
		// 内部说法不该出现在给客户/老板看的页面里。
		product = models.Product{Name: name, OwnerID: userID}
		// WebhookToken 在这里显式生成：数据库列是 unique，必须走服务层，
		// 不能留给 GORM 默认值（为空时会撞唯一索引）。
		if product.WebhookToken == "" {
			token, err := generateWebhookToken()
			if err != nil {
				return fmt.Errorf("生成推送 Token 失败: %w", err)
			}
			product.WebhookToken = token
		}
		if err := tx.Create(&product).Error; err != nil {
			return fmt.Errorf("创建产品失败: %w", err)
		}
		if err := tx.Create(&models.ProductMember{
			ProductID: product.ID, UserID: userID, Role: "owner",
		}).Error; err != nil {
			return fmt.Errorf("加入团队成员失败: %w", err)
		}

		metric = models.Metric{
			ProductID: product.ID,
			Name:      name,
			Type:      "http_api",
			Enabled:   true,
			// 推送入口要能真的收数：/api/webhooks/metrics/:token 只认 http_api 类型里
			// config.mode=push 且 valueField 已配置的指标（历史约定），不是任意类型都收。
			// apiUrl 留空 + mode=push，定时拉取任务会自动跳过，只等你推。
			Config: fmt.Sprintf(`{"mode":"push","valueField":"value","webhookToken":%q,"authToken":%q}`,
				product.WebhookToken, product.WebhookToken),
		}
		if err := tx.Create(&metric).Error; err != nil {
			return fmt.Errorf("创建指标失败: %w", err)
		}

		condition, err := json.Marshal(models.TriggerCondition{
			Type:        models.TriggerConditionTypeAny,
			Description: "任意一次上涨",
		})
		if err != nil {
			return err
		}
		alert = models.MetricAlert{
			MetricID:         metric.ID,
			Name:             quickstartAlertName,
			AlertType:        "audio",
			Enabled:          true,
			TriggerCondition: string(condition),
			// 锣声是「把数字变成现场」最直接的那一下，也是首页文案「让每一个增长，都有回声」的原型。
			AudioFile:       "builtin:gong",
			AudioType:       "builtin",
			CooldownMinutes: quickstartCooldownMinutes,
		}
		if err := tx.Create(&alert).Error; err != nil {
			return fmt.Errorf("创建提醒失败: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	res.ProductID = product.ID
	res.MetricID = metric.ID
	res.AlertID = alert.ID
	res.MetricName = metric.Name
	res.Unit = metric.Unit
	res.CurrentValue = req.Value

	// 浏览器推送渠道：只建配置，不连第三方；建失败不阻断（大屏已经能响）。
	note := models.ProductNotification{
		ProductID:   product.ID,
		Name:        "浏览器推送",
		Type:        models.NotificationTypeBrowserPush,
		Enabled:     true,
		Config:      "{}",
		Description: "90 秒上手自动创建：大屏与浏览器提醒",
		TriggerType: models.TriggerTypeAnyChange,
	}
	if err := db.Create(&note).Error; err == nil {
		res.NotificationID = note.ID
	}

	// 真实的第一次响：走正式上报链路。
	res.Ring = s.soundFirstRing(db, userID, &product, &metric, req.Value)

	res.DashboardURL, res.ShareURL, res.BadgeURL = quickstartURLs(product.ID)
	res.BadgeMarkdown = fmt.Sprintf("![%s](%s)", res.MetricName, res.BadgeURL)
	res.WebhookURL = fmt.Sprintf("/api/webhooks/metrics/%s", product.WebhookToken)
	res.AuthToken = product.WebhookToken

	if res.DashboardURL == "" {
		res.Warnings = append(res.Warnings, "未配置 FRONTEND_URL，分享/大屏链接暂为空；配置后自动带上")
	}
	return res, nil
}

// soundFirstRing 用正式上报链路把「第一次响」变成真事件。
//
// 顺序很关键：先写一条 0 基准报告（只有一个指标、数值为 0 时跳过），
// 再上报真实值。这样 ReportMetric 算出的 Change 就是「从 0 到当前值」，
// 「任意上涨就响」必然命中，且落库 / 大屏事件 / WebSocket / 通知扇出
// 全部与线上同步是同一条代码路径——这不是 dry-run 预览。
func (s *QuickstartService) soundFirstRing(db *gorm.DB, userID uint, product *models.Product, metric *models.Metric, value float64) *QuickstartRing {
	ms := NewMetricService()
	now := time.Now()
	if value != 0 {
		baseline := &models.MetricReport{
			MetricID:  metric.ID,
			ProductID: product.ID,
			UserID:    userID,
			Value:     0,
			Change:    0,
			Message:   "起点",
			CreatedAt: now,
			UpdatedAt: now,
		}
		if err := db.Create(baseline).Error; err != nil {
			return nil
		}
	}

	// 数值为 0 时不能伪造「涨了 0」：那条报告会变成一条 change=0 的假事件。
	// 如实返回「这次没响（数字还是 0）」，让前端说「先填一个数，下次上涨就响」。
	if value == 0 {
		return &QuickstartRing{AlreadySounded: false, OldValue: 0, NewValue: 0}
	}

	report := &models.MetricReport{
		MetricID:  metric.ID,
		ProductID: product.ID,
		UserID:    userID,
		Value:     value,
		Change:    value,
		Message:   "第一次上报",
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := ms.ReportMetric(report); err != nil {
		return nil
	}

	// 从刚建的事件里取事实，而不是自己另算一份：前端展示的必须与事件表一致。
	var event models.ScreenEvent
	if err := db.Where("product_id = ? AND metric_id = ?", product.ID, metric.ID).
		Order("id DESC").First(&event).Error; err != nil {
		return nil
	}

	ring := &QuickstartRing{
		AlreadySounded: true,
		AlertName:      quickstartAlertName,
		EventID:        event.ID,
		OldValue:       event.OldValue,
		NewValue:       event.NewValue,
	}

	var detail models.TriggerOutcome
	if event.TriggerDetail != "" {
		_ = json.Unmarshal([]byte(event.TriggerDetail), &detail)
	}
	// 没命中（数值为 0 等）就如实说没响，不要编一个「已响」。
	if detail.Status != models.TriggerStatusFired || len(detail.Fired) == 0 {
		ring.AlreadySounded = false
		ring.AlertName = ""
		return ring
	}
	ring.AlertName = detail.Fired[0]

	var actions []models.ClientAction
	if event.ActionsJSON != "" {
		_ = json.Unmarshal([]byte(event.ActionsJSON), &actions)
	}
	for _, action := range actions {
		switch action.Kind {
		case models.ClientActionSound:
			if ring.Sound == "" {
				switch action.Audio.Kind {
				case "builtin":
					// AudioRef.ID 历史上有两种写法：裸 id（gong）与已带前缀的
					// builtin:gong。统一成带前缀的完整写法，别拼出 builtin:builtin:gong。
					ring.Sound = models.NormalizeBuiltinSoundID(action.Audio.ID)
				case "legacy":
					ring.Sound = action.Audio.URL
				case "custom":
					ring.Sound = "/api/audio-files/" + action.Audio.ID
				}
			}
		case models.ClientActionSpeech:
			if ring.Speech == "" {
				ring.Speech = action.Text
			}
		}
	}
	return ring
}

// quickstartURLs 拼出三个对外地址。基址取 FRONTEND_URL（与登录回跳同一套配置），
// 未配置时返回空串而不是写死 localhost——写死的链接在群里点不开。
func quickstartURLs(productID uint) (dashboardURL, shareURL, badgeURL string) {
	base := frontendBaseURL()
	if base == "" {
		return "", "", ""
	}
	dashboardURL = fmt.Sprintf("%s/products/%d/dashboard", base, productID)
	shareURL = ShareURL(base, productID)
	badgeURL = badgeAPIBase() + fmt.Sprintf("/api/products/%d/share/badge.svg", productID)
	return dashboardURL, shareURL, badgeURL
}

// badgeAPIBase 是 badge 的 API 基址：优先 PUBLIC_BASE_URL（对外可达），
// 否则退回前端基址（同域部署时 /api 也通），都没有时用相对路径。
func badgeAPIBase() string {
	if base := publicBaseURL(); base != "" {
		return base
	}
	return frontendBaseURL()
}

// publicBaseURL 取本服务对外地址（与 OAuth redirect_uri 同一套配置）。
func publicBaseURL() string {
	if u := strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_BASE_URL")), "/"); u != "" {
		return u
	}
	if config.AppConfig != nil {
		if u := strings.TrimRight(strings.TrimSpace(config.AppConfig.PublicBaseURL), "/"); u != "" {
			return u
		}
	}
	return ""
}

// quickstartBadgeValue 把当前值格式化成千分位整数/一位小数，badge 上不出现裸浮点数。
func quickstartBadgeValue(v float64, unit string) string {
	out := models.FormatMilestoneNumber(v)
	if unit != "" {
		out += " " + unit
	}
	return out
}

// Badge 生成嵌入用的 SVG 徽章：一个产品名 + 当前值。
//
// 为什么是 SVG 而不是 shield 式图片：用户把它贴进 README/落地页时不想被
// 第三方图片服务跟踪，也不该为一次渲染付一次外部请求。这里直接返回
// 一个自包含、可缓存的 SVG，颜色与字号写死，任意页面都能用 <img> 引入。
func (s *QuickstartService) Badge(productID uint) (string, error) {
	return renderBadgeSVG(s.dbOrGlobal(), productID)
}

// renderBadgeSVG 是可被 handler 与测试直接调用的纯函数版本。
func renderBadgeSVG(db *gorm.DB, productID uint) (string, error) {
	if db == nil {
		return "", errors.New("badge: database not ready")
	}
	var product models.Product
	if err := db.Select("id", "name").First(&product, productID).Error; err != nil {
		return "", err
	}

	var metric models.Metric
	var latest models.MetricReport
	if err := db.Where("product_id = ? AND enabled = ?", productID, true).
		Order("id ASC").First(&metric).Error; err == nil {
		_ = db.Where("metric_id = ?", metric.ID).
			Order("created_at DESC, id DESC").First(&latest).Error
	}

	label := "暂无数据"
	if metric.ID != 0 {
		label = quickstartBadgeValue(latest.Value, metric.Unit)
	}
	return buildBadgeSVG(product.Name, label), nil
}

// buildBadgeSVG 拼出 SVG 文本。所有用户可控文本都走 escapeXML，
// 否则产品名里的 & < > 会直接把徽章弄成破图。
func buildBadgeSVG(name, value string) string {
	// 宽度按字符数粗算：中文按 2 个单位、ASCII 按 1 个，避免长名字被裁掉。
	wName := textUnits(name)
	wValue := textUnits(value)
	left := 12 + float64(wName)*6.6 + 12
	right := 12 + float64(wValue)*6.6 + 12
	width := int(left + right)
	if width < 120 {
		width = 120
	}
	const height = 24
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" role="img" aria-label="%s: %s">
  <title>%s: %s</title>
  <rect width="%d" height="%d" rx="6" fill="#1f2430"/>
  <rect x="%.2f" width="%.2f" height="%d" rx="6" fill="#2f7d32"/>
  <text x="12" y="16" font-family="-apple-system,BlinkMacSystemFont,Segoe UI,Helvetica,Arial,sans-serif" font-size="12" fill="#e8eaed">%s</text>
  <text x="%.2f" y="16" font-family="-apple-system,BlinkMacSystemFont,Segoe UI,Helvetica,Arial,sans-serif" font-size="12" font-weight="600" fill="#ffffff">%s</text>
</svg>`, width, height,
		escapeXML(name), escapeXML(value),
		escapeXML(name), escapeXML(value),
		width, height,
		left, right, height,
		escapeXML(name),
		left+12, escapeXML(value))
}

// textUnits 估算文本宽度单位：CJK 记 2，其余记 1。
func textUnits(s string) int {
	units := 0
	for _, r := range s {
		if r > 0x2E80 {
			units += 2
		} else {
			units++
		}
	}
	return units
}

// escapeXML 转义 XML 文本节点里的五个特殊字符。
func escapeXML(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	return r.Replace(s)
}
