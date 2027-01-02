package services

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// NotificationRecordService 通知记录服务
type NotificationRecordService struct {
	db *gorm.DB
}

// NewNotificationRecordService 创建通知记录服务
func NewNotificationRecordService() *NotificationRecordService {
	return &NotificationRecordService{
		db: database.DB,
	}
}

// NewNotificationRecordServiceWithDB 使用指定数据库创建服务（用于测试）
func NewNotificationRecordServiceWithDB(db *gorm.DB) *NotificationRecordService {
	return &NotificationRecordService{db: db}
}

// CreateRecord 创建通知记录
func (s *NotificationRecordService) CreateRecord(record *models.NotificationRecord) error {
	return s.db.Create(record).Error
}

// FindPendingDeferred 找出该渠道对该指标「还没到补发时刻」的勿扰记录。
//
// 用来做夜间折叠：同一夜同一个渠道对同一个指标只留一条待补发记录，
// 后到的变化改写它的标题/正文而不是再建一条。否则用户早上会被
// 「凌晨 3 点涨了」「4 点又涨了」……一串消息轰炸，比不开勿扰还烦。
func (s *NotificationRecordService) FindPendingDeferred(configID, metricID uint, now time.Time) (*models.NotificationRecord, error) {
	var record models.NotificationRecord
	err := s.db.Where("notification_config_id = ? AND metric_id = ? AND status = ? AND next_retry_at > ?",
		configID, metricID, models.NotificationStatusDeferred, now).
		Order("next_retry_at DESC").
		First(&record).Error
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, nil
		}
		return nil, err
	}
	return &record, nil
}

// UpdateDeferredPayload 用最新的渲染结果改写一条待补发的勿扰记录，
// 同时把这次变化累加进「这一夜共几次、合计多少」。
//
// 折叠让用户早上只收到一条，正文却是最后一次渲染——不累计的话，
// 2 点 +10、4 点 +40 在早上读起来只有 +40，用户会以为漏了一条。
func (s *NotificationRecordService) UpdateDeferredPayload(recordID uint, payload string, reportID uint, change float64) error {
	return s.db.Model(&models.NotificationRecord{}).
		Where("id = ? AND status = ?", recordID, models.NotificationStatusDeferred).
		Updates(map[string]interface{}{
			"request_payload":  payload,
			"metric_report_id": reportID,
			// 计数从 1 起算：这条记录本身就是第一次变化落的，折叠时是第 2 次。
			"deferred_count":  gorm.Expr("deferred_count + 1"),
			"deferred_change": gorm.Expr("deferred_change + ?", change),
		}).Error
}

// UpdateRecord 更新通知记录
func (s *NotificationRecordService) UpdateRecord(recordID uint, updates map[string]interface{}) error {
	return s.db.Model(&models.NotificationRecord{}).Where("id = ?", recordID).Updates(updates).Error
}

// GetRecordByID 根据ID获取记录
func (s *NotificationRecordService) GetRecordByID(recordID uint) (*models.NotificationRecord, error) {
	var record models.NotificationRecord
	err := s.db.Preload("NotificationConfig").Preload("Metric").First(&record, recordID).Error
	if err != nil {
		return nil, err
	}
	return &record, nil
}

// RecordFilter 记录过滤条件
type RecordFilter struct {
	Status    string     // 状态过滤
	StartTime *time.Time // 开始时间
	EndTime   *time.Time // 结束时间
	// Trigger 按来源过滤：metric（指标触发）/ digest（每日摘要）/ manual（手动测试）。
	// 用户要看「昨晚日报到底发了没」时只需要传 digest。
	Trigger string
}

// GetRecordsByConfigID 获取配置的通知记录（支持分页和过滤）
func (s *NotificationRecordService) GetRecordsByConfigID(configID uint, page, pageSize int, filter *RecordFilter) ([]models.NotificationRecord, int64, error) {
	var records []models.NotificationRecord
	var total int64

	query := s.db.Model(&models.NotificationRecord{}).Where("notification_config_id = ?", configID)

	// 应用过滤条件
	if filter != nil {
		if filter.Status != "" {
			query = query.Where("status = ?", filter.Status)
		}
		if filter.Trigger != "" {
			query = query.Where("trigger = ?", filter.Trigger)
		}
		if filter.StartTime != nil {
			query = query.Where("created_at >= ?", filter.StartTime)
		}
		if filter.EndTime != nil {
			query = query.Where("created_at <= ?", filter.EndTime)
		}
	}

	// 获取总数
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// 分页查询，按创建时间降序
	offset := (page - 1) * pageSize
	err := query.Order("created_at DESC").
		Offset(offset).
		Limit(pageSize).
		Preload("Metric").
		Find(&records).Error

	return records, total, err
}

// GetConfigStats 获取配置的统计信息
func (s *NotificationRecordService) GetConfigStats(configID uint) (*models.NotificationStats, error) {
	stats := &models.NotificationStats{}

	// 统计总数
	if err := s.db.Model(&models.NotificationRecord{}).
		Where("notification_config_id = ?", configID).
		Count(&stats.TotalSent).Error; err != nil {
		return nil, err
	}

	// 统计成功数。
	//
	// 包含「由这条配置本身送出」和「作为别人的后备把消息送到了」两种：
	// 前者是 notification_config_id 就是它，后者是 delivered_by_notification_id 是它。
	// 后备渠道真的送出去了却不计入，用户看到的可用性会把它读成「从来没成功过」，
	// 明明刚用它收过消息，页面上却是红的。
	if err := s.db.Model(&models.NotificationRecord{}).
		Where("status = ? AND (notification_config_id = ? OR delivered_by_notification_id = ?)",
			models.NotificationStatusSuccess, configID, configID).
		Count(&stats.SuccessCount).Error; err != nil {
		return nil, err
	}

	// 统计失败数
	if err := s.db.Model(&models.NotificationRecord{}).
		Where("notification_config_id = ? AND status = ?", configID, models.NotificationStatusFailed).
		Count(&stats.FailureCount).Error; err != nil {
		return nil, err
	}

	// 统计重试中数量
	if err := s.db.Model(&models.NotificationRecord{}).
		Where("notification_config_id = ? AND status = ?", configID, models.NotificationStatusRetrying).
		Count(&stats.RetryingCount).Error; err != nil {
		return nil, err
	}

	// 获取最后发送时间
	var lastRecord models.NotificationRecord
	if err := s.db.Model(&models.NotificationRecord{}).
		Where("notification_config_id = ?", configID).
		Order("created_at DESC").
		First(&lastRecord).Error; err == nil {
		stats.LastSentAt = &lastRecord.CreatedAt
	}

	// 最近一次手动测试：这是「渠道当前可用性」最直接的证据。
	var manual models.NotificationTestResult
	if err := s.db.Model(&models.NotificationTestResult{}).
		Where("notification_config_id = ?", configID).
		Order("created_at DESC, id DESC").First(&manual).Error; err == nil {
		stats.LastManualAt = &manual.CreatedAt
		ok := manual.Success
		stats.LastManualSuccess = &ok
	}

	// 最近一次真实成功与失败（用于回答「最近还能不能真的送达」）。
	var lastSuccess models.NotificationRecord
	if err := s.db.Model(&models.NotificationRecord{}).
		Where("status = ? AND (notification_config_id = ? OR delivered_by_notification_id = ?)",
			models.NotificationStatusSuccess, configID, configID).
		Order("created_at DESC, id DESC").First(&lastSuccess).Error; err == nil {
		stats.LastSuccessAt = &lastSuccess.CreatedAt
		// 这条成功是替别人送出的：可用性判定要说明「它送的是别的渠道的消息」，
		// 否则「最近一次成功」读起来像「主渠道自己恢复了」。
		if lastSuccess.NotificationConfigID != configID {
			stats.DeliveredAsFallback = true
		}
	}

	var lastFailure models.NotificationRecord
	if err := s.db.Model(&models.NotificationRecord{}).
		Where("notification_config_id = ? AND status = ?", configID, models.NotificationStatusFailed).
		Order("created_at DESC, id DESC").First(&lastFailure).Error; err == nil {
		stats.LastFailureAt = &lastFailure.CreatedAt
		stats.LastError = lastFailure.ErrorMessage
	}

	// 手动测试失败也是失败证据，且通常是最新的错误原因；以更晚者为准。
	var manualFailure models.NotificationTestResult
	if err := s.db.Model(&models.NotificationTestResult{}).
		Where("notification_config_id = ? AND success = ?", configID, false).
		Order("created_at DESC, id DESC").First(&manualFailure).Error; err == nil {
		if stats.LastFailureAt == nil || manualFailure.CreatedAt.After(*stats.LastFailureAt) {
			stats.LastFailureAt = &manualFailure.CreatedAt
			stats.LastError = manualFailure.ErrorMessage
		}
	}

	// 「它正在给谁兜底」：同一个产品下启用渠道里，把 fallback_notification_id
	// 指向本渠道的那些。这是渠道列表能直接说出的一句话事实，不必前端自己扫。
	if err := s.db.Model(&models.ProductNotification{}).
		Where("fallback_notification_id = ? AND enabled = ?", configID, true).
		Order("id ASC").
		Pluck("name", &stats.FallbackForNames).Error; err == nil {
		if stats.FallbackForNames == nil {
			stats.FallbackForNames = []string{}
		}
	}

	// 计算成功率、健康状态与可用性
	stats.CalculateSuccessRate()
	stats.DetermineHealth()
	stats.DetermineAvailability()

	return stats, nil
}

// RecordManualTest 记录一次手动测试结果。
// 测试与指标无关，单独存 notification_test_results，避免触发记录表的指标外键。
func (s *NotificationRecordService) RecordManualTest(configID uint, err error) error {
	result := &models.NotificationTestResult{
		NotificationConfigID: configID,
		Success:              err == nil,
	}
	if err != nil {
		result.ErrorMessage = err.Error()
	}
	return s.db.Create(result).Error
}

// RecordDigestSend 记录一次「每日摘要已发送」.
//
// 写进 notification_records 而不是 notification_test_results：
//   - 摘要是真实送达，用 status=success 参与可用性判定（与真实触发同权）；
//   - trigger=digest 把它与指标触发的记录区分开，用户/接口能单独查「昨晚日报发了没」；
//   - 不再冒充「手动测试成功」，避免 DetermineAvailability 把日报当成渠道验证。
//
// MetricID/MetricReportID 必须显式 Omit：表上有 fk_notification_records_metric
// 外键，模型字段是 uint，零值会被写成 0 而插入失败；跳过这两列让它们落成 NULL。
//
// sendErr 非空时写 status=failed：日报没送到也是用户要看见的事实——
// 只在成功时留记录的话，渠道坏掉的那个早晨，记录页会显示「昨晚没有日报」，
// 用户会读成「日报没开」，而不是「日报发了但没送到」。
// 返回刚写入的记录：日报失败的站内信链路（NotifyChannelFailure）要复用这条记录做
// 恢复判断、连号统计与去重，调用方拿不到 ID 就只能另起一套，口径必然分叉。
func (s *NotificationRecordService) RecordDigestSend(configID uint, title, content string, sendErr error) (*models.NotificationRecord, error) {
	payload, err := json.Marshal(map[string]interface{}{"title": title, "content": content})
	if err != nil {
		return nil, err
	}
	record := &models.NotificationRecord{
		NotificationConfigID: configID,
		Status:               models.NotificationStatusSuccess,
		Trigger:              models.NotificationTriggerDigest,
		RequestPayload:       string(payload),
		ResponsePayload:      "每日摘要已送达",
	}
	if sendErr != nil {
		// 本地执行型渠道（浏览器推送）不归服务端投递：日报对它「发送失败」是必然的
		// 正常结果，不是渠道坏了。记中性终态，避免把「日报没送到」写进失败率
		// 和可用性判定——否则每个开了浏览器推送的渠道都会因为日报而变红。
		if IsLocalExecOnlyError(sendErr) {
			record.Status = models.NotificationStatusLocalExec
			record.ResponsePayload = LocalExecNote
		} else {
			record.Status = models.NotificationStatusFailed
			record.ResponsePayload = ""
			record.ErrorMessage = sendErr.Error()
		}
	}
	if err := s.db.Omit("MetricID", "MetricReportID").Create(record).Error; err != nil {
		return nil, err
	}
	return record, nil
}

// RecordDigestDeferred 记录一条「日报到点了，但此刻正处夜间勿扰，推迟到窗口结束」。
//
// 为什么必须落一条真实记录、而不是吞掉那一天：
//   - 用户设了勿扰，就是「这个钟点别叫我」——日报 07:00 撞上 22:00–08:00 的窗口时
//     继续投递等于勿扰对这个渠道失效；
//   - 但也不能静默跳过：那不叫推迟，叫丢了一天日报。用户第二天只看到「昨天没日报」。
//     所以落 status=deferred + next_retry_at=窗口结束，由 retry worker 在窗口结束时按
//     首次发送补投，和指标触发的 deferred 走完全同一条链路（含正文前的推迟说明句）。
//   - trigger 保持 digest，用户在通知记录里能直接查到「昨晚的日报被推迟了、几点补发」。
//
// MetricID / MetricReportID 与 RecordDigestSend 一样必须 Omit（外键为 NULL）。
func (s *NotificationRecordService) RecordDigestDeferred(configID uint, title, content string, resumeAt time.Time) (*models.NotificationRecord, error) {
	payload, err := json.Marshal(map[string]interface{}{"title": title, "content": content})
	if err != nil {
		return nil, err
	}
	record := &models.NotificationRecord{
		NotificationConfigID: configID,
		Status:               models.NotificationStatusDeferred,
		Trigger:              models.NotificationTriggerDigest,
		RequestPayload:       string(payload),
		ResponsePayload:      DeferredRecordNote(resumeAt),
		NextRetryAt:          &resumeAt,
		// 这条记录本身就是一条完整日报（含整夜的汇总），折叠次数记 1：
		// 与指标 deferred 的口径一致，补发时可说「原发生于 HH:MM」。
		DeferredCount:  1,
		DeferredChange: 0,
	}
	if err := s.db.Omit("MetricID", "MetricReportID").Create(record).Error; err != nil {
		return nil, err
	}
	return record, nil
}

// DigestLocalOnlyNote 是本地执行型渠道的日报记录上那句说明。
//
// 它必须写「日报」而不是套用指标用的通用 LocalExecNote：用户点开这条记录
// 想知道的是「昨晚那份摘要去哪了」，一句「送达由浏览器在本地完成」
// 放在日报上下文里仍然没回答「那我为什么没看到」——所以要把它和
// 「服务端不投递、这不是失败」一起说完。
const DigestLocalOnlyNote = "浏览器推送由前端本地送达，服务端本次日报未投递（不是发送失败）"

// RecordDigestLocalOnly 为本地执行型渠道落一条 trigger=digest 的 local_exec 记录。
//
// 为什么不再「先调 SendNotification 拿必然出现的 local-exec 错误、再把 failed 改成
// local_exec」：那条路径上的错误会被 DigestResult 当成 DeliveryError 带出去，
// 用户看到的就是「日报没送到 + BROWSER_PUSH_LOCAL」。服务端本来就没有这个动作，
// 不该先制造失败再洗白——直接写正确终态，结果里就不会有假错误。
//
// MetricID / MetricReportID 与其它日报记录一样必须 Omit（外键为 NULL）。
func (s *NotificationRecordService) RecordDigestLocalOnly(configID uint, title, content string) (*models.NotificationRecord, error) {
	payload, err := json.Marshal(map[string]interface{}{"title": title, "content": content})
	if err != nil {
		return nil, err
	}
	record := &models.NotificationRecord{
		NotificationConfigID: configID,
		Status:               models.NotificationStatusLocalExec,
		Trigger:              models.NotificationTriggerDigest,
		RequestPayload:       string(payload),
		ResponsePayload:      DigestLocalOnlyNote,
	}
	if err := s.db.Omit("MetricID", "MetricReportID").Create(record).Error; err != nil {
		return nil, err
	}
	return record, nil
}

// CountPendingDeferredDigests 统计某产品此刻还有几条日报在等窗口结束补发。
//
// 用 JOIN 而不是先查渠道再汇总：渠道列表随时可能因为配置改动而变，
// 而记录是既成事实——用户问的是「现在有几条没发出去」，不是「按当前配置应该有几条」。
// product_notifications 有软删除，join 条件必须带 deleted_at IS NULL，否则渠道删掉后
// 残留的 deferred 记录会永远算进「待补发」。
func (s *NotificationRecordService) CountPendingDeferredDigests(productID uint, now time.Time) (int, error) {
	var count int64
	err := s.db.Table("notification_records AS r").
		Joins("JOIN product_notifications AS n ON n.id = r.notification_config_id").
		Where("n.product_id = ? AND n.deleted_at IS NULL", productID).
		Where("r.status = ? AND r.trigger = ? AND r.next_retry_at > ?",
			models.NotificationStatusDeferred, models.NotificationTriggerDigest, now).
		Count(&count).Error
	return int(count), err
}

// GetPendingRetries 获取待重试的记录。
//
// 除 retrying 外，也捞「卡住的 pending」：首次发送时先建 pending 记录、再调外部渠道，
// 若进程在两步之间崩溃（或渠道超时前进程被重启），记录会永久停在 pending，
// 既不在重试队列、也不会再发，通知静默丢失。超过 grace 仍未进入终态的 pending
// 视为发送中途失败，按重试处理。grace 取 5 分钟，避免与正在发送的记录抢跑
// （单次渠道调用超时为 30s）。
func (s *NotificationRecordService) GetPendingRetries() ([]models.NotificationRecord, error) {
	var records []models.NotificationRecord
	now := time.Now()
	staleBefore := now.Add(-5 * time.Minute)

	err := s.db.Where(
		"(status = ? AND next_retry_at <= ?) OR (status = ? AND created_at <= ?) OR (status = ? AND next_retry_at <= ?) OR (status = ? AND next_retry_at <= ?)",
		models.NotificationStatusRetrying, now,
		models.NotificationStatusPending, staleBefore,
		models.NotificationStatusProcessing, now,
		// 勿扰窗口里被推迟的记录：到点（next_retry_at = 窗口结束）才捞。
		// 必须按 next_retry_at 判断而不是 created_at，否则「勿扰」会变成「延迟几分钟就发」。
		models.NotificationStatusDeferred, now,
	).
		Preload("NotificationConfig").
		Preload("Metric").
		Find(&records).Error

	return records, err
}

// ClaimForRetry 原子领取一条待重试记录。
// 只有把 next_retry_at 推到未来的那一次 UPDATE 能成功（RowsAffected=1），
// 多个 worker 并发处理同一批记录时，同一条只会被一个 worker 发送。
// 领取时观察到的「可领取状态」集合。调用方传入自己看到的旧状态，
// UPDATE 只在该行仍处于那个旧状态时才生效——两个 worker 同时读到 retrying，
// 先到的把它改成 processing，后到的 WHERE 不再命中，RowsAffected=0。
func (s *NotificationRecordService) ClaimForRetry(recordID uint, fromStatus string, until time.Time) (bool, error) {
	// 勿扰补发是「这条通知的首次发送」，不是一次失败重试：把 retry_count +1
	// 会吃掉本来给失败预留的次数（max_retries=1 的渠道补发失败一次就耗尽全部配额）。
	countExpr := gorm.Expr("retry_count + 1")
	if fromStatus == models.NotificationStatusDeferred {
		countExpr = gorm.Expr("retry_count")
	}
	res := s.db.Model(&models.NotificationRecord{}).
		Where("id = ? AND status = ?", recordID, fromStatus).
		Updates(map[string]interface{}{
			"status":        models.NotificationStatusProcessing,
			"next_retry_at": until,
			"retry_count":   countExpr,
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// MarkAsRetrying 标记为重试中
func (s *NotificationRecordService) MarkAsRetrying(recordID uint, nextRetryAt time.Time) error {
	return s.db.Model(&models.NotificationRecord{}).
		Where("id = ?", recordID).
		Updates(map[string]interface{}{
			"status":        models.NotificationStatusRetrying,
			"next_retry_at": nextRetryAt,
			"retry_count":   gorm.Expr("retry_count + 1"),
		}).Error
}

// MarkAsSuccess 标记为成功。
// 必须同时清空 error_message：重试或手动重发成功时，上一次尝试留下的错误
// 会残留在「成功」记录上，记录详情页会显示「成功」却带着「状态码: 401」。
func (s *NotificationRecordService) MarkAsSuccess(recordID uint, responsePayload string) error {
	err := s.db.Model(&models.NotificationRecord{}).
		Where("id = ?", recordID).
		Updates(map[string]interface{}{
			"status":           models.NotificationStatusSuccess,
			"response_payload": responsePayload,
			"error_message":    "",
			"next_retry_at":    nil,
		}).Error
	if err != nil {
		return err
	}
	// 成功是「渠道恢复」的唯一证据：若此前报过失败告警，这里把闭环补上。
	NotifyChannelRecoveredBestEffort(s.db, recordID)
	// 后备送达但主渠道这次确实坏了：补一条「谁替它送了」的提示。
	// 放在这里（所有成功路径共用）而不是各处发送点各写一份：
	// 评估器、重试、手动重发与日报都走 MarkAsSuccess/这里，口径天然一致。
	NotifyFallbackBestEffort(s.db, recordID)
	return nil
}

// MarkAsLocalExec 把记录标成「本地执行型渠道」的中性终态。
//
// 用于两类场景：本地渠道的真实触发（服务端本就不投递），以及历史记录被重试
// worker/手动重发再次碰到时。同时清空 error_message 与 next_retry_at：记录上
// 残留「浏览器推送由前端本地执行」这类错误文案会让人误读成一次失败。
func (s *NotificationRecordService) MarkAsLocalExec(recordID uint, note string) error {
	return s.db.Model(&models.NotificationRecord{}).
		Where("id = ?", recordID).
		Updates(map[string]interface{}{
			"status":           models.NotificationStatusLocalExec,
			"response_payload": note,
			"error_message":    "",
			"next_retry_at":    nil,
		}).Error
}

// MarkAsFailed 标记为永久失败
func (s *NotificationRecordService) MarkAsFailed(recordID uint, errorMessage string) error {
	return s.db.Model(&models.NotificationRecord{}).
		Where("id = ?", recordID).
		Updates(map[string]interface{}{
			"status":        models.NotificationStatusFailed,
			"error_message": errorMessage,
			"next_retry_at": nil,
		}).Error
}

// getLastActivityTime 返回「最近一次发送活动」时间（含 pending/retrying）。
//
// 静默期必须看「发送活动」而不是「发送成功」：真实发送是异步且慢的，
// 两条并发事件在第一条发送完成前都看不到成功记录，会各自发送一次，
// 静默期形同虚设。发送前先落一条 pending 记录，就把它计为占位。
func (s *NotificationRecordService) getLastActivityTime(configID, metricID uint) (*time.Time, error) {
	var record models.NotificationRecord
	err := s.db.Where("notification_config_id = ? AND metric_id = ?", configID, metricID).
		Order("created_at DESC, id DESC").
		First(&record).Error
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, nil
		}
		return nil, err
	}
	return &record.CreatedAt, nil
}

// GetLastNotificationTime 获取指定配置和指标的最后通知时间。
//
// 以 updated_at 为准而不是 created_at：记录创建于首次尝试，重试可能在数十分钟后
// 才成功；用创建时间会让静默期从「第一次失败」而不是「真正送达」起算，
// 提前失效、重复打扰。updated_at 在 MarkAsSuccess 时刷新为成功时刻。
func (s *NotificationRecordService) GetLastNotificationTime(configID, metricID uint) (*time.Time, error) {
	var record models.NotificationRecord
	err := s.db.Where("notification_config_id = ? AND metric_id = ? AND status = ?",
		configID, metricID, models.NotificationStatusSuccess).
		Order("updated_at DESC").
		First(&record).Error

	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, nil
		}
		return nil, err
	}

	return &record.UpdatedAt, nil
}

// CleanupOldRecords 清理旧记录（保留最近N天的记录）
func (s *NotificationRecordService) CleanupOldRecords(retentionDays int) (int64, error) {
	cutoffTime := time.Now().AddDate(0, 0, -retentionDays)
	result := s.db.Where("created_at < ?", cutoffTime).Delete(&models.NotificationRecord{})
	return result.RowsAffected, result.Error
}

// RetryRecordNow 让用户对一条失败通知「手动重发一次」。
//
// 为什么需要它：失败记录在重试耗尽后就永久停在 failed，用户修好渠道
// （比如换了 webhook key）之后，原本那一条已经丢了——只能在通知页看
// 一条「失败」，却没有办法把它补发出去。自动重试是为了「等外部恢复」，
// 手动重发是为了「我已经修好了，现在再发一次」。
//
// 契约：
//   - 只允许重发 failed / retrying 记录；pending/processing 可能正在发送，
//     重复点击会重复送达；success 不需要重发。
//   - 用 RequestPayload 里已渲染好的标题/正文重发，而不是重新求值：
//     用户要补的是「那一条」，不是「现在的数值」。
//   - 重发前把记录置回 processing 并清空 next_retry_at，避免与 worker 抢；
//     失败则标 failed 并把错误写回记录。
func (s *NotificationRecordService) RetryRecordNow(recordID uint) (*models.NotificationRecord, error) {
	record, err := s.GetRecordByID(recordID)
	if err != nil {
		return nil, err
	}

	switch record.Status {
	case models.NotificationStatusFailed, models.NotificationStatusRetrying:
		// 可重发
	case models.NotificationStatusPending, models.NotificationStatusProcessing:
		return nil, NewNonRetryableError("IN_FLIGHT", "这条通知正在发送中，请稍后再试", nil)
		// 用非重试错误类型复用错误结构，避免新增依赖；文案面向用户。
	case models.NotificationStatusSuccess:
		return nil, NewNonRetryableError("ALREADY_SENT", "这条通知已经发送成功，不需要重发", nil)
	default:
		return nil, NewNonRetryableError("INVALID_STATUS", "该状态不支持重发", nil)
	}

	var notification models.ProductNotification
	if err := s.db.First(&notification, record.NotificationConfigID).Error; err != nil {
		return nil, fmt.Errorf("通知配置不存在: %w", err)
	}

	// 本地执行型渠道没有服务端投递动作：重发按钮对它是死路，点一次就多一条 failed。
	// 直接回中性终态并说明原因，不调 SendNotification。
	if IsLocalExecChannel(&notification) {
		// 日报记录要说日报自己的话：用户点开的是「昨晚那份摘要」，
		// 一句「送达由浏览器在本地完成」回答不了「那我为什么不走服务端」。
		note := LocalExecNote
		if record.Trigger == models.NotificationTriggerDigest {
			note = DigestLocalOnlyNote
		}
		if err := s.MarkAsLocalExec(recordID, note); err != nil {
			return nil, err
		}
		return s.GetRecordByID(recordID)
	}

	var payload struct {
		Title   string `json:"title"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal([]byte(record.RequestPayload), &payload); err != nil {
		return nil, NewNonRetryableError("BAD_PAYLOAD", "记录里没有可重发的标题/正文", err)
	}
	if payload.Title == "" && payload.Content == "" {
		return nil, NewNonRetryableError("BAD_PAYLOAD", "记录里没有可重发的标题/正文", nil)
	}

	// 置为 processing 并清空下次重试：若另有 worker 正在处理它，这次 CAS 不生效，
	// 以 update 的结果判断是否抢到。
	res := s.db.Model(&models.NotificationRecord{}).
		Where("id = ? AND status IN ?", recordID,
			[]string{models.NotificationStatusFailed, models.NotificationStatusRetrying}).
		Updates(map[string]interface{}{
			"status":        models.NotificationStatusProcessing,
			"next_retry_at": nil,
		})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, NewNonRetryableError("IN_FLIGHT", "这条通知正在发送中，请稍后再试", nil)
	}

	sendErr := NewNotificationService().SendNotification(&notification, payload.Title, payload.Content)
	if sendErr != nil {
		if IsLocalExecOnlyError(sendErr) {
			s.MarkAsLocalExec(recordID, LocalExecNote)
		} else {
			s.MarkAsFailed(recordID, sendErr.Error())
		}
		// 重发失败不写告警消息：用户此刻就在页面上，已经看到错误了。
		// 告警消息是为「用户不在场」时准备的。
	} else {
		s.MarkAsSuccess(recordID, "手动重发成功")
	}

	return s.GetRecordByID(recordID)
}

// GetAvailability 返回某条通知配置的可用性摘要（供列表页一次展示）。
// 本地执行型渠道直接返回 local：服务端既没有它的送达证据，也没有立场判它坏。
func (s *NotificationRecordService) GetAvailability(configID uint) *models.NotificationStats {
	stats, err := s.GetConfigStats(configID)
	if err != nil {
		stats = &models.NotificationStats{}
	}
	if s.isLocalExecConfig(configID) {
		stats.Availability = models.AvailabilityLocal
	}
	return stats
}

// isLocalExecConfig 判断渠道类型是否「只由前端本地执行」。
// 读不到配置时按外部渠道处理（保守：宁可多报一次失败，也不把真坏掉的渠道静默）。
func (s *NotificationRecordService) isLocalExecConfig(configID uint) bool {
	var notification models.ProductNotification
	if err := s.db.Select("id", "type").First(&notification, configID).Error; err != nil {
		return false
	}
	return IsLocalExecChannel(&notification)
}

// GetAvailabilityForConfigs 批量返回可用性，避免列表页 N+1。
func (s *NotificationRecordService) GetAvailabilityForConfigs(configIDs []uint) map[uint]*models.NotificationStats {
	out := make(map[uint]*models.NotificationStats, len(configIDs))
	for _, id := range configIDs {
		out[id] = s.GetAvailability(id)
	}
	return out
}
