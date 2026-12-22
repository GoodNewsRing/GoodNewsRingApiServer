package services

import (
	"fmt"
	"log"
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
	winStart := time.Now().Add(-channelAlertDedupeWindow)
	var recent int64
	if err := s.db.Model(&models.Message{}).
		Where("type = ? AND related_type = ? AND related_id = ? AND created_at >= ?",
			models.MessageTypeSystem, ChannelAlertCode, notification.ID, winStart).
		Count(&recent).Error; err != nil {
		return false, err
	}
	if recent > 0 {
		return false, nil
	}

	channelName := notification.Name
	if channelName == "" {
		channelName = string(notification.Type)
	}
	errMsg := record.ErrorMessage
	if errMsg == "" {
		errMsg = "未知错误"
	}

	title := fmt.Sprintf("通知渠道「%s」发送失败", channelName)
	content := fmt.Sprintf(
		"渠道「%s」在重试 %d 次后仍然发送失败，最近一次错误为：%s。\n"+
			"这意味着增长发生时，这个渠道不会再真实送达。请到「产品 - 通知」里检查配置或重新测试。",
		channelName, record.RetryCount, errMsg)

	recipients, err := s.productRecipients(notification.ProductID)
	if err != nil {
		return false, err
	}
	if len(recipients) == 0 {
		return false, nil
	}

	extra := fmt.Sprintf(`{"code":%q,"notification_id":%d,"product_id":%d,"record_id":%d}`,
		ChannelAlertCode, notification.ID, notification.ProductID, record.ID)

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
