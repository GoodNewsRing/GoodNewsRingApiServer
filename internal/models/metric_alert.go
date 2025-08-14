package models

import (
	"time"

	"gorm.io/gorm"
)

// MetricAlert 指标提醒配置模型
type MetricAlert struct {
	ID               uint           `json:"id" gorm:"primaryKey"`
	MetricID         uint           `json:"metric_id" gorm:"not null"`
	Name             string         `json:"name" gorm:"type:varchar(255);not null"`                    // 提醒配置名称
	AlertType        string         `json:"alert_type" gorm:"type:varchar(50);not null"`              // speech, audio
	Enabled          bool           `json:"enabled" gorm:"default:true"`                              // 是否启用
	TriggerCondition string         `json:"trigger_condition" gorm:"type:text"`                       // JSON格式的触发条件
	SpeechText       string         `json:"speech_text" gorm:"type:text"`                             // 语音播报文本
	AudioFile        string         `json:"audio_file" gorm:"type:varchar(500)"`                      // 音频文件路径
	AudioType        string         `json:"audio_type" gorm:"type:varchar(50);default:'builtin'"`     // builtin, custom
	CreatedAt        time.Time      `json:"created_at"`
	UpdatedAt        time.Time      `json:"updated_at"`
	DeletedAt        gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	Metric Metric `json:"metric" gorm:"foreignKey:MetricID"`
}

// TriggerCondition 触发条件结构
type TriggerCondition struct {
	Type        string  `json:"type"`         // absolute, relative, any
	Threshold   float64 `json:"threshold"`    // 阈值
	TimeWindow  int     `json:"time_window"`  // 时间窗口（分钟）
	Description string  `json:"description"`  // 条件描述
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
