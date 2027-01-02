package models

import (
	"time"

	"gorm.io/gorm"
)

// NotificationStatus 通知状态常量
const (
	NotificationStatusPending  = "pending"  // 待发送
	NotificationStatusSuccess  = "success"  // 发送成功
	NotificationStatusFailed   = "failed"   // 发送失败（已达最大重试次数）
	NotificationStatusRetrying = "retrying" // 重试中
	// NotificationStatusProcessing 是 worker 已领取、正在发送的瞬时状态。
	// 用独立状态而不是只推后 next_retry_at：并发 worker 依赖「状态变更」
	// 抢占，同一记录只有一个能把 retrying/pending 改成 processing。
	NotificationStatusProcessing = "processing" // 发送中（已领取）
	// NotificationStatusLocalExec 是「本地执行型渠道」的中性终态：
	// 服务端本就不承担它的送达，投递动作在用户浏览器里完成（如 browser_push 的前端
	// Notification）。既不能记 success（服务端没发送任何字节，记成功会污染送达统计，
	// 并让可用性判定把一条从未验证过的渠道读成「可用」），也不能记 failed（失败语义是
	// 「本该送达却没送到」，会触发渠道告警与体检红灯）。它不进重试队列，不计入失败率。
	NotificationStatusLocalExec = "local_exec"
	// NotificationStatusDeferred 是「夜间勿扰窗口」里被推迟的记录：
	// 触发条件已经命中，但此刻是用户明确说了「别吵」的钟点。
	// 它不是失败（渠道没坏），也不是成功（还没送达），更不是本地执行。
	// next_retry_at 存补发时刻（窗口结束），重试 worker 到点后按「首次发送」
	// 处理——不计重试次数，失败也从第一轮退避开始。
	NotificationStatusDeferred = "deferred"
)

// NotificationRecord 通知发送记录
type NotificationRecord struct {
	ID                   uint   `json:"id" gorm:"primaryKey"`
	NotificationConfigID uint   `json:"notification_config_id" gorm:"not null;index"`
	MetricID             uint   `json:"metric_id" gorm:"index"`
	MetricReportID       uint   `json:"metric_report_id" gorm:"index"`
	Status               string `json:"status" gorm:"type:varchar(20);not null;default:'pending';index"`
	// DeferredCount / DeferredChange 只在 status=deferred 时有意义：
	// 这条记录在夜间勿扰窗口里被折叠了几次变化、这些变化合计是多少。
	//
	// 存在的理由：折叠让用户早上只收到一条，但正文仍按「最后一次变化」渲染，
	// 于是 2 点涨 10、4 点涨 40 在早上看起来只涨了 40。用户读不出「这是攒的」，
	// 会以为通知漏了。补发时用它拼一句摘要，说清次数与合计。
	DeferredCount  int     `json:"deferred_count" gorm:"default:0"`
	DeferredChange float64 `json:"deferred_change" gorm:"default:0"`
	// Trigger 标记真实发送还是手动测试：早期记录没有该列，回填为 metric。
	Trigger         string `json:"trigger" gorm:"type:varchar(20);not null;default:'metric'"`
	RequestPayload  string `json:"request_payload" gorm:"type:text"`
	ResponsePayload string `json:"response_payload" gorm:"type:text"`
	ErrorMessage    string `json:"error_message" gorm:"type:text"`

	// DeliveredByNotificationID 是「这条消息最终由哪个渠道送出」。
	//
	// NotificationConfigID 记的是「按哪条渠道的规则触发、在哪条记录下追踪」，
	// 主渠道坏掉、后备渠道送出时两者会不一样。用户点开一条 success 记录，
	// 看到的是主渠道的名字却不知道它其实没发出去——这不叫送达，叫误会。
	// 0 表示老记录（由 NotificationConfigID 自己送出），读侧按它回落。
	DeliveredByNotificationID uint `json:"delivered_by_notification_id,omitempty" gorm:"default:0"`
	// FallbackAttempts 是这次投递里「成功的渠道之外，试过并失败的渠道」的轨迹快照
	// （JSON 数组，见 FallbackTrace）。只在走过兜底链时写，普通记录为空：
	// 记录页要能区分「主力失败但备用送达」和「全都失败」，前者必须留下谁坏了。
	FallbackAttempts string         `json:"fallback_attempts" gorm:"type:text"`
	RetryCount       int            `json:"retry_count" gorm:"default:0"`
	NextRetryAt      *time.Time     `json:"next_retry_at" gorm:"index"`
	CreatedAt        time.Time      `json:"created_at"`
	UpdatedAt        time.Time      `json:"updated_at"`
	DeletedAt        gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	NotificationConfig ProductNotification `json:"notification_config" gorm:"foreignKey:NotificationConfigID"`
	Metric             Metric              `json:"metric" gorm:"foreignKey:MetricID"`
}

// TableName 指定表名
func (NotificationRecord) TableName() string {
	return "notification_records"
}

// 记录来源
const (
	NotificationTriggerMetric = "metric" // 真实指标变化触发
	NotificationTriggerManual = "manual" // 用户手动测试（仅用于可用性判定，不占用指标外键）
	// NotificationTriggerDigest 是「每日摘要已送达」的独立事实记录。
	// 它与 metric 一样是真实发送成功（参与可用性判定），但能按 trigger 单独查询，
	// 不再借用「手动测试」冒充渠道验证。
	NotificationTriggerDigest = "digest" // 每日摘要发送成功
)

// IsRetryable 判断是否可以重试
func (r *NotificationRecord) IsRetryable(maxRetries int) bool {
	return r.Status == NotificationStatusRetrying && r.RetryCount < maxRetries
}

// IsPermanentlyFailed 判断是否永久失败
func (r *NotificationRecord) IsPermanentlyFailed() bool {
	return r.Status == NotificationStatusFailed
}

// NotificationStats 通知统计信息
type NotificationStats struct {
	TotalSent     int64      `json:"total_sent"`
	SuccessCount  int64      `json:"success_count"`
	FailureCount  int64      `json:"failure_count"`
	RetryingCount int64      `json:"retrying_count"`
	LastSentAt    *time.Time `json:"last_sent_at"`
	SuccessRate   float64    `json:"success_rate"`
	IsHealthy     bool       `json:"is_healthy"`

	// 可用性：手动测试是最直接的证据，真实发送是间接证据。
	LastManualAt      *time.Time `json:"last_manual_at"`
	LastManualSuccess *bool      `json:"last_manual_success"`
	LastSuccessAt     *time.Time `json:"last_success_at"`
	LastFailureAt     *time.Time `json:"last_failure_at"`
	LastError         string     `json:"last_error"`
	Availability      string     `json:"availability"`

	// DeliveredAsFallback 表示「最近一次成功」是作为别的渠道的后备送出的。
	// 用户要看的是「它自己还发不发得动」，把「替别人送过一次」读成「它好了」
	// 会让一条从没成功过的主渠道一直显示正常。
	DeliveredAsFallback bool `json:"delivered_as_fallback"`
	// FallbackForNames 是这条渠道作为后备时，替哪几个主渠道兜过底（启用渠道名）。
	// 列表页据此直接说「它正在给 X 兜底」，而不必让用户点进每条记录去翻。
	FallbackForNames []string `json:"fallback_for_names"`
}

// 渠道可用性判定结果
const (
	// AvailabilityVerified 最近一次手动测试成功
	AvailabilityVerified = "verified"
	// AvailabilityOK 最近一次真实发送成功，且之后没有失败
	AvailabilityOK = "ok"
	// AvailabilityDegraded 最近一次失败，但历史上成功过
	AvailabilityDegraded = "degraded"
	// AvailabilityBroken 只有失败记录
	AvailabilityBroken = "broken"
	// AvailabilityUnknown 从未测试也从未真实发送
	AvailabilityUnknown = "unknown"
	// AvailabilityLocal 本地执行型渠道：投递动作在用户浏览器里，
	// 服务端没有可验证的送达证据，也就谈不上「可用/坏了」。
	AvailabilityLocal = "local"
)

// DetermineAvailability 依据「最晚一次证据」判定渠道可用性。
//
//	最晚一次是手动测试成功 → verified（直接验证了渠道本身）
//	最晚一次是真实成功       → ok
//	最晚一次失败但曾成功过   → degraded
//	只有失败                 → broken
//	没有任何记录             → unknown
func (s *NotificationStats) DetermineAvailability() {
	var manualAt, successAt, failureAt time.Time
	if s.LastManualAt != nil {
		manualAt = *s.LastManualAt
	}
	if s.LastSuccessAt != nil {
		successAt = *s.LastSuccessAt
	}
	if s.LastFailureAt != nil {
		failureAt = *s.LastFailureAt
	}
	if manualAt.IsZero() && successAt.IsZero() && failureAt.IsZero() {
		s.Availability = AvailabilityUnknown
		return
	}

	manualKnown := !manualAt.IsZero() && s.LastManualSuccess != nil
	manualSuccess := manualKnown && *s.LastManualSuccess
	if manualKnown && !manualSuccess && manualAt.After(failureAt) {
		failureAt = manualAt
	}
	if manualSuccess && manualAt.After(successAt) {
		successAt = manualAt
	}

	hasSuccess := !successAt.IsZero()
	hasFailure := !failureAt.IsZero()
	if hasFailure && (!hasSuccess || failureAt.After(successAt)) {
		if hasSuccess {
			s.Availability = AvailabilityDegraded
		} else {
			s.Availability = AvailabilityBroken
		}
		return
	}
	if manualSuccess && successAt.Equal(manualAt) {
		s.Availability = AvailabilityVerified
		return
	}
	s.Availability = AvailabilityOK
}

// NotificationTestResult 手动测试结果。
// 单独成表而不是复用 notification_records：测试与指标无关，
// 记录表有 fk_notification_records_metric 外键，写 0 会插入失败。
type NotificationTestResult struct {
	ID                   uint      `json:"id" gorm:"primaryKey"`
	NotificationConfigID uint      `json:"notification_config_id" gorm:"not null;index"`
	Success              bool      `json:"success" gorm:"not null;default:false"`
	ErrorMessage         string    `json:"error_message" gorm:"type:text"`
	CreatedAt            time.Time `json:"created_at" gorm:"index"`
}

// TableName 指定表名
func (NotificationTestResult) TableName() string {
	return "notification_test_results"
}

// CalculateSuccessRate 计算成功率
func (s *NotificationStats) CalculateSuccessRate() {
	if s.TotalSent > 0 {
		s.SuccessRate = float64(s.SuccessCount) / float64(s.TotalSent) * 100
	} else {
		s.SuccessRate = 0
	}
}

// DetermineHealth 判断健康状态（成功率 >= 80% 或无发送记录视为健康）
func (s *NotificationStats) DetermineHealth() {
	s.IsHealthy = s.TotalSent == 0 || s.SuccessRate >= 80
}
