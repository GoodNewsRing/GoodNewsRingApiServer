package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

type ProductNotificationService struct{}

func NewProductNotificationService() *ProductNotificationService {
	return &ProductNotificationService{}
}

// GetProductNotifications 获取产品的所有通知配置
func (s *ProductNotificationService) GetProductNotifications(productID uint, userID uint) ([]models.ProductNotification, error) {
	db := database.GetDB()

	// 检查用户是否有权限访问该产品
	if !s.hasProductAccess(productID, userID) {
		return nil, errors.New("无权限访问该产品")
	}

	var notifications []models.ProductNotification
	err := db.Where("product_id = ?", productID).Find(&notifications).Error
	if err != nil {
		return nil, fmt.Errorf("获取通知配置失败: %v", err)
	}

	return notifications, nil
}

// GetNotificationByID 根据ID获取通知配置
func (s *ProductNotificationService) GetNotificationByID(id uint, userID uint) (*models.ProductNotification, error) {
	db := database.GetDB()

	var notification models.ProductNotification
	err := db.First(&notification, id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("通知配置不存在")
		}
		return nil, fmt.Errorf("获取通知配置失败: %v", err)
	}

	// 检查用户是否有权限访问该产品
	if !s.hasProductAccess(notification.ProductID, userID) {
		return nil, errors.New("无权限访问该通知配置")
	}

	return &notification, nil
}

// CreateNotification 创建通知配置
func (s *ProductNotificationService) CreateNotification(notification *models.ProductNotification, userID uint) error {
	db := database.GetDB()

	// 检查用户是否有权限访问该产品
	if !s.hasProductAccess(notification.ProductID, userID) {
		return errors.New("无权限访问该产品")
	}

	// 验证通知配置
	if err := s.validateNotificationConfig(notification); err != nil {
		return err
	}

	err := db.Create(notification).Error
	if err != nil {
		return fmt.Errorf("创建通知配置失败: %v", err)
	}

	return nil
}

// UpdateNotification 更新通知配置
func (s *ProductNotificationService) UpdateNotification(id uint, updates *models.ProductNotification, userID uint) error {
	db := database.GetDB()

	// 获取现有通知配置
	existingNotification, err := s.GetNotificationByID(id, userID)
	if err != nil {
		return err
	}

	// 更新请求体不携带 product_id（以 URL 上的通知 ID 为准），
	// 校验绑定指标归属时需要它，这里补上现有产品的 ID。
	if updates.ProductID == 0 {
		updates.ProductID = existingNotification.ProductID
	}
	// 校验后备次序时需要知道「这条渠道自己是谁」：否则「后备设成自己」和
	// 「链条绕回自己」这两类成环在编辑路径上会漏过。
	updates.ID = id

	// 验证通知配置
	if err := s.validateNotificationConfig(updates); err != nil {
		return err
	}

	// 更新字段。
	// 触发条件、静默期、模板、重试策略必须一并写入：此前只更新名称/类型/启用/
	// 配置/描述，用户改了阈值或静默期保存后仍然按旧值工作，且没有任何报错。
	updateData := map[string]interface{}{
		"name":              updates.Name,
		"type":              updates.Type,
		"enabled":           updates.Enabled,
		"metric_id":         updates.MetricID,
		"config":            updates.Config,
		"description":       updates.Description,
		"trigger_type":      updates.TriggerType,
		"trigger_threshold": updates.TriggerThreshold,
		"cooldown_minutes":  updates.CooldownMinutes,
		"title_template":    updates.TitleTemplate,
		"content_template":  updates.ContentTemplate,
		"max_retries":       updates.MaxRetries,
		"retry_interval":    updates.RetryInterval,
		// 每日摘要开关必须一起写：否则「在界面上开了摘要」保存后不生效，
		// 这是本仓库此前出现过的同类缺陷（更新只写部分字段）。
		"digest_enabled": updates.DigestEnabled,
		"digest_time":    updates.DigestTime,
		// 勿扰窗口同理必须写入：开关与起止时间要作为一个整体保存，
		// 只写开关不写起止会得到一个开着却没有窗口的渠道（等于没生效）。
		"quiet_hours_enabled": updates.QuietHoursEnabled,
		"quiet_hours_start":   updates.QuietHoursStart,
		"quiet_hours_end":     updates.QuietHoursEnd,
		// 后备次序必须一起写：只在界面上把「主 → 备」选好、更新接口不写这一列，
		// 保存后兜底链根本不存在，用户会以为已经配好了。
		"fallback_notification_id": updates.FallbackNotificationID,
	}

	err = db.Model(existingNotification).Updates(updateData).Error
	if err != nil {
		return fmt.Errorf("更新通知配置失败: %v", err)
	}

	return nil
}

// DeleteNotification 删除通知配置
func (s *ProductNotificationService) DeleteNotification(id uint, userID uint) error {
	db := database.GetDB()

	// 获取现有通知配置（检查权限）
	_, err := s.GetNotificationByID(id, userID)
	if err != nil {
		return err
	}

	err = db.Delete(&models.ProductNotification{}, id).Error
	if err != nil {
		return fmt.Errorf("删除通知配置失败: %v", err)
	}

	return nil
}

// hasProductAccess 检查用户是否有权限访问产品。
//
// 必须同时校验租户归属：只按 owner_id / 成员记录判断时，一条历史或异常数据里
// 残留的跨租户成员记录（例如租户迁移前写入）会让别的租户用户通过。产品与用户
// 的 tenant_id 不一致时一律拒绝，与 ProductService.IsUserProductOwner/Member
// 的 sameTenant 口径保持一致（防止两条判定路径漂移）。
func (s *ProductNotificationService) hasProductAccess(productID uint, userID uint) bool {
	db := database.GetDB()

	var count int64
	db.Table("products p").
		Joins("JOIN users u ON u.id = ?", userID).
		Where("p.id = ? AND p.tenant_id = u.tenant_id", productID).
		Where("(p.owner_id = ? OR p.id IN (SELECT product_id FROM product_members WHERE user_id = ?))",
			userID, userID).
		Count(&count)

	return count > 0
}

// validateNotificationConfig 验证通知配置
func (s *ProductNotificationService) validateNotificationConfig(notification *models.ProductNotification) error {
	if notification.Name == "" {
		return errors.New("通知配置名称不能为空")
	}

	// 绑定的指标必须存在且属于同一产品。否则「只推 Star」会被存成指向
	// 别人的指标（或者已被删除的指标），发送端永远匹配不到、静默失效。
	if notification.MetricID != nil && *notification.MetricID != 0 {
		var metric models.Metric
		if err := database.DB.Select("id", "product_id").First(&metric, *notification.MetricID).Error; err != nil {
			return errors.New("绑定的指标不存在")
		}
		if metric.ProductID != notification.ProductID {
			return errors.New("绑定的指标不属于该产品")
		}
	}

	if notification.Config == "" {
		return errors.New("通知配置不能为空")
	}

	// 后备渠道（「主渠道挂了由谁来补发」）的候选范围必须在保存时就收紧：
	// 跨产品、指向自己、指向停用/本地执行型渠道、以及成环，都会让运行时的
	// 兜底链要么替别的产品发言，要么原地打转。宁可保存时报错，也不要存下
	// 一个「看起来配了兜底、实际永远送不出去」的渠道。
	if err := s.validateFallbackNotification(notification); err != nil {
		return err
	}

	// 触发阈值与静默期不得为负：负阈值会让 absolute 条件在「无变化」时也命中，
	// 负静默期等价于关闭抑制。指标提醒的保存路径已校验，通知侧此前漏了。
	if notification.TriggerThreshold < 0 {
		return errors.New("触发阈值不能为负数")
	}
	if notification.CooldownMinutes < 0 {
		return errors.New("静默期不能为负数")
	}

	// 根据通知类型验证配置格式
	// 这里必须覆盖 NotificationService 实际支持的全部类型：此前只认企业微信/钉钉/
	// 飞书/Server酱四种，前端提供的 WebHook、邮件、Telegram、Slack、Discord、浏览器推送
	// 在保存阶段就被判「不支持的通知类型」，对应发送器形同虚设。
	switch notification.Type {
	case models.NotificationTypeWorkWechat:
		var config models.WorkWechatConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("企业微信通知配置格式错误")
		}
		if config.WebhookURL == "" {
			return errors.New("企业微信Webhook URL不能为空")
		}
	case models.NotificationTypeDingTalk:
		var config models.DingTalkConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("钉钉通知配置格式错误")
		}
		if config.WebhookURL == "" {
			return errors.New("钉钉Webhook URL不能为空")
		}
	case models.NotificationTypeFeishu:
		var config models.FeishuConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("飞书通知配置格式错误")
		}
		if config.WebhookURL == "" {
			return errors.New("飞书Webhook URL不能为空")
		}
	case models.NotificationTypeServerChan:
		var config models.ServerChanConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Server酱通知配置格式错误")
		}
		if config.SendKey == "" {
			return errors.New("Server酱SendKey不能为空")
		}
	case models.NotificationTypeWebHook:
		var config WebHookConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("WebHook通知配置格式错误")
		}
		if config.URL == "" {
			return errors.New("WebHook URL不能为空")
		}
	case models.NotificationTypeEmail:
		var config EmailConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("邮件通知配置格式错误")
		}
		if len(config.Recipients) == 0 {
			return errors.New("邮件收件人不能为空")
		}
	case models.NotificationTypeTelegram:
		var config TelegramConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Telegram通知配置格式错误")
		}
		if config.BotToken == "" {
			return errors.New("Telegram Bot Token不能为空")
		}
		if config.ChatID == "" {
			return errors.New("Telegram Chat ID不能为空")
		}
	case models.NotificationTypeSlack:
		var config SlackConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Slack通知配置格式错误")
		}
		if config.WebhookURL == "" {
			return errors.New("Slack Webhook URL不能为空")
		}
	case models.NotificationTypeDiscord:
		var config DiscordConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Discord通知配置格式错误")
		}
		if config.WebhookURL == "" {
			return errors.New("Discord Webhook URL不能为空")
		}
	case models.NotificationTypeBark:
		var config models.BarkConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Bark 通知配置格式错误")
		}
		if strings.TrimSpace(config.DeviceKey) == "" {
			return errors.New("Bark Device Key 不能为空")
		}
	case models.NotificationTypePushPlus:
		var config models.PushPlusConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("PushPlus 通知配置格式错误")
		}
		if strings.TrimSpace(config.Token) == "" {
			return errors.New("PushPlus Token 不能为空")
		}
	case models.NotificationTypePushDeer:
		var config models.PushDeerConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("PushDeer 通知配置格式错误")
		}
		if strings.TrimSpace(config.PushKey) == "" {
			return errors.New("PushDeer PushKey 不能为空")
		}
	case models.NotificationTypeNtfy:
		var config models.NtfyConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("ntfy 通知配置格式错误")
		}
		if strings.TrimSpace(config.Topic) == "" {
			return errors.New("ntfy Topic 不能为空")
		}
	case models.NotificationTypePushover:
		var config models.PushoverConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Pushover 通知配置格式错误")
		}
		if strings.TrimSpace(config.Token) == "" || strings.TrimSpace(config.User) == "" {
			return errors.New("Pushover Token 与 User Key 不能为空")
		}
	case models.NotificationTypeGotify:
		var config models.GotifyConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Gotify 通知配置格式错误")
		}
		if strings.TrimSpace(config.Server) == "" || strings.TrimSpace(config.Token) == "" {
			return errors.New("Gotify 服务地址与 Token 不能为空")
		}
	case models.NotificationTypeWxPusher:
		var config models.WxPusherConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("WxPusher 通知配置格式错误")
		}
		if strings.TrimSpace(config.AppToken) == "" {
			return errors.New("WxPusher AppToken 不能为空")
		}
		if len(config.UIDs) == 0 && len(config.TopicIDs) == 0 {
			return errors.New("WxPusher 至少需要填写一个 UID 或主题 ID")
		}
	case models.NotificationTypeWorkWechatApp:
		var config models.WorkWechatAppConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("企业微信应用消息配置格式错误")
		}
		if config.CorpID == "" || config.Secret == "" || config.AgentID == 0 {
			return errors.New("企业微信应用消息需要 corpid、secret 与 agentid")
		}
	case models.NotificationTypeGoogleChat:
		var config models.GoogleChatConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Google Chat 通知配置格式错误")
		}
		if strings.TrimSpace(config.WebhookURL) == "" {
			return errors.New("Google Chat Webhook URL 不能为空")
		}
	case models.NotificationTypeMSTeams:
		var config models.MSTeamsConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Teams 通知配置格式错误")
		}
		if strings.TrimSpace(config.WebhookURL) == "" {
			return errors.New("Teams Webhook URL 不能为空")
		}
	case models.NotificationTypeMattermost:
		var config models.MattermostConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Mattermost 通知配置格式错误")
		}
		if strings.TrimSpace(config.WebhookURL) == "" {
			return errors.New("Mattermost Webhook URL 不能为空")
		}
	case models.NotificationTypeRocketChat:
		var config models.RocketChatConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Rocket.Chat 通知配置格式错误")
		}
		if strings.TrimSpace(config.WebhookURL) == "" {
			return errors.New("Rocket.Chat Webhook URL 不能为空")
		}
	case models.NotificationTypePushbullet:
		var config models.PushbulletConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Pushbullet 通知配置格式错误")
		}
		if strings.TrimSpace(config.AccessToken) == "" {
			return errors.New("Pushbullet Access Token 不能为空")
		}
	case models.NotificationTypeSimplepush:
		var config models.SimplepushConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Simplepush 通知配置格式错误")
		}
		if strings.TrimSpace(config.Key) == "" {
			return errors.New("Simplepush Key 不能为空")
		}
	case models.NotificationTypeZulip:
		var config models.ZulipConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Zulip 通知配置格式错误")
		}
		if config.Server == "" || config.Email == "" || config.APIKey == "" || config.Stream == "" {
			return errors.New("Zulip 需要服务地址、机器人邮箱、API Key 与频道名")
		}
	case models.NotificationTypeMatrix:
		var config models.MatrixConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Matrix 通知配置格式错误")
		}
		if config.Homeserver == "" || config.AccessToken == "" || config.RoomID == "" {
			return errors.New("Matrix 需要 Homeserver、Access Token 与 Room ID")
		}
	case models.NotificationTypeMastodon:
		var config models.MastodonConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Mastodon 通知配置格式错误")
		}
		if config.Instance == "" || config.AccessToken == "" {
			return errors.New("Mastodon 需要实例地址与访问令牌")
		}
	case models.NotificationTypeTwilioSMS:
		var config models.TwilioSMSConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Twilio 短信配置格式错误")
		}
		if config.AccountSID == "" || config.AuthToken == "" || config.From == "" || len(config.To) == 0 {
			return errors.New("Twilio 需要 Account SID、Auth Token、发送号码与接收号码")
		}
	case models.NotificationTypeQmsg:
		var config models.QmsgConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Qmsg 通知配置格式错误")
		}
		if strings.TrimSpace(config.Key) == "" {
			return errors.New("Qmsg Key 不能为空")
		}
	case models.NotificationTypePushMe:
		var config models.PushMeConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("PushMe 通知配置格式错误")
		}
		if strings.TrimSpace(config.PushKey) == "" {
			return errors.New("PushMe PushKey 不能为空")
		}
	case models.NotificationTypeWebex:
		var config models.WebexConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Webex 通知配置格式错误")
		}
		if strings.TrimSpace(config.AccessToken) == "" || strings.TrimSpace(config.RoomID) == "" {
			return errors.New("Webex 需要 Access Token 与 Room ID")
		}
	case models.NotificationTypePagerDuty:
		var config models.PagerDutyConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("PagerDuty 通知配置格式错误")
		}
		if strings.TrimSpace(config.RoutingKey) == "" {
			return errors.New("PagerDuty Routing Key 不能为空")
		}
	case models.NotificationTypeOpsGenie:
		var config models.OpsGenieConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Opsgenie 通知配置格式错误")
		}
		if strings.TrimSpace(config.APIKey) == "" {
			return errors.New("Opsgenie API Key 不能为空")
		}
	case models.NotificationTypeSlackBot:
		var config models.SlackBotConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Slack Bot 通知配置格式错误")
		}
		if strings.TrimSpace(config.BotToken) == "" || strings.TrimSpace(config.Channel) == "" {
			return errors.New("Slack Bot 需要 Bot Token 与频道")
		}
	case models.NotificationTypePushsafer:
		var config models.PushsaferConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Pushsafer 通知配置格式错误")
		}
		if strings.TrimSpace(config.PrivateKey) == "" {
			return errors.New("Pushsafer 私钥不能为空")
		}
	case models.NotificationTypeFeishuApp:
		var config models.FeishuAppConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("飞书应用消息配置格式错误")
		}
		if config.AppID == "" || config.AppSecret == "" || config.ReceiveID == "" {
			return errors.New("飞书应用消息需要 AppID、AppSecret 与接收者 ID")
		}
	case models.NotificationTypeDingTalkApp:
		var config models.DingTalkAppConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("钉钉应用消息配置格式错误")
		}
		if config.AppKey == "" || config.AppSecret == "" || config.AgentID == 0 || len(config.UserIDs) == 0 {
			return errors.New("钉钉应用消息需要 AppKey、AppSecret、AgentID 与接收成员")
		}
	case models.NotificationTypeDiscordBot:
		var config models.DiscordBotConfig
		if err := json.Unmarshal([]byte(notification.Config), &config); err != nil {
			return errors.New("Discord Bot 配置格式错误")
		}
		if strings.TrimSpace(config.BotToken) == "" || strings.TrimSpace(config.ChannelID) == "" {
			return errors.New("Discord Bot 需要 Bot Token 与频道 ID")
		}
	case models.NotificationTypeBrowserPush:
		// 浏览器推送由前端本地执行，后端只需要一个可解析的配置对象（可为空 JSON）。
		if !json.Valid([]byte(notification.Config)) {
			return errors.New("浏览器推送通知配置格式错误")
		}
	default:
		return errors.New("不支持的通知类型")
	}

	return nil
}

// maxFallbackHop 是保存侧允许的最长「主 → 备」跳数。
// 与运行时的链条上限保持一致：运行时多走一跳此刻不该被存进来。
const maxFallbackHop = 5

// validateFallbackNotification 校验「主渠道 → 后备渠道」这条次序是否可以保存。
//
// 只在 FallbackNotificationID 非空时校验；为空即老行为，一个库查询都不多发。
// 拒绝的情形都是运行时同样会拒绝的：不存在的渠道、跨产品、指向自己、
// 停用渠道、浏览器推送这类本地执行型渠道，以及沿链条向上能找到自己（成环）。
func (s *ProductNotificationService) validateFallbackNotification(notification *models.ProductNotification) error {
	if notification.FallbackNotificationID == nil || *notification.FallbackNotificationID == 0 {
		return nil
	}
	fallbackID := *notification.FallbackNotificationID

	// 指向自己是「主渠道坏了用自己补」——运行时每次都会直接跳过，存了也是假的。
	// 编辑已有渠道时 notification.ID 已知；新建时 ID 为 0，这条判断自然不触发。
	if notification.ID != 0 && notification.ID == fallbackID {
		return errors.New("不能把渠道自己的「后备渠道」设成它自己")
	}

	var candidate models.ProductNotification
	if err := database.GetDB().Select("id", "product_id", "name", "type", "enabled", "fallback_notification_id").
		First(&candidate, fallbackID).Error; err != nil {
		return errors.New("指定的后备渠道不存在")
	}
	if candidate.ProductID != notification.ProductID {
		return errors.New("后备渠道必须属于同一个产品")
	}
	if !candidate.Enabled {
		return fmt.Errorf("后备渠道「%s」已停用，无法作为后备", candidate.Name)
	}
	// 本地执行型渠道（浏览器推送）只能由用户浏览器当时恰好在线时送达，服务端
	// 不能承诺「主渠道挂了它一定能补上」，因此不能作为后备。
	if candidate.IsLocalExecOnly() {
		return fmt.Errorf("后备渠道「%s」是浏览器推送，只能本地送达，不能作为后备", candidate.Name)
	}
	// 本条渠道自己也不能是本地执行型：那种渠道没有服务端投递动作，谈不上「失败后转后备」。
	if notification.IsLocalExecOnly() {
		return errors.New("浏览器推送渠道不会在服务端发送，无法配置后备渠道")
	}

	// 成环检查：从候选渠道沿它自己的 fallback_notification_id 往上走，
	// 若走回本条渠道（编辑场景 ID 已知）或形成闭环（走回候选自身），拒绝。
	visited := map[uint]bool{candidate.ID: true}
	current := candidate
	for i := 0; i < maxFallbackHop; i++ {
		if current.FallbackNotificationID == nil || *current.FallbackNotificationID == 0 {
			return nil
		}
		nextID := *current.FallbackNotificationID
		if notification.ID != 0 && nextID == notification.ID {
			return errors.New("后备渠道的链条会绕回本条渠道，不能保存成环的兜底链")
		}
		if visited[nextID] {
			return errors.New("后备渠道的链条已经成环，请检查这几条渠道的后备设置")
		}
		visited[nextID] = true

		var next models.ProductNotification
		if err := database.GetDB().Select("id", "fallback_notification_id").
			First(&next, nextID).Error; err != nil {
			// 链条上某条渠道已删除：运行时会把这一跳记成 FALLBACK_MISSING 并停住。
			// 保存侧不因此拒绝——用户可能正在逐个修，删掉的渠道不是这次配置的错。
			return nil
		}
		current = next
	}
	return nil
}
