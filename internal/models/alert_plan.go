package models

import (
	"strconv"
	"strings"
)

// 一次指标变化命中的不再是「一条播报」，而是一组「事件 → 动作」。
// 动作按顺序执行：先播声音，再放视觉特效，最后弹浏览器通知。
// 新增响应方式时只扩 ActionKind，不改事件与引擎。

// ActionKind 动作类型
type ActionKind string

const (
	ClientActionSound       ActionKind = "sound"        // 内置音效 / 自定义音频
	ClientActionSpeech      ActionKind = "speech"       // 浏览器语音合成
	ClientActionVisual      ActionKind = "visual"       // 大屏闪烁、指标卡脉冲、庆祝特效
	ClientActionBrowserPing ActionKind = "browser_ping" // 浏览器系统通知
	ClientActionToast       ActionKind = "toast"        // 应用内提示条
)

// 视觉特效强度
const (
	VisualIntensitySubtle    = "subtle"    // 指标卡脉冲
	VisualIntensityNotice    = "notice"    // 大屏闪烁
	VisualIntensityCelebrate = "celebrate" // 全屏庆祝
)

// ClientAction 一个可在客户端执行的响应动作
type ClientAction struct {
	Kind ActionKind `json:"kind"`

	// sound
	Audio AudioRef `json:"audio,omitempty"`
	// speech
	Text  string `json:"text,omitempty"`
	Voice string `json:"voice,omitempty"`
	// visual
	Intensity string `json:"intensity,omitempty"`
	// toast / browser_ping
	Title string `json:"title,omitempty"`
	Body  string `json:"body,omitempty"`
}

// IsEmpty 动作是否没有任何有效内容
func (a ClientAction) IsEmpty() bool {
	switch a.Kind {
	case ClientActionSound:
		return a.Audio.IsEmpty()
	case ClientActionSpeech:
		return strings.TrimSpace(a.Text) == ""
	case ClientActionVisual:
		return a.Intensity == ""
	case ClientActionBrowserPing, ClientActionToast:
		return strings.TrimSpace(a.Body) == "" && strings.TrimSpace(a.Title) == ""
	default:
		return true
	}
}

// Normalize 统一音频引用写法
func (a *ClientAction) Normalize() {
	a.Audio.Kind = string(NormalizeAudioKind(a.Audio.Kind))
	if a.Audio.Kind == string(AudioKindBuiltin) && a.Audio.ID != "" {
		a.Audio.ID = NormalizeBuiltinSoundID(a.Audio.ID)
	}
}

// AlertPlan 保留旧名，作为「动作集合」的载体：一次指标变化产出一条计划，
// 计划里是一串按顺序执行的动作。前端与后端都只认 ActionKind。
type AlertPlan struct {
	ID      uint           `json:"id"`
	Source  string         `json:"source,omitempty"` // 来自哪条提醒配置
	Actions []ClientAction `json:"actions"`
}

// HasActions 计划是否还有可执行动作
func (p *AlertPlan) HasActions() bool {
	for _, a := range p.Actions {
		if !a.IsEmpty() {
			return true
		}
	}
	return false
}

// Append 追加非空动作
func (p *AlertPlan) Append(actions ...ClientAction) {
	for _, a := range actions {
		normalized := a
		normalized.Normalize()
		if !normalized.IsEmpty() {
			p.Actions = append(p.Actions, normalized)
		}
	}
}

// AudioKind 引用种类：内置音效 / 用户上传 / 历史路径
type AudioKind string

const (
	AudioKindBuiltin AudioKind = "builtin"
	AudioKindCustom  AudioKind = "custom"
	AudioKindLegacy  AudioKind = "legacy"
)

// NormalizeAudioKind 把历史里的 audio_type / alert_type 混写折成引用种类。
func NormalizeAudioKind(kind string) AudioKind {
	switch kind {
	case string(AudioKindBuiltin):
		return AudioKindBuiltin
	case string(AudioKindCustom):
		return AudioKindCustom
	case string(AudioKindLegacy):
		return AudioKindLegacy
	default:
		return ""
	}
}

// ResolveStudio 根据产品设置把提醒配置翻译成动作。
type AlertActionContext struct {
	SpeechText string // 已替换变量的播报文本
	Title      string // 事件标题，供 browser_ping/toast 用
	Body       string // 事件正文
}

// ActionFromAlert 把一个提醒配置折成 0~N 个动作。
// 历史 alert_type 只有 speech / audio，统一映射到 speech / sound 动作。
func ActionFromAlert(alert *MetricAlert, ctx AlertActionContext) []ClientAction {
	if alert == nil {
		return nil
	}

	var out []ClientAction
	switch alert.AlertType {
	case "speech":
		out = append(out, ClientAction{
			Kind:  ClientActionSpeech,
			Text:  ctx.SpeechText,
			Voice: alert.VoiceType,
		})
	case "audio":
		out = append(out, ClientAction{
			Kind:  ClientActionSound,
			Audio: audioRefFromAlert(alert),
		})
	case "visual":
		out = append(out, ClientAction{
			Kind:      ClientActionVisual,
			Intensity: normalizeVisualIntensity(alert.AudioType),
		})
	case "browser_ping":
		title, body := pingTexts(alert, ctx)
		out = append(out, ClientAction{Kind: ClientActionBrowserPing, Title: title, Body: body})
	case "toast":
		title, body := pingTexts(alert, ctx)
		out = append(out, ClientAction{Kind: ClientActionToast, Title: title, Body: body})
	}
	return out
}

// audioRefFromAlert 把提醒配置里的音频字段折成引用
func audioRefFromAlert(alert *MetricAlert) AudioRef {
	switch {
	case strings.HasPrefix(alert.AudioFile, "/api/audio-files/"):
		return AudioRef{Kind: string(AudioKindCustom), ID: strings.TrimPrefix(alert.AudioFile, "/api/audio-files/")}
	case alert.AudioType == string(AudioKindCustom):
		return AudioRef{Kind: string(AudioKindLegacy), URL: alert.AudioFile}
	default:
		return AudioRef{Kind: string(AudioKindBuiltin), ID: NormalizeBuiltinAudioFile(alert.AudioFile)}
	}
}

// normalizeVisualIntensity 视觉强度空值时给一个保守值
func normalizeVisualIntensity(v string) string {
	switch v {
	case VisualIntensitySubtle, VisualIntensityNotice, VisualIntensityCelebrate:
		return v
	default:
		return VisualIntensityNotice
	}
}

// pingTexts 通知类动作的标题/正文
func pingTexts(alert *MetricAlert, ctx AlertActionContext) (string, string) {
	title := ctx.Title
	body := ctx.Body
	if speech := strings.TrimSpace(alert.SpeechText); speech != "" {
		body = speech
	}
	return title, body
}

// FallbackAction 没配置提醒时，用指标名拼一句兜底语音，让大屏不至于完全哑掉。
func FallbackAction(metricName string, change float64, voice string) []ClientAction {
	if strings.TrimSpace(metricName) == "" || change == 0 {
		return nil
	}
	amount := formatNumber(change)
	text := metricName + " 增长了 " + amount + "，恭喜！"
	if change < 0 {
		text = metricName + " 下降了 " + formatNumber(-change)
	}
	return []ClientAction{{Kind: ClientActionSpeech, Text: text, Voice: voice}}
}

// FormatChange 整数不带小数点，小数保留一位，播报与通知里读起来自然。
func FormatChange(v float64) string {
	return formatNumber(v)
}

// formatNumber 整数不带小数点，小数保留一位，播报里读起来自然。
func formatNumber(v float64) string {
	if v == float64(int64(v)) {
		return strconv.FormatInt(int64(v), 10)
	}
	return strconv.FormatFloat(v, 'f', 1, 64)
}
