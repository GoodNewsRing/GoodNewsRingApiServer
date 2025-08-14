package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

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

	return database.DB.Model(&models.MetricAlert{}).Where("id = ?", alertID).Updates(alert).Error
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
		"metric_name":   variables.MetricName,
		"product_name":  variables.ProductName,
		"current_value": variables.CurrentValue,
		"change_value":  variables.ChangeValue,
		"repo_name":     variables.RepoName,
		"timestamp":     variables.Timestamp,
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

// CheckTriggerCondition 检查是否满足触发条件
func (s *MetricAlertService) CheckTriggerCondition(conditionJSON string, currentValue, previousValue float64) (bool, error) {
	if conditionJSON == "" {
		return true, nil // 空条件默认触发
	}

	var condition models.TriggerCondition
	if err := json.Unmarshal([]byte(conditionJSON), &condition); err != nil {
		return false, err
	}

	changeValue := currentValue - previousValue

	switch condition.Type {
	case "any":
		return changeValue > 0, nil
	case "absolute":
		return changeValue >= condition.Threshold, nil
	case "relative":
		if previousValue == 0 {
			return changeValue > 0, nil
		}
		changePercent := (changeValue / previousValue) * 100
		return changePercent >= condition.Threshold, nil
	default:
		return false, errors.New("unknown trigger condition type")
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

	validTypes := []string{"any", "absolute", "relative"}
	isValidType := false
	for _, validType := range validTypes {
		if condition.Type == validType {
			isValidType = true
			break
		}
	}

	if !isValidType {
		return errors.New("invalid condition type")
	}

	if condition.Type != "any" && condition.Threshold < 0 {
		return errors.New("threshold must be non-negative")
	}

	return nil
}
