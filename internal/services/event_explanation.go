package services

import (
	"encoding/json"
	"strings"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// EventExplainer 把事件的触发判定（TriggerOutcome）翻译成一句人话。
//
// 现状：事件详情只给 status=fired / cooldown / not_matched 这类英文判定位，
// 用户要理解「这次为什么响 / 为什么没响」得去问 AI（路径还很深）。
// 但判定所需的全部信息（命中哪条提醒、被哪条静默期挡下、阈值多少、实际变化多少）
// 都已经在库里，**根本不需要模型**——纯规则就能给出一句准确、可解释的结论。
//
// 取舍：
//   - 返回结构化 Code + Params，而不是拼好的中文句子。后端不该硬编码中文
//     （项目有 i18n 硬编码检查），前端按 Code 渲染中文/英文；同一份数据也能被
//
// AI 助手直接引用，不需要再解析自然语言。
//   - 解释只读、不写：任何一次查询都会得到与当时一致的解释（幂等）。
//
// 这是产品最不可被 GitHub Actions 替代的能力之一：Actions 不会回答「我为什么没通知你」。
type EventExplainer struct {
	db *gorm.DB
}

// NewEventExplainer 使用全局数据库。
func NewEventExplainer() *EventExplainer {
	return NewEventExplainerWithDB(database.DB)
}

// NewEventExplainerWithDB 使用指定数据库（测试用）。
func NewEventExplainerWithDB(db *gorm.DB) *EventExplainer {
	return &EventExplainer{db: db}
}

// EventExplanation 一条事件触发结果的机器可读解释。
//
// Code 是稳定契约（前端与 AI 都按它分支），Params 是填充模板用的数值。
// 前端渲染成「命中提醒「XX」，已推送到 2 个渠道」，英文用户得到对应英文句子。
type EventExplanation struct {
	Code string `json:"code"`
	// Status 原始判定位，保留给旧调用方与调试。
	Status string `json:"status"`
	// Params 模板参数：提醒名、条数、阈值、实际值、恢复时间等。
	Params map[string]interface{} `json:"params,omitempty"`
}

// 解释结果的 Code 常量（与前端渲染表一一对应）。
const (
	// ExplanationFired 命中并已下发动作。
	ExplanationFired = "fired"
	// ExplanationCooldown 命中但被静默期抑制，未下发。
	ExplanationCooldown = "cooldown"
	// ExplanationNotMatched 配了提醒但都没命中本次变化。
	ExplanationNotMatched = "not_matched"
	// ExplanationNoAlerts 一条提醒都没配，用指标名兜底/保持安静。
	ExplanationNoAlerts = "no_alerts"
	// ExplanationConfigError 读取提醒配置失败。
	ExplanationConfigError = "config_error"
	// ExplanationMilestone 命中且跨过里程碑/目标（fired 的加强版，带 milestone 数值）。
	ExplanationMilestone = "milestone"
	// ExplanationQuietHours 命中但处于夜间勿扰窗口，消息被推迟到窗口结束补发。
	// 与 ExplanationCooldown 的分界是用户最关心的一点：「会补发」还是「不发了」。
	ExplanationQuietHours = "quiet_hours"
)

// Explain 为一条已落库的事件生成解释。
//
// 判定摘要缺失（历史事件、或创建时没传 outcome）时返回 nil——不猜测，
// 前端据此隐藏解释行，而不是显示一句可能错误的话。
func (e *EventExplainer) Explain(event *models.ScreenEvent) *EventExplanation {
	if event == nil || strings.TrimSpace(event.TriggerDetail) == "" {
		return nil
	}
	var outcome models.TriggerOutcome
	if err := json.Unmarshal([]byte(event.TriggerDetail), &outcome); err != nil {
		return nil
	}
	if outcome.Status == "" {
		return nil
	}
	return e.explainFromOutcome(&outcome, event)
}

func (e *EventExplainer) explainFromOutcome(outcome *models.TriggerOutcome, event *models.ScreenEvent) *EventExplanation {
	params := map[string]interface{}{
		"evaluated":    outcome.Evaluated,
		"action_count": outcome.ActionCount,
	}
	if event != nil {
		params["old_value"] = event.OldValue
		params["new_value"] = event.NewValue
		params["change"] = event.Change
	}
	if len(outcome.Fired) > 0 {
		params["fired"] = outcome.Fired
	}
	if len(outcome.Suppressed) > 0 {
		params["suppressed"] = outcome.Suppressed
	}
	if len(outcome.NotMatched) > 0 {
		params["not_matched"] = outcome.NotMatched
	}
	if len(outcome.NotMatchedReasons) > 0 {
		params["not_matched_reasons"] = outcome.NotMatchedReasons
	}

	switch outcome.Status {
	case models.TriggerStatusFired:
		// 里程碑：命中且带 milestone 数值时升级为「突破 N」的解释。
		if outcome.Milestone > 0 {
			params["milestone"] = models.FormatMilestoneNumber(outcome.Milestone)
			code := ExplanationMilestone
			if len(outcome.Fired) > 0 {
				params["alert_name"] = outcome.Fired[0]
			}
			params["milestone_raw"] = outcome.Milestone
			return &EventExplanation{Code: code, Status: outcome.Status, Params: params}
		}
		if len(outcome.Fired) > 0 {
			params["alert_name"] = outcome.Fired[0]
		}
		return &EventExplanation{Code: ExplanationFired, Status: outcome.Status, Params: params}

	case models.TriggerStatusCooldown:
		// 静默期抑制：附带「何时恢复」，这才是用户真正想问的。
		if len(outcome.SuppressedUntil) > 0 && len(outcome.Suppressed) > 0 {
			if until, ok := outcome.SuppressedUntil[outcome.Suppressed[0]]; ok {
				params["resume_at"] = until.Format("15:04")
				params["resume_at_full"] = until.Format("2006-01-02 15:04")
			}
		}
		if len(outcome.Suppressed) > 0 {
			params["alert_name"] = outcome.Suppressed[0]
		}
		return &EventExplanation{Code: ExplanationCooldown, Status: outcome.Status, Params: params}

	case models.TriggerStatusQuietHours:
		// 夜间勿扰：说清「谁被推迟、什么时候补发」。用户早上看到补发的消息，
		// 翻这条事件时要能对上。
		if len(outcome.QuietHoursChannels) > 0 {
			params["quiet_hours_channels"] = outcome.QuietHoursChannels
			params["channel_count"] = len(outcome.QuietHoursChannels)
		}
		if outcome.ResumeAt != nil {
			params["resume_at"] = outcome.ResumeAt.Format("15:04")
			params["resume_at_full"] = outcome.ResumeAt.Format("2006-01-02 15:04")
		}
		return &EventExplanation{Code: ExplanationQuietHours, Status: outcome.Status, Params: params}

	case models.TriggerStatusNotMatched:
		return &EventExplanation{Code: ExplanationNotMatched, Status: outcome.Status, Params: params}

	case models.TriggerStatusFallback:
		return &EventExplanation{Code: ExplanationNoAlerts, Status: outcome.Status, Params: params}

	case models.TriggerStatusConfigError:
		return &EventExplanation{Code: ExplanationConfigError, Status: outcome.Status, Params: params}
	}
	return nil
}

// ExplainDetail 是「为什么没响」的逐条依据：把 NotMatchedReasons 拼成
// 「「星标每涨 100」：变化量未达阈值」这种可读条目，供事件详情展开。
// 返回的仍是结构化数据（提醒名 + 原因码/中英文原文），渲染交前端。
func (e *EventExplainer) ExplainDetail(event *models.ScreenEvent) []ExplainItem {
	if event == nil || strings.TrimSpace(event.TriggerDetail) == "" {
		return nil
	}
	var outcome models.TriggerOutcome
	if err := json.Unmarshal([]byte(event.TriggerDetail), &outcome); err != nil {
		return nil
	}
	items := make([]ExplainItem, 0, len(outcome.NotMatched)+len(outcome.Suppressed)+len(outcome.QuietHoursChannels))
	for _, name := range outcome.NotMatched {
		reason := outcome.NotMatchedReasons[name]
		item := ExplainItem{AlertName: name, Kind: "not_matched", ReasonCode: reason.Code, Reason: reason.Text}
		items = append(items, item)
	}
	for _, name := range outcome.Suppressed {
		item := ExplainItem{AlertName: name, Kind: "cooldown"}
		if until, ok := outcome.SuppressedUntil[name]; ok {
			item.ResumeAt = until.Format("15:04")
		}
		items = append(items, item)
	}
	// 夜间勿扰的渠道逐条列出：与 cooldown 混在同一段里会让用户以为它们也不发了。
	for _, name := range outcome.QuietHoursChannels {
		item := ExplainItem{AlertName: name, Kind: "quiet_hours"}
		if outcome.ResumeAt != nil {
			item.ResumeAt = outcome.ResumeAt.Format("15:04")
		}
		items = append(items, item)
	}
	return items
}

// ExplainItem 一条提醒的「为什么没响」依据。
type ExplainItem struct {
	AlertName  string `json:"alert_name"`
	Kind       string `json:"kind"`                  // not_matched / cooldown / quiet_hours
	ReasonCode string `json:"reason_code,omitempty"` // 稳定代码，前端按它本地化
	Reason     string `json:"reason,omitempty"`      // 原因原文（中文，供 AI/日志）
	ResumeAt   string `json:"resume_at,omitempty"`
}

// EventView 事件 + 人话解释。事件列表、收件箱、详情都返回这个形态：
// 原有字段一个不少（内嵌 ScreenEvent），只多出 explanation / explanation_items
// 与 anomaly（这次变化相对历史算大还是算小）。
//
// 不把解释写回事件表：解释是「对已有判定字段的派生视图」，随 TriggerDetail
// 一起变化，存两份会不同步（改了口径还得回填历史数据）。
type EventView struct {
	models.ScreenEvent
	Explanation      *EventExplanation `json:"explanation,omitempty"`
	ExplanationItems []ExplainItem     `json:"explanation_items,omitempty"`
	// Anomaly 本次变化相对该指标历史典型变化的放大倍数（只对正向变化有意义）。
	// nil 表示无法判断（没有指标或查询失败），前端隐藏这一行。
	Anomaly *Anomaly `json:"anomaly,omitempty"`
}

// BuildEventViews 给一批事件附上解释（同一实例复用，避免每条事件新建服务）。
func (e *EventExplainer) BuildEventViews(events []models.ScreenEvent) []EventView {
	out := make([]EventView, 0, len(events))
	for i := range events {
		out = append(out, e.viewOf(&events[i]))
	}
	return out
}

// InboxEventView 收件箱事件：跨产品事件 + 产品名 + 人话解释。
type InboxEventView struct {
	CrossProductUnreadEvent
	Explanation      *EventExplanation `json:"explanation,omitempty"`
	ExplanationItems []ExplainItem     `json:"explanation_items,omitempty"`
	Anomaly          *Anomaly          `json:"anomaly,omitempty"`
}

// BuildInboxViews 给收件箱事件批量附上解释。
func (e *EventExplainer) BuildInboxViews(rows []CrossProductUnreadEvent) []InboxEventView {
	out := make([]InboxEventView, 0, len(rows))
	for i := range rows {
		ev := &rows[i].ScreenEvent
		out = append(out, InboxEventView{
			CrossProductUnreadEvent: rows[i],
			Explanation:             e.Explain(ev),
			ExplanationItems:        e.ExplainDetail(ev),
			Anomaly:                 e.explainAnomaly(ev),
		})
	}
	return out
}

// ViewOf 单条事件的视图（事件详情接口用）。
func (e *EventExplainer) ViewOf(event *models.ScreenEvent) EventView {
	return e.viewOf(event)
}

func (e *EventExplainer) viewOf(event *models.ScreenEvent) EventView {
	return EventView{
		ScreenEvent:      *event,
		Explanation:      e.Explain(event),
		ExplanationItems: e.ExplainDetail(event),
		Anomaly:          e.explainAnomaly(event),
	}
}

// explainAnomaly 用同一条数据库连接算异常结论。
//
// 复用 EventExplainer 的 db 而不是新建 AnomalyService：事件列表一次要渲染几十条，
// 每条各建服务会重复拿连接；也保证「解释」与「异常」永远看同一份数据快照。
func (e *EventExplainer) explainAnomaly(event *models.ScreenEvent) *Anomaly {
	if e == nil || event == nil {
		return nil
	}
	svc := NewAnomalyServiceWithDB(e.db)
	return svc.BuildAnomaly(event)
}
