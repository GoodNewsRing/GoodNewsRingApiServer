package services

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// DigestService 生成并发送「每日摘要」。
//
// 为什么做规则版而不是让 AI 写：摘要的价值在「每天都稳定出现」，不在文采。
// 规则版可测试、零成本、不依赖模型配置；AI 版可以作为措辞增强，但不能成为
// 这条留存链路的单点依赖（模型没配好时摘要就发不出来，等于没有留存锚点）。
//
// 落点选择：复用产品已有的通知渠道（ProductNotification.DigestEnabled），
// 而不是新建一套「摘要渠道」——用户已经配好的微信/飞书就是最自然的收件箱。
type DigestService struct {
	metrics       *MetricService
	notifications *ProductNotificationService
	notifier      digestNotifier
	records       *NotificationRecordService
	// momentum/advice 与首页、AI 上下文用的是同一批服务：日报里的「动量」与「今天建议」
	// 不能自己另算一套，否则用户会发现首页说失速、日报说平稳。
	momentum *MomentumService
	advice   *AdviceService
}

// digestNotifier 是日报投递动作的接口。
//
// 只为一处能力做接口不是为了抽象，是为了能被验证：日报对本地执行型渠道
// 「应该一次 SendNotification 都不调」，而 *NotificationService 是具体类型，
// 测试无法断言「没被调过」——只能靠副作用（外部渠道收到几次）间接推断，
// 一旦代码路径再多一条就测不出来。接口让测试直接数调用次数。
type digestNotifier interface {
	SendNotification(notification *models.ProductNotification, title, content string) error
}

func NewDigestService() *DigestService {
	return &DigestService{
		metrics:       NewMetricService(),
		notifications: NewProductNotificationService(),
		notifier:      NewNotificationService(),
		records:       NewNotificationRecordService(),
		momentum:      NewMomentumService(),
		advice:        NewAdviceService(),
	}
}

// DigestResult 是一次摘要生成的结果，供接口与任务日志展示。
type DigestResult struct {
	ProductID        uint   `json:"product_id"`
	ProductName      string `json:"product_name"`
	Title            string `json:"title"`
	Content          string `json:"content"`
	GrownMetrics     int    `json:"grown_metrics"`
	DroppedMetrics   int    `json:"dropped_metrics"`
	TriggeredEvents  int    `json:"triggered_events"`
	SuppressedEvents int    `json:"suppressed_events"`
	// QuietHoursEvents 是昨日被夜间勿扰推迟、窗口结束后会补发的次数。
	// 它计入 SuppressedEvents（确实没有在这个钟点响），但必须在正文里单独说明：
	// 「推迟」与「不发」对用户是两件不同的事，混在一句「被挡下」里会被读成
	// 「昨晚那波增长的消息丢了」。
	QuietHoursEvents  int `json:"quiet_hours_events"`
	BrokenChannels    int `json:"broken_channels"`
	MilestonesCrossed int `json:"milestones_crossed"` // 昨天跨过的里程碑总数
	// StaleMetrics 是「昨天没有一条新上报、但屏幕上还挂着一个旧数字」的指标数。
	// 它们不出现变化行，若日报也不提，用户会读成「昨天什么都没发生」——
	// 实际可能是数据源断了，只是因为没超过 24 小时体检才没报。
	StaleMetrics int `json:"stale_metrics"`
	// Stale 是这些指标的逐条事实：谁、多久没新数、是断流还是只是没变化。
	Stale []DigestStaleLine `json:"stale,omitempty"`
	// DigestRecords 是本次发送写下的独立事实记录数（每个渠道一条，trigger=digest）。
	DigestRecords int `json:"digest_records"`
	// DeferredDigests 是其中因日报时刻落在勿扰窗口而推迟的渠道数。
	// 单独计数：这部分没有「送达」，但在记录表里确有事实、窗口结束会补投，
	// 与「失败了」是两件事，混进 DeliveryError 会被读成渠道坏了。
	DeferredDigests int `json:"deferred_digests"`
	// LocalChannels 是该产品开启中的本地执行型渠道数（如浏览器推送）。
	// 正文必须提到它：这类渠道的日报由浏览器在本地完成，服务端一条都不会发。
	// 不说这句，用户看到日报「没收到」时会去怀疑服务端坏了。
	LocalChannels int `json:"local_channels"`
	// 三个投递分桶，和通知记录里的终态一一对应，互不重叠：
	//   ServerDelivered → success（服务端真的把消息交出去了，有外部送达证据）
	//   LocalOnly       → local_exec（浏览器推送这类本地执行渠道，服务端未投递也不该判失败）
	//   Failed          → failed（渠道坏了，用户确实没收到）
	//
	// 为什么必须分开而不是只有「送达/没送达」两态：三者对用户是三种不同的现实。
	// 混成一种时，只开了浏览器推送的产品会被读成「日报天天发送失败」，
	// 而真正坏掉的 webhook 又会被「反正还有本地渠道送达」掩盖。
	ServerDelivered int `json:"server_delivered"`
	LocalOnly       int `json:"local_only"`
	Failed          int `json:"failed"`
	// Delivered 保留旧语义但收窄为「服务端至少真送达了一条」。
	// 本地执行型渠道不参与判定：它们的送达由浏览器完成，服务端没有证据，
	// 把它们算进 Delivered 会让任务日志说「已发送」而实际一条都没出去。
	Delivered     bool   `json:"delivered"`
	DeliveryError string `json:"delivery_error,omitempty"`
}

// DigestStaleLine 是日报 stale 段里的一行：某个指标昨天没有新数据，以及原因。
//
// Reason 用与体检/建议同一套机器码（never_reported / pull_failing / silent_gap），
// 由前端本地化。判定走 JudgeStaleReason + sourceHealthOf，保证同一个指标在日报、
// 首页、体检里说的是同一件事——三处各写一句中文就会互相矛盾。
type DigestStaleLine struct {
	MetricID uint     `json:"metric_id"`
	Name     string   `json:"name"`
	Reason   string   `json:"reason"`
	Unit     string   `json:"unit,omitempty"`
	AgeHours *float64 `json:"age_hours"`
	FixPath  string   `json:"fix_path"`
	// Note 是给日报正文用的一句中文（与体检 Message 同口径），不是最终给用户的唯一文案。
	Note string `json:"note"`
}

// metricDigestLine 是摘要里的一行指标变化。
type metricDigestLine struct {
	Name   string
	Old    float64
	New    float64
	Unit   string
	Change float64
	// Milestones 是昨天跨过的里程碑档位（整百/整千）。为空表示没跨过。
	// 与提醒同源用 models.MilestoneValue 计算，保证摘要与播报口径一致。
	Milestones []float64
}

// BuildDigest 生成某产品的「昨日摘要」文本。
//
// 时间窗口按服务器本地时区的「昨天 00:00 → 今天 00:00」计算：用户说的「昨天」
// 就是日历意义上的昨天，不是「过去 24 小时」。
func (s *DigestService) BuildDigest(productID uint, now time.Time) (*DigestResult, error) {
	if productID == 0 {
		return nil, fmt.Errorf("缺少 product_id")
	}
	var product models.Product
	if err := database.DB.First(&product, productID).Error; err != nil {
		return nil, fmt.Errorf("产品不存在")
	}

	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, -1)
	dayEnd := dayStart.AddDate(0, 0, 1)

	res := &DigestResult{ProductID: product.ID, ProductName: product.Name}

	// 1) 每个指标「昨天最后一次值」与「昨天之前最后一次值」的差：
	//    直接数上报条数没有意义，用户要的是「涨了多少」。
	var metrics []models.Metric
	database.DB.Where("product_id = ? AND enabled = ?", product.ID, true).Find(&metrics)
	lines := make([]metricDigestLine, 0, len(metrics))
	var staleLines []DigestStaleLine
	for _, m := range metrics {
		last, before, ok := s.metricValuesAround(m.ID, dayStart)
		if !ok {
			// 昨天没有新上报。绝不能像以前一样直接 continue：用户看到日报里
			// 没有这个指标，会读成「昨天什么都没发生」，实际可能是数据源断了。
			// 逐条给出原因（断流 / 没变化 / 从没接上），让用户自己判断要不要去修。
			staleLines = append(staleLines, s.digestStaleLineOf(m, product, now))
			res.StaleMetrics++
			continue
		}
		line := metricDigestLine{Name: m.Name, Old: before, New: last, Unit: m.Unit, Change: last - before}
		// 昨天跨过的整百/整千档位。一次跨多档时只保留最高的那一个（与播报一致），
		// 让摘要里出现「突破 2,000」这种有分量的里程碑，而不是又一串 +N。
		if ms, crossed := crossedMilestones(before, last); crossed {
			line.Milestones = append(line.Milestones, ms)
			res.MilestonesCrossed++
		}
		if line.Change > 0 {
			res.GrownMetrics++
		} else if line.Change < 0 {
			res.DroppedMetrics++
		}
		lines = append(lines, line)
	}

	// 2) 昨日事件与其中「为什么没响」的比例。被静默期抑制的次数是用户最想知道
	//    却最难看懂的数字（「明明涨了为什么没响」就是它）。
	var events []models.ScreenEvent
	database.DB.Where("product_id = ? AND created_at >= ? AND created_at < ?", product.ID, dayStart, dayEnd).
		Find(&events)
	for _, e := range events {
		// 按判定状态（而不是文案）分桶：解析 JSON 一次拿全，
		// 免得以后加一个新状态又要回来改这里，也免得只看字符串漏掉 quiet_hours。
		var outcome models.TriggerOutcome
		_ = json.Unmarshal([]byte(e.TriggerDetail), &outcome)
		switch outcome.Status {
		case models.TriggerStatusCooldown, models.TriggerStatusNotMatched:
			res.SuppressedEvents++
		case models.TriggerStatusQuietHours:
			// 夜间勿扰：确实没在夜里响，但窗口结束会补发。
			res.SuppressedEvents++
			res.QuietHoursEvents++
		default:
			res.TriggeredEvents++
		}
	}

	// 3) 通知渠道健康度：昨天有没有发不出去的。渠道坏了 = 不再回来了。
	//
	// 本地执行型渠道（浏览器推送）不算：服务端本就不投递，把它算成「发不出去」
	// 会让日报每天早上都说「有 N 个渠道最近发送失败」，而用户其实什么都没配错。
	var notifications []models.ProductNotification
	database.DB.Where("product_id = ?", product.ID).Find(&notifications)
	ids := make([]uint, 0, len(notifications))
	for _, n := range notifications {
		if IsLocalExecChannel(&n) {
			res.LocalChannels++
			continue
		}
		ids = append(ids, n.ID)
	}
	for _, stat := range s.records.GetAvailabilityForConfigs(ids) {
		if stat != nil && (stat.Availability == models.AvailabilityBroken || stat.Availability == models.AvailabilityDegraded) {
			res.BrokenChannels++
		}
	}

	res.Stale = staleLines
	res.Title = fmt.Sprintf("📊 %s 昨日摘要", product.Name)
	// 动量与建议段走与首页/AI 相同的服务（BuildMomentum / BuildToday），
	// 保证「同一份结论」而不是日报自己再算一遍。
	res.Content = s.renderDigestBody(product.Name, lines, res,
		s.digestMomentumSection(product.ID, now),
		s.digestAdviceSection(product.ID, product.OwnerID, now),
	)
	return res, nil
}

// digestStaleLineOf 为「昨天没有新上报」的指标给出逐条事实与原因。
//
// 原因判定复用体检的同一套事实与判定函数（sourceHealthOf + JudgeStaleReason）：
// 日报说「断了」、体检说「没变化」，用户就不知道该信谁。取最后一次上报时间算
// 距今天数；从未上报时 AgeHours 为 nil，前端应说「还没接上」而不是「很久以前」。
func (s *DigestService) digestStaleLineOf(m models.Metric, product models.Product, now time.Time) DigestStaleLine {
	var latest models.MetricReport
	neverReported := database.DB.Where("metric_id = ?", m.ID).
		Order("created_at DESC, id DESC").First(&latest).Error != nil
	var freshness MetricFreshness
	if neverReported {
		freshness = ComputeFreshness(nil, now)
	} else {
		freshness = ComputeFreshness(&latest.CreatedAt, now)
	}
	// HealthCheckService 的 sourceHealthOf 只读 m 与 now，不依赖 service 内部状态，
	// 这里直接用一个零值实例复用它的判定，避免两处各写一遍拉取配置解析。
	reason := JudgeStaleReason(freshness, NewHealthCheckService().sourceHealthOf(m, neverReported, now))
	return DigestStaleLine{
		MetricID: m.ID,
		Name:     m.Name,
		Reason:   reason,
		Unit:     m.Unit,
		AgeHours: freshness.AgeHours,
		FixPath:  staleFixPath(product.ID, m, reason),
		Note:     digestStaleNote(m.Name, reason, freshness),
	}
}

// digestStaleNote 把 stale 事实说成一句完整的话，措辞与体检的 Message 对齐。
//
// 三种原因必须说三件事：没接上 / 拉不回来 / 有数但昨天没有。每一句都要能独立
// 读完（「数字停在 1 小时」这种半句话在真机预览里读起来像截断了），所以量词
// 在这里补全，renderDigestBody 只负责加「· 」前缀。
func digestStaleNote(name, reason string, f MetricFreshness) string {
	switch reason {
	case StaleReasonNeverReported:
		return fmt.Sprintf("「%s」还没有接过数据，大屏上的数字不是现状", name)
	case StaleReasonPullFailing:
		if f.AgeHours == nil {
			return fmt.Sprintf("「%s」配了自动拉取，但一次都没成功过，大屏上一直没有数字", name)
		}
		// 「停在 …前」要读成「停在 1 小时前的那条数据」，不是「停在 1 小时」。
		return fmt.Sprintf("「%s」的数据源一直没送来新数据（自动拉取或推送失败），大屏上的数字还是 %s前的",
			name, freshnessAgeCN(f))
	default:
		if f.AgeHours == nil {
			return fmt.Sprintf("「%s」昨天没有新数据", name)
		}
		// silent_gap 不一定是坏事：按天/按事件上报的指标昨天可能真的没变化。
		// 说成「断了」会让用户去修一个没坏的东西，所以末尾给出另一种可能。
		return fmt.Sprintf("「%s」昨天没有新数据（最后一条在 %s前）——也可能只是昨天真的没有变化",
			name, freshnessAgeCN(f))
	}
}

// digestMomentumSection 用与首页动量卡同一个 MomentumService 算出本产品的动量事实。
//
// 只取本产品、最多 3 条：日报是「昨天怎么样」的回顾加「接下来会怎样」的一句前瞻，
// 不是把首页整张卡搬过来。
func (s *DigestService) digestMomentumSection(productID uint, now time.Time) []string {
	if s.momentum == nil {
		return nil
	}
	m := s.momentum.BuildMomentum([]uint{productID}, now)
	if m == nil {
		return nil
	}
	if m.Code == MomentumNoData {
		return []string{"动量：最近 14 天有数据的天数不足 8 天，样本不够，暂不给「加速/失速」结论。"}
	}
	out := make([]string, 0, 4)
	for _, metric := range m.Metrics {
		if len(out) >= 3 {
			break
		}
		if sentence := MomentumSentence(metric); sentence != "" {
			out = append(out, "动量："+sentence+"。")
		}
	}
	return out
}

// digestAdviceSection 用与首页建议卡同一个 AdviceService 取本产品的建议。
//
// 口径同源的具体含义：这里不是另算一遍「什么算问题」，而是调用
// BuildToday(owner) 后按 product_id 过滤——首页看到的建议与日报里写的是同一批对象。
func (s *DigestService) digestAdviceSection(productID, ownerID uint, now time.Time) []string {
	if s.advice == nil || ownerID == 0 {
		return nil
	}
	today := s.advice.BuildToday(ownerID, now)
	if today == nil {
		return nil
	}
	switch today.Code {
	case AdviceNoProducts:
		// 用户没有产品就不可能有这个产品的日报，直接不写建议段。
		return nil
	case AdviceAllClear:
		return nil
	}
	out := make([]string, 0, 4)
	for _, a := range today.Advices {
		// 严格按产品过滤：上手检查表这类用户级建议（ProductID 为 0）不往每个产品的
		// 日报里各塞一遍，否则三个产品就收到三份一样的「还差一步」。
		if a.ProductID != productID {
			continue
		}
		if len(out) >= 3 {
			break
		}
		out = append(out, "今天建议："+AdviceSentence(a)+"。")
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// metricValuesAround 返回指标在 dayStart 之前最后一次值、以及当天最后一次值。
// 当天没有任何上报时返回 ok=false（不出现在摘要里，避免一整屏「无变化」）。
func (s *DigestService) metricValuesAround(metricID uint, dayStart time.Time) (last, before float64, ok bool) {
	var today models.MetricReport
	if err := database.DB.Where("metric_id = ? AND created_at >= ? AND created_at < ?",
		metricID, dayStart, dayStart.AddDate(0, 0, 1)).
		Order("created_at DESC, id DESC").First(&today).Error; err != nil {
		return 0, 0, false
	}
	var prev models.MetricReport
	if err := database.DB.Where("metric_id = ? AND created_at < ?", metricID, dayStart).
		Order("created_at DESC, id DESC").First(&prev).Error; err != nil {
		// 昨天是第一条数据：以 0 为基准，变化量就是当前值。
		return today.Value, 0, true
	}
	return today.Value, prev.Value, true
}

// renderDigestBody 把事实拼成人话。纯模板，不调模型。
//
// momentumLines / adviceLines 由调用方用同一批服务算好后传入（可以是 nil）：
// 它们为空时不出段，摘要保持原来的样子。
func (s *DigestService) renderDigestBody(productName string, lines []metricDigestLine, res *DigestResult,
	momentumLines, adviceLines []string) string {
	var b strings.Builder
	if len(lines) == 0 {
		b.WriteString("昨天没有新的指标上报。\n")
	} else {
		b.WriteString("昨日指标变化：\n")
		for _, l := range lines {
			if l.Change == 0 {
				b.WriteString(fmt.Sprintf("· %s 持平（%s%s）\n", l.Name, formatDigestNumber(l.New), l.Unit))
				continue
			}
			arrow := "↑"
			if l.Change < 0 {
				arrow = "↓"
			}
			b.WriteString(fmt.Sprintf("· %s %s %s%s（%s → %s%s）\n",
				l.Name, arrow, formatDigestNumber(absFloat(l.Change)), l.Unit,
				formatDigestNumber(l.Old), formatDigestNumber(l.New), l.Unit))
			// 跨过里程碑的行再补一句「🎉 突破 N」：把有分量的增长高亮，
			// 不让它淹没在「+N」里。
			for _, ms := range l.Milestones {
				b.WriteString(fmt.Sprintf("  🎉 突破 %s%s 里程碑！\n", models.FormatMilestoneNumber(ms), l.Unit))
			}
		}
	}
	// 昨天没有新数据的指标：不能沉默。否则「变化行里没有它」会被读成「没有变化」，
	// 而其中可能有一条已经断流了。按原因措辞，让用户知道该去接数据还是去修数据源。
	if len(res.Stale) > 0 {
		b.WriteString(fmt.Sprintf("\n昨天没有新数据的指标（%d 个）：\n", len(res.Stale)))
		for _, s := range res.Stale {
			b.WriteString("· " + s.Note + "\n")
		}
	}
	b.WriteString(fmt.Sprintf("\n昨日触发了 %d 次提醒", res.TriggeredEvents))
	if res.SuppressedEvents > 0 {
		b.WriteString(fmt.Sprintf("，另有 %d 次被静默期或条件挡下（可在事件页查看原因）", res.SuppressedEvents))
	}
	// 勿扰推迟要说清「会补发」：它是推迟不是丢弃，缺这句会被读成消息丢了。
	if res.QuietHoursEvents > 0 {
		b.WriteString(fmt.Sprintf("；其中 %d 次因夜间勿扰推迟，已在窗口结束后补发", res.QuietHoursEvents))
	}
	b.WriteString("。\n")
	if res.BrokenChannels > 0 {
		b.WriteString(fmt.Sprintf("⚠️ 有 %d 个通知渠道最近发送失败，可能收不到提醒。\n", res.BrokenChannels))
	}
	// 本地执行型渠道（浏览器推送）要说清「为什么服务端没有发」：
	// 用户打开日报时收到的若是这条消息本身，说明它已经走到了某个没问题的渠道；
	// 但只有浏览器推送的产品，日报只能由浏览器在本地弹出——正文不提这句，
	// 用户会以为日报会在服务端「推」过来，然后一直等一个不会来的推送。
	if res.LocalChannels > 0 {
		b.WriteString(fmt.Sprintf("ℹ️ 另有 %d 个浏览器推送渠道的日报由浏览器本地送达，服务端不投递（也不是发送失败）。\n",
			res.LocalChannels))
	}
	// 接下来会怎样（动量）与今天该做什么（建议）：这两段让日报不止是回看。
	for _, line := range momentumLines {
		b.WriteString(line + "\n")
	}
	for _, line := range adviceLines {
		b.WriteString(line + "\n")
	}
	return b.String()
}

// crossedMilestones 返回 (before, after) 之间跨过的最高里程碑档位（整百）。
// 复用 models.MilestoneValue，保证摘要与提醒播报的「跨过哪个档位」口径一致。
func crossedMilestones(before, after float64) (float64, bool) {
	return models.MilestoneValue(before, after, 0)
}

// formatDigestNumber 大数字用千分位，小数保留两位；摘要里最忌讳一串裸浮点数。
func formatDigestNumber(v float64) string {
	if v == float64(int64(v)) {
		whole := fmt.Sprintf("%d", int64(v))
		// 插入千分位
		var out []byte
		for i, c := range whole {
			if i > 0 && (len(whole)-i)%3 == 0 && c != '-' {
				out = append(out, ',')
			}
			out = append(out, byte(c))
		}
		return string(out)
	}
	return fmt.Sprintf("%.2f", v)
}

// DefaultDigestTime 是「一键开启日报」的默认时刻：早上九点，用户上班打开电脑时
// 第一条消息就是昨天的结论。与前端 i18n 的「每天 09:00」共用同一个值。
const DefaultDigestTime = "09:00"

// DigestEnableResult 是一次「一键开启日报」的结果。
type DigestEnableResult struct {
	ProductID uint `json:"product_id"`
	// Enabled 本次真正打开摘要的渠道数（幂等：已经开着的不会重复算）。
	Enabled int `json:"enabled"`
	// AlreadyOn 上次就已经开着摘要的渠道数：两者都为 0 说明这个产品没有可用渠道。
	AlreadyOn int `json:"already_on"`
	// DigestTime 打开后的每日发送时刻（HH:MM）。
	DigestTime string `json:"digest_time"`
}

// EnableDigest 把该产品**所有启用中的通知渠道**打开每日摘要，统一到默认时刻。
//
// 为什么是「所有启用渠道」而不是让用户逐个挑：日报的价值在于「一定会收到」。
// 只发一个渠道，那条渠道坏了就又没声音了；多开几条只是多一份副本，
// 而用户随时可以在渠道设置里单独关掉。
//
// 幂等：已经开着的渠道不改时间（用户自己调过的 08:30 不该被一键操作覆盖为 09:00）。
// 没有可用渠道时返回 enabled=0/already_on=0，由调用方提示「先配渠道」。
func (s *DigestService) EnableDigest(productID uint, now time.Time) (*DigestEnableResult, error) {
	if productID == 0 {
		return nil, fmt.Errorf("缺少 product_id")
	}
	var product models.Product
	if err := database.DB.First(&product, productID).Error; err != nil {
		return nil, fmt.Errorf("产品不存在")
	}
	res := &DigestEnableResult{ProductID: product.ID, DigestTime: DefaultDigestTime}

	var channels []models.ProductNotification
	if err := database.DB.Where("product_id = ? AND enabled = ?", product.ID, true).
		Find(&channels).Error; err != nil {
		return nil, err
	}
	for _, ch := range channels {
		if ch.DigestEnabled && ch.DigestTime != "" {
			res.AlreadyOn++
			continue
		}
		updates := map[string]interface{}{
			"digest_enabled": true,
			"digest_time":    DefaultDigestTime,
		}
		if err := database.DB.Model(&models.ProductNotification{}).
			Where("id = ?", ch.ID).Updates(updates).Error; err != nil {
			return nil, fmt.Errorf("开启渠道 %d 的日报失败: %v", ch.ID, err)
		}
		res.Enabled++
	}
	return res, nil
}

// SendDigestForProduct 生成并发送摘要到该产品的所有 DigestEnabled 渠道。
//
// 每条发送都走正式 SendNotification 并落通知记录，因此摘要的到达情况也能在
// 通知记录的可用性里看到，不需要另一套观测。
func (s *DigestService) SendDigestForProduct(productID uint, now time.Time) (*DigestResult, error) {
	res, err := s.BuildDigest(productID, now)
	if err != nil {
		return nil, err
	}

	var targets []models.ProductNotification
	if err := database.DB.Where("product_id = ? AND digest_enabled = ? AND enabled = ?",
		productID, true, true).Find(&targets).Error; err != nil {
		return res, err
	}
	if len(targets) == 0 {
		return res, fmt.Errorf("没有启用每日摘要的通知渠道")
	}

	var firstErr error
	for i := range targets {
		// 日报与勿扰：这个渠道的日报时刻落在自己的勿扰窗口里时，用户明说「别叫我」。
		// 旧实现完全不看窗口 → 「22:00–08:00 勿扰 + 07:00 日报」每天照响。
		// 不投递、也不丢：落一条 deferred 日报记录，窗口结束由 retry worker 补投。
		//
		// 判定顺序：勿扰优先于本地执行。勿扰是用户更强的指令（「这个钟点连准备都不要」），
		// 而本地执行只是「不在服务端发」；先记成 deferred，补发时刻再按本地执行落记录，
		// 用户看到的是「推迟到 08:00」而不是「反正本地会送」。
		if resume, conflict := DigestQuietConflict(&targets[i], now); conflict {
			rec, recErr := s.records.RecordDigestDeferred(targets[i].ID, res.Title, res.Content, resume)
			if recErr != nil {
				log.Printf("[DIGEST] 写入推迟日报记录失败（渠道 %d）: %v", targets[i].ID, recErr)
				if firstErr == nil {
					firstErr = recErr
				}
			} else {
				res.DigestRecords++
				res.DeferredDigests++
				log.Printf("[DIGEST] 渠道 %d 的日报落在勿扰窗口，推迟到 %s 补发（记录 %d）",
					targets[i].ID, resume.Format("15:04"), rec.ID)
			}
			continue
		}

		// 本地执行型渠道（浏览器推送）：服务端没有「发出去」这个动作。
		//
		// 旧实现照样调 SendNotification，拿到一个必然出现的 BROWSER_PUSH_LOCAL 错误，
		// 然后把它记成 local_exec、把错误吞掉——记录是对的，但结果对象里留下一个
		// DeliveryError，用户看到的就是「昨日摘要没送到 + 一句看不懂的机器码」。
		// 直接落一条带说明的记录，不产生任何「错误」语义：既没有失败，也不算服务端送达。
		if IsLocalExecChannel(&targets[i]) {
			rec, recErr := s.records.RecordDigestLocalOnly(targets[i].ID, res.Title, res.Content)
			if recErr != nil {
				log.Printf("[DIGEST] 写入本地执行日报记录失败（渠道 %d）: %v", targets[i].ID, recErr)
				if firstErr == nil {
					firstErr = recErr
				}
			} else {
				res.DigestRecords++
				res.LocalOnly++
				log.Printf("[DIGEST] 渠道 %d 是本地执行型，日报不投递、由浏览器本地送达（记录 %d）",
					targets[i].ID, rec.ID)
			}
			continue
		}

		sendErr := s.notifier.SendNotification(&targets[i], res.Title, res.Content)
		if sendErr != nil && firstErr == nil {
			firstErr = sendErr
		}
		if sendErr == nil {
			res.Delivered = true
			res.ServerDelivered++
		}
		// 每个渠道都要留一条**独立事实**，成功/失败都留，而不是冒充「手动测试成功」。
		//
		// 旧实现调 RecordManualTest：DetermineAvailability 会把「昨晚日报发了」
		// 读成「渠道刚被手动验证过」→ 可用性变成 verified，而「每日摘要到底发没发」
		// 在通知记录里完全查不到。改成写 trigger=digest 的发送记录：
		// 它同样是「真实送达」的证据（可参与可用性判定），又能按 trigger 单独查询，
		// 用户打开通知记录就能看到「昨晚 09:00 日报已发送」——失败的渠道则是
		// 「昨晚日报没送到」加具体原因。
		// 日报失败与指标失败走同一条站内信链路：记录先落库（用户能在通知记录里
		// 看到「昨晚日报没送到」），再用它的 ID 进渠道告警——恢复判断、6h 冷却
		// 去重、连号统计都依赖这条真实记录。日报没有重试链，失败即终态，
		// 所以这里必须直接把告警发出去，否则坏掉的渠道只会静默吞掉每天的摘要。
		rec, recErr := s.records.RecordDigestSend(targets[i].ID, res.Title, res.Content, sendErr)
		if recErr != nil {
			log.Printf("[DIGEST] 写入摘要发送记录失败（渠道 %d）: %v", targets[i].ID, recErr)
		} else {
			res.DigestRecords++
			// 失败分桶按**记录里的终态**计算，而不是按 sendErr 是否为空：
			// 记录才是用户在通知记录页看到的那个事实，两者口径不一致时
			// 会出现「结果说成功、记录页说失败」这种自相矛盾的日报。
			if rec.Status == models.NotificationStatusFailed {
				res.Failed++
				if _, alertErr := NewChannelAlertServiceWithDB(database.DB).NotifyChannelFailure(rec.ID); alertErr != nil {
					log.Printf("[DIGEST] 日报失败告警写入失败（渠道 %d，记录 %d）: %v", targets[i].ID, rec.ID, alertErr)
				}
			}
		}
		if sendErr != nil {
			log.Printf("[DIGEST] 产品 %d 摘要发送失败（渠道 %d）: %v", productID, targets[i].ID, sendErr)
		}
	}
	if firstErr != nil && !res.Delivered {
		res.DeliveryError = firstErr.Error()
	}
	return res, nil
}

// DigestDueProducts 返回当前时刻应该发摘要的产品与渠道。
//
// 判定口径：DigestEnabled 且 DigestTime（HH:MM）与当前时分相同。
// 由每分钟运行的调度任务调用，因此不需要存「已发过没」的状态；
// 同一分钟重复执行由调用方按分钟去重（任务粒度是每分钟一次）。
func (s *DigestService) DigestDueProducts(now time.Time) ([]uint, error) {
	hm := now.Format("15:04")
	var rows []struct {
		ProductID uint
	}
	if err := database.DB.Model(&models.ProductNotification{}).
		Select("DISTINCT product_id").
		Where("digest_enabled = ? AND enabled = ? AND digest_time = ?", true, true, hm).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]uint, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.ProductID)
	}
	return out, nil
}
