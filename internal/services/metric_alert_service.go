package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

type MetricAlertService struct{}

func NewMetricAlertService() *MetricAlertService {
	return &MetricAlertService{}
}

// CreateAlert 创建提醒配置
func (s *MetricAlertService) CreateAlert(alert *models.MetricAlert) error {
	// 验证提醒类型
	if !alert.ValidateAlertType() {
		return errors.New("invalid alert type")
	}

	// 验证音频类型
	if alert.AlertType == "audio" && !alert.ValidateAudioType() {
		return errors.New("invalid audio type")
	}

	// 验证触发条件
	if err := s.validateTriggerCondition(alert.TriggerCondition); err != nil {
		return fmt.Errorf("invalid trigger condition: %v", err)
	}
	if alert.CooldownMinutes < 0 {
		return errors.New("cooldown minutes must be non-negative")
	}

	return database.DB.Create(alert).Error
}

// GetAlertsByMetricID 获取指标的所有提醒配置
func (s *MetricAlertService) GetAlertsByMetricID(metricID uint) ([]models.MetricAlert, error) {
	var alerts []models.MetricAlert
	err := database.DB.Where("metric_id = ?", metricID).Find(&alerts).Error
	return alerts, err
}

// GetAlertByID 根据ID获取提醒配置
func (s *MetricAlertService) GetAlertByID(alertID uint) (*models.MetricAlert, error) {
	var alert models.MetricAlert
	err := database.DB.Preload("Metric").First(&alert, alertID).Error
	if err != nil {
		return nil, err
	}
	return &alert, nil
}

// UpdateAlert 更新提醒配置
//
// 用 map 写库而不是传给 GORM 一个 struct：struct 更新会忽略零值字段，
// 用户在编辑页把「启用」关掉、把静默期从 30 改成 0 都不会被保存，
// 表面上保存成功、实际仍在按旧配置响。（这是此前既有行为，已修。）
func (s *MetricAlertService) UpdateAlert(alertID uint, alert *models.MetricAlert) error {
	// 验证提醒类型
	if !alert.ValidateAlertType() {
		return errors.New("invalid alert type")
	}

	// 验证音频类型
	if alert.AlertType == "audio" && !alert.ValidateAudioType() {
		return errors.New("invalid audio type")
	}

	// 验证触发条件
	if err := s.validateTriggerCondition(alert.TriggerCondition); err != nil {
		return fmt.Errorf("invalid trigger condition: %v", err)
	}
	if alert.CooldownMinutes < 0 {
		return errors.New("cooldown minutes must be non-negative")
	}

	updates := map[string]interface{}{
		"name":              alert.Name,
		"alert_type":        alert.AlertType,
		"enabled":           alert.Enabled,
		"trigger_condition": alert.TriggerCondition,
		"speech_text":       alert.SpeechText,
		"audio_file":        alert.AudioFile,
		"audio_type":        alert.AudioType,
		"voice_type":        alert.VoiceType,
		"cooldown_minutes":  alert.CooldownMinutes,
	}
	return database.DB.Model(&models.MetricAlert{}).Where("id = ?", alertID).Updates(updates).Error
}

// DeleteAlert 删除提醒配置
func (s *MetricAlertService) DeleteAlert(alertID uint) error {
	return database.DB.Delete(&models.MetricAlert{}, alertID).Error
}

// ToggleAlertStatus 切换提醒配置状态
func (s *MetricAlertService) ToggleAlertStatus(alertID uint, enabled bool) error {
	return database.DB.Model(&models.MetricAlert{}).Where("id = ?", alertID).Update("enabled", enabled).Error
}

// GetBuiltinAudios 获取内置音频列表
func (s *MetricAlertService) GetBuiltinAudios() []models.BuiltinAudio {
	return models.GetBuiltinAudios()
}

// GetBuiltinAudioIDs 返回全部内置音效 ID（不含 builtin: 前缀），供前端合成播放用。
func (s *MetricAlertService) GetBuiltinAudioIDs() []string {
	audios := models.GetBuiltinAudios()
	ids := make([]string, 0, len(audios))
	for _, a := range audios {
		ids = append(ids, strings.TrimPrefix(a.File, models.BuiltinSoundPrefix))
	}
	return ids
}

// GetBuiltinVoiceTypes 获取内置语音类型列表
func (s *MetricAlertService) GetBuiltinVoiceTypes() []models.VoiceType {
	return models.GetBuiltinVoiceTypes()
}

// GetDefaultSpeechTemplates 获取默认语音模板
func (s *MetricAlertService) GetDefaultSpeechTemplates() []string {
	return models.GetDefaultSpeechTemplates()
}

// ReplaceVariables 替换语音文本中的变量
func (s *MetricAlertService) ReplaceVariables(template string, variables models.AlertVariables) string {
	// 定义变量映射
	varMap := map[string]interface{}{
		"metric_name":    variables.MetricName,
		"product_name":   variables.ProductName,
		"current_value":  variables.CurrentValue,
		"change_value":   variables.ChangeValue,
		"change_percent": variables.ChangePercent,
		"repo_name":      variables.RepoName,
		"unit":           variables.Unit,
		"timestamp":      variables.Timestamp,
	}
	// 里程碑/目标达成时才会被填值；为 0 时不注入，避免模板里出现「突破 0」。
	if variables.MilestoneValue > 0 {
		varMap["milestone_value"] = models.FormatMilestoneNumber(variables.MilestoneValue)
	}

	// 使用正则表达式替换变量
	re := regexp.MustCompile(`\$\{(\w+)\}`)
	result := re.ReplaceAllStringFunc(template, func(match string) string {
		// 提取变量名
		varName := strings.Trim(match, "${}")
		if value, exists := varMap[varName]; exists {
			return fmt.Sprintf("%v", value)
		}
		return match // 如果变量不存在，保持原样
	})

	return result
}

// CheckTriggerCondition 检查是否满足触发条件。
// 判定逻辑统一在 models.EvaluateTriggerCondition，指标提醒与产品通知共用一套，
// 这里只负责把「条件 JSON + 旧值/新值」翻译过去，并保留非法条件的错误语义。
//
// 空条件的语义是「任意正向变化」，与通知链路的 any_change 对齐。
// 此前这里对空条件直接放行（returns true），下降也会触发，
// 与同一套 TriggerCondition 的 any 分支自相矛盾。
func (s *MetricAlertService) CheckTriggerCondition(conditionJSON string, currentValue, previousValue float64) (bool, error) {
	if conditionJSON == "" {
		return currentValue > previousValue, nil
	}

	var condition models.TriggerCondition
	if err := json.Unmarshal([]byte(conditionJSON), &condition); err != nil {
		return false, err
	}
	if !models.IsTriggerConditionTypeValid(condition.Type) {
		return false, errors.New("unknown trigger condition type")
	}

	triggered, _ := condition.Evaluate(previousValue, currentValue)
	return triggered, nil
}

// CheckTriggerConditionForMetric 求值时多带一个「指标目标值」，
// 供 target 条件使用：target 条件自身不存阈值，阈值来自 Metric.TargetValue，
// 用户在指标页改了目标，提醒不用跟着改。其余类型行为与 CheckTriggerCondition 一致。
func (s *MetricAlertService) CheckTriggerConditionForMetric(conditionJSON string, currentValue, previousValue, targetValue float64) (bool, error) {
	if conditionJSON == "" {
		return currentValue > previousValue, nil
	}
	var condition models.TriggerCondition
	if err := json.Unmarshal([]byte(conditionJSON), &condition); err != nil {
		return false, err
	}
	if !models.IsTriggerConditionTypeValid(condition.Type) {
		return false, errors.New("unknown trigger condition type")
	}
	if condition.Type == models.TriggerConditionTypeTarget {
		// 指标没设目标时 target 条件必然无法命中，直接返回 false（不当成 any）。
		if targetValue <= 0 {
			return false, nil
		}
		condition.Threshold = targetValue
	}
	triggered, _ := condition.Evaluate(previousValue, currentValue)
	return triggered, nil
}

// TriggeredMilestone 返回本次跨过的里程碑数值（milestone / target 条件用）。
// 不是这两类、或本次没跨过时返回 0。
func (s *MetricAlertService) TriggeredMilestone(conditionJSON string, currentValue, previousValue, targetValue float64) float64 {
	if conditionJSON == "" {
		return 0
	}
	var condition models.TriggerCondition
	if err := json.Unmarshal([]byte(conditionJSON), &condition); err != nil {
		return 0
	}
	switch condition.Type {
	case models.TriggerConditionTypeMilestone:
		v, ok := models.MilestoneValue(previousValue, currentValue, condition.Milestone)
		if ok {
			return v
		}
	case models.TriggerConditionTypeTarget:
		if targetValue > 0 && currentValue >= targetValue && previousValue < targetValue {
			return targetValue
		}
	}
	return 0
}

// MarkTriggered 把「本次确实产出了动作」的提醒记为已触发，用于静默期计算。
// 只更新命中并产出动作的那几条；失败只记日志，不影响上报主流程。
func (s *MetricAlertService) MarkTriggered(plans []*models.AlertPlan, at time.Time) {
	if len(plans) == 0 {
		return
	}
	ids := make([]uint, 0, len(plans))
	for _, p := range plans {
		if p != nil && p.ID != 0 {
			ids = append(ids, p.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	if err := database.DB.Model(&models.MetricAlert{}).
		Where("id IN ?", ids).
		Update("last_triggered_at", at).Error; err != nil {
		log.Printf("更新提醒触发时间失败: %v", err)
	}
}

// validateTriggerCondition 验证触发条件
func (s *MetricAlertService) validateTriggerCondition(conditionJSON string) error {
	if conditionJSON == "" {
		return nil // 空条件是有效的
	}

	var condition models.TriggerCondition
	if err := json.Unmarshal([]byte(conditionJSON), &condition); err != nil {
		return errors.New("invalid JSON format")
	}

	if !models.IsTriggerConditionTypeValid(condition.Type) {
		return errors.New("invalid condition type")
	}
	if condition.Type == models.TriggerConditionTypeCompare {
		if condition.Compare != models.TriggerCompareLT && condition.Compare != models.TriggerCompareGT {
			return errors.New("compare condition requires compare=lt|gt")
		}
		return nil
	}

	// 里程碑：Milestone 可留空（默认整百），但给了就不能是负数。
	if condition.Type == models.TriggerConditionTypeMilestone {
		if condition.Milestone < 0 {
			return errors.New("milestone step must be non-negative")
		}
		return nil
	}
	// 目标达成：阈值来自指标自身的 TargetValue，条件里不需要也不应存阈值。
	if condition.Type == models.TriggerConditionTypeTarget {
		return nil
	}

	if condition.Type != models.TriggerConditionTypeAny &&
		condition.Type != models.TriggerConditionTypeDecrease &&
		condition.Threshold < 0 {
		return errors.New("threshold must be non-negative")
	}

	return nil
}
