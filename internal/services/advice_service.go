package services

// 每日可执行建议：把体检、上手检查表、动量三份结论合成「今天先做这几件事」。
//
// 为什么需要它：产品已经有体检（配了哪里会漏响）、检查表（还差几步才能听到第一声锣）、
// 动量（速度在加速还是失速）。三份结论各自正确，但用户打开首页面对的是三张卡、
// 十几条信息，真正的问题是「我今天该做什么」。没有这一层，用户要么全看一遍
// （累），要么只看最上面那张（漏掉关键的）。
//
// 设计取舍（全部为了「不编建议」）：
//   - 每条建议必须能追溯到具体来源（某个体检 issue / 某个跑不通的检查表步骤 /
//     某个指标的动量结论）。追溯不到就丢弃——凭空的建议比没有建议更糟。
//   - 只出 code + params，不出句子：中文/英文/AI 三处共用一份事实。
//   - 空态不是空数组，而是 all_clear（「今天该配的都配好了」）。空数组在页面上
//     等于「这功能坏了」；all_clear 才是一个结论。
//   - 上游任何一步失败都降级成空，不让建议卡把首页拖进错误态——建议是增强项。
//   - 只读、不落库：与体检/战报/动量同一条原则。

import (
	"fmt"
	"sort"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// 建议卡的整体状态。
const (
	// AdviceHasAdvice 至少有一条可执行建议。
	AdviceHasAdvice = "has_advice"
	// AdviceAllClear 检查了、没有可做的问题（正面结论，不是空数组）。
	AdviceAllClear = "all_clear"
	// AdviceNoProducts 用户还没有产品，当然也无从建议。
	AdviceNoProducts = "no_products"
)

// 单条建议的来源与类型码。前端按 title_code 做本地化。
const (
	// 体检来源的建议**直接复用体检的机器码**（broken_channel / untested_channel /
	// no_alerts / stale_metric / repo_without_metric）：同一个问题在体检 JSON 与
	// 建议 JSON 里必须叫同一个名字，否则前端要维护两套判定、改一边漏一边。
	// 下面的建议码只标记「建议这一层特有」的来源。
	// AdviceOnboardingStep 上手检查表还没走完：还差几步才能听到第一声锣。
	AdviceOnboardingStep = "onboarding_step"
	// AdviceMomentumFalling 指标从加速转失速：再不动手可能到不了目标。
	AdviceMomentumFalling = "momentum_falling"
	// AdviceMomentumMilestone 按当前速度几天内就能跨过一个档次：适合顺势庆祝推一把。
	AdviceMomentumMilestone = "momentum_milestone"
	// AdviceTargetNear 按当前速度几天内就能达成目标：临门一脚。
	AdviceTargetNear = "target_near"
	// AdviceTargetOffTrack 按当前速度赶不上目标日期。
	AdviceTargetOffTrack = "target_off_track"
	// AdviceAllClear 没有可做的问题。
	AdviceAllClearCode = "all_clear"
	// AdviceDigestOff 有可用渠道但没开每日摘要：留存锚点等于没接。
	// 日报是唯一「用户什么都不用点也会收到」的入口，关着就意味着没有回访理由。
	AdviceDigestOff = "digest_off"
	// AdviceAllConfigured 全部配好（含进阶清单四步）的正面结论。
	// 与 all_clear 的区别：all_clear 是「今天没有要修的问题」，all_configured 是
	// 「连长期价值那几件事也做完了」——值得给用户看一眼，而不是一条「没事」。
	AdviceAllConfigured = "all_configured"
	// AdviceZeroCooldown 直接复用体检的机器码（见上面「体检来源的建议复用机器码」约定）：
	// 零静默期提醒以前被 adviceFromHealthIssue 的 default 分支丢弃，现在接回建议层。
	AdviceZeroCooldown = HealthZeroCooldown
)

// AdviceActionEnableDigest 是建议行上的一次性动作：点一下就把该产品所有启用渠道
// 打开每日摘要（默认 09:00）。前端据此直接调开启接口，而不是让用户再进设置页点一遍。
const AdviceActionEnableDigest = "enable_digest"

// AdvicePriority 是建议的优先级（越小越靠前，1 最高）。
//
// 判定口径：能让「提醒永远不响 / 响了收不到」的问题排最前（渠道与提醒缺失），
// 其次是「已经接上但数据断了」（stale），再其次是「还能补上就更好的」（上手步骤），
// 最后才是「未来可能会落后」的预测类建议（失速/临门）。
const (
	advicePriorityChannel    = 1
	advicePriorityOnboarding = 2
	advicePriorityMomentum   = 3
	advicePriorityMilestone  = 4
	// advicePriorityDigest 比上手步骤低一档：日报是「让已配好的东西每天回来」，
	// 不排在「还差一步才能响」前面，但要比纯预测类建议更早——它决定用户明天还会不会来。
	advicePriorityDigest = 3
	// advicePriorityAdvanced 是「响过之后还能更好」的进阶项（静默期等）：
	// 它既不会让提醒漏响，也不影响今天的数据结论，排在上手/日报之后、预测类之前。
	advicePriorityAdvanced = 4
)

// adviceLimit 建议卡最多展示的条目数：超过 5 条就不再是「今天做什么」，而是一份报表。
const adviceLimit = 5

// adviceMilestoneEtaDays 是「临近里程碑」的窗口：几天内能跨过才算临门。
const adviceMilestoneEtaDays = 3

// Advice 是一条可执行建议。
//
// 所有文案都由前端按 TitleCode + Params 渲染；服务端不拼中文。
type Advice struct {
	// Code 是建议类型（与 title_code 同值，保留 Code 是为了让调用方不必两处都读）。
	Code string `json:"code"`
	// TitleCode 前端据此选句模板。
	TitleCode string `json:"title_code"`
	// Params 是模板参数（metric_name / product_name / days / remaining 等）。
	Params map[string]interface{} `json:"params"`
	// Path 是直达入口（相对路径）。每条建议都必须能点进去，没路径的建议不给。
	Path string `json:"path"`
	// Action 是行内一次性动作（目前只有 enable_digest）：前端点一下直接调接口，
	// 不必把用户送回设置页。为空表示只能靠 Path 跳转。
	Action string `json:"action,omitempty"`
	// Priority 数值，越小越靠前。
	Priority    int    `json:"priority"`
	ProductID   uint   `json:"product_id,omitempty"`
	ProductName string `json:"product_name,omitempty"`
	MetricID    uint   `json:"metric_id,omitempty"`
	MetricName  string `json:"metric_name,omitempty"`
}

// AdviceToday 是 GET /api/advice/today 的响应。
type AdviceToday struct {
	Code string `json:"code"`
	// Advices 最多 adviceLimit 条，已按 Priority 升序排列。
	Advices []Advice `json:"advices"`
	// Total 是发现的问题总数（可能多于 len(Advices)）。
	Total int `json:"total"`
	// More 是没展示出来的条数（Total - len(Advices)），前端据此显示「还有 N 条」。
	More      int       `json:"more"`
	CheckedAt time.Time `json:"checked_at"`
}

// AdviceService 组装每日建议。
type AdviceService struct {
	db          *gorm.DB
	product     *ProductService
	health      *HealthCheckService
	onboard     *OnboardingService
	momentum    *MomentumService
	advanceList *AdvanceChecklistService
}

func NewAdviceService() *AdviceService {
	return NewAdviceServiceWithDB(database.DB)
}

func NewAdviceServiceWithDB(db *gorm.DB) *AdviceService {
	if db == nil {
		db = database.DB
	}
	return &AdviceService{
		db:          db,
		product:     NewProductService(),
		health:      NewHealthCheckService(),
		onboard:     NewOnboardingService(),
		momentum:    NewMomentumServiceWithDB(db),
		advanceList: NewAdvanceChecklistServiceWithDB(db),
	}
}

// BuildToday 按当前用户的数据算一遍今日建议。
//
// 新用户（无产品）返回 no_products 而不是空数组：空数组在页面上读起来像坏了，
// no_products 则明确「先去接入一个产品」。
func (s *AdviceService) BuildToday(userID uint, now time.Time) *AdviceToday {
	out := &AdviceToday{
		Code:      AdviceAllClear,
		Advices:   []Advice{},
		CheckedAt: now,
	}

	products, err := s.product.GetUserProducts(userID)
	if err != nil {
		// 查询失败时降级成 no_products 而不是报错：建议卡是增强项，
		// 不能因为它把首页拖进错误态。
		out.Code = AdviceNoProducts
		return out
	}
	if len(products) == 0 {
		out.Code = AdviceNoProducts
		return out
	}

	productIDs := make([]uint, 0, len(products))
	for _, p := range products {
		productIDs = append(productIDs, p.ID)
	}

	collected := make([]Advice, 0, 8)

	// 1) 体检：渠道故障、没有提醒、长期无数据、零静默期提醒。体检只算一次，
	//    结果同时交给第 5 步的进阶清单复用（静默期那一步的事实就来自这份报告）。
	var healthReport *HealthReport
	if report, err := s.health.CheckUser(userID); err == nil && report != nil {
		healthReport = report
		for _, issue := range report.Issues {
			if a, ok := adviceFromHealthIssue(issue); ok {
				collected = append(collected, a)
			}
		}
	}

	// 2) 上手检查表：还没走完时只给「下一步」，不是把 5 步全列一遍——
	//    一次给出五件事等于什么都没说清今天先做哪件。
	if checklist := s.onboard.BuildChecklist(userID); checklist != nil &&
		!checklist.AllDone && checklist.NextStep != "" && checklist.NextPath != "" {
		collected = append(collected, Advice{
			Code:      AdviceOnboardingStep,
			TitleCode: AdviceOnboardingStep,
			Params: map[string]interface{}{
				"step":       checklist.NextStep,
				"done_count": checklist.DoneCount,
				"total":      checklist.Total,
			},
			Path:     checklist.NextPath,
			Priority: advicePriorityOnboarding,
		})
	}

	// 3) 动量：失速与临门。
	if m := s.momentum.BuildMomentum(productIDs, now); m != nil {
		for _, metric := range m.Metrics {
			if a, ok := adviceFromMomentum(metric); ok {
				collected = append(collected, a)
			}
		}
	}

	// 4) 每日摘要没开：有启用渠道却一条摘要都没开，等于没有「每天自己找上门」的入口。
	collected = append(collected, s.digestOffAdvices(productIDs)...)

	// 5) 进阶清单：静默期以外的三步（里程碑档位/目标值/多指标对比卡）不属于「会漏响」，
	//    但如果连这些也没做，说明用户还没用上长期价值那部分——只报当前那一件，
	//    与上手检查表同一口径（一次只催一件事）。
	//    静默期那一步不在这里重复报：它已经由第 1 步的 zero_cooldown 建议覆盖。
	advanceList := s.advanceList.BuildWithReport(userID, now, healthReport)
	if advanceList != nil && advanceList.Code == AdvanceChecklistHasNext &&
		advanceList.NextStep != "" && advanceList.NextPath != "" &&
		advanceList.NextStep != AdvanceStepCooldown {
		collected = append(collected, adviceFromAdvanceStep(advanceList, len(products)))
	}

	if len(collected) == 0 {
		// 检查了、没有可做的问题：给正面结论。产品数让「检查了几个」也有个依据。
		// 进阶清单也走完时升级成 all_configured——这不是「没事」，是「都做完了」。
		code := AdviceAllClearCode
		if advanceList != nil && advanceList.Code == AdvanceChecklistAllConfigured {
			code = AdviceAllConfigured
		}
		out.Code = AdviceAllClear
		out.Advices = []Advice{{
			Code:      code,
			TitleCode: code,
			Params:    map[string]interface{}{"products": len(products)},
			// all_clear 不需要点击：Path 留空，前端据此渲染成不可点的结论行。
			Path:     "",
			Priority: 99,
		}}
		out.Total = 0
		return out
	}

	sortAdvices(collected)
	out.Code = AdviceHasAdvice
	out.Total = len(collected)
	if len(collected) > adviceLimit {
		out.Advices = collected[:adviceLimit]
		out.More = len(collected) - adviceLimit
	} else {
		out.Advices = collected
	}
	return out
}

// digestOffAdvices 给出「日报没开」的建议，每个产品最多一条。
//
// 判定口径（三条都必须成立，否则不出建议）：
//  1. 该产品有**启用的通知渠道**——没有渠道的，先说「配渠道」（体检会报
//     no_notifications，这里再报一遍只是噪音）；
//  2. 该产品**没有任何一条**渠道打开 digest_enabled——已经开了一条就不催，
//     同一份摘要发两次只会让人觉得吵；
//  3. 默认时间由 EnableDigest 统一给（09:00），建议里带上「每天几点」，让用户
//     点之前就知道它会什么时候出现。
//
// 与其余建议不同，这条带 Action：前端点一下直接开启，不必再去通知设置页找开关。
func (s *AdviceService) digestOffAdvices(productIDs []uint) []Advice {
	if len(productIDs) == 0 {
		return nil
	}
	var channels []models.ProductNotification
	if err := s.dbOrGlobal().Where("product_id IN ? AND enabled = ?", productIDs, true).
		Find(&channels).Error; err != nil {
		// 读失败不阻断其它建议：日报建议是增强项。
		return nil
	}
	enabledChannels := map[uint]int{}
	digestOn := map[uint]bool{}
	for _, ch := range channels {
		enabledChannels[ch.ProductID]++
		if ch.DigestEnabled && ch.DigestTime != "" {
			digestOn[ch.ProductID] = true
		}
	}
	var products []models.Product
	if err := s.dbOrGlobal().Select("id", "name").Where("id IN ?", productIDs).Find(&products).Error; err != nil {
		return nil
	}
	out := make([]Advice, 0, len(products))
	for _, p := range products {
		if enabledChannels[p.ID] == 0 || digestOn[p.ID] {
			continue
		}
		out = append(out, Advice{
			Code:      AdviceDigestOff,
			TitleCode: AdviceDigestOff,
			Params: map[string]interface{}{
				"product_name": p.Name,
				"channels":     enabledChannels[p.ID],
				"digest_time":  DefaultDigestTime,
			},
			Path:        fmt.Sprintf("/products/%d/notifications", p.ID),
			Action:      AdviceActionEnableDigest,
			Priority:    advicePriorityDigest,
			ProductID:   p.ID,
			ProductName: p.Name,
		})
	}
	return out
}

// adviceFromHealthIssue 把体检问题翻译成建议。只翻译「今天能动手改」的几类。
func adviceFromHealthIssue(issue HealthIssue) (Advice, bool) {
	params := map[string]interface{}{}
	if issue.ProductName != "" {
		params["product_name"] = issue.ProductName
	}
	if issue.MetricName != "" {
		params["metric_name"] = issue.MetricName
	}
	if issue.AlertName != "" {
		params["alert_name"] = issue.AlertName
	}
	if issue.Level != "" {
		params["level"] = issue.Level
	}

	priority := advicePriorityOnboarding
	switch issue.Code {
	case HealthBrokenChannel, HealthUntestedChannel:
		priority = advicePriorityChannel
	case HealthNoAlerts, HealthRepoWithoutMetric:
		priority = advicePriorityChannel
	case HealthStaleMetric:
		priority = advicePriorityOnboarding
	case HealthZeroCooldown:
		// 以前这一条被丢弃（「与今天做什么无关」）。但它是**最容易被忽略且代价最高**的
		// 配置问题：零静默期的高频提醒会在几小时内把人吵到直接关掉提醒，此后整个产品
		// 对他失效。所以接回建议层，排在进阶档（会漏响的问题之后，纯预测之前）。
		priority = advicePriorityAdvanced
	default:
		// 其它体检项（no_notifications）不进入每日建议：属于「一并配置」而不是「今天就改」。
		return Advice{}, false
	}
	if issue.FixPath == "" {
		// 没有修复入口的建议不可执行，丢弃。
		return Advice{}, false
	}
	return Advice{
		Code:        issue.Code,
		TitleCode:   issue.Code,
		Params:      params,
		Path:        issue.FixPath,
		Priority:    priority,
		ProductID:   issue.ProductID,
		ProductName: issue.ProductName,
		MetricID:    issue.MetricID,
		MetricName:  issue.MetricName,
	}, true
}

// adviceFromAdvanceStep 把进阶清单的下一步翻译成建议。
//
// 静默期那一步不在这里：它已经由体检 zero_cooldown 的 advice 覆盖（同一份事实只说一次）。
func adviceFromAdvanceStep(cl *AdvanceChecklist, productCount int) Advice {
	params := map[string]interface{}{}
	for k, v := range cl.NextParams {
		params[k] = v
	}
	if _, ok := params["products"]; !ok {
		params["products"] = productCount
	}
	return Advice{
		Code:      cl.NextStep,
		TitleCode: cl.NextStep,
		Params:    params,
		Path:      cl.NextPath,
		Priority:  advicePriorityAdvanced,
	}
}

// adviceFromMomentum 把动量结论翻译成建议。只有「真的需要动作」的才翻译。
func adviceFromMomentum(metric MomentumMetric) (Advice, bool) {
	params := map[string]interface{}{
		"metric_name":  metric.MetricName,
		"product_name": metric.ProductName,
		"unit":         metric.Unit,
		"current":      metric.Current,
	}
	base := Advice{
		Code:        AdviceMomentumFalling,
		TitleCode:   AdviceMomentumFalling,
		Params:      params,
		ProductID:   metric.ProductID,
		ProductName: metric.ProductName,
		MetricID:    metric.MetricID,
		MetricName:  metric.MetricName,
		Priority:    advicePriorityMomentum,
	}
	// 每条建议必须能点进指标详情，所以先算路径。
	if metric.ProductID == 0 || metric.MetricID == 0 {
		return Advice{}, false
	}
	base.Path = adviceMetricPath(metric.ProductID, metric.MetricID)

	// 目标临门：有目标、按当前速度几天内能达成 → 值得今天就盯一下。
	if metric.TargetValue > 0 && metric.EtaDays != nil && *metric.EtaDays <= adviceMilestoneEtaDays {
		params["days"] = *metric.EtaDays
		params["target"] = metric.TargetValue
		if metric.Remaining != nil {
			params["remaining"] = *metric.Remaining
		}
		out := base
		out.Code = AdviceTargetNear
		out.TitleCode = AdviceTargetNear
		out.Priority = advicePriorityMilestone
		return out, true
	}
	// 里程碑临门：没有目标时，跨过下一档也是值得推一把的时刻。
	if metric.TargetValue == 0 && metric.NextMilestone > 0 &&
		metric.MilestoneEtaDays != nil && *metric.MilestoneEtaDays <= adviceMilestoneEtaDays {
		params["days"] = *metric.MilestoneEtaDays
		params["milestone"] = metric.NextMilestone
		remaining := metric.NextMilestone - metric.Current
		if remaining < 0 {
			remaining = 0
		}
		params["remaining"] = remaining
		out := base
		out.Code = AdviceMomentumMilestone
		out.TitleCode = AdviceMomentumMilestone
		out.Priority = advicePriorityMilestone
		return out, true
	}
	// 有目标但赶不上：说明速度不够，值得今天看一眼。
	if metric.OnTrack != nil && !*metric.OnTrack && metric.TargetValue > 0 {
		if metric.Remaining != nil {
			params["remaining"] = *metric.Remaining
		}
		params["target"] = metric.TargetValue
		out := base
		out.Code = AdviceTargetOffTrack
		out.TitleCode = AdviceTargetOffTrack
		out.Priority = advicePriorityMomentum
		return out, true
	}
	// 失速：从加速/平稳转为下行。flat（从来没在涨）不说成「失速」——
	// 那会把「新指标还没起量」说成「衰退」，是错的情绪导出。
	if metric.Code == MomentumDecelerating {
		if metric.SpeedChange != nil {
			params["speed_change_percent"] = -(*metric.SpeedChange) * 100
		}
		params["speed"] = metric.Speed
		params["prev_speed"] = metric.PrevSpeed
		out := base
		out.Code = AdviceMomentumFalling
		out.TitleCode = AdviceMomentumFalling
		out.Priority = advicePriorityMomentum
		return out, true
	}
	return Advice{}, false
}

// AdviceSentence 把一条建议渲染成中文句子。
//
// 为什么中文句放在服务层：同一条建议会出现在三处——首页建议卡（前端按
// title_code 本地化）、AI 助手上下文、每日摘要。如果三处各写一套句子，
// 改一条文案就得改三遍，而且很容易出现「首页说失速、日报说平稳」的口径分裂。
// 这里只保留一份服务端中文句，供 AI 上下文与摘要共用；前端仍按 title_code
// 自己渲染（它要支持中英双语，不能拿服务端中文）。
//
// 未知 title_code 降级成「有一项需要看一眼」而不是报错：建议是增强项，
// 未来加新码时宁可少说一句，也不要让摘要/上下文整个失败。
func AdviceSentence(a Advice) string {
	p := a.Params
	str := func(key string) string {
		if p == nil {
			return ""
		}
		if v, ok := p[key].(string); ok {
			return v
		}
		return ""
	}
	num := func(key string) float64 {
		if p == nil {
			return 0
		}
		if v, ok := p[key].(float64); ok {
			return v
		}
		return 0
	}
	metric := str("metric_name")
	product := str("product_name")
	if metric == "" {
		metric = a.MetricName
	}
	if product == "" {
		product = a.ProductName
	}
	unit := str("unit")

	switch a.TitleCode {
	case HealthBrokenChannel:
		return fmt.Sprintf("「%s」的通知渠道最近发送失败，提醒等于没接——先去修渠道", product)
	case HealthUntestedChannel:
		return fmt.Sprintf("「%s」有通知渠道从没测试过，不确定是否真能收到——先发一条测试", product)
	case HealthNoAlerts:
		return fmt.Sprintf("「%s」没有任何启用的提醒，增长时不会响——先配一条提醒", metric)
	case HealthRepoWithoutMetric:
		return fmt.Sprintf("「%s」绑了 GitHub 仓库但没有 GitHub 指标，什么都不会同步", product)
	case HealthStaleMetric:
		return fmt.Sprintf("「%s」最近 7 天没有新数据，可能是拉取或上报断了", metric)
	case AdviceOnboardingStep:
		step := str("step")
		return fmt.Sprintf("上手检查表还差「%s」（%d/%d）——先走这一步",
			onboardingStepCN(step), int(num("done_count")), int(num("total")))
	case AdviceMomentumFalling:
		return fmt.Sprintf("「%s」日增从 %s 掉到 %s%s/天，在失速——看看是不是渠道或投放出了问题",
			metric, formatDigestNumber(num("prev_speed")), formatDigestNumber(num("speed")), unit)
	case AdviceMomentumMilestone:
		return fmt.Sprintf("「%s」照当前速度约 %d 天后跨过 %s（还差 %s%s）——值得盯一下",
			metric, int(num("days")), formatDigestNumber(num("milestone")), formatDigestNumber(num("remaining")), unit)
	case AdviceTargetNear:
		return fmt.Sprintf("「%s」照当前速度约 %d 天后达成目标 %s（还差 %s%s）——临门一脚",
			metric, int(num("days")), formatDigestNumber(num("target")), formatDigestNumber(num("remaining")), unit)
	case AdviceTargetOffTrack:
		return fmt.Sprintf("「%s」按当前速度赶不上目标 %s（还差 %s%s）——要么加把劲，要么调目标",
			metric, formatDigestNumber(num("target")), formatDigestNumber(num("remaining")), unit)
	case AdviceAllClearCode:
		return fmt.Sprintf("检查了 %d 个产品，今天该配的都配好了，没有需要动手的", int(num("products")))
	case AdviceDigestOff:
		return fmt.Sprintf("「%s」还没开启每日摘要——点一下，每天 %s 自动把昨天的结论发到这 %d 个渠道",
			product, str("digest_time"), int(num("channels")))
	case AdviceZeroCooldown:
		alert := str("alert_name")
		if alert == "" {
			alert = metric
		}
		return fmt.Sprintf("「%s」的提醒「%s」没有静默期，高频同步下会反复响——给它加一个静默期，别让它把人吵到直接关掉",
			metric, alert)
	case AdviceAllConfigured:
		return fmt.Sprintf("检查了 %d 个产品，基础的都配好了，进阶的四件事也做完了——今天没有要动手的，安心看数据",
			int(num("products")))
	default:
		if metric == "" {
			return "有一项需要看一眼"
		}
		return fmt.Sprintf("「%s」有一项需要看一眼", metric)
	}
}

// onboardingStepCN 把上手检查表的步骤码翻成中文。
// 文案与前端 dashboard.adviceStep* 逐字一致：同一句「下一步」不能首页说「建一个产品」、
// 日报说「接入一个产品」。
func onboardingStepCN(step string) string {
	switch step {
	case "product":
		return "建一个产品"
	case "metric":
		return "加一个指标"
	case "alert":
		return "配一条提醒"
	case "channel":
		return "配一个通知渠道"
	case "first_ring":
		return "让锣响一次"
	default:
		return "完成剩下的上手步骤"
	}
}

// adviceMetricPath 是指标详情的直达路径（与体检修复入口同一路径风格）。
func adviceMetricPath(productID, metricID uint) string {
	return fmt.Sprintf("/products/%d/metrics/%d", productID, metricID)
}

// dbOrGlobal 返回服务持有的 DB；为 nil 时回落全局（生产装配是全局，测试可注入）。
func (s *AdviceService) dbOrGlobal() *gorm.DB {
	if s.db != nil {
		return s.db
	}
	return database.DB
}

// sortAdvices 按优先级升序；同优先级时「days 越小越前」，
// 再按产品/指标 ID 稳定排序，保证同一份数据每次顺序一致。
func sortAdvices(items []Advice) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Priority != items[j].Priority {
			return items[i].Priority < items[j].Priority
		}
		di, dj := adviceDays(items[i]), adviceDays(items[j])
		if di != dj {
			return di < dj
		}
		if items[i].ProductID != items[j].ProductID {
			return items[i].ProductID < items[j].ProductID
		}
		return items[i].MetricID < items[j].MetricID
	})
}

// adviceDays 取出建议里的「还有几天」参数，没有时返回一个很大的数（排后面）。
func adviceDays(a Advice) int {
	if a.Params == nil {
		return 1 << 20
	}
	switch v := a.Params["days"].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	default:
		return 1 << 20
	}
}
