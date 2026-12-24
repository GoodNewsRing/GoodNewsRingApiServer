package models

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"gorm.io/gorm"
)

// MetricAlert 指标提醒配置模型
type MetricAlert struct {
	ID               uint   `json:"id" gorm:"primaryKey"`
	MetricID         uint   `json:"metric_id" gorm:"not null"`
	Name             string `json:"name" gorm:"type:varchar(255);not null"`                             // 提醒配置名称
	AlertType        string `json:"alert_type" gorm:"type:varchar(50);not null"`                        // speech, audio, visual, browser_ping, toast
	Enabled          bool   `json:"enabled" gorm:"default:true"`                                        // 是否启用
	TriggerCondition string `json:"trigger_condition" gorm:"type:text"`                                 // JSON格式的触发条件
	SpeechText       string `json:"speech_text" gorm:"type:text"`                                       // 语音播报文本
	AudioFile        string `json:"audio_file" gorm:"type:varchar(500)"`                                // 音频文件路径
	AudioType        string `json:"audio_type" gorm:"type:varchar(50);default:'builtin'"`               // sound: builtin/custom；visual: subtle/notice/celebrate
	VoiceType        string `json:"voice_type" gorm:"type:varchar(100);default:'zh-CN-XiaoxiaoNeural'"` // 语音类型ID
	// CooldownMinutes 单条提醒的静默期（分钟）。0 表示不静默。
	// 此前只有 ProductNotification 有静默期，指标提醒没有：GitHub 每 5 分钟同步一次，
	// 「任意增长」的提醒会每 5 分钟响一次，用户无法抑制。现在与通知对齐。
	CooldownMinutes int `json:"cooldown_minutes" gorm:"default:0"`
	// LastTriggeredAt 上次真正产出动作的时间，用于计算静默期。由命中提醒的一方写入。
	LastTriggeredAt *time.Time     `json:"last_triggered_at,omitempty" gorm:"index"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
	DeletedAt       gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	Metric Metric `json:"metric" gorm:"foreignKey:MetricID"`
}

// TriggerCondition 触发条件结构
//
// Type 决定「什么算一次变化」：
//   - "any"（或空）：任意正向变化
//   - "absolute"：变化量 >= Threshold
//   - "relative"：变化百分比 >= Threshold
//   - "decrease"：任意负向变化（下降告警）
//
// Compare 把「变化」换成「和基准值比」：lt / gt 与 Threshold 比较当前值。
// 这两种语义此前前端写了、后端从未执行（前后端各有一套触发求值实现），
// 现在统一由 EvaluateTriggerCondition 处理。
//
// TimeWindow 是「相邻两次上报之间的间隔超过它就不算连续变化」的消抖窗口，
// 由 EvaluateTriggerChange 使用；但当前没有任何调用方填充带时间戳的历史，
// 因此该字段仍只被存储、未参与求值。
type TriggerCondition struct {
	// Type：any / absolute / relative / decrease / compare / milestone / target
	Type        string  `json:"type"`
	Threshold   float64 `json:"threshold"`   // 阈值
	Compare     string  `json:"compare"`     // compare 类型时的比较方向：lt / gt
	Milestone   float64 `json:"milestone"`   // milestone 类型的档位（如 100/1000/10000；0 视为任意整百）
	TimeWindow  int     `json:"time_window"` // 时间窗口（分钟，暂未参与求值）
	Description string  `json:"description"` // 条件描述
}

// MilestoneValue 返回本次新值跨过的、最接近新值的那个里程碑档位。
// 没有跨过任何档位时第二个返回值为 false。
//
// 档位口径：
//   - Step > 0（如 1000）：每跨过 Step 的整数倍算一个里程碑（1000、2000、3000…）
//   - Step == 0：默认任意「整百」档位（100、200、…、1000、1100…）
//
// 取「最接近新值」而不是全部：一次上报跨过多个档位（如 950 → 2100 跨了 1000、2000）
// 时只播报最高那一个，避免一次爆三个喜报。用户关心「突破了 2000」而不是「突破了 1000、2000」。
func MilestoneValue(oldValue, newValue, step float64) (float64, bool) {
	if newValue <= oldValue {
		return 0, false
	}
	if step <= 0 {
		step = 100
	}
	// 新值所在档位（向下取整到 step 的整数倍）
	high := math.Floor(newValue/step) * step
	// 如果新值正好落在档位上（如 2000 / 1000 = 2.0），high 就是它；
	// 否则向下取整得到的是它已跨过的那一档。只有当那一档 > 旧值时才算是「本次跨过」。
	if high > oldValue && high > 0 {
		return high, true
	}
	return 0, false
}

// formatMilestoneNumber 里程碑数字带千分位：播报里「突破 2,000」比「突破 2000」更醒目，
// 也避免大数字（100000）读的时候数不过来。整数去掉小数尾巴。
func FormatMilestoneNumber(v float64) string {
	whole := fmt.Sprintf("%.0f", v)
	neg := strings.HasPrefix(whole, "-")
	whole = strings.TrimPrefix(whole, "-")
	var out []byte
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, byte(c))
	}
	s := string(out)
	if neg {
		s = "-" + s
	}
	return s
}

// AlertVariables 提醒变量结构
type AlertVariables struct {
	MetricName    string  `json:"metric_name"`
	ProductName   string  `json:"product_name"`
	CurrentValue  float64 `json:"current_value"`
	ChangeValue   float64 `json:"change_value"`
	ChangePercent float64 `json:"change_percent"`
	RepoName      string  `json:"repo_name,omitempty"`
	Unit          string  `json:"unit"`
	Timestamp     string  `json:"timestamp"`
	// MilestoneValue 是本次跨过的里程碑档位（无则空串）。播报文案里
	// 「突破 ${milestone_value}」要显示 2000 而不是 2,000 的裸数字，这里存原始数值，
	// 渲染时由前端/后端统一格式化。
	MilestoneValue float64 `json:"milestone_value,omitempty"`
}

// BuiltinAudio 内置音频结构
type BuiltinAudio struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	File string `json:"file"`
}

// VoiceType 语音类型结构
type VoiceType struct {
	ID          string  `json:"id"`           // 语音ID
	Name        string  `json:"name"`         // 语音名称
	DisplayName string  `json:"display_name"` // 显示名称
	Lang        string  `json:"lang"`         // 语言代码
	Gender      string  `json:"gender"`       // 性别：male, female
	Age         string  `json:"age"`          // 年龄段：child, young, adult, elderly
	Style       string  `json:"style"`        // 风格：formal, casual, cheerful, calm
	Rate        float32 `json:"rate"`         // 默认语速 (0.1-10)
	Pitch       float32 `json:"pitch"`        // 默认音调 (0-2)
	Volume      float32 `json:"volume"`       // 默认音量 (0-1)
	IsDefault   bool    `json:"is_default"`   // 是否为默认语音
	IsSystem    bool    `json:"is_system"`    // 是否为系统语音
	Description string  `json:"description"`  // 语音描述
}

// GetBuiltinAudios 获取内置音频列表
func GetBuiltinAudios() []BuiltinAudio {
	return []BuiltinAudio{
		// 基础庆祝音效
		{ID: "congratulations", Name: "恭喜发财", File: "builtin:congratulations"},
		{ID: "success", Name: "成功提示", File: "builtin:success"},
		{ID: "celebration", Name: "庆祝音效", File: "builtin:celebration"},
		{ID: "bell", Name: "铃声提醒", File: "builtin:bell"},
		{ID: "cheer", Name: "欢呼声", File: "builtin:cheer"},

		// 节日庆祝音效
		{ID: "new_year", Name: "新年快乐", File: "builtin:new_year"},
		{ID: "birthday", Name: "生日快乐", File: "builtin:birthday"},
		{ID: "christmas", Name: "圣诞快乐", File: "builtin:christmas"},
		{ID: "spring_festival", Name: "春节祝福", File: "builtin:spring_festival"},
		{ID: "mid_autumn", Name: "中秋佳节", File: "builtin:mid_autumn"},

		// 成就解锁音效
		{ID: "achievement_1", Name: "成就解锁1", File: "builtin:achievement_1"},
		{ID: "achievement_2", Name: "成就解锁2", File: "builtin:achievement_2"},
		{ID: "achievement_3", Name: "成就解锁3", File: "builtin:achievement_3"},
		{ID: "level_up", Name: "升级提示", File: "builtin:level_up"},
		{ID: "milestone", Name: "里程碑", File: "builtin:milestone"},

		// 胜利音效
		{ID: "victory_1", Name: "胜利1", File: "builtin:victory_1"},
		{ID: "victory_2", Name: "胜利2", File: "builtin:victory_2"},
		{ID: "victory_3", Name: "胜利3", File: "builtin:victory_3"},
		{ID: "win", Name: "获胜", File: "builtin:win"},
		{ID: "champion", Name: "冠军", File: "builtin:champion"},

		// 鼓掌音效
		{ID: "applause_1", Name: "鼓掌1", File: "builtin:applause_1"},
		{ID: "applause_2", Name: "鼓掌2", File: "builtin:applause_2"},
		{ID: "applause_3", Name: "鼓掌3", File: "builtin:applause_3"},
		{ID: "clapping", Name: "拍手", File: "builtin:clapping"},
		{ID: "ovation", Name: "热烈掌声", File: "builtin:ovation"},

		// 音乐庆祝
		{ID: "fanfare_1", Name: "号角1", File: "builtin:fanfare_1"},
		{ID: "fanfare_2", Name: "号角2", File: "builtin:fanfare_2"},
		{ID: "trumpet", Name: "小号", File: "builtin:trumpet"},
		{ID: "drums", Name: "鼓声", File: "builtin:drums"},
		{ID: "orchestra", Name: "管弦乐", File: "builtin:orchestra"},

		// 欢呼声变种
		{ID: "hooray", Name: "万岁", File: "builtin:hooray"},
		{ID: "yahoo", Name: "耶", File: "builtin:yahoo"},
		{ID: "woohoo", Name: "呜呼", File: "builtin:woohoo"},
		{ID: "yay", Name: "耶耶", File: "builtin:yay"},
		{ID: "hurrah", Name: "万岁万岁", File: "builtin:hurrah"},

		// 铃声变种
		{ID: "bell_church", Name: "教堂钟声", File: "builtin:bell_church"},
		{ID: "bell_wind", Name: "风铃", File: "builtin:bell_wind"},
		{ID: "bell_dinner", Name: "晚餐铃", File: "builtin:bell_dinner"},
		{ID: "chime", Name: "编钟", File: "builtin:chime"},
		{ID: "gong", Name: "锣声", File: "builtin:gong"},

		// 烟花爆竹
		{ID: "fireworks_1", Name: "烟花1", File: "builtin:fireworks_1"},
		{ID: "fireworks_2", Name: "烟花2", File: "builtin:fireworks_2"},
		{ID: "fireworks_3", Name: "烟花3", File: "builtin:fireworks_3"},
		{ID: "firecrackers", Name: "鞭炮", File: "builtin:firecrackers"},
		{ID: "sparklers", Name: "仙女棒", File: "builtin:sparklers"},

		// 动物庆祝声
		{ID: "rooster", Name: "公鸡报晓", File: "builtin:rooster"},
		{ID: "bird_song", Name: "鸟儿歌唱", File: "builtin:bird_song"},
		{ID: "dolphin", Name: "海豚叫声", File: "builtin:dolphin"},
		{ID: "elephant", Name: "大象鸣叫", File: "builtin:elephant"},
		{ID: "lion_roar", Name: "狮子咆哮", File: "builtin:lion_roar"},

		// 自然庆祝声
		{ID: "thunder", Name: "雷声", File: "builtin:thunder"},
		{ID: "rain_joy", Name: "喜雨", File: "builtin:rain_joy"},
		{ID: "wind_chime", Name: "风声", File: "builtin:wind_chime"},
		{ID: "ocean_wave", Name: "海浪", File: "builtin:ocean_wave"},
		{ID: "waterfall", Name: "瀑布", File: "builtin:waterfall"},

		// 乐器独奏
		{ID: "piano_joy", Name: "钢琴欢快", File: "builtin:piano_joy"},
		{ID: "violin_celebration", Name: "小提琴庆祝", File: "builtin:violin_celebration"},
		{ID: "guitar_happy", Name: "吉他欢乐", File: "builtin:guitar_happy"},
		{ID: "flute_melody", Name: "长笛旋律", File: "builtin:flute_melody"},
		{ID: "saxophone_jazz", Name: "萨克斯爵士", File: "builtin:saxophone_jazz"},

		// 传统中国音效
		{ID: "guzheng", Name: "古筝", File: "builtin:guzheng"},
		{ID: "erhu", Name: "二胡", File: "builtin:erhu"},
		{ID: "pipa", Name: "琵琶", File: "builtin:pipa"},
		{ID: "dizi", Name: "笛子", File: "builtin:dizi"},
		{ID: "chinese_drum", Name: "中国鼓", File: "builtin:chinese_drum"},

		// 现代电子音效
		{ID: "synth_celebration", Name: "合成器庆祝", File: "builtin:synth_celebration"},
		{ID: "electronic_cheer", Name: "电子欢呼", File: "builtin:electronic_cheer"},
		{ID: "digital_success", Name: "数字成功", File: "builtin:digital_success"},
		{ID: "tech_achievement", Name: "科技成就", File: "builtin:tech_achievement"},
		{ID: "cyber_victory", Name: "网络胜利", File: "builtin:cyber_victory"},

		// 游戏音效
		{ID: "game_win", Name: "游戏胜利", File: "builtin:game_win"},
		{ID: "coin_collect", Name: "收集金币", File: "builtin:coin_collect"},
		{ID: "power_up", Name: "能量提升", File: "builtin:power_up"},
		{ID: "bonus_round", Name: "奖励关卡", File: "builtin:bonus_round"},
		{ID: "high_score", Name: "高分记录", File: "builtin:high_score"},

		// 办公庆祝
		{ID: "office_cheer", Name: "办公室欢呼", File: "builtin:office_cheer"},
		{ID: "meeting_success", Name: "会议成功", File: "builtin:meeting_success"},
		{ID: "project_complete", Name: "项目完成", File: "builtin:project_complete"},
		{ID: "deadline_met", Name: "按时完成", File: "builtin:deadline_met"},
		{ID: "promotion", Name: "升职庆祝", File: "builtin:promotion"},

		// 体育庆祝
		{ID: "goal_scored", Name: "进球得分", File: "builtin:goal_scored"},
		{ID: "touchdown", Name: "达阵", File: "builtin:touchdown"},
		{ID: "home_run", Name: "本垒打", File: "builtin:home_run"},
		{ID: "slam_dunk", Name: "扣篮", File: "builtin:slam_dunk"},
		{ID: "race_finish", Name: "冲过终点", File: "builtin:race_finish"},

		// 学习成就
		{ID: "graduation", Name: "毕业典礼", File: "builtin:graduation"},
		{ID: "exam_pass", Name: "考试通过", File: "builtin:exam_pass"},
		{ID: "scholarship", Name: "获得奖学金", File: "builtin:scholarship"},
		{ID: "degree_earned", Name: "获得学位", File: "builtin:degree_earned"},
		{ID: "knowledge_gained", Name: "知识获得", File: "builtin:knowledge_gained"},

		// 爱情庆祝
		{ID: "wedding_bells", Name: "婚礼钟声", File: "builtin:wedding_bells"},
		{ID: "love_song", Name: "爱情歌曲", File: "builtin:love_song"},
		{ID: "romantic_melody", Name: "浪漫旋律", File: "builtin:romantic_melody"},
		{ID: "heart_beat", Name: "心跳声", File: "builtin:heart_beat"},
		{ID: "kiss_sound", Name: "亲吻声", File: "builtin:kiss_sound"},

		// 财富庆祝
		{ID: "money_rain", Name: "金钱雨", File: "builtin:money_rain"},
		{ID: "cash_register", Name: "收银机", File: "builtin:cash_register"},
		{ID: "jackpot", Name: "大奖", File: "builtin:jackpot"},
		{ID: "lottery_win", Name: "彩票中奖", File: "builtin:lottery_win"},
		{ID: "treasure_found", Name: "发现宝藏", File: "builtin:treasure_found"},

		// 科技创新
		{ID: "rocket_launch", Name: "火箭发射", File: "builtin:rocket_launch"},
		{ID: "satellite_beep", Name: "卫星信号", File: "builtin:satellite_beep"},
		{ID: "robot_cheer", Name: "机器人欢呼", File: "builtin:robot_cheer"},
		{ID: "ai_success", Name: "AI成功", File: "builtin:ai_success"},
		{ID: "innovation_sound", Name: "创新音效", File: "builtin:innovation_sound"},

		// 季节庆祝
		{ID: "spring_bloom", Name: "春天绽放", File: "builtin:spring_bloom"},
		{ID: "summer_joy", Name: "夏日欢乐", File: "builtin:summer_joy"},
		{ID: "autumn_harvest", Name: "秋收", File: "builtin:autumn_harvest"},
		{ID: "winter_wonder", Name: "冬日奇迹", File: "builtin:winter_wonder"},
		{ID: "season_change", Name: "季节变换", File: "builtin:season_change"},
	}
}

// GetBuiltinVoiceTypes 获取内置语音类型列表
func GetBuiltinVoiceTypes() []VoiceType {
	return []VoiceType{
		// 中文语音
		{ID: "zh-CN-XiaoxiaoNeural", Name: "晓晓", DisplayName: "晓晓 (温柔女声)", Lang: "zh-CN", Gender: "female", Age: "young", Style: "gentle", Rate: 1.0, Pitch: 1.0, Volume: 1.0, IsDefault: true, IsSystem: false, Description: "温柔甜美的女声，适合播报好消息"},
		{ID: "zh-CN-YunxiNeural", Name: "云希", DisplayName: "云希 (阳光男声)", Lang: "zh-CN", Gender: "male", Age: "young", Style: "cheerful", Rate: 1.0, Pitch: 1.0, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "阳光活泼的男声，充满活力"},
		{ID: "zh-CN-YunyangNeural", Name: "云扬", DisplayName: "云扬 (专业男声)", Lang: "zh-CN", Gender: "male", Age: "adult", Style: "formal", Rate: 1.0, Pitch: 1.0, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "专业稳重的男声，适合正式场合"},
		{ID: "zh-CN-XiaoyiNeural", Name: "晓伊", DisplayName: "晓伊 (甜美女声)", Lang: "zh-CN", Gender: "female", Age: "young", Style: "sweet", Rate: 1.0, Pitch: 1.1, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "甜美可爱的女声，音调较高"},
		{ID: "zh-CN-YunjianNeural", Name: "云健", DisplayName: "云健 (成熟男声)", Lang: "zh-CN", Gender: "male", Age: "adult", Style: "calm", Rate: 0.9, Pitch: 0.9, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "成熟稳重的男声，语速较慢"},
		{ID: "zh-CN-XiaochenNeural", Name: "晓辰", DisplayName: "晓辰 (活泼女声)", Lang: "zh-CN", Gender: "female", Age: "young", Style: "cheerful", Rate: 1.1, Pitch: 1.1, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "活泼开朗的女声，语速较快"},
		{ID: "zh-CN-YunyeNeural", Name: "云野", DisplayName: "云野 (磁性男声)", Lang: "zh-CN", Gender: "male", Age: "adult", Style: "deep", Rate: 0.9, Pitch: 0.8, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "低沉磁性的男声，很有魅力"},
		{ID: "zh-CN-XiaomengNeural", Name: "晓梦", DisplayName: "晓梦 (温暖女声)", Lang: "zh-CN", Gender: "female", Age: "adult", Style: "warm", Rate: 1.0, Pitch: 1.0, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "温暖亲切的女声，如邻家姐姐"},
		{ID: "zh-CN-YunfengNeural", Name: "云峰", DisplayName: "云峰 (商务男声)", Lang: "zh-CN", Gender: "male", Age: "adult", Style: "business", Rate: 1.0, Pitch: 1.0, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "商务专业的男声，适合工作场景"},
		{ID: "zh-CN-XiaoruiNeural", Name: "晓睿", DisplayName: "晓睿 (知性女声)", Lang: "zh-CN", Gender: "female", Age: "adult", Style: "intellectual", Rate: 1.0, Pitch: 1.0, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "知性优雅的女声，富有内涵"},

		// 更多中文语音变体
		{ID: "zh-CN-XiaoxiaoNeural-Fast", Name: "晓晓快语", DisplayName: "晓晓 (快语版)", Lang: "zh-CN", Gender: "female", Age: "young", Style: "gentle", Rate: 1.3, Pitch: 1.0, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "晓晓的快语版本，语速较快"},
		{ID: "zh-CN-XiaoxiaoNeural-Slow", Name: "晓晓慢语", DisplayName: "晓晓 (慢语版)", Lang: "zh-CN", Gender: "female", Age: "young", Style: "gentle", Rate: 0.7, Pitch: 1.0, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "晓晓的慢语版本，语速较慢"},
		{ID: "zh-CN-YunxiNeural-Excited", Name: "云希兴奋", DisplayName: "云希 (兴奋版)", Lang: "zh-CN", Gender: "male", Age: "young", Style: "excited", Rate: 1.2, Pitch: 1.2, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "云希的兴奋版本，充满激情"},
		{ID: "zh-CN-XiaoyiNeural-Cute", Name: "晓伊萌音", DisplayName: "晓伊 (萌音版)", Lang: "zh-CN", Gender: "female", Age: "child", Style: "cute", Rate: 1.0, Pitch: 1.3, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "晓伊的萌音版本，声音更加可爱"},
		{ID: "zh-CN-YunjianNeural-Deep", Name: "云健低音", DisplayName: "云健 (低音版)", Lang: "zh-CN", Gender: "male", Age: "adult", Style: "deep", Rate: 0.8, Pitch: 0.7, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "云健的低音版本，声音更加低沉"},

		// 特殊风格语音
		{ID: "zh-CN-Narrator", Name: "旁白", DisplayName: "专业旁白", Lang: "zh-CN", Gender: "male", Age: "adult", Style: "narrator", Rate: 1.0, Pitch: 1.0, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "专业的旁白声音，适合解说"},
		{ID: "zh-CN-NewsAnchor", Name: "新闻主播", DisplayName: "新闻主播", Lang: "zh-CN", Gender: "female", Age: "adult", Style: "news", Rate: 1.0, Pitch: 1.0, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "新闻主播的专业声音"},
		{ID: "zh-CN-Robot", Name: "机器人", DisplayName: "机器人声音", Lang: "zh-CN", Gender: "neutral", Age: "adult", Style: "robot", Rate: 1.0, Pitch: 1.0, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "机器人风格的声音，科技感十足"},
		{ID: "zh-CN-Child", Name: "童声", DisplayName: "可爱童声", Lang: "zh-CN", Gender: "child", Age: "child", Style: "cute", Rate: 1.1, Pitch: 1.4, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "可爱的童声，天真无邪"},
		{ID: "zh-CN-Elderly", Name: "长者", DisplayName: "慈祥长者", Lang: "zh-CN", Gender: "male", Age: "elderly", Style: "wise", Rate: 0.8, Pitch: 0.8, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "慈祥的长者声音，充满智慧"},

		// 情感化语音
		{ID: "zh-CN-Happy", Name: "开心", DisplayName: "开心播报", Lang: "zh-CN", Gender: "female", Age: "young", Style: "happy", Rate: 1.1, Pitch: 1.2, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "充满开心情绪的播报声音"},
		{ID: "zh-CN-Calm", Name: "平静", DisplayName: "平静播报", Lang: "zh-CN", Gender: "male", Age: "adult", Style: "calm", Rate: 0.9, Pitch: 0.9, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "平静沉稳的播报声音"},
		{ID: "zh-CN-Energetic", Name: "活力", DisplayName: "活力播报", Lang: "zh-CN", Gender: "female", Age: "young", Style: "energetic", Rate: 1.2, Pitch: 1.1, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "充满活力的播报声音"},
		{ID: "zh-CN-Gentle", Name: "温柔", DisplayName: "温柔播报", Lang: "zh-CN", Gender: "female", Age: "adult", Style: "gentle", Rate: 0.9, Pitch: 1.0, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "温柔体贴的播报声音"},
		{ID: "zh-CN-Confident", Name: "自信", DisplayName: "自信播报", Lang: "zh-CN", Gender: "male", Age: "adult", Style: "confident", Rate: 1.0, Pitch: 1.0, Volume: 1.0, IsDefault: false, IsSystem: false, Description: "自信有力的播报声音"},

		// 系统默认语音（作为备选）
		{ID: "system-default", Name: "系统默认", DisplayName: "系统默认语音", Lang: "zh-CN", Gender: "neutral", Age: "adult", Style: "default", Rate: 1.0, Pitch: 1.0, Volume: 1.0, IsDefault: false, IsSystem: true, Description: "使用系统默认的语音合成"},
	}
}

// GetDefaultSpeechTemplates 获取默认语音模板
func GetDefaultSpeechTemplates() []string {
	return []string{
		// 基础模板
		"${product_name}的${metric_name}增加了${change_value}${unit}",
		"恭喜！${metric_name}达到了${current_value}${unit}",
		"GitHub仓库${repo_name}的${metric_name}增长了${change_value}个",
		"太棒了！${product_name}又有新的增长，${metric_name}增加了${change_value}${unit}",
		"好消息！${metric_name}在${timestamp}增长了${change_value}${unit}",

		// 庆祝类模板
		"🎉 庆祝！${product_name}的${metric_name}突破了${current_value}${unit}！",
		"🚀 厉害了！${metric_name}又增长了${change_value}${unit}，继续加油！",
		"✨ 太棒了！${product_name}在${metric_name}方面取得了新突破！",
		"🎊 恭喜恭喜！${metric_name}增长了${change_value}${unit}，值得庆祝！",
		"🌟 好消息！${product_name}的${metric_name}达到了新高度：${current_value}${unit}！",

		// 鼓励类模板
		"💪 加油！${product_name}的${metric_name}正在稳步增长，已达${current_value}${unit}！",
		"🔥 热烈祝贺！${metric_name}增长了${change_value}${unit}，势头很好！",
		"⭐ 优秀！${product_name}在${timestamp}实现了${metric_name}的新增长！",
		"🎯 目标达成！${metric_name}成功增长${change_value}${unit}！",
		"📈 数据喜人！${product_name}的${metric_name}持续上升，现已达${current_value}${unit}！",

		// GitHub专用模板
		"👨‍💻 开源项目${repo_name}获得了${change_value}个新的${metric_name}！",
		"🌟 GitHub仓库${repo_name}的${metric_name}突破${current_value}个，太棒了！",
		"🚀 开源力量！${repo_name}项目的${metric_name}增长了${change_value}个！",
		"💻 代码的魅力！${repo_name}仓库${metric_name}达到${current_value}个里程碑！",
		"🎉 开源社区的认可！${repo_name}的${metric_name}又增加了${change_value}个！",

		// 专业类模板
		"📊 数据报告：${product_name}的${metric_name}指标在${timestamp}增长${change_value}${unit}",
		"📈 增长分析：${metric_name}表现优异，当前值为${current_value}${unit}",
		"🎯 业绩提升：${product_name}在${metric_name}方面实现${change_value}${unit}的增长",
		"💼 商业成功：${metric_name}指标持续向好，已达${current_value}${unit}",
		"🏆 成就解锁：${product_name}的${metric_name}创下${current_value}${unit}新纪录！",
	}
}

// ValidateAlertType 验证提醒类型
func (ma *MetricAlert) ValidateAlertType() bool {
	validTypes := []string{"speech", "audio", "visual", "browser_ping", "toast"}
	for _, validType := range validTypes {
		if ma.AlertType == validType {
			return true
		}
	}
	return false
}

// InCooldown 报告该提醒在 now 时刻是否处于静默期。
// 静默期从「上一次真正产出动作」开始计算，而不是从最后一次尝试计算，
// 这样持续触发但被抑制的提醒不会把静默期无限往后推。
func (ma *MetricAlert) InCooldown(now time.Time) bool {
	if ma.CooldownMinutes <= 0 || ma.LastTriggeredAt == nil {
		return false
	}
	return now.Before(ma.LastTriggeredAt.Add(time.Duration(ma.CooldownMinutes) * time.Minute))
}

// 触发条件类型常量（与前端表单、产品通知共用同一套取值）
const (
	TriggerConditionTypeAny      = "any"
	TriggerConditionTypeAbsolute = "absolute"
	TriggerConditionTypeRelative = "relative"
	TriggerConditionTypeDecrease = "decrease"
	TriggerConditionTypeCompare  = "compare"
	// TriggerConditionTypeMilestone：跨过整千/整百/任意档位时触发（如 1999→2000）。
	// 与 compare(gt) 的区别：compare 是固定单阈值的边沿触发，配一次只能管一个数；
	// milestone 是「任意档位都算」，配一次就能长期覆盖 1000、2000、3000…
	TriggerConditionTypeMilestone = "milestone"
	// TriggerConditionTypeTarget：跨过指标自己设置的目标值时触发（复用 Metric.TargetValue）。
	TriggerConditionTypeTarget = "target"

	TriggerCompareLT = "lt"
	TriggerCompareGT = "gt"
)

// 事件类型常量（ScreenEvent.EventType）
const (
	EventTypeMetricIncrease = "metric_increase"
	EventTypeMetricDecrease = "metric_decrease"
	EventTypeMetricUpdate   = "metric_update"
)

// EvaluateTriggerCondition 是「一次指标变化是否触发某个条件」的唯一实现。
// 指标提醒（MetricAlert）与产品通知（ProductNotification）都走这里，
// 不再各写一份，避免 absolute/relative/any 在两条链路上判定不一致。
// 返回是否触发与原因；条件 JSON 非法时返回错误，调用方按「不触发」处理。
func EvaluateTriggerCondition(conditionJSON string, oldValue, newValue float64) (bool, string, error) {
	if strings.TrimSpace(conditionJSON) == "" {
		return newValue > oldValue, "任意正向变化", nil
	}
	var c TriggerCondition
	if err := json.Unmarshal([]byte(conditionJSON), &c); err != nil {
		return false, "", err
	}
	triggered, reason := c.Evaluate(oldValue, newValue)
	return triggered, reason, nil
}

// 触发判定原因码（EventExplanation / 收件箱解释的前端渲染依据）。
//
// Evaluate 原本只返回一句中文说明，AI 与中文界面够用，但英文界面会看到中文，
// 且前端无法可靠地按文案分支。这里把「为什么没命中」升成稳定代码 + 原文双份：
// 前端按 Code 渲染本地化文案，原文留给 AI 与日志（不丢信息）。
const (
	ReasonCodeAnyIncrease         = "any_increase"
	ReasonCodeNoIncrease          = "no_increase"
	ReasonCodeAnyDecrease         = "any_decrease"
	ReasonCodeNoDecrease          = "no_decrease"
	ReasonCodeThresholdReached    = "threshold_reached"
	ReasonCodeThresholdNotReached = "threshold_not_reached"
	ReasonCodeBaseZeroPositive    = "base_zero_positive"
	ReasonCodePercentReached      = "percent_reached"
	ReasonCodePercentNotReached   = "percent_not_reached"
	ReasonCodeCompareLTCrossed    = "compare_lt_crossed"
	ReasonCodeCompareLTSustained  = "compare_lt_sustained"
	ReasonCodeCompareLTNotBelow   = "compare_lt_not_below"
	ReasonCodeCompareGTCrossed    = "compare_gt_crossed"
	ReasonCodeCompareGTSustained  = "compare_gt_sustained"
	ReasonCodeCompareGTNotAbove   = "compare_gt_not_above"
	ReasonCodeCompareNoDirection  = "compare_no_direction"
	ReasonCodeMilestoneCrossed    = "milestone_crossed"
	ReasonCodeMilestoneNotCrossed = "milestone_not_crossed"
	ReasonCodeTargetReached       = "target_reached"
	ReasonCodeTargetNotReached    = "target_not_reached"
	ReasonCodeTargetUnset         = "target_unset"
	ReasonCodeUnknownType         = "unknown_type"
)

// TriggerReason 一次判定的原因：稳定代码 + 可读原文。
type TriggerReason struct {
	Code string `json:"code"`
	Text string `json:"text"`
}

// Evaluate 对一次变化求值。返回 (是否触发, 人类可读原因)。
func (c TriggerCondition) Evaluate(oldValue, newValue float64) (bool, string) {
	triggered, reason := c.EvaluateDetailed(oldValue, newValue)
	return triggered, reason.Text
}

// EvaluateDetailed 在 Evaluate 的基础上多返回一个稳定原因码。
// 判定逻辑只此一份：Evaluate 委托到这里，避免两套实现漂移。
func (c TriggerCondition) EvaluateDetailed(oldValue, newValue float64) (bool, TriggerReason) {
	change := newValue - oldValue

	switch c.Type {
	case "", TriggerConditionTypeAny:
		if change > 0 {
			return true, TriggerReason{ReasonCodeAnyIncrease, "任意正向变化"}
		}
		return false, TriggerReason{ReasonCodeNoIncrease, "无正向变化"}
	case TriggerConditionTypeDecrease:
		if change < 0 {
			return true, TriggerReason{ReasonCodeAnyDecrease, "任意负向变化"}
		}
		return false, TriggerReason{ReasonCodeNoDecrease, "无负向变化"}
	case TriggerConditionTypeAbsolute:
		if change >= c.Threshold {
			return true, TriggerReason{ReasonCodeThresholdReached, "变化量达到阈值"}
		}
		return false, TriggerReason{ReasonCodeThresholdNotReached, "变化量未达阈值"}
	case TriggerConditionTypeRelative:
		if oldValue == 0 {
			triggered := change > 0
			return triggered, TriggerReason{ReasonCodeBaseZeroPositive, "基准值为 0，按正向变化判定"}
		}
		percent := (change / oldValue) * 100
		if percent >= c.Threshold {
			return true, TriggerReason{ReasonCodePercentReached, "变化百分比达到阈值"}
		}
		return false, TriggerReason{ReasonCodePercentNotReached, "变化百分比未达阈值"}
	case TriggerConditionTypeCompare:
		// 数值阈值是「跨过阈值」而不是「处于阈值某侧」：
		// 只按当前值判定的话，保持在阈值以上（或以下）期间每次上报都会再响一次，
		// 阈值提醒会变成持续的噪音。这里用边沿触发：必须从另一侧跨过来才命中。
		// 旧值恰好等于阈值时以「已在阈值上」为准，不重复触发。
		switch c.Compare {
		case TriggerCompareLT:
			if newValue < c.Threshold && oldValue >= c.Threshold {
				return true, TriggerReason{ReasonCodeCompareLTCrossed, "当前值向下跨过阈值"}
			}
			if newValue < c.Threshold {
				return false, TriggerReason{ReasonCodeCompareLTSustained, "当前值持续低于阈值（未再次跨过）"}
			}
			return false, TriggerReason{ReasonCodeCompareLTNotBelow, "当前值未低于阈值"}
		case TriggerCompareGT:
			if newValue > c.Threshold && oldValue <= c.Threshold {
				return true, TriggerReason{ReasonCodeCompareGTCrossed, "当前值向上跨过阈值"}
			}
			if newValue > c.Threshold {
				return false, TriggerReason{ReasonCodeCompareGTSustained, "当前值持续高于阈值（未再次跨过）"}
			}
			return false, TriggerReason{ReasonCodeCompareGTNotAbove, "当前值未高于阈值"}
		default:
			return false, TriggerReason{ReasonCodeCompareNoDirection, "compare 条件缺少比较方向"}
		}
	case TriggerConditionTypeMilestone:
		// 跨过任意档位（默认整百，可用 Milestone 指定步长如 10000）。
		// 边沿触发由 MilestoneValue 保证：只有本次新值跨过的档位才命中，
		// 之后维持在档位之上不会重复响。
		unit := c.Milestone
		if unit <= 0 {
			unit = 100
		}
		if v, ok := MilestoneValue(oldValue, newValue, unit); ok {
			return true, TriggerReason{ReasonCodeMilestoneCrossed, fmt.Sprintf("跨过里程碑 %s", FormatMilestoneNumber(v))}
		}
		return false, TriggerReason{ReasonCodeMilestoneNotCrossed, "本次未跨过任何里程碑"}
	case TriggerConditionTypeTarget:
		// 跨过指标目标值（TargetValue）。目标有效性由调用方在组装条件时填入
		// Threshold；这里按「新值 >= 目标 且 旧值 < 目标」判定一次。
		if c.Threshold > 0 && newValue >= c.Threshold && oldValue < c.Threshold {
			return true, TriggerReason{ReasonCodeTargetReached, fmt.Sprintf("达成目标 %s", FormatMilestoneNumber(c.Threshold))}
		}
		return false, TriggerReason{ReasonCodeTargetNotReached, "本次未达成目标"}
	default:
		return false, TriggerReason{ReasonCodeUnknownType, "未知触发条件类型"}
	}
}

// IsTriggerConditionTypeValid 供保存时的校验使用。
func IsTriggerConditionTypeValid(t string) bool {
	switch t {
	case "", TriggerConditionTypeAny, TriggerConditionTypeAbsolute,
		TriggerConditionTypeRelative, TriggerConditionTypeDecrease,
		TriggerConditionTypeCompare, TriggerConditionTypeMilestone,
		TriggerConditionTypeTarget:
		return true
	}
	return false
}

// ValidateAudioType 验证音频类型
func (ma *MetricAlert) ValidateAudioType() bool {
	validTypes := []string{"builtin", "custom", "subtle", "notice", "celebrate"}
	for _, validType := range validTypes {
		if ma.AudioType == validType {
			return true
		}
	}
	return false
}
