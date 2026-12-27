package services

// 进阶清单：上手检查表回答「怎么让锣响第一次」，这张清单回答「响过之后怎么让它更聪明」。
//
// 为什么需要它：新用户把产品/指标/提醒/渠道配好、听过第一声锣之后，检查表就收起来了。
// 但真正决定长期价值的是下一步的四件事——静默期（别刷屏）、里程碑档位（只在大数上响）、
// 目标值（知道还差多少）、多指标对比（一张卡看全盘）。这些以前只在体检里零星出现，
// 而且建议层直接把静默期这一条丢弃了（零静默期属于「体验问题」，被当成与今天无关）。
//
// 设计取舍（与上手检查表同一条原则）：
//   - 只读、不落库：每一步完成与否都由既有配置推导，不额外记「已完成」标记；
//   - 一次只催一件事：清单给全四步，但 NextStep 只给第一个未完成的，避免四件事一起说；
//   - 事实同源：静默期那一步直接消费体检的 zero_cooldown issue（同一份数据里已经有
//     产品/指标/提醒三级的 ID 与修复路径），不另写一套「什么算零静默期」的判定；
//   - 全部完成时给 all_configured 而不是空数组：空态在页面上等于「坏了」。

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// 进阶步骤码（稳定机器码，前端据此本地化）。
const (
	AdvanceStepCooldown  = "quiet_period"   // 给提醒加静默期
	AdvanceStepMilestone = "milestone_tier" // 加里程碑档位
	AdvanceStepTarget    = "target_value"   // 给指标设目标
	AdvanceStepCompare   = "compare_widget" // 加多指标对比卡
)

// 清单整体状态。
const (
	AdvanceChecklistNoProducts    = "no_products"    // 还没有产品，无从进阶
	AdvanceChecklistAllConfigured = "all_configured" // 四步都完成了
	AdvanceChecklistHasNext       = "has_next"       // 还有下一步
)

// advanceStepOrder 是固定顺序：先别刷屏，再让响声有意义，再给方向，最后给全盘。
var advanceStepOrder = []string{
	AdvanceStepCooldown,
	AdvanceStepMilestone,
	AdvanceStepTarget,
	AdvanceStepCompare,
}

// AdvanceStep 是进阶清单的一步。
type AdvanceStep struct {
	Code   string                 `json:"code"`
	Done   bool                   `json:"done"`
	Path   string                 `json:"path,omitempty"`
	Params map[string]interface{} `json:"params,omitempty"`
}

// AdvanceChecklist 是 GET /api/onboarding/advanced 的响应。
//
// AllDone 与 Code 同时给：Code 用于前端选整体样式，AllDone 用于逻辑判断，
// 与上手检查表保持同一组字段名（all_done / next_step / next_path）。
type AdvanceChecklist struct {
	Steps      []AdvanceStep          `json:"steps"`
	Total      int                    `json:"total"`
	DoneCount  int                    `json:"done_count"`
	AllDone    bool                   `json:"all_done"`
	NextStep   string                 `json:"next_step,omitempty"`
	NextPath   string                 `json:"next_path,omitempty"`
	NextParams map[string]interface{} `json:"next_params,omitempty"`
	Code       string                 `json:"code"`
	CheckedAt  time.Time              `json:"checked_at"`
}

// advanceStepBudget 是「里程碑档位」这一步建议看几条指标：全列出来就不是下一步了。
const advanceStepBudget = 3

// AdvanceChecklistService 组装进阶清单。
type AdvanceChecklistService struct {
	db     *gorm.DB
	health *HealthCheckService
}

func NewAdvanceChecklistService() *AdvanceChecklistService {
	return NewAdvanceChecklistServiceWithDB(database.DB)
}

func NewAdvanceChecklistServiceWithDB(db *gorm.DB) *AdvanceChecklistService {
	if db == nil {
		db = database.DB
	}
	return &AdvanceChecklistService{db: db, health: NewHealthCheckService()}
}

// Build 按当前用户的数据算一遍进阶清单（自己跑一次体检）。
func (s *AdvanceChecklistService) Build(userID uint, now time.Time) *AdvanceChecklist {
	return s.BuildWithReport(userID, now, nil)
}

// BuildWithReport 与 Build 相同，但允许调用方传入已经算好的体检报告。
// 建议层一次 build 里已经跑过体检，再跑一遍既慢又可能踩到两次查询之间的数据差。
func (s *AdvanceChecklistService) BuildWithReport(userID uint, now time.Time,
	report *HealthReport) *AdvanceChecklist {
	out := &AdvanceChecklist{
		Steps:     make([]AdvanceStep, 0, len(advanceStepOrder)),
		Total:     len(advanceStepOrder),
		CheckedAt: now,
	}

	db := s.dbOrGlobal()
	if db == nil {
		out.Code = AdvanceChecklistNoProducts
		return out
	}

	var products []models.Product
	if err := db.Preload("Metrics").Where("owner_id = ?", userID).Find(&products).Error; err != nil || len(products) == 0 {
		// 查不到产品（或查询失败）一律 no_products：给「全配好了」的假结论比报错更糟。
		out.Code = AdvanceChecklistNoProducts
		return out
	}

	metrics := make([]models.Metric, 0)
	for _, p := range products {
		metrics = append(metrics, p.Metrics...)
	}
	metricIDs := make([]uint, 0, len(metrics))
	for _, m := range metrics {
		metricIDs = append(metricIDs, m.ID)
	}

	var alerts []models.MetricAlert
	if len(metricIDs) > 0 {
		// 只取启用的提醒：停用的提醒不会响，「让它更聪明」也就无从谈起。
		if err := db.Where("metric_id IN ? AND enabled = ?", metricIDs, true).
			Order("id ASC").Find(&alerts).Error; err != nil {
			alerts = nil
		}
	}

	cooldown := s.cooldownStep(userID, report, alerts, metrics, products)
	milestone := s.milestoneStep(alerts, metrics, products)
	target := s.targetStep(metrics, products)
	compare := s.compareStep(userID, metrics)

	steps := map[string]AdvanceStep{
		AdvanceStepCooldown:  cooldown,
		AdvanceStepMilestone: milestone,
		AdvanceStepTarget:    target,
		AdvanceStepCompare:   compare,
	}
	for _, code := range advanceStepOrder {
		step := steps[code]
		if step.Code == "" {
			step.Code = code
		}
		if step.Done {
			step.Path = ""
			step.Params = nil
			out.DoneCount++
		}
		out.Steps = append(out.Steps, step)
	}

	out.AllDone = out.DoneCount == out.Total
	if out.AllDone {
		out.Code = AdvanceChecklistAllConfigured
		return out
	}
	out.Code = AdvanceChecklistHasNext
	for _, step := range out.Steps {
		if !step.Done {
			out.NextStep = step.Code
			out.NextPath = step.Path
			out.NextParams = step.Params
			break
		}
	}
	return out
}

// cooldownStep 用体检的 zero_cooldown issue 作为唯一事实来源。
//
// 完成口径：没有任何 zero_cooldown（也就是没有启用的高频提醒零静默期）。
// 没有提醒时不算完成——但那时第一步仍然是「先配一条会响的提醒」，
// 与上手检查表衔接：这里给建提醒的入口，而不是一个空的「已完成」。
func (s *AdvanceChecklistService) cooldownStep(userID uint, report *HealthReport,
	alerts []models.MetricAlert, metrics []models.Metric, products []models.Product) AdvanceStep {
	step := AdvanceStep{Code: AdvanceStepCooldown}
	if len(alerts) == 0 {
		// 没有启用提醒：第一步其实就是「先配一条会响的提醒」，与上手检查表同一落点。
		step.Path = newAlertPath(metrics, products)
		if m, ok := firstEnabledMetric(metrics); ok {
			step.Params = map[string]interface{}{"metric_name": m.Name}
		}
		return step
	}

	if report == nil {
		// 调用方没给报告（例如直接调 Build）：自己跑一次体检。
		if r, err := s.health.CheckUser(userID); err == nil {
			report = r
		}
	}
	if report != nil {
		for _, issue := range report.Issues {
			if issue.Code != HealthZeroCooldown {
				continue
			}
			params := map[string]interface{}{}
			if issue.MetricName != "" {
				params["metric_name"] = issue.MetricName
			}
			if issue.AlertName != "" {
				params["alert_name"] = issue.AlertName
			}
			if issue.FixPath != "" {
				params["path"] = issue.FixPath
			}
			step.Path = issue.FixPath
			step.Params = params
			return step
		}
	}
	// 体检没算出零静默期（有启用的、带静默期或非高频的提醒）：这一步算完成。
	step.Done = true
	return step
}

// milestoneStep 完成口径：任一启用提醒的触发条件是 milestone。
func (s *AdvanceChecklistService) milestoneStep(alerts []models.MetricAlert,
	metrics []models.Metric, products []models.Product) AdvanceStep {
	step := AdvanceStep{Code: AdvanceStepMilestone}
	for _, a := range alerts {
		// 与动量/触发求值同一份解析口径：只看 JSON 里的 type，不做字符串包含判断。
		var cond models.TriggerCondition
		if err := json.Unmarshal([]byte(a.TriggerCondition), &cond); err == nil &&
			cond.Type == models.TriggerConditionTypeMilestone {
			step.Done = true
			return step
		}
	}
	// 未完成：落点取第一条启用的可累积指标（里程碑只对有累计量的指标有意义）。
	if m, ok := firstEnabledMetric(metrics); ok {
		step.Params = map[string]interface{}{"metric_name": m.Name}
		step.Path = fmt.Sprintf("/products/%d/metrics/%d/alerts/create", m.ProductID, m.ID)
		return step
	}
	step.Path = newAlertPath(nil, products)
	return step
}

// targetStep 完成口径：任一启用指标设了目标值。
func (s *AdvanceChecklistService) targetStep(metrics []models.Metric,
	products []models.Product) AdvanceStep {
	step := AdvanceStep{Code: AdvanceStepTarget}
	for _, m := range metrics {
		if m.Enabled && m.TargetValue > 0 {
			step.Done = true
			return step
		}
	}
	if m, ok := firstEnabledMetric(metrics); ok {
		step.Params = map[string]interface{}{"metric_name": m.Name}
		step.Path = fmt.Sprintf("/products/%d/metrics/%d/edit", m.ProductID, m.ID)
		return step
	}
	// 一个启用的指标都没有：先去加指标，再谈目标值。
	step.Path = newAlertPath(nil, products)
	return step
}

// compareStep 完成口径：用户有一张 bar 或 pie 卡片且带至少两个指标。
//
// 这是用户级配置（DashboardWidget 带 user_id）：团队成员各自一张看板，
// 用别人的卡片当「自己已完成」会让这一步永远勾不上。
func (s *AdvanceChecklistService) compareStep(userID uint, metrics []models.Metric) AdvanceStep {
	step := AdvanceStep{Code: AdvanceStepCompare, Path: "/dashboard"}
	db := s.dbOrGlobal()
	if db != nil {
		var widgets []models.DashboardWidget
		if err := db.Where("user_id = ?", userID).Find(&widgets).Error; err == nil {
			for _, w := range widgets {
				if w.Type != models.WidgetTypeBar && w.Type != models.WidgetTypePie {
					continue
				}
				if dashboardWidgetMetricCount(w.MetricIDs) >= 2 {
					step.Done = true
					step.Path = ""
					return step
				}
			}
		}
	}
	// 未完成：取前几条启用指标名，让用户在点进去之前就知道「对比哪几个」。
	names := make([]interface{}, 0, advanceStepBudget)
	for _, m := range metrics {
		if !m.Enabled {
			continue
		}
		names = append(names, m.Name)
		if len(names) >= advanceStepBudget {
			break
		}
	}
	if len(names) > 0 {
		step.Params = map[string]interface{}{"metric_names": names}
	}
	return step
}

// firstEnabledMetric 返回第一个启用的指标：进阶三步的「点进去能继续做事」落点。
// 统一取第一个而不是「最合适的那个」，是为了让同一份数据每次给的路径一致。
func firstEnabledMetric(metrics []models.Metric) (models.Metric, bool) {
	for _, m := range metrics {
		if m.Enabled {
			return m, true
		}
	}
	return models.Metric{}, false
}

// newAlertPath 返回「配一条提醒」的路径：有指标就直达该指标的建提醒页，
// 没有就退回建指标，再没有就退回建产品——与上手检查表同一落点口径。
func newAlertPath(metrics []models.Metric, products []models.Product) string {
	if m, ok := firstEnabledMetric(metrics); ok {
		return fmt.Sprintf("/products/%d/metrics/%d/alerts/create", m.ProductID, m.ID)
	}
	if len(products) > 0 {
		return fmt.Sprintf("/products/%d/metrics/create", products[0].ID)
	}
	return "/products/create"
}

// dashboardWidgetMetricCount 数一张看板卡片配了几个指标。
// 卡片把指标存成 JSON 数组字符串；解析失败按 0 算（不阻断清单）。
func dashboardWidgetMetricCount(raw string) int {
	var ids []uint
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return 0
	}
	return len(ids)
}

// dbOrGlobal 返回服务持有的 DB；为 nil 时回落全局（生产装配是全局，测试可注入）。
func (s *AdvanceChecklistService) dbOrGlobal() *gorm.DB {
	if s.db != nil {
		return s.db
	}
	return database.DB
}
