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

	if n, first := countConsecutiveFailures(db, record); n > 0 {
		sum.Consecutive = n
		sum.LostCount = n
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
		if sum.OldValue == 0 && sum.NewValue == 0 && sum.Change == 0 {
			b.WriteString("这次增长。\n")
		} else {
			fmt.Fprintf(&b, "从 %s 变成 %s%s（%s）。\n",
				formatValue(sum.OldValue), formatValue(sum.NewValue), sum.Unit, formatSignedChange(sum.Change, sum.Unit))
		}
	}

	if sum != nil && sum.Consecutive > 1 && !sum.FirstFailureAt.IsZero() {
		fmt.Fprintf(&b, "这 %d 次连续失败从 %s 开始，这期间的同类增长都没有送达这个渠道。\n",
			sum.Consecutive, sum.FirstFailureAt.Format("2006-01-02 15:04"))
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
	} else {
		b.WriteString("这意味着今天早晨的摘要没有送到，你不打开记录就不会知道它发失败了。\n")
	}
	b.WriteString("请到「产品 - 通知」里检查配置或重新测试。")
	return b.String()
}

// countConsecutiveFailures 从本次记录往前数「同渠道 + 同指标」的连续 failed 段，
// 返回段内条数与最早一条的时间。
//
// 按指标分开数：一个渠道挂全部指标时，指标 A 连坏 5 次而指标 B 刚成功过，
// 合并计数会把两件事说成一件。中间遇到 success 就断开（渠道恢复过）。
func countConsecutiveFailures(db *gorm.DB, record *models.NotificationRecord) (int, time.Time) {
	query := db.Model(&models.NotificationRecord{}).
		Where("notification_config_id = ? AND status = ?",
			record.NotificationConfigID, models.NotificationStatusFailed).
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
	if err := query.Select("id", "created_at").
		Order("created_at ASC, id ASC").
		Find(&recent).Error; err != nil {
		return 0, time.Time{}
	}
	if len(recent) == 0 {
		return 0, time.Time{}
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
		return 1, record.CreatedAt
	}

	count := 0
	var first time.Time
	cursor := recent[idx].CreatedAt
	// 从 idx 往前数，相邻失败间隔不超过窗口就视为同一段；超过即断（中间有过平静期）。
	for i := idx; i >= 0; i-- {
		gap := cursor.Sub(recent[i].CreatedAt)
		if count > 0 && gap > consecutiveFailureWindow {
			break
		}
		count++
		first = recent[i].CreatedAt
		cursor = recent[i].CreatedAt
	}
	return count, first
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
