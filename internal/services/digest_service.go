package services

import (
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
	notifier      *NotificationService
	records       *NotificationRecordService
	// momentum/advice 与首页、AI 上下文用的是同一批服务：日报里的「动量」与「今天建议」
	// 不能自己另算一套，否则用户会发现首页说失速、日报说平稳。
	momentum *MomentumService
	advice   *AdviceService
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
	ProductID         uint   `json:"product_id"`
	ProductName       string `json:"product_name"`
	Title             string `json:"title"`
	Content           string `json:"content"`
	GrownMetrics      int    `json:"grown_metrics"`
	DroppedMetrics    int    `json:"dropped_metrics"`
	TriggeredEvents   int    `json:"triggered_events"`
	SuppressedEvents  int    `json:"suppressed_events"`
	BrokenChannels    int    `json:"broken_channels"`
	MilestonesCrossed int    `json:"milestones_crossed"` // 昨天跨过的里程碑总数
	Delivered         bool   `json:"delivered"`
	DeliveryError     string `json:"delivery_error,omitempty"`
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
	for _, m := range metrics {
		last, before, ok := s.metricValuesAround(m.ID, dayStart)
		if !ok {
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
		if strings.Contains(e.TriggerDetail, `"status":"cooldown"`) ||
			strings.Contains(e.TriggerDetail, `"status":"not_matched"`) {
			res.SuppressedEvents++
		} else {
			res.TriggeredEvents++
		}
	}

	// 3) 通知渠道健康度：昨天有没有发不出去的。渠道坏了 = 不再回来了。
	var notifications []models.ProductNotification
	database.DB.Where("product_id = ?", product.ID).Find(&notifications)
	ids := make([]uint, 0, len(notifications))
	for _, n := range notifications {
		ids = append(ids, n.ID)
	}
	for _, stat := range s.records.GetAvailabilityForConfigs(ids) {
		if stat != nil && (stat.Availability == models.AvailabilityBroken || stat.Availability == models.AvailabilityDegraded) {
			res.BrokenChannels++
		}
	}

	res.Title = fmt.Sprintf("📊 %s 昨日摘要", product.Name)
	// 动量与建议段走与首页/AI 相同的服务（BuildMomentum / BuildToday），
	// 保证「同一份结论」而不是日报自己再算一遍。
	res.Content = s.renderDigestBody(product.Name, lines, res,
		s.digestMomentumSection(product.ID, now),
		s.digestAdviceSection(product.ID, product.OwnerID, now),
	)
	return res, nil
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
	b.WriteString(fmt.Sprintf("\n昨日触发了 %d 次提醒", res.TriggeredEvents))
	if res.SuppressedEvents > 0 {
		b.WriteString(fmt.Sprintf("，另有 %d 次被静默期或条件挡下（可在事件页查看原因）", res.SuppressedEvents))
	}
	b.WriteString("。\n")
	if res.BrokenChannels > 0 {
		b.WriteString(fmt.Sprintf("⚠️ 有 %d 个通知渠道最近发送失败，可能收不到提醒。\n", res.BrokenChannels))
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
		if err := s.notifier.SendNotification(&targets[i], res.Title, res.Content); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			log.Printf("[DIGEST] 产品 %d 摘要发送失败（渠道 %d）: %v", productID, targets[i].ID, err)
			continue
		}
		res.Delivered = true
		_ = s.records.RecordManualTest(targets[i].ID, nil)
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
