package services

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// ChannelAlertService 解决「监控系统自己坏了，没人知道」的问题。
//
// 现状：渠道发送失败时走 retry_worker 重试，重试耗尽后记录永久停在 failed，
// 但**没有任何人收到告警**——体检卡片只在用户主动打开首页时才被动查询。
// 用户以为「通知在正常工作」，实际上微信推送早就发不出去了。
//
// 做法：把渠道故障写成站内系统消息（MessageTypeSystem 枚举早就有，但全库
// 没有任何写入方），推送给产品所有者与全部成员；用户一登录「消息中心」就能
// 看到「运营群 WebHook 连续 N 次发送失败：401 Unauthorized」。
//
// 关键取舍：
//   - 告警走站内信而不是外部渠道：外部渠道本身可能已经坏了，用它报警报不出去。
//   - 同一渠道「未恢复期间只报一次」：用一段冷却窗口去重，避免每次重试耗尽
//     都推一条；恢复后重新计数，下次再坏再报。
//   - 告警不阻塞失败处理：写站内信失败只记日志，不影响记录本身的状态流转。
type ChannelAlertService struct {
	db       *gorm.DB
	messages *MessageService
}

// NewChannelAlertService 用全局数据库创建告警服务。
func NewChannelAlertService() *ChannelAlertService {
	return NewChannelAlertServiceWithDB(database.DB)
}

// NewChannelAlertServiceWithDB 用指定数据库创建（测试用）。
func NewChannelAlertServiceWithDB(db *gorm.DB) *ChannelAlertService {
	return &ChannelAlertService{
		db:       db,
		messages: &MessageService{db: db},
	}
}

// channelAlertDedupeWindow 同一渠道在「未恢复」期间的告警冷却窗口。
// 渠道坏了之后每 30 秒清理一次、每次都可能判失败，不能每次都推送；
// 6 小时内至多一条，用户找回渠道后若再坏会重新报。
const channelAlertDedupeWindow = 6 * time.Hour

// ChannelAlertCode 系统消息的机器码，前端据此在消息中心展示不同图标。
const ChannelAlertCode = "channel_failure"

// ChannelRecoveredCode 渠道恢复的系统消息机器码（与告警配对）。
const ChannelRecoveredCode = "channel_recovered"

// NotifyChannelFailure 在渠道记录被标记永久失败时调用。
//
// 只在「连续失败且尚未恢复」时推送一次；同渠道在冷却窗口内不重复推送。
// 返回是否真的写了一条消息（供测试断言）。
func (s *ChannelAlertService) NotifyChannelFailure(recordID uint) (bool, error) {
	var record models.NotificationRecord
	if err := s.db.First(&record, recordID).Error; err != nil {
		return false, fmt.Errorf("通知记录不存在: %w", err)
	}

	var notification models.ProductNotification
	if err := s.db.First(&notification, record.NotificationConfigID).Error; err != nil {
		return false, fmt.Errorf("通知配置不存在: %w", err)
	}

	// 本地执行型渠道（浏览器推送）永远不会走服务端投递，因此也不存在「渠道坏了」：
	// 拦截在告警入口，任何遗漏的调用路径（重试/手动重发/历史记录）都无法再写出
	// 「这个渠道不会再真实送达」这种与事实相反的告警。
	if IsLocalExecChannel(&notification) {
		return false, nil
	}

	// 渠道已经恢复（存在比本次失败更晚的成功），就不再告警。
	// 场景：重试期间用户已经修好了渠道并手动发成功过一次，旧的失败记录
	// 才被 worker 标成 failed——这种「迟到失败」不应再打扰用户。
	var latestSuccess models.NotificationRecord
	if err := s.db.Where("notification_config_id = ? AND status = ?",
		notification.ID, models.NotificationStatusSuccess).
		Order("updated_at DESC, id DESC").First(&latestSuccess).Error; err == nil {
		if !latestSuccess.UpdatedAt.Before(record.UpdatedAt) {
			return false, nil
		}
	}

	// 冷却窗口去重：查该渠道是否有近窗口内的同类系统消息。
	//
	// 关键：消息的 RelatedID 存的是**产品 ID**（消息中心按产品归档），不是渠道 ID。
	// 此前这里用 notification.ID 比对，产品 ID 与渠道 ID 不等时（现实几乎总是如此）
	// 去重永远不命中——同一渠道 6 小时内反复失败会反复刷告警。渠道身份从
	// ExtraData 的 notification_id 精确匹配。
	winStart := time.Now().Add(-channelAlertDedupeWindow)
	var recentMsgs []models.Message
	if err := s.db.Model(&models.Message{}).
		Where("type = ? AND related_type = ? AND related_id = ? AND created_at >= ?",
			models.MessageTypeSystem, ChannelAlertCode, notification.ProductID, winStart).
		Select("id", "extra_data").
		Order("created_at DESC").Limit(50).
		Find(&recentMsgs).Error; err != nil {
		return false, err
	}
	for _, m := range recentMsgs {
		if messageNotificationID(m.ExtraData) == notification.ID {
			return false, nil
		}
	}

	channelName := notification.Name
	if channelName == "" {
		channelName = string(notification.Type)
	}

	// 摘要只是「让告警说清丢的是什么」，任何一步失败都不能阻止告警本身写出来。
	summary := BuildFailureSummary(s.db, &record)

	title := fmt.Sprintf("通知渠道「%s」发送失败", channelName)
	content := AlertContentWithSummary(channelName, &record, summary)
	source := "metric"
	if record.Trigger == models.NotificationTriggerDigest {
		// 日报失败与指标失败共用一条告警链路（同一入口、同一 6h 冷却窗口），
		// 但文案必须分开：日报丢的不是「某次增长」，而是「每天早晨那份摘要」。
		// 写成增长口径会让人以为又要去补一次指标通知。
		source = "digest"
		title = fmt.Sprintf("每日摘要没送达 · 通知渠道「%s」发送失败", channelName)
		content = AlertContentForDigest(channelName, &record, summary)
	} else if summary != nil && summary.HasEvent && summary.MetricName != "" {
		title = fmt.Sprintf("通知渠道「%s」发送失败 · 「%s」这次增长没送达", channelName, summary.MetricName)
	}

	recipients, err := s.productRecipients(notification.ProductID)
	if err != nil {
		return false, err
	}
	if len(recipients) == 0 {
		return false, nil
	}

	extra := fmt.Sprintf(`{"code":%q,"notification_id":%d,"product_id":%d,"record_id":%d,"source":%q}`,
		ChannelAlertCode, notification.ID, notification.ProductID, record.ID, source)

	wrote := 0
	for _, userID := range recipients {
		msg := &models.Message{
			Type:        models.MessageTypeSystem,
			ReceiverID:  userID,
			Title:       title,
			Content:     content,
			Status:      models.MessageStatusUnread,
			RelatedID:   &notification.ProductID,
			RelatedType: ChannelAlertCode,
			ExtraData:   extra,
		}
		if err := s.messages.CreateMessage(msg); err != nil {
			log.Printf("[CHANNEL-ALERT] 写入系统消息失败（用户 %d，渠道 %d）: %v", userID, notification.ID, err)
			continue
		}
		wrote++
	}
	return wrote > 0, nil
}

// NotifyChannelRecovered 在渠道「告警之后又发送成功」时把闭环补上。
//
// 问题：坏的时候报了（channel_failure），修好之后没有任何人知道；消息中心里那条
// 「发送失败」永远停在那里，用户会积累一堆未读告警直到全部忽略。
//
// 做法：
//   - 只在该渠道确实有**未处理的**失败告警（未读的 channel_failure 消息）时才写恢复消息；
//   - 写恢复消息的同时把旧的失败告警标为已读（「已处理」），这样同一渠道反复成功
//     找不到未读失败告警，自然不会重复写恢复消息（无需额外去重表）；
//   - 若从未报过失败（渠道一直是好的），成功是常态，不打扰。
func (s *ChannelAlertService) NotifyChannelRecovered(recordID uint) (bool, error) {
	var record models.NotificationRecord
	if err := s.db.First(&record, recordID).Error; err != nil {
		return false, fmt.Errorf("通知记录不存在: %w", err)
	}

	var notification models.ProductNotification
	if err := s.db.First(&notification, record.NotificationConfigID).Error; err != nil {
		return false, fmt.Errorf("通知配置不存在: %w", err)
	}

	// 找该渠道仍未处理的失败告警。RelatedID 存的是产品 ID，渠道 ID 在 ExtraData 里，
	// 这里按 related_type + 产品 + 渠道一起过滤，避免把别的渠道的告警标成已处理。
	var failures []models.Message
	if err := s.db.Where("type = ? AND related_type = ? AND related_id = ? AND status = ?",
		models.MessageTypeSystem, ChannelAlertCode, notification.ProductID, models.MessageStatusUnread).
		Order("created_at DESC").
		Find(&failures).Error; err != nil {
		return false, err
	}

	// 按用户收集该渠道的全部未读失败告警：一个人只收一条恢复消息，但他手上
	// 叠着的所有旧告警都要一起标为已处理。
	//
	// 只标最新一条是错的：同一渠道坏了几个小时会留下多条未读告警（冷却窗口
	// 6h 一过再来一条），恢复后消息中心仍是「已恢复」和一片红的失败告警并列；
	// 更糟的是未读告警没清空，下一次成功会再写一条恢复消息，幂等失效。
	openByUser := map[uint][]models.Message{}
	for _, m := range failures {
		if messageNotificationID(m.ExtraData) != notification.ID {
			continue
		}
		openByUser[m.ReceiverID] = append(openByUser[m.ReceiverID], m)
	}
	if len(openByUser) == 0 {
		// 没有未处理的失败告警：要么从没坏过，要么已经闭环过了。
		return false, nil
	}

	channelName := notification.Name
	if channelName == "" {
		channelName = string(notification.Type)
	}

	// 恢复消息只发给「手上还有未处理失败告警」的人：其他成员本来就没被这条
	// 渠道的故障打扰过，不该因为修好了再收到一条。
	recipients, err := s.productRecipients(notification.ProductID)
	if err != nil {
		return false, err
	}
	if len(recipients) == 0 {
		return false, nil
	}

	title := fmt.Sprintf("通知渠道「%s」已恢复", channelName)
	content := fmt.Sprintf(
		"渠道「%s」最近一次发送已成功，增长发生时又能正常送达了。\n"+
			"之前的发送失败告警已自动标记为已处理。",
		channelName)

	extra := fmt.Sprintf(`{"code":%q,"notification_id":%d,"product_id":%d,"record_id":%d}`,
		ChannelRecoveredCode, notification.ID, notification.ProductID, record.ID)

	now := time.Now()
	wrote := 0
	ids := make([]uint, 0, len(openByUser))
	for _, userID := range recipients {
		olds, ok := openByUser[userID]
		if !ok {
			continue
		}
		msg := &models.Message{
			Type:        models.MessageTypeSystem,
			ReceiverID:  userID,
			Title:       title,
			Content:     content,
			Status:      models.MessageStatusUnread,
			RelatedID:   &notification.ProductID,
			RelatedType: ChannelRecoveredCode,
			ExtraData:   extra,
		}
		if err := s.messages.CreateMessage(msg); err != nil {
			log.Printf("[CHANNEL-ALERT] 写入恢复消息失败（用户 %d，渠道 %d）: %v", userID, notification.ID, err)
			continue
		}
		wrote++
		// 恢复消息写成功，这位名下的所有旧告警一起闭环；写失败则保留未读，
		// 下次成功还会再尝试（幂等判定依赖未读告警是否存在）。
		for _, old := range olds {
			ids = append(ids, old.ID)
		}
	}

	// 旧告警标记为已处理，并把「解决时间」写进 ExtraData——前端据此把告警卡片
	// 显示成「已恢复」而不是单纯的一条已读消息。只处理真正写出了恢复消息的
	// 那几位用户的告警；写入失败的那位保留未读，下次成功时还会再尝试。
	if len(ids) > 0 {
		resolvedExtra := fmt.Sprintf(`{"code":%q,"notification_id":%d,"product_id":%d,"record_id":%d,"resolved":true,"resolved_at":%q}`,
			ChannelAlertCode, notification.ID, notification.ProductID, record.ID, now.Format(time.RFC3339))
		if err := s.db.Model(&models.Message{}).Where("id IN ?", ids).
			Updates(map[string]interface{}{
				"status":     models.MessageStatusRead,
				"extra_data": resolvedExtra,
			}).Error; err != nil {
			log.Printf("[CHANNEL-ALERT] 标记失败告警已处理失败（渠道 %d）: %v", notification.ID, err)
		}
	}
	return wrote > 0, nil
}

// NotifyChannelRecoveredBestEffort 是「发送成功」各分支的统一收尾钩子。
// 闭环是锦上添花：任何错误只记日志，绝不影响记录本身的状态流转。
func NotifyChannelRecoveredBestEffort(db *gorm.DB, recordID uint) {
	if db == nil {
		return
	}
	if _, err := NewChannelAlertServiceWithDB(db).NotifyChannelRecovered(recordID); err != nil {
		log.Printf("[CHANNEL-ALERT] 渠道恢复消息写入失败 (记录ID: %d): %v", recordID, err)
	}
}

// messageNotificationID 从系统消息的 ExtraData 里取通知渠道 ID。
// ExtraData 是 JSON，解析失败按 0 处理（当作不匹配，不误标别人的告警）。
func messageNotificationID(extra string) uint {
	if extra == "" {
		return 0
	}
	var payload struct {
		NotificationID uint `json:"notification_id"`
	}
	if err := json.Unmarshal([]byte(extra), &payload); err != nil {
		return 0
	}
	return payload.NotificationID
}

// productRecipients 返回产品应收到渠道告警的用户：所有者 + 全部成员，
// 且与产品同租户（成员记录可能因租户迁移与产品不一致，以产品归属为准）。
func (s *ChannelAlertService) productRecipients(productID uint) ([]uint, error) {
	var product models.Product
	if err := s.db.Select("id", "owner_id", "tenant_id").First(&product, productID).Error; err != nil {
		return nil, err
	}

	ids := map[uint]struct{}{}
	collect := func(id uint) {
		if id != 0 {
			ids[id] = struct{}{}
		}
	}
	collect(product.OwnerID)

	var members []models.ProductMember
	if err := s.db.Select("user_id").Where("product_id = ?", productID).Find(&members).Error; err == nil {
		for _, m := range members {
			collect(m.UserID)
		}
	}

	if len(ids) == 0 {
		return nil, nil
	}

	// 只保留仍属于同一租户的用户；已删除/封禁用户也不打扰。
	var users []models.User
	if err := s.db.Select("id").Where("id IN ? AND tenant_id = ? AND is_banned = ?",
		keysOf(ids), product.TenantID, false).Find(&users).Error; err != nil {
		return nil, err
	}
	out := make([]uint, 0, len(users))
	for _, u := range users {
		out = append(out, u.ID)
	}
	// 保证所有者在前（前端按时间排序，这里只是让结果稳定可测）。
	ownerFirst := make([]uint, 0, len(out))
	for _, id := range out {
		if id == product.OwnerID {
			ownerFirst = append(ownerFirst, id)
		}
	}
	for _, id := range out {
		if id != product.OwnerID {
			ownerFirst = append(ownerFirst, id)
		}
	}
	return ownerFirst, nil
}

func keysOf(m map[uint]struct{}) []uint {
	out := make([]uint, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// ChannelFallbackCode 是「主力失败、后备送达」这类提示的系统消息机器码。
// 与 ChannelAlertCode 分开：那条说的是「消息丢了」，这条说的是「消息没丢、但送它的渠道换了」。
const ChannelFallbackCode = "channel_fallback_delivered"

// NotifyFallbackBroken 是「主力失败、后备送达」时的如实记录：这条增长送到了，
// 但送它的不是你以为的那条渠道。
//
// 与 NotifyChannelFailure 的分工：
//   - 全都没送到 → NotifyChannelFailure 照旧按 failed 记录发「渠道坏了」；
//   - 主力坏了但后备送到了 → 这里写一条提示。它不能复用失败告警：
//     失败告警的语义是「消息丢了」，而这条其实没丢，骗用户去补发是错的。
//
// 冷却窗口与失败告警同一套（同一渠道 6 小时至多一条提示），否则主渠道挂着不动时，
// 每次变化都补一句「又是它坏了」。
func (s *ChannelAlertService) NotifyFallbackBroken(recordID uint) (bool, error) {
	var record models.NotificationRecord
	if err := s.db.First(&record, recordID).Error; err != nil {
		return false, fmt.Errorf("通知记录不存在: %w", err)
	}

	landing := DescribeRecordFallback(s.db, &record)
	if landing == nil || !landing.PrimaryFailed {
		return false, nil
	}
	// 只有「换人送达」才提示；全都失败由失败告警负责说清楚。
	if !landing.FallbackDelivered() {
		return false, nil
	}

	var notification models.ProductNotification
	if err := s.db.First(&notification, record.NotificationConfigID).Error; err != nil {
		return false, fmt.Errorf("通知配置不存在: %w", err)
	}
	if IsLocalExecChannel(&notification) {
		return false, nil
	}

	winStart := time.Now().Add(-channelAlertDedupeWindow)
	var recentMsgs []models.Message
	if err := s.db.Model(&models.Message{}).
		Where("type = ? AND related_type = ? AND related_id = ? AND created_at >= ?",
			models.MessageTypeSystem, ChannelFallbackCode, notification.ProductID, winStart).
		Select("id", "extra_data").
		Order("created_at DESC").Limit(50).
		Find(&recentMsgs).Error; err != nil {
		return false, err
	}
	for _, m := range recentMsgs {
		if messageNotificationID(m.ExtraData) == notification.ID {
			return false, nil
		}
	}

	// 「丢的是什么」只说变化值：用户要判断的是「这条值不值得现在去修主力」，
	// 给他一个具体数字就够了；事件名与正文在记录抽屉里本来就能展开看到。
	eventText := ""
	if record.MetricReportID != 0 {
		var report models.MetricReport
		if err := s.db.Select("id", "value").First(&report, record.MetricReportID).Error; err == nil {
			name := ""
			if record.MetricID != 0 {
				var metric models.Metric
				if err := s.db.Select("id", "name", "unit").First(&metric, record.MetricID).Error; err == nil {
					name = metric.Name
					if metric.Unit != "" {
						eventText = fmt.Sprintf("这次「%s」到了 %s%s。\n", name, models.FormatMilestoneNumber(report.Value), metric.Unit)
					}
				}
			}
			if eventText == "" && name != "" {
				eventText = fmt.Sprintf("这次「%s」到了 %s。\n", name, models.FormatMilestoneNumber(report.Value))
			}
		}
	}

	title := fmt.Sprintf("通知渠道「%s」发送失败，这次由「%s」送达", landing.PrimaryName, landing.DeliveredByName)
	var b strings.Builder
	b.WriteString(landing.Summary())
	b.WriteString("，但这条消息没有丢，不用手动补发。\n")
	b.WriteString(eventText)
	for _, t := range landing.Attempts {
		if t.Error == "" {
			continue
		}
		fmt.Fprintf(&b, "· 「%s」失败原因：%s\n", t.NotificationName, t.Error)
	}
	b.WriteString("修好主力渠道后，后续通知会重新走它。")

	recipients, err := s.productRecipients(notification.ProductID)
	if err != nil {
		return false, err
	}
	if len(recipients) == 0 {
		return false, nil
	}

	extra := fmt.Sprintf(`{"code":%q,"notification_id":%d,"product_id":%d,"record_id":%d,"delivered_by":%d}`,
		ChannelFallbackCode, notification.ID, notification.ProductID, record.ID, record.DeliveredByNotificationID)

	wrote := 0
	for _, userID := range recipients {
		msg := &models.Message{
			Type:        models.MessageTypeSystem,
			ReceiverID:  userID,
			Title:       title,
			Content:     b.String(),
			Status:      models.MessageStatusUnread,
			RelatedID:   &notification.ProductID,
			RelatedType: ChannelFallbackCode,
			ExtraData:   extra,
		}
		if err := s.messages.CreateMessage(msg); err != nil {
			log.Printf("[CHANNEL-ALERT] 写入兜底送达提示失败（用户 %d，渠道 %d）: %v", userID, notification.ID, err)
			continue
		}
		wrote++
	}
	return wrote > 0, nil
}

// NotifyFallbackBestEffort 是「主力失败但送到了」之后的收尾钩子，任何错误只记日志。
func NotifyFallbackBestEffort(db *gorm.DB, recordID uint) {
	if db == nil {
		return
	}
	if _, err := NewChannelAlertServiceWithDB(db).NotifyFallbackBroken(recordID); err != nil {
		log.Printf("[CHANNEL-ALERT] 兜底送达提示写入失败 (记录ID: %d): %v", recordID, err)
	}
}
