package services

import (
	"errors"
	"fmt"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// DryRunService 回答一个产品层面的问题：「我配的这些东西，真的会在增长时响吗？」
//
// 为什么需要它：用户配完提醒/通知后，只能相信它。真实增长可能几天后才来，
// 这中间没有任何正反馈；而现有的「测试通知」只验证渠道能发出去，不验证
// 「一次增长会不会命中提醒」。
//
// 试响的语义（关键取舍）：
//   - **不写 MetricReport**：试响不是一次真实上报，写进去会污染历史曲线，
//     还会让下一次真实上报的变化量基准错掉。
//   - **不刷新静默期**：否则用户试响一次，之后 30 分钟内的真实增长会被静默，
//     等于试响把真提醒关掉了。
//   - **不真正发送外部通知**（默认）：只渲染将要发出的标题/内容。
//     真发一条由用户显式勾选 TextOnly=false 才执行。
//
// 复用正式链路的求值代码：清单一律来自 getAlertPlansForMetric 与
// NotificationEvaluator 的判定，避免预览与真实行为漂移。
type DryRunService struct {
	metricService *MetricService
	alertService  *MetricAlertService
	notifications *ProductNotificationService
	notifier      *NotificationService
	records       *NotificationRecordService
}

func NewDryRunService() *DryRunService {
	return &DryRunService{
		metricService: NewMetricService(),
		alertService:  NewMetricAlertService(),
		notifications: NewProductNotificationService(),
		notifier:      NewNotificationService(),
		records:       NewNotificationRecordService(),
	}
}

// DryRunRequest 是试响的输入。不传值时按「比上次上报多 1」造一次增长，
// 这样「任意增长」类提醒必然命中，用户能立刻看到效果。
type DryRunRequest struct {
	MetricID uint
	// OldValue / NewValue 非零时使用用户给定的一对值，否则自动构造。
	HasExplicitValues bool
	OldValue          float64
	NewValue          float64
	// SendNotifications 为 true 时真的发送外部通知（会消耗一次渠道额度）。
	SendNotifications bool
}

// DryRunAlertResult 是一条提醒的试响结果。
type DryRunAlertResult struct {
	AlertID   uint   `json:"alert_id"`
	AlertName string `json:"alert_name"`
	AlertType string `json:"alert_type"`
	Matched   bool   `json:"matched"`
	// Reason 说明为什么没命中：cooldown / not_matched / disabled / config_error。
	Reason  string                `json:"reason,omitempty"`
	Actions []models.ClientAction `json:"actions,omitempty"`
	// SpeechText 是替换变量后的播报文本（仅在语音提醒时有值）。
	SpeechText string `json:"speech_text,omitempty"`
}

// DryRunNotificationResult 是一条通知渠道的试响结果。
type DryRunNotificationResult struct {
	NotificationID uint   `json:"notification_id"`
	Name           string `json:"name"`
	Type           string `json:"type"`
	Matched        bool   `json:"matched"`
	// Reason 说明为什么没命中：disabled / metric_scope / cooldown / condition。
	Reason  string `json:"reason,omitempty"`
	Title   string `json:"title,omitempty"`
	Content string `json:"content,omitempty"`
	Sent    bool   `json:"sent"`
	// LocalExec 为 true 表示这是「只在前端本地送达」的渠道（浏览器推送）：
	// 预览里给了标题正文，但服务端不会也不应发送，验证要去浏览器里点测试。
	LocalExec bool   `json:"local_exec"`
	SendErr   string `json:"send_error,omitempty"`
}

// LocalExecPreviewHint 是本地执行型渠道在试响（真发送模式）下的说明，
// 不是错误：用户要看的是「这个渠道不需要服务端发」。
const LocalExecPreviewHint = "浏览器推送由前端在本地弹出，不需要服务端发送；要验证请在浏览器里点「测试」"

// DryRunResult 是试响的完整结果，前端据此展示「会发生什么」。
type DryRunResult struct {
	MetricID      uint                       `json:"metric_id"`
	MetricName    string                     `json:"metric_name"`
	Unit          string                     `json:"unit"`
	OldValue      float64                    `json:"old_value"`
	NewValue      float64                    `json:"new_value"`
	Change        float64                    `json:"change"`
	EventType     string                     `json:"event_type"`
	EventTitle    string                     `json:"event_title"`
	Alerts        []DryRunAlertResult        `json:"alerts"`
	Notifications []DryRunNotificationResult `json:"notifications"`
	// Warnings 是「配置本身有问题」的提示，例如没配任何提醒。
	Warnings []string `json:"warnings,omitempty"`
}

// DryRun 对一个指标执行一次「只求值、不落库」的试响。
func (s *DryRunService) DryRun(req DryRunRequest) (*DryRunResult, error) {
	if req.MetricID == 0 {
		return nil, errors.New("缺少 metric_id")
	}
	metric, err := s.metricService.GetMetricByID(req.MetricID)
	if err != nil {
		return nil, errors.New("指标不存在")
	}
	if !metric.Enabled {
		return nil, errors.New("指标已禁用，试响不会触发任何动作；请先启用指标")
	}
	if metric.Product.ID == 0 && metric.ProductID != 0 {
		var product models.Product
		if err := database.DB.First(&product, metric.ProductID).Error; err == nil {
			metric.Product = product
		}
	}

	oldValue, newValue := req.OldValue, req.NewValue
	if !req.HasExplicitValues {
		// 默认构造：以最近一次上报为基准 +1（无历史时从 0 → 1），
		// 保证「任意增长」类提醒必中，用户一眼能看到效果。
		var last models.MetricReport
		if err := database.DB.Where("metric_id = ?", metric.ID).
			Order("created_at DESC, id DESC").First(&last).Error; err == nil {
			oldValue = last.Value
		} else {
			oldValue = 0
		}
		newValue = oldValue + 1
	}
	change := newValue - oldValue
	result := &DryRunResult{
		MetricID:      metric.ID,
		MetricName:    metric.Name,
		Unit:          metric.Unit,
		OldValue:      oldValue,
		NewValue:      newValue,
		Change:        change,
		EventType:     models.EventTypeMetricIncrease,
		EventTitle:    changeTitle(metric.Name, change),
		Alerts:        make([]DryRunAlertResult, 0),
		Notifications: make([]DryRunNotificationResult, 0),
	}
	if change < 0 {
		result.EventType = models.EventTypeMetricDecrease
	}

	if change == 0 {
		result.Warnings = append(result.Warnings, "新旧值相同，不会产生变化事件，所有提醒都不会触发")
	}

	s.evaluateAlerts(metric, change, oldValue, newValue, result)
	if err := s.evaluateNotifications(metric, change, oldValue, newValue, req.SendNotifications, result); err != nil {
		result.Warnings = append(result.Warnings, "评估通知渠道失败: "+err.Error())
	}

	if len(result.Alerts) == 0 {
		result.Warnings = append(result.Warnings, "这个指标还没有配置任何提醒，增长时大屏不会响")
	}
	if metric.ProductID != 0 {
		// 直接数表而不是走 GetProductNotifications：后者要 userID 做归属校验，
		// 试响是只读预览，不该依赖调用者身份；这里只需要「有没有配」这个事实。
		var notificationCount int64
		database.DB.Model(&models.ProductNotification{}).
			Where("product_id = ? AND deleted_at IS NULL", metric.ProductID).Count(&notificationCount)
		if notificationCount == 0 {
			result.Warnings = append(result.Warnings, "这个产品还没有配置任何通知渠道，只会在本平台内播报")
		}
	}
	return result, nil
}

// evaluateAlerts 逐条评估指标提醒。
//
// 与正式链路的两处差异都是「不产生副作用」：不检查静默期（试响不应被自己上一次
// 试响挡住），也不调用 MarkTriggered（试响不应占用真实提醒的静默期）。
// 其余（触发条件求值、动作生成、播报变量替换）与正式链路同源。
func (s *DryRunService) evaluateAlerts(metric *models.Metric, change, oldValue, newValue float64, result *DryRunResult) {
	alerts, err := s.alertService.GetAlertsByMetricID(metric.ID)
	if err != nil {
		result.Warnings = append(result.Warnings, "读取提醒配置失败: "+err.Error())
		return
	}

	variables := s.metricService.createAlertVariablesForMetric(metric, newValue, change, changePercent(oldValue, newValue))
	actionCtx := models.AlertActionContext{
		Title: changeTitle(metric.Name, change),
		Body:  changeBody(metric.Name, oldValue, newValue),
	}

	for i := range alerts {
		alert := &alerts[i]
		item := DryRunAlertResult{
			AlertID:   alert.ID,
			AlertName: alert.Name,
			AlertType: alert.AlertType,
		}
		if !alert.Enabled {
			item.Reason = "disabled"
			result.Alerts = append(result.Alerts, item)
			continue
		}
		triggered, err := s.alertService.CheckTriggerConditionForMetric(alert.TriggerCondition, newValue, oldValue, metric.TargetValue)
		if err != nil {
			item.Reason = "config_error"
			result.Alerts = append(result.Alerts, item)
			continue
		}
		if !triggered {
			item.Reason = "not_matched"
			result.Alerts = append(result.Alerts, item)
			continue
		}
		// 里程碑/目标达成时把「跨过的那个数」注入播报变量，与正式链路一致。
		vars := variables
		if ms := s.alertService.TriggeredMilestone(alert.TriggerCondition, newValue, oldValue, metric.TargetValue); ms > 0 {
			vars.MilestoneValue = ms
		}
		speechText := ""
		if alert.SpeechText != "" {
			speechText = s.alertService.ReplaceVariables(alert.SpeechText, vars)
		}
		localCtx := actionCtx
		localCtx.SpeechText = speechText
		item.Matched = true
		item.SpeechText = speechText
		item.Actions = models.ActionFromAlert(alert, localCtx)
		result.Alerts = append(result.Alerts, item)
	}
}

// evaluateNotifications 逐条评估通知渠道并渲染将要发送的内容。
//
// 默认只渲染不发送（SendNotifications=false）：试响不应该消耗用户的渠道额度，
// 也不应该在用户只是想看看效果时真的把消息发到群里。
func (s *DryRunService) evaluateNotifications(metric *models.Metric, change, oldValue, newValue float64, send bool, result *DryRunResult) error {
	if metric.ProductID == 0 {
		return nil
	}
	var list []models.ProductNotification
	if err := database.DB.Where("product_id = ?", metric.ProductID).Find(&list).Error; err != nil {
		return err
	}
	evaluator := NewNotificationEvaluator()

	for i := range list {
		n := &list[i]
		item := DryRunNotificationResult{
			NotificationID: n.ID,
			Name:           n.Name,
			Type:           string(n.Type),
		}
		if !n.Enabled {
			item.Reason = "disabled"
			result.Notifications = append(result.Notifications, item)
			continue
		}
		if n.MetricID != nil && *n.MetricID != 0 && *n.MetricID != metric.ID {
			item.Reason = "metric_scope"
			result.Notifications = append(result.Notifications, item)
			continue
		}
		if !evaluator.CheckTriggerCondition(*n, oldValue, newValue) {
			item.Reason = "condition"
			result.Notifications = append(result.Notifications, item)
			continue
		}
		// 试响不检查静默期：预览要能回答「条件命中时会不会发」，而不是
		// 「现在这个时刻能不能发」。真实静默期状态在通知列表的可用性里已能看到。
		title, content := evaluator.renderNotificationContent(*n, metric.Product, *metric, oldValue, newValue)
		item.Matched = true
		item.Title = title
		item.Content = content

		// 本地执行型渠道（浏览器推送）：试响只回答「条件命中时会渲染成什么」，
		// 不再调服务端发送——那是必然失败的一步，会把 send_error 挂到预览上，
		// 让人误以为渠道坏了。真正的验证在浏览器里点「测试」。
		if IsLocalExecChannel(n) {
			item.LocalExec = true
			if send {
				item.SendErr = LocalExecPreviewHint
			}
			result.Notifications = append(result.Notifications, item)
			continue
		}

		if send {
			if err := s.notifier.SendNotification(n, title, content); err != nil {
				item.SendErr = err.Error()
			} else {
				item.Sent = true
				// 真发送要留痕，才能被可用性统计看到（与「手动测试」同一条记录路径）。
				_ = s.records.RecordManualTest(n.ID, nil)
			}
		}
		result.Notifications = append(result.Notifications, item)
	}
	return nil
}

// DryRunPreviewText 生成一句人类可读的总结，供前端 toast/卡片直接展示。
func (s *DryRunService) DryRunPreviewText(r *DryRunResult) string {
	matchedAlerts := 0
	for _, a := range r.Alerts {
		if a.Matched {
			matchedAlerts++
		}
	}
	matchedNotify := 0
	for _, n := range r.Notifications {
		if n.Matched {
			matchedNotify++
		}
	}
	return fmt.Sprintf("本次变化 %s → %s：%d 条提醒会响，%d 个通知渠道会发",
		models.FormatChange(r.OldValue), models.FormatChange(r.NewValue), matchedAlerts, matchedNotify)
}
