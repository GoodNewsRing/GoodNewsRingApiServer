package models

import (
	"time"

	"gorm.io/gorm"
)

// NotificationType 通知类型枚举
type NotificationType string

const (
	NotificationTypeWorkWechat  NotificationType = "work_wechat"  // 企业微信
	NotificationTypeDingTalk    NotificationType = "dingtalk"     // 钉钉群
	NotificationTypeFeishu      NotificationType = "feishu"       // 飞书群
	NotificationTypeServerChan  NotificationType = "serverchan"   // Server酱
	NotificationTypeWebHook     NotificationType = "webhook"      // 自定义 WebHook
	NotificationTypeEmail       NotificationType = "email"        // 邮件
	NotificationTypeTelegram    NotificationType = "telegram"     // Telegram
	NotificationTypeSlack       NotificationType = "slack"        // Slack
	NotificationTypeDiscord     NotificationType = "discord"      // Discord
	NotificationTypeBrowserPush NotificationType = "browser_push" // 浏览器推送
	NotificationTypeBark        NotificationType = "bark"         // Bark（iOS 推送到手机）
	NotificationTypePushPlus    NotificationType = "pushplus"     // PushPlus（微信推送）
	NotificationTypePushDeer    NotificationType = "pushdeer"     // PushDeer（自建/官方微信推送）

	// 以下渠道在 2026-12-14 扩展：覆盖自建推送、跨平台 IM 与微信应用消息。
	NotificationTypeNtfy          NotificationType = "ntfy"            // ntfy（自建/官方，Android/iOS/Web）
	NotificationTypePushover      NotificationType = "pushover"        // Pushover（Android/iOS）
	NotificationTypeGotify        NotificationType = "gotify"          // Gotify（自建，Android）
	NotificationTypeWxPusher      NotificationType = "wxpusher"        // WxPusher（微信）
	NotificationTypeWorkWechatApp NotificationType = "work_wechat_app" // 企业微信应用消息（向成员/部门）
	NotificationTypeGoogleChat    NotificationType = "google_chat"     // Google Chat（Workspace）
	NotificationTypeMSTeams       NotificationType = "msteams"         // Microsoft Teams
	NotificationTypeMattermost    NotificationType = "mattermost"      // Mattermost（自建）
	NotificationTypeRocketChat    NotificationType = "rocketchat"      // Rocket.Chat（自建）
	NotificationTypePushbullet    NotificationType = "pushbullet"      // Pushbullet（Android/iOS/浏览器）
	NotificationTypeSimplepush    NotificationType = "simplepush"      // Simplepush（Android）
	NotificationTypeZulip         NotificationType = "zulip"           // Zulip（团队 IM）
	NotificationTypeMatrix        NotificationType = "matrix"          // Matrix（开放协议）
	NotificationTypeMastodon      NotificationType = "mastodon"        // Mastodon（社交时间线）
	NotificationTypeTwilioSMS     NotificationType = "twilio_sms"      // Twilio 短信
	NotificationTypeQmsg          NotificationType = "qmsg"            // Qmsg酱（QQ）
	NotificationTypePushMe        NotificationType = "pushme"          // PushMe（微信/QQ）
	NotificationTypeWebex         NotificationType = "webex"           // Cisco Webex
	NotificationTypePagerDuty     NotificationType = "pagerduty"       // PagerDuty（值班告警）
	NotificationTypeOpsGenie      NotificationType = "opsgenie"        // Opsgenie（值班告警）
	NotificationTypeSlackBot      NotificationType = "slack_bot"       // Slack Bot API（可发到任意频道）
	NotificationTypePushsafer     NotificationType = "pushsafer"       // Pushsafer（iOS/Android/Windows）
	NotificationTypeFeishuApp     NotificationType = "feishu_app"      // 飞书应用消息（向成员/群）
	NotificationTypeDingTalkApp   NotificationType = "dingtalk_app"    // 钉钉应用消息（向成员/群）
	NotificationTypeDiscordBot    NotificationType = "discord_bot"     // Discord Bot（发到任意频道）
)

// TriggerType 触发条件类型常量
const (
	TriggerTypeAnyChange = "any_change" // 任意变化
	TriggerTypeAbsolute  = "absolute"   // 绝对阈值
	TriggerTypeRelative  = "relative"   // 相对阈值（百分比）
)

// ProductNotification 产品通知配置
type ProductNotification struct {
	ID          uint             `json:"id" gorm:"primaryKey"`
	ProductID   uint             `json:"product_id" gorm:"not null;index"`
	Name        string           `json:"name" gorm:"type:varchar(255);not null"` // 通知配置名称
	Type        NotificationType `json:"type" gorm:"type:varchar(50);not null"`  // 通知类型
	Enabled     bool             `json:"enabled" gorm:"default:true"`            // 是否启用
	Config      string           `json:"config" gorm:"type:text"`                // 通知配置JSON
	Description string           `json:"description" gorm:"type:text"`           // 描述

	// 触发条件配置
	TriggerType      string  `json:"trigger_type" gorm:"type:varchar(20);default:'any_change'"` // 触发类型
	TriggerThreshold float64 `json:"trigger_threshold" gorm:"default:0"`                        // 触发阈值

	// MetricID 非 0 时只对指定指标生效。
	// 一个产品通常有 Stars / Forks / Issues / PRs / Watchers 多个指标，
	// 「Star 涨了就推微信」不能变成「任何指标变化都推微信」——否则 Issue 一多
	// 也会推成好消息。留空（0）表示对产品全部指标生效，保持历史行为。
	MetricID *uint `json:"metric_id,omitempty" gorm:"index"`

	// 静默期配置（分钟）
	CooldownMinutes int `json:"cooldown_minutes" gorm:"default:0"`

	// 夜间勿扰窗口（HH:MM，服务器本地时区，支持跨午夜如 22:00–08:00）。
	//
	// 静默期管「同一指标别连续刷屏」，勿扰窗口管「这个钟点我不想被叫醒」：
	// 配 60 分钟静默期，整夜仍会每小时响一次。窗口内命中条件不立即发送，
	// 落 deferred 记录并把补发时间推到窗口结束，醒来后收到的是「昨晚涨了多少」。
	QuietHoursEnabled bool   `json:"quiet_hours_enabled" gorm:"default:false"`
	QuietHoursStart   string `json:"quiet_hours_start" gorm:"type:varchar(5)"`
	QuietHoursEnd     string `json:"quiet_hours_end" gorm:"type:varchar(5)"`

	// 自定义模板
	TitleTemplate   string `json:"title_template" gorm:"type:text"`   // 标题模板
	ContentTemplate string `json:"content_template" gorm:"type:text"` // 内容模板

	// 重试配置
	MaxRetries    int `json:"max_retries" gorm:"default:3"`     // 最大重试次数
	RetryInterval int `json:"retry_interval" gorm:"default:30"` // 初始重试间隔（秒）

	// FallbackNotificationID 是「这条渠道发不出去时，改由谁送达」——即本渠道的后备渠道。
	//
	// 为什么挂在渠道上而不是新建「兜底链」：用户已经有 N 条配好的渠道，缺的不是
	// 再建一套概念，而是「主的那条挂了，用我另一条已经配好的那条发」。留空（nil）
	// 就是老行为——独立渠道，谁也不给谁兜底，默认路径一字不变。
	// 只允许指向同一产品下已启用、非浏览器推送的另一条渠道，且链条不允许成环。
	// 被指向的渠道在常规评估里不抢跑，只在主力失败时由兜底链交给它。
	FallbackNotificationID *uint `json:"fallback_notification_id,omitempty" gorm:"index"`

	// 每日摘要：同一个渠道除了「变化时推送」，还可以每天固定时间推一条汇总。
	// 只为已有渠道加开关，而不是新增一套「摘要渠道」——用户已经配好的微信/飞书
	// 就是最合适的落点，再加一套渠道体系只会增加理解成本。
	// DigestEnabled 为 true 时，每天 DigestTime（HH:MM，服务器本地时区）发送一次。
	DigestEnabled bool   `json:"digest_enabled" gorm:"default:false"`
	DigestTime    string `json:"digest_time" gorm:"type:varchar(10)"`

	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	Product Product `json:"product" gorm:"foreignKey:ProductID"`

	// 统计字段（计算字段，不存储在数据库）
	TotalSent    int64      `json:"total_sent" gorm:"-"`
	SuccessCount int64      `json:"success_count" gorm:"-"`
	FailureCount int64      `json:"failure_count" gorm:"-"`
	LastSentAt   *time.Time `json:"last_sent_at" gorm:"-"`
	SuccessRate  float64    `json:"success_rate" gorm:"-"`
	IsHealthy    bool       `json:"is_healthy" gorm:"-"`
}

// IsLocalExecOnlyType 判断某个渠道类型是否「只由前端本地执行」。
//
// 这类渠道服务端没有可执行的投递动作：送达发生在用户浏览器里（前端 Notification），
// 服务端既没有证据说它成功，也没有立场说它失败。因此它们在发送链路、重试链路、
// 失败告警与体检里都必须走单独口径，不能与 webhook/微信这类真投递渠道混在一起。
//
// 用白名单而非启发式：判断错了会让一个真坏掉的 webhook 被静默放过。
// 新增本地动作型渠道时只改这里一处。
func IsLocalExecOnlyType(t NotificationType) bool {
	switch t {
	case NotificationTypeBrowserPush:
		return true
	default:
		return false
	}
}

// IsLocalExecOnly 见 IsLocalExecOnlyType。
func (n *ProductNotification) IsLocalExecOnly() bool {
	if n == nil {
		return false
	}
	return IsLocalExecOnlyType(n.Type)
}

// WorkWechatConfig 企业微信通知配置
type WorkWechatConfig struct {
	WebhookURL string `json:"webhook_url"` // 企业微信机器人Webhook URL
}

// DingTalkConfig 钉钉群通知配置
type DingTalkConfig struct {
	WebhookURL string `json:"webhook_url"` // 钉钉群机器人Webhook URL
	Secret     string `json:"secret"`      // 钉钉群机器人密钥（可选）
}

// FeishuConfig 飞书群通知配置
type FeishuConfig struct {
	WebhookURL string `json:"webhook_url"` // 飞书群机器人Webhook URL
	Secret     string `json:"secret"`      // 飞书群机器人密钥（可选）
}

// ServerChanConfig Server酱通知配置
type ServerChanConfig struct {
	SendKey string `json:"send_key"` // Server酱SendKey
}

// BarkConfig Bark（iOS 推送）配置。server 为空时用官方 https://api.day.app。
type BarkConfig struct {
	Server    string `json:"server"`     // 自建 Bark 服务地址（可选）
	DeviceKey string `json:"device_key"` // 设备 Key
	Group     string `json:"group"`      // 通知分组（可选）
	Icon      string `json:"icon"`       // 图标 URL（可选）
	Sound     string `json:"sound"`      // 铃声（可选）
}

// PushPlusConfig PushPlus（微信推送）配置。
type PushPlusConfig struct {
	Token    string `json:"token"`    // 用户令牌
	Topic    string `json:"topic"`    // 群组编码（可选，一对多推送）
	Template string `json:"template"` // 消息模板：html/txt/json/markdown（可选）
}

// PushDeerConfig PushDeer 配置。
type PushDeerConfig struct {
	Endpoint string `json:"endpoint"` // 自建服务地址（可选，默认官方）
	PushKey  string `json:"push_key"` // PushKey
}

// NtfyConfig ntfy 配置。Server 为空时用 https://ntfy.sh。
type NtfyConfig struct {
	Server   string `json:"server"`   // 自建服务地址（可选）
	Topic    string `json:"topic"`    // 主题
	Username string `json:"username"` // Basic Auth 用户名（可选，私有主题需要）
	Password string `json:"password"` // Basic Auth 密码（可选）
	Priority string `json:"priority"` // 优先级 1-5（可选）
	Tags     string `json:"tags"`     // 标签，逗号分隔（可选）
}

// PushoverConfig Pushover 配置。
type PushoverConfig struct {
	Token    string `json:"token"`    // 应用 Token
	User     string `json:"user"`     // 用户/组 Key
	Device   string `json:"device"`   // 指定设备（可选，逗号分隔）
	Priority int    `json:"priority"` // 优先级 -2..2（可选，0 为默认）
	Sound    string `json:"sound"`    // 提示音（可选）
}

// GotifyConfig Gotify 配置（自建服务）。
type GotifyConfig struct {
	Server string `json:"server"` // 服务地址，如 https://gotify.example.com
	Token  string `json:"token"`  // 应用 Token
}

// WxPusherConfig WxPusher 配置（微信）。
type WxPusherConfig struct {
	AppToken string   `json:"app_token"` // AppToken（AT_ 开头）
	UIDs     []string `json:"uids"`      // 接收者 UID
	TopicIDs []int    `json:"topic_ids"` // 主题 ID（可选，一对多）
}

// WorkWechatAppConfig 企业微信应用消息配置（向成员/部门/标签发送）。
// 与群机器人不同，应用消息需要企业微信后台的 corpid + secret + agentid。
type WorkWechatAppConfig struct {
	CorpID  string `json:"corpid"`
	Secret  string `json:"secret"`
	AgentID int    `json:"agentid"`
	ToUser  string `json:"to_user"`  // 成员 ID，多个用 | 分隔；@all 表示全部
	ToParty string `json:"to_party"` // 部门 ID（可选）
	ToTag   string `json:"to_tag"`   // 标签 ID（可选）
}

// GoogleChatConfig Google Chat 配置（Workspace 群）。
type GoogleChatConfig struct {
	WebhookURL string `json:"webhook_url"` // Chat webhook URL（含 key/token）
}

// MSTeamsConfig Microsoft Teams 配置（Incoming Webhook / Workflows）。
type MSTeamsConfig struct {
	WebhookURL string `json:"webhook_url"`
}

// MattermostConfig Mattermost 配置（自建）。
type MattermostConfig struct {
	WebhookURL string `json:"webhook_url"`
	Channel    string `json:"channel"`  // 指定频道（可选）
	Username   string `json:"username"` // 显示名（可选）
}

// RocketChatConfig Rocket.Chat 配置（自建）。
type RocketChatConfig struct {
	WebhookURL string `json:"webhook_url"`
	Channel    string `json:"channel"` // 指定频道（可选）
}

// PushbulletConfig Pushbullet 配置。
type PushbulletConfig struct {
	AccessToken string `json:"access_token"` // Access Token（o. 开头）
	DeviceIDen  string `json:"device_iden"`  // 指定设备（可选）
	ChannelTag  string `json:"channel_tag"`  // 指定频道（可选）
}

// SimplepushConfig Simplepush 配置。
type SimplepushConfig struct {
	Key   string `json:"key"`   // Simplepush Key
	Event string `json:"event"` // 事件通道名（可选）
}

// ZulipConfig Zulip 配置。
type ZulipConfig struct {
	Server string `json:"server"`  // 组织地址，如 https://org.zulipchat.com
	Email  string `json:"email"`   // 机器人邮箱
	APIKey string `json:"api_key"` // 机器人 API Key
	Stream string `json:"stream"`  // 频道名
	Topic  string `json:"topic"`   // 话题（可选）
}

// MatrixConfig Matrix 配置。
type MatrixConfig struct {
	Homeserver  string `json:"homeserver"`   // 如 https://matrix.example.com
	AccessToken string `json:"access_token"` // 用户/机器人 access token
	RoomID      string `json:"room_id"`      // 房间 ID
}

// MastodonConfig Mastodon 配置。
type MastodonConfig struct {
	Instance    string `json:"instance"`     // 实例地址
	AccessToken string `json:"access_token"` // 访问令牌
	Visibility  string `json:"visibility"`   // public/unlisted/private/direct（可选）
}

// TwilioSMSConfig Twilio 短信配置。
type TwilioSMSConfig struct {
	AccountSID string   `json:"account_sid"`
	AuthToken  string   `json:"auth_token"`
	From       string   `json:"from"` // 发送号码
	To         []string `json:"to"`   // 接收号码
}

// QmsgConfig Qmsg酱（QQ）配置。机器人 QQ 向用户或群推送。
type QmsgConfig struct {
	Key  string `json:"key"`  // Qmsg Key
	QQ   string `json:"qq"`   // 目标 QQ（好友/群，可选，默认推给自己）
	Type string `json:"type"` // send（私聊）/ group（群，可选）
}

// PushMeConfig PushMe 配置（微信/QQ 手机推送）。
type PushMeConfig struct {
	PushKey string `json:"push_key"`
	Title   string `json:"title"`   // 标题（可选）
	Content string `json:"content"` // 正文（可选）
}

// WebexConfig Cisco Webex 配置。
type WebexConfig struct {
	AccessToken string `json:"access_token"` // Bot access token
	RoomID      string `json:"room_id"`      // 目标房间 ID
}

// PagerDutyConfig PagerDuty Events API v2 配置。
type PagerDutyConfig struct {
	RoutingKey string `json:"routing_key"` // 服务集成 Routing Key
	Severity   string `json:"severity"`    // info/warning/error/critical（可选）
}

// OpsGenieConfig Opsgenie 配置。
type OpsGenieConfig struct {
	APIKey   string `json:"api_key"`  // API 集成 Key
	Region   string `json:"region"`   // us / eu（可选，默认 us）
	Priority string `json:"priority"` // 优先级（可选）
}

// SlackBotConfig Slack Bot API 配置（可发到任意频道，支持私有频道）。
type SlackBotConfig struct {
	BotToken string `json:"bot_token"` // xoxb-...
	Channel  string `json:"channel"`   // 频道 ID 或名称
}

// PushsaferConfig Pushsafer 配置。
type PushsaferConfig struct {
	PrivateKey string `json:"private_key"` // Pushsafer 私钥
	Device     string `json:"device"`      // 设备 ID（可选，默认全部）
}

// FeishuAppConfig 飞书应用消息配置（自建应用）。
type FeishuAppConfig struct {
	AppID     string `json:"app_id"`
	AppSecret string `json:"app_secret"`
	ReceiveID string `json:"receive_id"` // open_id / user_id / chat_id
	IDType    string `json:"id_type"`    // open_id / user_id / chat_id（默认 open_id）
}

// DingTalkAppConfig 钉钉应用消息配置。
type DingTalkAppConfig struct {
	AppKey    string   `json:"app_key"`
	AppSecret string   `json:"app_secret"`
	AgentID   int      `json:"agent_id"`
	UserIDs   []string `json:"user_ids"` // 接收成员 userid 列表
}

// DiscordBotConfig Discord Bot 配置。
type DiscordBotConfig struct {
	BotToken  string `json:"bot_token"`
	ChannelID string `json:"channel_id"`
}

// TableName 指定表名
func (ProductNotification) TableName() string {
	return "product_notifications"
}
