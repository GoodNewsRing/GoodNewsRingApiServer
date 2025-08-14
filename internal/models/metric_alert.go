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
		{ID: "congratulations", Name: "恭喜发财", File: "/audios/congratulations.mp3"},
		{ID: "success", Name: "成功提示", File: "/audios/success.mp3"},
		{ID: "celebration", Name: "庆祝音效", File: "/audios/celebration.mp3"},
		{ID: "bell", Name: "铃声提醒", File: "/audios/bell.mp3"},
		{ID: "cheer", Name: "欢呼声", File: "/audios/cheer.mp3"},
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
		"${product_name}的${metric_name}增加了${change_value}${unit}",
		"恭喜！${metric_name}达到了${current_value}${unit}",
		"GitHub仓库${repo_name}的${metric_name}增长了${change_value}个",
		"太棒了！${product_name}又有新的增长，${metric_name}增加了${change_value}${unit}",
		"好消息！${metric_name}在${timestamp}增长了${change_value}${unit}",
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
