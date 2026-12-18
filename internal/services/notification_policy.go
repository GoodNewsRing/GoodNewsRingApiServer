package services

import (
	"errors"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// ErrInvalidNotificationTriggerType is returned when a write names a trigger
// type outside any_change, absolute, and relative. Empty is not invalid; it
// defaults to any_change.
var ErrInvalidNotificationTriggerType = errors.New("无效的触发类型，支持: any_change, absolute, relative")

// NotificationWritePolicy is the trigger and retry decision shared by create
// and update. Callers still own HTTP status codes.
type NotificationWritePolicy struct {
	TriggerType   string
	MaxRetries    int
	RetryInterval int
}

// NormalizeNotificationPolicy rejects unknown trigger types and fills the same
// defaults the create and update handlers used inline: empty trigger becomes
// any_change, non-positive retries become 3, non-positive interval becomes 30.
//
// 写入口只接受通知表单提供的三种类型。求值端虽已能处理任何合法的
// TriggerCondition 类型，但把 decrease/compare 这类指标提醒语义开放给
// 通知表单没有对应界面，只会制造「能存不能配」的暗状态，因此写入口
// 仍按表单能力收紧。
func NormalizeNotificationPolicy(triggerType string, maxRetries, retryInterval int) (NotificationWritePolicy, error) {
	if triggerType != "" && triggerType != models.TriggerTypeAnyChange &&
		triggerType != models.TriggerTypeAbsolute && triggerType != models.TriggerTypeRelative {
		return NotificationWritePolicy{}, ErrInvalidNotificationTriggerType
	}
	if triggerType == "" {
		triggerType = models.TriggerTypeAnyChange
	}
	if maxRetries <= 0 {
		maxRetries = 3
	}
	if retryInterval <= 0 {
		retryInterval = 30
	}
	return NotificationWritePolicy{
		TriggerType:   triggerType,
		MaxRetries:    maxRetries,
		RetryInterval: retryInterval,
	}, nil
}

// NotificationTemplateFieldError wraps template syntax errors with the field
// label the handlers return. An empty template is skipped. Title is checked
// before content.
func NotificationTemplateFieldError(title, content string, validate func(string) error) error {
	if title != "" {
		if err := validate(title); err != nil {
			return errors.New("标题模板错误: " + err.Error())
		}
	}
	if content != "" {
		if err := validate(content); err != nil {
			return errors.New("内容模板错误: " + err.Error())
		}
	}
	return nil
}
