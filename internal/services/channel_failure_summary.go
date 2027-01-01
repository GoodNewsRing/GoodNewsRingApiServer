package services

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// FailureSummary 回答「这次失败到底丢了什么」。
//
// 现状（T6 之前）：告警正文只有「渠道 X 发送失败，最近一次错误 Y」，用户知道自己
// 有个渠道坏了，但不知道丢的是哪次增长、丢了几次、从什么时候开始丢的——
// 这三件事决定了用户是「去修一下」还是「马上换个渠道」。
//
// 所有字段都是**从已有记录派生**，不落表：记录里本来就有 MetricReportID、
// RequestPayload（真正要送达的标题/正文）、以及同渠道同指标的 failed 连号历史。
type FailureSummary struct {
	ProductName    string    `json:"product_name"`
	MetricName     string    `json:"metric_name"`
	OldValue       float64   `json:"old_value"`
	NewValue       float64   `json:"new_value"`
	Change         float64   `json:"change"`
	Unit           string    `json:"unit"`
	Consecutive    int       `json:"consecutive"`
	LostCount      int       `json:"lost_count"`
	FirstFailureAt time.Time `json:"first_failure_at"`
	Title          string    `json:"title"`
	Content        string    `json:"content"`
	HasEvent       bool      `json:"has_event"`
	// Deferred* 描述「这条消息是夜间勿扰推迟出来的、补发时失败了」。
	//
	// 为什么必须带出来：延迟发送的失败与普通失败在用户眼里是两件事——
	// 普通失败丢的是「现在这一次变化」，推迟失败丢的是「昨夜攒了一夜、
	// 合并了 N 次变化、合计 X 的那一条」。只写「渠道失败」等于把积压一夜的
	// 账抹掉；这四元组全部来自记录上的既有列（deferred_count/deferred_change），
	// 不新增表也不重新求值。
	DeferredConfirmed bool      `json:"deferred_confirmed"`
	DeferredCount     int       `json:"deferred_count"`
	DeferredChange    float64   `json:"deferred_change"`
	DeferredSince     time.Time `json:"deferred_since"`
	// DeferredInChain 是这一串连续失败里「由夜间勿扰推迟而来」的条数。
	// 用户要判断的是「我这几夜的消息都卡住了，还是只有今早这一条」，
	// 只有把推迟来源的条数点出来，连续 N 次才有正确的含义。
	DeferredInChain int `json:"deferred_in_chain"`
	// Trigger 是这条失败记录的来源：metric（某次指标变化没送达）/ digest（某份
	// 每日摘要没送达）。记录抽屉据此决定说「丢了哪次增长」还是「丢了哪份日报」，
	// 不必让前端自己从 metric_name 是否为空去猜。
	Trigger string `json:"trigger"`
}

// BuildFailureSummary 为一条 failed 记录生成摘要。
//
// 任何一步读库失败都只降级该字段（产品名空、连号=1），绝不返回错误让告警写不出来：
// 「告警少一句细节」远好于「渠道坏了但没人知道」。
func BuildFailureSummary(db *gorm.DB, record *models.NotificationRecord) *FailureSummary {
	sum := &FailureSummary{Consecutive: 1, LostCount: 1, FirstFailureAt: record.CreatedAt}
	sum.Trigger = record.Trigger
	if sum.Trigger == "" {
		sum.Trigger = models.NotificationTriggerMetric
	}

	var notification models.ProductNotification
	if err := db.Select("id", "product_id", "name", "type").
		First(&notification, record.NotificationConfigID).Error; err == nil {
		var product models.Product
		if err := db.Select("id", "name").First(&product, notification.ProductID).Error; err == nil {
			sum.ProductName = product.Name
		}
	}

	var metric models.Metric
	if record.MetricID != 0 {
		if err := db.Select("id", "name", "unit").First(&metric, record.MetricID).Error; err == nil {
			sum.MetricName = metric.Name
			sum.Unit = metric.Unit
		}
	}

	// 本次要送达的事件：值变化来自 MetricReport（Change 是相对上一份报告），
	// 真正要发出去的标题/正文来自 RequestPayload。
	if record.MetricReportID != 0 {
		var report models.MetricReport
		if err := db.Select("id", "value", "change").First(&report, record.MetricReportID).Error; err == nil {
			sum.NewValue = report.Value
			sum.Change = report.Change
			sum.OldValue = report.Value - report.Change
			sum.HasEvent = true
		}
	}
	sum.Title, sum.Content = parseRequestPayload(record.RequestPayload)

	// 夜间勿扰折叠出来的记录：deferred_count / deferred_change 是当初一夜里
	// 攒下的次数与合计变化量。这两列只有「延迟那条」才有值，普通记录为 0，
	// 因此「> 0」就是「这条是攒了一夜的」的可靠判据，不必回查事件表。
	//
	// 次数按 1 起算：本列上线前的旧 deferred 记录没记账，但它确实被推迟了
	// 一次变化——与 deferredBriefing 的口径保持一致，宁可少报也不说成 0 次。
	if record.DeferredCount > 0 || record.DeferredChange != 0 {
		sum.DeferredConfirmed = true
		sum.DeferredCount = record.DeferredCount
		if sum.DeferredCount <= 0 {
			sum.DeferredCount = 1
		}
		sum.DeferredChange = record.DeferredChange
		sum.DeferredSince = record.CreatedAt
	}

	if n, first, deferred := countConsecutiveFailures(db, record); n > 0 {
		sum.Consecutive = n
		sum.LostCount = n
		sum.DeferredInChain = deferred
		if !first.IsZero() {
			sum.FirstFailureAt = first
		}
	}
	return sum
}

// BuildFailureSummaries 批量生成，给记录列表用（避免 N+1）。
// 只对 failed 记录生成；key 是记录 ID。
func BuildFailureSummaries(db *gorm.DB, records []models.NotificationRecord) map[uint]*FailureSummary {
	out := make(map[uint]*FailureSummary)
	for i := range records {
		if records[i].Status != models.NotificationStatusFailed {
			continue
		}
		out[records[i].ID] = BuildFailureSummary(db, &records[i])
	}
	return out
}

// AlertContentWithSummary 把摘要折成告警正文。
//
// 首行必须一眼可读（渠道 + 连续次数 + 最近错误），细节放第二段：
// 前端的消息卡片会截断长正文，别把「丢的是哪次增长」埋到看不见的地方。
func AlertContentWithSummary(channelName string, record *models.NotificationRecord, sum *FailureSummary) string {
	errMsg := record.ErrorMessage
	if errMsg == "" {
		errMsg = "未知错误"
	}
	consecutive := record.RetryCount
	if sum != nil && sum.Consecutive > 0 {
		consecutive = sum.Consecutive
	}
	if consecutive < 1 {
		consecutive = 1
	}

	var b strings.Builder
	// 错误文案本身可能已带「最近一次错误：…」（重试耗尽的结论+根因形式），
	// 再前置一次就成了「最近一次错误：已达最大重试次数（最近一次错误：…）」。
	if strings.Contains(errMsg, "最近一次错误") {
		fmt.Fprintf(&b, "渠道「%s」连续 %d 次发送失败。%s\n", channelName, consecutive, errMsg)
	} else {
		fmt.Fprintf(&b, "渠道「%s」连续 %d 次发送失败，最近一次错误：%s。\n", channelName, consecutive, errMsg)
	}

	if sum != nil && sum.HasEvent {
		parts := make([]string, 0, 2)
		if sum.ProductName != "" {
			parts = append(parts, fmt.Sprintf("产品「%s」", sum.ProductName))
		}
		if sum.MetricName != "" {
			parts = append(parts, fmt.Sprintf("指标「%s」", sum.MetricName))
		}
		b.WriteString("这次没送达的是：")
		if len(parts) > 0 {
			b.WriteString(strings.Join(parts, " · "))
			b.WriteString("，")
		}
		// 报告存在但没有值变化信息（旧值为 0、变化为 0）时，不能输出
		// 「从 0 变成 0（+0）」这种噪音，只保留「哪次增长丢了」的主体。
		// 推迟而来的记录说的是一夜的合计，这一次的具体数值只是其中一笔，
		// 用「其中最后一次」限定，免得被读成「只丢了这一下」。
		if sum.OldValue == 0 && sum.NewValue == 0 && sum.Change == 0 {
			b.WriteString("这次增长。\n")
		} else if sum.DeferredConfirmed {
			fmt.Fprintf(&b, "其中最后一次是从 %s 变成 %s%s（%s）。\n",
				formatValue(sum.OldValue), formatValue(sum.NewValue), sum.Unit, formatSignedChange(sum.Change, sum.Unit))
		} else {
			fmt.Fprintf(&b, "从 %s 变成 %s%s（%s）。\n",
				formatValue(sum.OldValue), formatValue(sum.NewValue), sum.Unit, formatSignedChange(sum.Change, sum.Unit))
		}
	}

	// 推迟而来的一条：正文必须先把「这是攒了一夜的账」说清，再谈丢了多少。
	// 只说「某次增长没送达」，用户读到的是「刚才那一下丢了」，
	// 而事实是「昨夜攒的 N 次变化、合计 X，早上补发也没送到」——两者要做的决定不同。
	if sum != nil && sum.DeferredConfirmed {
		var since string
		if !sum.DeferredSince.IsZero() {
			since = "，原发生于 " + sum.DeferredSince.Format("01-02 15:04")
		} else if !record.CreatedAt.IsZero() {
			since = "，原发生于 " + record.CreatedAt.Format("01-02 15:04")
		}
		if sum.DeferredCount >= 2 {
			fmt.Fprintf(&b, "这条是夜间勿扰推迟后补发的：昨夜共 %d 次变化，合计 %s，今天早晨补发也没送达%s。\n",
				sum.DeferredCount, formatSignedChange(sum.DeferredChange, ""), since)
		} else {
			fmt.Fprintf(&b, "这条是夜间勿扰推迟后补发的：昨夜的那次变化推迟到今天早晨补发，仍然没送达%s。\n", since)
		}
	}

	if sum != nil && sum.Consecutive > 1 && !sum.FirstFailureAt.IsZero() {
		fmt.Fprintf(&b, "这 %d 次连续失败从 %s 开始，这期间的同类增长都没有送达这个渠道。\n",
			sum.Consecutive, sum.FirstFailureAt.Format("2006-01-02 15:04"))
		if sum.DeferredInChain > 0 {
			fmt.Fprintf(&b, "其中 %d 次是夜间勿扰推迟后的补发——这几个早晨的消息都卡在这一条渠道上。\n",
				sum.DeferredInChain)
		}
	} else {
		b.WriteString("这意味着增长发生时，这个渠道不会再真实送达。\n")
	}
	b.WriteString("请到「产品 - 通知」里检查配置或重新测试。")
	return b.String()
}

// AlertContentForDigest 把「一份日报没送到」折成告警正文。
//
// 与指标告警共用入口、去重与连号，但文案不能套增长口径：日报丢的是每天早晨
// 整份摘要（含昨天的增长、断流、动量与建议），不是某一次指标变化。
// 首行仍是一眼可读的「渠道 + 连续几次 + 根因」，第二句才说明丢的是哪份日报。
func AlertContentForDigest(channelName string, record *models.NotificationRecord, sum *FailureSummary) string {
	errMsg := record.ErrorMessage
	if errMsg == "" {
		errMsg = "未知错误"
	}
	consecutive := record.RetryCount
	if sum != nil && sum.Consecutive > 0 {
		consecutive = sum.Consecutive
	}
	if consecutive < 1 {
		consecutive = 1
	}

	var b strings.Builder
	// 与 AlertContentWithSummary 同样的嵌套保护：错误文案可能已带「最近一次错误」。
	if strings.Contains(errMsg, "最近一次错误") {
		fmt.Fprintf(&b, "渠道「%s」连续 %d 次没送达「每日摘要」。%s\n", channelName, consecutive, errMsg)
	} else {
		fmt.Fprintf(&b, "渠道「%s」连续 %d 次没送达「每日摘要」，最近一次错误：%s。\n", channelName, consecutive, errMsg)
	}
	b.WriteString("这次丢的是每日摘要（不是指标触发的通知），里面有你昨天的增长、断流和今天建议。\n")

	// 日报也可能被勿扰推迟：07:00 撞上 22:00–08:00 的窗口时，那天的摘要是
	// 「窗口结束后补发」的第一条。补发失败必须把「它是被推迟的」说出来，
	// 否则用户按「今天早晨 07:00 没收到」去排查，时间点根本对不上。
	if sum != nil && sum.DeferredConfirmed {
		since := sum.DeferredSince
		if since.IsZero() {
			since = record.CreatedAt
		}
		if !since.IsZero() {
			fmt.Fprintf(&b, "这份摘要是撞上夜间勿扰、推迟到窗口结束后补发的（原定 %s），补发这一次也没送达。\n",
				since.Format("01-02 15:04"))
		} else {
			b.WriteString("这份摘要是撞上夜间勿扰、推迟到窗口结束后补发的，补发这一次也没送达。\n")
		}
	}

	var digestTitle string
	if sum != nil {
		digestTitle = sum.Title
	} else {
		digestTitle, _ = parseRequestPayload(record.RequestPayload)
	}
	if strings.TrimSpace(digestTitle) != "" {
		fmt.Fprintf(&b, "没送到的是这一份：「%s」。\n", digestTitle)
	}

	if sum != nil && sum.Consecutive > 1 && !sum.FirstFailureAt.IsZero() {
		fmt.Fprintf(&b, "这 %d 次连续失败从 %s 开始，这几天的每日摘要都没有送达这个渠道。\n",
			sum.Consecutive, sum.FirstFailureAt.Format("2006-01-02 15:04"))
		if sum.DeferredInChain > 1 {
			fmt.Fprintf(&b, "其中 %d 份是被夜间勿扰推迟后补发失败的——早上那段窗口结束后，它们也都没送到。\n",
				sum.DeferredInChain)
		}
	} else {
		b.WriteString("这意味着今天早晨的摘要没有送到，你不打开记录就不会知道它发失败了。\n")
	}
	b.WriteString("请到「产品 - 通知」里检查配置或重新测试。")
	return b.String()
}

// countConsecutiveFailures 从本次记录往前数「同渠道 + 同指标」的连续失败段，
// 返回段内条数、最早一条的时间，以及段内「由夜间勿扰推迟而来」的条数。
//
// 按指标分开数：一个渠道挂全部指标时，指标 A 连坏 5 次而指标 B 刚成功过，
// 合并计数会把两件事说成一件。中间遇到 success 就断开（渠道恢复过）。
//
// 记住：扫描集合 = failed（含推迟补发失败的）+ deferred（窗口里还没发出去的）
// + success（断点）。success 必须进集合，否则「上周坏过、修好了、今天又坏」
// 会被数成一条长连号——成员根本不在集合里，就无从断开。
// 待发/重试中（pending/processing/retrying）既不断开也不计数：
// 它们既不是「已经丢了」，也不是「送达了」。
func countConsecutiveFailures(db *gorm.DB, record *models.NotificationRecord) (int, time.Time, int) {
	query := db.Model(&models.NotificationRecord{}).
		Where("notification_config_id = ?", record.NotificationConfigID).
		Where("status IN ?", []string{
			models.NotificationStatusFailed,
			models.NotificationStatusDeferred,
			models.NotificationStatusSuccess,
		}).
		// 按时间窗取，而不是按行数截断：渠道连坏 60 次时，
		// Limit(50) 会把「连续 60 次」数成 50，告警说错量级。
		Where("created_at >= ? AND created_at <= ?",
			record.CreatedAt.Add(-failureSummaryLookback), record.CreatedAt)
	// 按「同类失败」数：日报失败说「连续 N 次」就该是 N 天日报没送到，
	// 把同渠道的指标失败混进来，用户会以为渠道已经坏了 N 次（其实可能是两件事）。
	if record.Trigger == models.NotificationTriggerDigest {
		query = query.Where("trigger = ?", models.NotificationTriggerDigest)
	} else if record.MetricID != 0 {
		query = query.Where("metric_id = ?", record.MetricID)
	}
	var recent []models.NotificationRecord
	if err := query.Select("id", "status", "created_at", "deferred_count", "deferred_change").
		Order("created_at ASC, id ASC").
		Find(&recent).Error; err != nil {
		return 0, time.Time{}, 0
	}
	if len(recent) == 0 {
		return 0, time.Time{}, 0
	}

	// 找本次记录在窗口内的位置；同一 created_at 用 ID 排序保证位置稳定。
	idx := -1
	for i := len(recent) - 1; i >= 0; i-- {
		if recent[i].ID == record.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return 1, record.CreatedAt, 0
	}

	count := 0
	deferred := 0
	var first time.Time
	cursor := recent[idx].CreatedAt
	// 从 idx 往前数，相邻失败间隔不超过窗口就视为同一段；
	// 中途遇到成功即断（渠道恢复过），超过窗口也断（中间有过平静期）。
	for i := idx; i >= 0; i-- {
		gap := cursor.Sub(recent[i].CreatedAt)
		if count > 0 && gap > consecutiveFailureWindow {
			break
		}
		if recent[i].Status == models.NotificationStatusSuccess {
			break
		}
		count++
		if recent[i].DeferredCount > 0 || recent[i].DeferredChange != 0 {
			deferred++
		}
		first = recent[i].CreatedAt
		cursor = recent[i].CreatedAt
	}
	return count, first, deferred
}

// consecutiveFailureWindow 认为两次失败属于同一段的相邻间隔上限。
// 同渠道同指标连续触发的失败互相之间不会隔太久；超过就当作中间有过
// 「没有触发的平静期」，不再算连续。
const consecutiveFailureWindow = 7 * 24 * time.Hour

// failureSummaryLookback 连号统计往回看的时间上限。链最长也只会比窗口多滚一次，
// 90 天足够覆盖「天天失败」的长故障，又不会扫全表。
const failureSummaryLookback = 90 * 24 * time.Hour

// failureWithLastError 把「结论」和「最近一次真实错误」拼在一起。
// 只写结论（已达最大重试次数）等于没说：用户要修的是连接被拒/401 这类根因。
func failureWithLastError(lastError, conclusion string) string {
	last := strings.TrimSpace(lastError)
	if last == "" {
		return conclusion
	}
	if strings.Contains(last, conclusion) {
		return last
	}
	return conclusion + "（最近一次错误：" + last + "）"
}

// parseRequestPayload 从记录里取真正要送达的标题/正文。
// 老记录可能是别的 JSON 形状，解析失败返回空串（摘要里不出现空字段即可）。
func parseRequestPayload(raw string) (string, string) {
	if raw == "" {
		return "", ""
	}
	var payload struct {
		Title   string `json:"title"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return "", ""
	}
	return payload.Title, payload.Content
}

func formatValue(v float64) string {
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d", int64(v))
	}
	return fmt.Sprintf("%.1f", v)
}

func formatSignedChange(change float64, unit string) string {
	if change == float64(int64(change)) {
		return fmt.Sprintf("%+d%s", int64(change), unit)
	}
	return fmt.Sprintf("%+.1f%s", change, unit)
}
