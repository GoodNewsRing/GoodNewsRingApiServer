package models

import (
	"time"

	"gorm.io/gorm"
)

// MetricAlert 指标提醒配置模型
type MetricAlert struct {
	ID               uint           `json:"id" gorm:"primaryKey"`
	MetricID         uint           `json:"metric_id" gorm:"not null"`
	Name             string         `json:"name" gorm:"type:varchar(255);not null"`                             // 提醒配置名称
	AlertType        string         `json:"alert_type" gorm:"type:varchar(50);not null"`                        // speech, audio
	Enabled          bool           `json:"enabled" gorm:"default:true"`                                        // 是否启用
	TriggerCondition string         `json:"trigger_condition" gorm:"type:text"`                                 // JSON格式的触发条件
	SpeechText       string         `json:"speech_text" gorm:"type:text"`                                       // 语音播报文本
	AudioFile        string         `json:"audio_file" gorm:"type:varchar(500)"`                                // 音频文件路径
	AudioType        string         `json:"audio_type" gorm:"type:varchar(50);default:'builtin'"`               // builtin, custom
	VoiceType        string         `json:"voice_type" gorm:"type:varchar(100);default:'zh-CN-XiaoxiaoNeural'"` // 语音类型ID
	CreatedAt        time.Time      `json:"created_at"`
	UpdatedAt        time.Time      `json:"updated_at"`
	DeletedAt        gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	Metric Metric `json:"metric" gorm:"foreignKey:MetricID"`
}

// TriggerCondition 触发条件结构
type TriggerCondition struct {
	Type        string  `json:"type"`        // absolute, relative, any
	Threshold   float64 `json:"threshold"`   // 阈值
	TimeWindow  int     `json:"time_window"` // 时间窗口（分钟）
	Description string  `json:"description"` // 条件描述
}

// AlertVariables 提醒变量结构
type AlertVariables struct {
	MetricName   string  `json:"metric_name"`
	ProductName  string  `json:"product_name"`
	CurrentValue float64 `json:"current_value"`
	ChangeValue  float64 `json:"change_value"`
	RepoName     string  `json:"repo_name,omitempty"`
	Timestamp    string  `json:"timestamp"`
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
		{ID: "congratulations", Name: "恭喜发财", File: "/audios/congratulations.mp3"},
		{ID: "success", Name: "成功提示", File: "/audios/success.mp3"},
		{ID: "celebration", Name: "庆祝音效", File: "/audios/celebration.mp3"},
		{ID: "bell", Name: "铃声提醒", File: "/audios/bell.mp3"},
		{ID: "cheer", Name: "欢呼声", File: "/audios/cheer.mp3"},

		// 节日庆祝音效
		{ID: "new_year", Name: "新年快乐", File: "/audios/new_year.mp3"},
		{ID: "birthday", Name: "生日快乐", File: "/audios/birthday.mp3"},
		{ID: "christmas", Name: "圣诞快乐", File: "/audios/christmas.mp3"},
		{ID: "spring_festival", Name: "春节祝福", File: "/audios/spring_festival.mp3"},
		{ID: "mid_autumn", Name: "中秋佳节", File: "/audios/mid_autumn.mp3"},

		// 成就解锁音效
		{ID: "achievement_1", Name: "成就解锁1", File: "/audios/achievement_1.mp3"},
		{ID: "achievement_2", Name: "成就解锁2", File: "/audios/achievement_2.mp3"},
		{ID: "achievement_3", Name: "成就解锁3", File: "/audios/achievement_3.mp3"},
		{ID: "level_up", Name: "升级提示", File: "/audios/level_up.mp3"},
		{ID: "milestone", Name: "里程碑", File: "/audios/milestone.mp3"},

		// 胜利音效
		{ID: "victory_1", Name: "胜利1", File: "/audios/victory_1.mp3"},
		{ID: "victory_2", Name: "胜利2", File: "/audios/victory_2.mp3"},
		{ID: "victory_3", Name: "胜利3", File: "/audios/victory_3.mp3"},
		{ID: "win", Name: "获胜", File: "/audios/win.mp3"},
		{ID: "champion", Name: "冠军", File: "/audios/champion.mp3"},

		// 鼓掌音效
		{ID: "applause_1", Name: "鼓掌1", File: "/audios/applause_1.mp3"},
		{ID: "applause_2", Name: "鼓掌2", File: "/audios/applause_2.mp3"},
		{ID: "applause_3", Name: "鼓掌3", File: "/audios/applause_3.mp3"},
		{ID: "clapping", Name: "拍手", File: "/audios/clapping.mp3"},
		{ID: "ovation", Name: "热烈掌声", File: "/audios/ovation.mp3"},

		// 音乐庆祝
		{ID: "fanfare_1", Name: "号角1", File: "/audios/fanfare_1.mp3"},
		{ID: "fanfare_2", Name: "号角2", File: "/audios/fanfare_2.mp3"},
		{ID: "trumpet", Name: "小号", File: "/audios/trumpet.mp3"},
		{ID: "drums", Name: "鼓声", File: "/audios/drums.mp3"},
		{ID: "orchestra", Name: "管弦乐", File: "/audios/orchestra.mp3"},

		// 欢呼声变种
		{ID: "hooray", Name: "万岁", File: "/audios/hooray.mp3"},
		{ID: "yahoo", Name: "耶", File: "/audios/yahoo.mp3"},
		{ID: "woohoo", Name: "呜呼", File: "/audios/woohoo.mp3"},
		{ID: "yay", Name: "耶耶", File: "/audios/yay.mp3"},
		{ID: "hurrah", Name: "万岁万岁", File: "/audios/hurrah.mp3"},

		// 铃声变种
		{ID: "bell_church", Name: "教堂钟声", File: "/audios/bell_church.mp3"},
		{ID: "bell_wind", Name: "风铃", File: "/audios/bell_wind.mp3"},
		{ID: "bell_dinner", Name: "晚餐铃", File: "/audios/bell_dinner.mp3"},
		{ID: "chime", Name: "编钟", File: "/audios/chime.mp3"},
		{ID: "gong", Name: "锣声", File: "/audios/gong.mp3"},

		// 烟花爆竹
		{ID: "fireworks_1", Name: "烟花1", File: "/audios/fireworks_1.mp3"},
		{ID: "fireworks_2", Name: "烟花2", File: "/audios/fireworks_2.mp3"},
		{ID: "fireworks_3", Name: "烟花3", File: "/audios/fireworks_3.mp3"},
		{ID: "firecrackers", Name: "鞭炮", File: "/audios/firecrackers.mp3"},
		{ID: "sparklers", Name: "仙女棒", File: "/audios/sparklers.mp3"},

		// 动物庆祝声
		{ID: "rooster", Name: "公鸡报晓", File: "/audios/rooster.mp3"},
		{ID: "bird_song", Name: "鸟儿歌唱", File: "/audios/bird_song.mp3"},
		{ID: "dolphin", Name: "海豚叫声", File: "/audios/dolphin.mp3"},
		{ID: "elephant", Name: "大象鸣叫", File: "/audios/elephant.mp3"},
		{ID: "lion_roar", Name: "狮子咆哮", File: "/audios/lion_roar.mp3"},

		// 自然庆祝声
		{ID: "thunder", Name: "雷声", File: "/audios/thunder.mp3"},
		{ID: "rain_joy", Name: "喜雨", File: "/audios/rain_joy.mp3"},
		{ID: "wind_chime", Name: "风声", File: "/audios/wind_chime.mp3"},
		{ID: "ocean_wave", Name: "海浪", File: "/audios/ocean_wave.mp3"},
		{ID: "waterfall", Name: "瀑布", File: "/audios/waterfall.mp3"},

		// 乐器独奏
		{ID: "piano_joy", Name: "钢琴欢快", File: "/audios/piano_joy.mp3"},
		{ID: "violin_celebration", Name: "小提琴庆祝", File: "/audios/violin_celebration.mp3"},
		{ID: "guitar_happy", Name: "吉他欢乐", File: "/audios/guitar_happy.mp3"},
		{ID: "flute_melody", Name: "长笛旋律", File: "/audios/flute_melody.mp3"},
		{ID: "saxophone_jazz", Name: "萨克斯爵士", File: "/audios/saxophone_jazz.mp3"},

		// 传统中国音效
		{ID: "guzheng", Name: "古筝", File: "/audios/guzheng.mp3"},
		{ID: "erhu", Name: "二胡", File: "/audios/erhu.mp3"},
		{ID: "pipa", Name: "琵琶", File: "/audios/pipa.mp3"},
		{ID: "dizi", Name: "笛子", File: "/audios/dizi.mp3"},
		{ID: "chinese_drum", Name: "中国鼓", File: "/audios/chinese_drum.mp3"},

		// 现代电子音效
		{ID: "synth_celebration", Name: "合成器庆祝", File: "/audios/synth_celebration.mp3"},
		{ID: "electronic_cheer", Name: "电子欢呼", File: "/audios/electronic_cheer.mp3"},
		{ID: "digital_success", Name: "数字成功", File: "/audios/digital_success.mp3"},
		{ID: "tech_achievement", Name: "科技成就", File: "/audios/tech_achievement.mp3"},
		{ID: "cyber_victory", Name: "网络胜利", File: "/audios/cyber_victory.mp3"},

		// 游戏音效
		{ID: "game_win", Name: "游戏胜利", File: "/audios/game_win.mp3"},
		{ID: "coin_collect", Name: "收集金币", File: "/audios/coin_collect.mp3"},
		{ID: "power_up", Name: "能量提升", File: "/audios/power_up.mp3"},
		{ID: "bonus_round", Name: "奖励关卡", File: "/audios/bonus_round.mp3"},
		{ID: "high_score", Name: "高分记录", File: "/audios/high_score.mp3"},

		// 办公庆祝
		{ID: "office_cheer", Name: "办公室欢呼", File: "/audios/office_cheer.mp3"},
		{ID: "meeting_success", Name: "会议成功", File: "/audios/meeting_success.mp3"},
		{ID: "project_complete", Name: "项目完成", File: "/audios/project_complete.mp3"},
		{ID: "deadline_met", Name: "按时完成", File: "/audios/deadline_met.mp3"},
		{ID: "promotion", Name: "升职庆祝", File: "/audios/promotion.mp3"},

		// 体育庆祝
		{ID: "goal_scored", Name: "进球得分", File: "/audios/goal_scored.mp3"},
		{ID: "touchdown", Name: "达阵", File: "/audios/touchdown.mp3"},
		{ID: "home_run", Name: "本垒打", File: "/audios/home_run.mp3"},
		{ID: "slam_dunk", Name: "扣篮", File: "/audios/slam_dunk.mp3"},
		{ID: "race_finish", Name: "冲过终点", File: "/audios/race_finish.mp3"},

		// 学习成就
		{ID: "graduation", Name: "毕业典礼", File: "/audios/graduation.mp3"},
		{ID: "exam_pass", Name: "考试通过", File: "/audios/exam_pass.mp3"},
		{ID: "scholarship", Name: "获得奖学金", File: "/audios/scholarship.mp3"},
		{ID: "degree_earned", Name: "获得学位", File: "/audios/degree_earned.mp3"},
		{ID: "knowledge_gained", Name: "知识获得", File: "/audios/knowledge_gained.mp3"},

		// 爱情庆祝
		{ID: "wedding_bells", Name: "婚礼钟声", File: "/audios/wedding_bells.mp3"},
		{ID: "love_song", Name: "爱情歌曲", File: "/audios/love_song.mp3"},
		{ID: "romantic_melody", Name: "浪漫旋律", File: "/audios/romantic_melody.mp3"},
		{ID: "heart_beat", Name: "心跳声", File: "/audios/heart_beat.mp3"},
		{ID: "kiss_sound", Name: "亲吻声", File: "/audios/kiss_sound.mp3"},

		// 财富庆祝
		{ID: "money_rain", Name: "金钱雨", File: "/audios/money_rain.mp3"},
		{ID: "cash_register", Name: "收银机", File: "/audios/cash_register.mp3"},
		{ID: "jackpot", Name: "大奖", File: "/audios/jackpot.mp3"},
		{ID: "lottery_win", Name: "彩票中奖", File: "/audios/lottery_win.mp3"},
		{ID: "treasure_found", Name: "发现宝藏", File: "/audios/treasure_found.mp3"},

		// 科技创新
		{ID: "rocket_launch", Name: "火箭发射", File: "/audios/rocket_launch.mp3"},
		{ID: "satellite_beep", Name: "卫星信号", File: "/audios/satellite_beep.mp3"},
		{ID: "robot_cheer", Name: "机器人欢呼", File: "/audios/robot_cheer.mp3"},
		{ID: "ai_success", Name: "AI成功", File: "/audios/ai_success.mp3"},
		{ID: "innovation_sound", Name: "创新音效", File: "/audios/innovation_sound.mp3"},

		// 季节庆祝
		{ID: "spring_bloom", Name: "春天绽放", File: "/audios/spring_bloom.mp3"},
		{ID: "summer_joy", Name: "夏日欢乐", File: "/audios/summer_joy.mp3"},
		{ID: "autumn_harvest", Name: "秋收", File: "/audios/autumn_harvest.mp3"},
		{ID: "winter_wonder", Name: "冬日奇迹", File: "/audios/winter_wonder.mp3"},
		{ID: "season_change", Name: "季节变换", File: "/audios/season_change.mp3"},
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
	validTypes := []string{"speech", "audio"}
	for _, validType := range validTypes {
		if ma.AlertType == validType {
			return true
		}
	}
	return false
}

// ValidateAudioType 验证音频类型
func (ma *MetricAlert) ValidateAudioType() bool {
	validTypes := []string{"builtin", "custom"}
	for _, validType := range validTypes {
		if ma.AudioType == validType {
			return true
		}
	}
	return false
}
