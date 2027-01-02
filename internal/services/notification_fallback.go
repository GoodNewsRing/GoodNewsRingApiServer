package services

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// 兜底链：主力渠道坏了，还有一条能送到。
//
// 问题：一个产品上「微信 + 邮件 + 短信」三条渠道，条件命中时三条各自独立发送；
// 微信 webhook 挂了，那条增长就只留在一条 failed 记录里，邮件那条照样会发——
// 用户以为自己「配了三条所以总有兜底」，其实三条谁都救不了谁。
//
// 做法：在渠道上挂一个「主力渠道」，本条渠道作为它失败后的后备。
//   - 只对当前这次投递生效：主渠道先试，可重试类错误（网络/5xx）就改由后备渠道
//     送出，并留下实际送达渠道与尝试轨迹；不可重试类错误（配置错、被删）直接
//     按老行为判失败并告警——补一次发只会失败得更彻底，还拖慢重试。
//   - 没配主力渠道（FallbackNotificationID 为空）时，行为与现状一字不差：
//     这条渠道对每次变化仍然独立发送，不读库、不建轨迹。
//   - 候选只限同产品下**已启用**的渠道，且链条不允许成环（保存时就拦住）。

// FallbackTrace 是兜底链上「一个渠道试过但没成功」的轨迹。
//
// 为什么落快照而不是每次新建一条记录：记录页的主线是「这条增长有没有送到」，
// 一次投递只该有一条记录。谁坏了、坏在哪一步，是这条记录的附注。
type FallbackTrace struct {
	NotificationID   uint   `json:"notification_id"`
	NotificationName string `json:"notification_name"`
	Type             string `json:"type"`
	ErrorCode        string `json:"error_code,omitempty"`
	Error            string `json:"error"`
	Retryable        bool   `json:"retryable"`
	At               string `json:"at"`
}

// FallbackOutcome 描述一次投递最终由哪条渠道送出、中间试过谁。
type FallbackOutcome struct {
	// Notification 是实际送达的渠道（没走过兜底链时就是主力渠道本身）。
	Notification *models.ProductNotification
	// Delivered 这一次消息确实送到了某个人手上（主力或后备，都算）。
	Delivered bool
	// PrimaryFailed 主力渠道这一轮没送出去（无论后缀是否送达）。
	PrimaryFailed bool
	// PrimaryError 主力渠道这一轮的错误；送达成功时为 nil。
	PrimaryError error
	// Traces 主渠道与中间被跳过/失败的后备渠道。
	Traces []FallbackTrace
}

// DeliverWithFallback 尝试把一条消息送达，主力失败时沿 FallbackNotificationID 走后备链。
//
// 返回值同时说明三件事：谁送出去的、主力是否失败、路上试过谁。
// 判断「整条投递算成功还是失败」仍由调用方按现有规则做（可重试进重试队列等），
// 这里只回答「有没有送到、谁送的」——单一职责，方便各个调用方（评估器、
// 重试 worker、日报）复用同一套次序，而不是各写一份。
func DeliverWithFallback(
	db *gorm.DB,
	notifier *NotificationService,
	primary *models.ProductNotification,
	title, content string,
) FallbackOutcome {
	out := FallbackOutcome{Notification: primary}
	if notifier == nil {
		out.PrimaryError = fmt.Errorf("通知服务不可用")
		out.PrimaryFailed = true
		out.Delivered = false
		return out
	}
	if db == nil || primary.FallbackNotificationID == nil || *primary.FallbackNotificationID == 0 {
		// 未配置后备：默认路径，与改造前完全一致（一次调用、一份错误）。
		err := notifier.SendNotification(primary, title, content)
		out.PrimaryError = err
		out.PrimaryFailed = err != nil
		out.Delivered = err == nil
		return out
	}

	// 本地执行型渠道没有服务端投递动作，也不该拿它当后备：
	// 「主渠道坏了，改由浏览器弹窗送达」只有在用户浏览器当时恰好在看着时成立，
	// 服务端无法确认。保存接口已拦住，这里再拦一次防历史数据。
	if IsLocalExecChannel(primary) {
		err := notifier.SendNotification(primary, title, content)
		out.PrimaryError = err
		out.PrimaryFailed = err != nil
		out.Delivered = err == nil
		return out
	}

	err := notifier.SendNotification(primary, title, content)
	if err == nil {
		out.Delivered = true
		return out
	}
	out.PrimaryError = err
	out.PrimaryFailed = true
	if IsLocalExecOnlyError(err) {
		return out
	}
	// 不可重试的错误（配置写错、机器人被删、URL 非法）再拿后备渠道试一次没有意义：
	// 重试链本身也会立即判失败，多试一次只是让这条消息晚一点被告知丢掉。
	if !IsRetryableError(err) {
		return out
	}

	out.Traces = append(out.Traces, traceOf(primary, err))

	visited := map[uint]bool{primary.ID: true}
	next := primary
	// 链长上限兜底：保存时已拒绝成环与自指，这里只防手工改库或并发写坏数据。
	for i := 0; i < maxFallbackChain; i++ {
		if next.FallbackNotificationID == nil || *next.FallbackNotificationID == 0 {
			break
		}
		fallbackID := *next.FallbackNotificationID
		if visited[fallbackID] {
			return out
		}

		var candidate models.ProductNotification
		if err := db.First(&candidate, fallbackID).Error; err != nil {
			out.Traces = append(out.Traces, FallbackTrace{
				NotificationID: fallbackID,
				ErrorCode:      "FALLBACK_MISSING",
				Error:          "后备渠道不存在或已被删除",
				At:             time.Now().Format(time.RFC3339),
			})
			return out
		}
		visited[candidate.ID] = true

		// 候选只限同产品、已启用的渠道：别的产品的渠道不该替这个产品发言，
		// 被用户关掉的渠道本来就不该再收到任何东西。
		if candidate.ProductID != primary.ProductID {
			out.Traces = append(out.Traces, traceOf(&candidate, NewNonRetryableError(
				"FALLBACK_CROSS_PRODUCT", "后备渠道不属于该产品，已跳过", nil)))
			return out
		}
		if !candidate.Enabled {
			out.Traces = append(out.Traces, traceOf(&candidate, NewNonRetryableError(
				"FALLBACK_DISABLED", "后备渠道已停用，已跳过", nil)))
			return out
		}
		// 本地执行型渠道不能承担兜底：见上面同一个理由。
		if IsLocalExecChannel(&candidate) {
			out.Traces = append(out.Traces, traceOf(&candidate, NewNonRetryableError(
				"FALLBACK_LOCAL_ONLY", "后备渠道只能由浏览器本地送达，已跳过", nil)))
			return out
		}

		fallbackErr := notifier.SendNotification(&candidate, title, content)
		if fallbackErr == nil {
			out.Notification = &candidate
			out.PrimaryError = err
			out.Delivered = true
			return out
		}
		out.Traces = append(out.Traces, traceOf(&candidate, fallbackErr))
		if IsLocalExecOnlyError(fallbackErr) || !IsRetryableError(fallbackErr) {
			// 后备也坏在「重试不会变好」的地方：再往后传只会继续失败。
			return out
		}
		next = &candidate
	}
	return out
}

// maxFallbackChain 是兜底链最多走几跳。用户实际不会配很长的链，这里只是防坏数据。
const maxFallbackChain = 5

func traceOf(n *models.ProductNotification, err error) FallbackTrace {
	t := FallbackTrace{
		NotificationID:   n.ID,
		NotificationName: notificationDisplayName(n),
		Type:             string(n.Type),
		Error:            err.Error(),
		Retryable:        IsRetryableError(err),
		At:               time.Now().Format(time.RFC3339),
	}
	if ne, ok := err.(*NotificationError); ok {
		t.ErrorCode = ne.Code
	}
	return t
}

// MarshalFallbackTraces 把轨迹写成记录上的快照列；空轨迹返回空串（老记录同款）。
func MarshalFallbackTraces(traces []FallbackTrace) string {
	if len(traces) == 0 {
		return ""
	}
	b, err := json.Marshal(traces)
	if err != nil {
		return ""
	}
	return string(b)
}

// FallbackLanding 是记录页要的一句话结论：
// 「主力失败但备用送达」与「全部失败」不能都显示成一句『发送失败』。
type FallbackLanding struct {
	// PrimaryName/PrimaryType 是这条记录本来的渠道。
	PrimaryName string `json:"primary_name"`
	PrimaryType string `json:"primary_type"`
	// DeliveredByName 实际送出它的渠道名；与主渠道同名时表示主力自己送出的。
	DeliveredByName string `json:"delivered_by_name"`
	// PrimaryFailed 主力这一轮没发出去。
	PrimaryFailed bool `json:"primary_failed"`
	// Kind 是给前端本地化用的两档结论：
	//   fallback_delivered —— 主力失败，但后备送到了（消息没丢）；
	//   all_failed         —— 主力与后备都没送到（消息丢了，要手动补）。
	// 前端按 Kind 取自己的文案，避免后端中文句子被直接渲染到英文界面。
	Kind string `json:"kind"`
	// SummaryEn 是英文版的一句话结论，只在列表里展示、不参与本地化决策。
	SummaryEn string `json:"summary_en,omitempty"`
	// Attempts 主渠道与中间被跳过/失败的后备渠道轨迹。
	Attempts []FallbackTrace `json:"attempts"`
}

// 兜底结论的两档取值，前端与后端共用同一套字符串（不做本地化翻译）。
const (
	FallbackKindDelivered = "fallback_delivered"
	FallbackKindAllFailed = "all_failed"
)

// DescribeFallbackLandings 为一批记录批量派生兜底结论（记录列表用）。
//
// 只处理「有兜底痕迹」的记录：FallbackAttempts 非空或 DeliveredByNotificationID 非 0。
// 普通记录几乎占满一页，不该为了它们每条都查一次库。
func DescribeFallbackLandings(db *gorm.DB, records []models.NotificationRecord) map[uint]*FallbackLanding {
	out := make(map[uint]*FallbackLanding)
	for i := range records {
		r := &records[i]
		if r.FallbackAttempts == "" && r.DeliveredByNotificationID == 0 {
			continue
		}
		if landing := DescribeRecordFallback(db, r); landing != nil {
			out[r.ID] = landing
		}
	}
	return out
}

// DescribeRecordFallback 从一条记录的既有列派生兜底结论，读侧不落库。
//
// 没有兜底痕迹（FallbackAttempts 为空且 DeliveredByNotificationID 为 0）时返回 nil：
// 绝大多数记录都是这种，前端不必为它们多渲染一段。
func DescribeRecordFallback(db *gorm.DB, record *models.NotificationRecord) *FallbackLanding {
	if record == nil {
		return nil
	}
	// 既没走过兜底链、也不是换人送达：普通记录，返回 nil，让调用方保留原有渲染。
	// 「failed 但没有兜底痕迹」也走这里——那种失败由已有的失败摘要负责说清楚。
	if record.FallbackAttempts == "" && record.DeliveredByNotificationID == 0 {
		return nil
	}
	out := &FallbackLanding{Attempts: []FallbackTrace{}}
	if record.FallbackAttempts != "" {
		_ = json.Unmarshal([]byte(record.FallbackAttempts), &out.Attempts)
	}
	if db != nil {
		var primary models.ProductNotification
		if err := db.Select("id", "name", "type").First(&primary, record.NotificationConfigID).Error; err == nil {
			out.PrimaryName = notificationDisplayName(&primary)
			out.PrimaryType = string(primary.Type)
		}
		if record.DeliveredByNotificationID != 0 {
			var delivered models.ProductNotification
			if err := db.Select("id", "name", "type").First(&delivered, record.DeliveredByNotificationID).Error; err == nil {
				out.DeliveredByName = notificationDisplayName(&delivered)
			}
		}
	}
	if out.DeliveredByName == "" {
		// 没写实际送达渠道：记录是主力自己送出的（或老记录）。
		out.DeliveredByName = out.PrimaryName
	}
	if record.DeliveredByNotificationID != 0 && out.DeliveredByName == "" {
		// 送达渠道已从库里删掉：如实说「已删除」，而不是回落成主渠道名让人误以为主力送的。
		out.DeliveredByName = "已删除的渠道"
	}
	out.PrimaryFailed = record.DeliveredByNotificationID != 0 ||
		record.Status == models.NotificationStatusFailed ||
		record.Status == models.NotificationStatusRetrying

	if out.FallbackDelivered() {
		// 主力失败但换人送到了：这条消息没丢，只是换了个口子。
		out.Kind = FallbackKindDelivered
		out.SummaryEn = fmt.Sprintf("primary channel %q failed; delivered by fallback channel %q", out.PrimaryName, out.DeliveredByName)
	} else if out.PrimaryFailed {
		// 主力失败、后备也没接住（或根本没配后备）：消息丢了。
		// 允许「配了后备但全挂」和「只有一个渠道挂掉」共用这一档——
		// 用户要做的事相同：去修渠道、或者手动补发。
		out.Kind = FallbackKindAllFailed
		names := make([]string, 0, len(out.Attempts))
		for _, t := range out.Attempts {
			names = append(names, t.NotificationName)
		}
		if len(names) == 0 {
			out.SummaryEn = fmt.Sprintf("channel %q failed", out.PrimaryName)
		} else {
			out.SummaryEn = fmt.Sprintf("primary channel %q and fallback channels %q all failed", out.PrimaryName, strings.Join(names, ", "))
		}
	} else {
		// 主力自己发成功，且带兜底痕迹（旧记录/探测成功）：不算兜底结论。
		out.Kind = ""
	}
	return out
}

// FallbackDelivered 说明这次是「换人送达」：主力失败、但消息确实送到了另一条渠道。
// 与 PrimaryFailed 一起构成两档事实——全都失败（丢消息）、换了人送达（没丢）。
func (l *FallbackLanding) FallbackDelivered() bool {
	if l == nil {
		return false
	}
	return l.PrimaryFailed && l.DeliveredByName != "" && l.DeliveredByName != l.PrimaryName
}

// Summary 是给告警正文/记录详情用的一句话，说清「谁坏了、谁送到了 / 谁都没送到」。
func (l *FallbackLanding) Summary() string {
	if l == nil {
		return ""
	}
	names := make([]string, 0, len(l.Attempts))
	for _, t := range l.Attempts {
		names = append(names, t.NotificationName)
	}
	failedPart := strings.Join(names, "、")
	switch {
	case l.PrimaryFailed && l.DeliveredByName != "" && l.DeliveredByName != l.PrimaryName:
		return fmt.Sprintf("主力渠道「%s」发送失败，已由后备渠道「%s」送达", l.PrimaryName, l.DeliveredByName)
	case l.PrimaryFailed && failedPart != "":
		return fmt.Sprintf("主力渠道「%s」与后备渠道「%s」都没送达", l.PrimaryName, failedPart)
	case l.PrimaryFailed:
		return fmt.Sprintf("渠道「%s」发送失败", l.PrimaryName)
	default:
		return fmt.Sprintf("渠道「%s」发送成功", l.DeliveredByName)
	}
}

func notificationDisplayName(n *models.ProductNotification) string {
	if n == nil {
		return ""
	}
	if n.Name != "" {
		return n.Name
	}
	return string(n.Type)
}

// CalculateNextRetryTimeForFallback 是给「主力失败、后备也失败」的投递算下次重试时刻。
// 与重试 worker 的指数退避同一口径，只是把渠道自身的重试间隔取回来。
func CalculateNextRetryTimeForFallback(n *models.ProductNotification, retryCount int) time.Time {
	interval := 30
	if n != nil && n.RetryInterval > 0 {
		interval = n.RetryInterval
	}
	return NewRetryWorker().CalculateNextRetryTime(retryCount, interval)
}

// outcomeErr 把「这次投递算不算失败」从结果里取出来。
//
// 只关心送达与否：主力失败但后备送达，仍然是成功（用户收到了）。
// 留成函数而不是方法，是为了让调用点读起来只有一行，不至于把
// 「谁送的」与「算不算失败」两件事混在一起。
func outcomeErr(out FallbackOutcome) error {
	if out.Delivered {
		return nil
	}
	return out.PrimaryError
}
