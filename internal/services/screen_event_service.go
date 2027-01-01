package services

import (
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// ScreenEventService 大屏事件服务
type ScreenEventService struct{}

// NewScreenEventService 创建新的大屏事件服务
func NewScreenEventService() *ScreenEventService {
	return &ScreenEventService{}
}

// CreateScreenEvent 创建大屏事件。audioFile 接受两种写法：
//   - 历史路径（/audios/x.mp3 或 /uploads/audios/x.mp3），会折成 builtin/custom 引用
//   - builtin:id（内置音效 ID）
func (s *ScreenEventService) CreateScreenEvent(productID, metricID uint, eventType, metricName string, oldValue, newValue, change float64, audioFile string) error {
	return s.recordAndBroadcast(productID, metricID, eventType, metricName, oldValue, newValue, change, plansOrNil(planFromLegacyAudioFile(audioFile)), nil)
}

// CreateScreenEventWithPlan 使用播报计划创建大屏事件。plan 为 nil 时不带声音。
func (s *ScreenEventService) CreateScreenEventWithPlan(productID, metricID uint, eventType, metricName string, oldValue, newValue, change float64, plan *models.AlertPlan) error {
	return s.recordAndBroadcast(productID, metricID, eventType, metricName, oldValue, newValue, change, plansOrNil(plan), nil)
}

// CreateScreenEventWithPlans 一次事件携带多个播报计划：全部落库到 audio_plans，
// 广播时也一并下发，前端按顺序执行（例如「叮」一声 + 语音播报）。
func (s *ScreenEventService) CreateScreenEventWithPlans(productID, metricID uint, eventType, metricName string, oldValue, newValue, change float64, plans []*models.AlertPlan) error {
	return s.recordAndBroadcast(productID, metricID, eventType, metricName, oldValue, newValue, change, plans, nil)
}

// CreateScreenEventWithOutcome 在计划之外带上触发判定摘要（TriggerOutcome），
// 落库到 TriggerDetail，供事件详情回答「这次为什么响 / 为什么被抑制」。
func (s *ScreenEventService) CreateScreenEventWithOutcome(productID, metricID uint, eventType, metricName string, oldValue, newValue, change float64, plans []*models.AlertPlan, outcome *models.TriggerOutcome) error {
	return s.recordAndBroadcast(productID, metricID, eventType, metricName, oldValue, newValue, change, plans, outcome)
}

// CreateScreenEventRecord 与 CreateScreenEventWithOutcome 行为一致，但返回落库后的事件：
// 调用方需要事件 id 才能在产品通知扇出结束后补写「被夜间勿扰推迟」的判定。
func (s *ScreenEventService) CreateScreenEventRecord(productID, metricID uint, eventType, metricName string, oldValue, newValue, change float64, plans []*models.AlertPlan, outcome *models.TriggerOutcome) (*models.ScreenEvent, error) {
	event := buildScreenEvent(productID, metricID, eventType, metricName, oldValue, newValue, change, plans, outcome)
	if err := database.DB.Create(event).Error; err != nil {
		return nil, fmt.Errorf("创建大屏事件失败: %v", err)
	}
	log.Printf("创建大屏事件成功: %s", event.Title)
	s.broadcastEventToWebSocket(productID, event, plans)
	return event, nil
}

func plansOrNil(plan *models.AlertPlan) []*models.AlertPlan {
	if plan == nil {
		return nil
	}
	return []*models.AlertPlan{plan}
}

// UpdateEventTriggerDetail 把后到的触发判定写回已经落库的事件。
//
// 存在的理由：外部通知扇出是异步的（不让渠道超时拖死上报接口），
// 「这次哪些渠道被夜间勿扰推迟」只有扇出结束后才知道。事件先建档、判定后补写，
// 用户第二天收到的补发消息才能在自己的事件页里找到对应的那一条。
//
// 只更新 trigger_detail 一列，不重新广播：异步回调里再推一次 WS 会让前端
// 收到两条同 id 的事件；前端下一次拉列表即可看到完整判定。
func (s *ScreenEventService) UpdateEventTriggerDetail(eventID uint, outcome *models.TriggerOutcome) error {
	if eventID == 0 || outcome == nil || outcome.Status == "" {
		return nil
	}
	b, err := json.Marshal(outcome)
	if err != nil {
		return err
	}
	return database.DB.Model(&models.ScreenEvent{}).
		Where("id = ?", eventID).
		Update("trigger_detail", string(b)).Error
}

// CreateScreenEventWithAudioConfig 兼容旧调用：把 map/字符串形式的音频配置折成播报计划。
// 新代码应直接构造 models.AlertPlan 走 CreateScreenEventWithPlan。
func (s *ScreenEventService) CreateScreenEventWithAudioConfig(productID, metricID uint, eventType, metricName string, oldValue, newValue, change float64, audioConfig interface{}) error {
	return s.recordAndBroadcast(productID, metricID, eventType, metricName, oldValue, newValue, change, plansOrNil(planFromLegacyAudioConfig(audioConfig)), nil)
}

func (s *ScreenEventService) recordAndBroadcast(productID, metricID uint, eventType, metricName string, oldValue, newValue, change float64, plans []*models.AlertPlan, outcome *models.TriggerOutcome) error {
	event := buildScreenEvent(productID, metricID, eventType, metricName, oldValue, newValue, change, plans, outcome)
	if err := database.DB.Create(event).Error; err != nil {
		return fmt.Errorf("创建大屏事件失败: %v", err)
	}

	log.Printf("创建大屏事件成功: %s", event.Title)

	s.broadcastEventToWebSocket(productID, event, plans)
	return nil
}

// buildScreenEvent 组装事件行（含标题/正文、动作与触发判定），不落库。
// 两条落库路径（返回 error / 返回 event）共用它，避免标题文案两处漂移。
func buildScreenEvent(productID, metricID uint, eventType, metricName string, oldValue, newValue, change float64, plans []*models.AlertPlan, outcome *models.TriggerOutcome) *models.ScreenEvent {
	verb := "增长"
	if change < 0 {
		verb = "下降"
	}
	title := fmt.Sprintf("%s %s了 %s", metricName, verb, models.FormatChange(absFloat(change)))
	message := fmt.Sprintf("%s 从 %s %s到 %s（%s %s）", metricName,
		models.FormatChange(oldValue), verb, models.FormatChange(newValue),
		verb, models.FormatChange(absFloat(change)))

	event := &models.ScreenEvent{
		ProductID: productID,
		MetricID:  metricID,
		EventType: eventType,
		Title:     title,
		Message:   message,
		OldValue:  oldValue,
		NewValue:  newValue,
		Change:    change,
		IsRead:    false,
	}
	applyPlansToEvent(event, plans)
	applyOutcomeToEvent(event, outcome)
	return event
}

// absFloat 取绝对值，只用于事件文案里的「增长 5」。
func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// flattenActions 把多条计划里的动作按顺序拍平，用于事件回放。
func flattenActions(plans []*models.AlertPlan) []models.ClientAction {
	out := make([]models.ClientAction, 0)
	for _, p := range plans {
		if p == nil {
			continue
		}
		for _, a := range p.Actions {
			if a.IsEmpty() {
				continue
			}
			a.Normalize()
			out = append(out, a)
		}
	}
	return out
}

// applyPlansToEvent 把动作计划落成事件表：完整动作列表进 audio_plans，
// 拍平后的动作列表进 actions_json（事件回放用），第一个声音动作与语音动作
// 同时写进历史字段，兼容老接口。
func applyPlansToEvent(event *models.ScreenEvent, plans []*models.AlertPlan) {
	if len(plans) == 0 {
		return
	}
	if b, err := json.Marshal(plans); err == nil {
		event.AudioPlans = string(b)
	}
	if flat := flattenActions(plans); len(flat) > 0 {
		if b, err := json.Marshal(flat); err == nil {
			event.ActionsJSON = string(b)
		}
	}
	// 第一条有名字的计划作为触发来源，便于排查「这次为什么响」
	for _, p := range plans {
		if p != nil && p.Source != "" {
			event.TriggerName = p.Source
			break
		}
	}
	// 没有声音动作时，历史字段继续放语音配置 JSON，保持既有读取方可用
	if speech := firstAction(plans, models.ClientActionSpeech); speech != nil {
		if b, err := json.Marshal(map[string]interface{}{
			"type":       "speech",
			"text":       speech.Text,
			"voice_type": speech.Voice,
		}); err == nil {
			event.AudioFile = string(b)
		}
	}

	action := firstSoundAction(plans)
	if action == nil {
		return
	}
	event.AudioKind = action.Audio.Kind
	event.AudioID = action.Audio.ID
	switch action.Audio.Kind {
	case string(models.AudioKindBuiltin):
		event.AudioFile = action.Audio.ID
	case string(models.AudioKindCustom):
		event.AudioFile = action.Audio.URL
		if event.AudioFile == "" && action.Audio.ID != "" {
			event.AudioFile = "/api/audio-files/" + action.Audio.ID
		}
	case string(models.AudioKindLegacy):
		event.AudioFile = action.Audio.URL
	}
}

// applyOutcomeToEvent 把触发判定摘要落库。outcome 为 nil（旧调用）时保持空值。
func applyOutcomeToEvent(event *models.ScreenEvent, outcome *models.TriggerOutcome) {
	if outcome == nil || outcome.Status == "" {
		return
	}
	if b, err := json.Marshal(outcome); err == nil {
		event.TriggerDetail = string(b)
	}
}

// firstAction 取指定类型的第一个有效动作
func firstAction(plans []*models.AlertPlan, kind models.ActionKind) *models.ClientAction {
	for _, p := range plans {
		if p == nil {
			continue
		}
		for i := range p.Actions {
			if p.Actions[i].Kind == kind && !p.Actions[i].IsEmpty() {
				return &p.Actions[i]
			}
		}
	}
	return nil
}

// firstSoundAction 取第一个有效的声音动作
func firstSoundAction(plans []*models.AlertPlan) *models.ClientAction {
	for _, p := range plans {
		if p == nil {
			continue
		}
		for i := range p.Actions {
			if p.Actions[i].Kind == models.ClientActionSound && !p.Actions[i].Audio.IsEmpty() {
				return &p.Actions[i]
			}
		}
	}
	return nil
}

// planFromLegacyAudioFile 把 CreateScreenEvent 的字符串参数折成计划。
func planFromLegacyAudioFile(audioFile string) *models.AlertPlan {
	if audioFile == "" {
		return nil
	}
	ref := models.AudioRef{Kind: string(models.AudioKindBuiltin), ID: models.NormalizeBuiltinAudioFile(audioFile)}
	if len(audioFile) >= len("/uploads/") && audioFile[:len("/uploads/")] == "/uploads/" {
		ref = models.AudioRef{Kind: string(models.AudioKindLegacy), URL: audioFile}
	}
	return &models.AlertPlan{Actions: []models.ClientAction{{Kind: models.ClientActionSound, Audio: ref}}}
}

// planFromLegacyAudioConfig 兼容旧的 map/字符串 audio_config。
func planFromLegacyAudioConfig(audioConfig interface{}) *models.AlertPlan {
	switch v := audioConfig.(type) {
	case nil:
		return nil
	case *models.AlertPlan:
		return v
	case models.AlertPlan:
		return &v
	case string:
		return planFromLegacyAudioFile(v)
	case map[string]interface{}:
		alertType, _ := v["alert_type"].(string)
		if alertType == "speech" {
			text, _ := v["speech_text"].(string)
			voice, _ := v["voice_type"].(string)
			if text == "" {
				return nil
			}
			return &models.AlertPlan{Actions: []models.ClientAction{{Kind: models.ClientActionSpeech, Text: text, Voice: voice}}}
		}
		audioType, _ := v["audio_type"].(string)
		file, _ := v["audio_file"].(string)
		if file == "" {
			return nil
		}
		if audioType == string(models.AudioKindCustom) {
			return &models.AlertPlan{Actions: []models.ClientAction{{Kind: models.ClientActionSound, Audio: models.AudioRef{Kind: string(models.AudioKindLegacy), URL: file}}}}
		}
		return &models.AlertPlan{Actions: []models.ClientAction{{Kind: models.ClientActionSound, Audio: models.AudioRef{Kind: string(models.AudioKindBuiltin), ID: models.NormalizeBuiltinAudioFile(file)}}}}
	default:
		return nil
	}
}

// GetUnreadEvents 获取未读事件
func (s *ScreenEventService) GetUnreadEvents(productID uint) ([]models.ScreenEvent, error) {
	var events []models.ScreenEvent

	err := database.DB.Where("product_id = ? AND is_read = ?", productID, false).
		Order("created_at DESC").
		Find(&events).Error

	return events, err
}

// GetRecentEvents 获取最近的事件
func (s *ScreenEventService) GetRecentEvents(productID uint, limit int) ([]models.ScreenEvent, error) {
	var events []models.ScreenEvent

	query := database.DB.Where("product_id = ?", productID).
		Order("created_at DESC")

	if limit > 0 {
		query = query.Limit(limit)
	}

	err := query.Find(&events).Error
	return events, err
}

// MarkEventAsRead 标记事件为已读
func (s *ScreenEventService) MarkEventAsRead(eventID uint) error {
	return database.DB.Model(&models.ScreenEvent{}).
		Where("id = ?", eventID).
		Update("is_read", true).Error
}

// MarkAllEventsAsRead 标记所有事件为已读
func (s *ScreenEventService) MarkAllEventsAsRead(productID uint) error {
	return database.DB.Model(&models.ScreenEvent{}).
		Where("product_id = ? AND is_read = ?", productID, false).
		Update("is_read", true).Error
}

// DeleteEvent 删除事件
func (s *ScreenEventService) DeleteEvent(eventID uint) error {
	return database.DB.Delete(&models.ScreenEvent{}, eventID).Error
}

// GetEventsByDateRange 根据日期范围获取事件
func (s *ScreenEventService) GetEventsByDateRange(productID uint, startDate, endDate time.Time) ([]models.ScreenEvent, error) {
	var events []models.ScreenEvent

	err := database.DB.Where("product_id = ? AND created_at BETWEEN ? AND ?", productID, startDate, endDate).
		Order("created_at DESC").
		Find(&events).Error

	return events, err
}

// GetEventStats 获取事件统计信息
func (s *ScreenEventService) GetEventStats(productID uint, days int) (map[string]interface{}, error) {
	startDate := time.Now().AddDate(0, 0, -days)

	stats := make(map[string]interface{})

	// 总事件数
	var totalCount int64
	if err := database.DB.Model(&models.ScreenEvent{}).
		Where("product_id = ? AND created_at >= ?", productID, startDate).
		Count(&totalCount).Error; err != nil {
		return nil, err
	}
	stats["total_events"] = totalCount

	// 未读事件数
	var unreadCount int64
	if err := database.DB.Model(&models.ScreenEvent{}).
		Where("product_id = ? AND is_read = ? AND created_at >= ?", productID, false, startDate).
		Count(&unreadCount).Error; err != nil {
		return nil, err
	}
	stats["unread_events"] = unreadCount

	// 按事件类型统计
	var eventTypeStats []struct {
		EventType string `json:"event_type"`
		Count     int64  `json:"count"`
	}
	if err := database.DB.Model(&models.ScreenEvent{}).
		Select("event_type, COUNT(*) as count").
		Where("product_id = ? AND created_at >= ?", productID, startDate).
		Group("event_type").
		Find(&eventTypeStats).Error; err != nil {
		return nil, err
	}
	stats["by_type"] = eventTypeStats

	// 按日期统计
	var dailyStats []struct {
		Date  string `json:"date"`
		Count int64  `json:"count"`
	}
	if err := database.DB.Model(&models.ScreenEvent{}).
		Select("DATE(created_at) as date, COUNT(*) as count").
		Where("product_id = ? AND created_at >= ?", productID, startDate).
		Group("DATE(created_at)").
		Order("date DESC").
		Find(&dailyStats).Error; err != nil {
		return nil, err
	}
	stats["by_date"] = dailyStats

	return stats, nil
}

// priorityForChange 按变化幅度给事件定优先级。此前这里恒为 "normal"，
// 前端按 critical/important 走的闪光逻辑从不生效；现在让「大幅增长」真的更显眼。
func priorityForChange(change float64) string {
	abs := absFloat(change)
	switch {
	case abs >= 100:
		return "critical"
	case abs >= 10:
		return "important"
	default:
		return "normal"
	}
}

// broadcastEventToWebSocket 通过WebSocket广播事件到前端。
// audio_config 与事件表同源，前端只读它，不再解析 audio_file 字符串。
func (s *ScreenEventService) broadcastEventToWebSocket(productID uint, event *models.ScreenEvent, plans []*models.AlertPlan) {
	message := map[string]interface{}{
		"type":       "screen_event",
		"product_id": productID,
		"event_id":   event.ID,
		"metric_id":  event.MetricID,
		"event_type": event.EventType,
		"title":      event.Title,
		"message":    event.Message,
		"content":    event.Message,
		"old_value":  event.OldValue,
		"new_value":  event.NewValue,
		"change":     event.Change,
		"priority":   priorityForChange(event.Change),
		"timestamp":  event.CreatedAt,
	}
	// 带上溯源字段：前端事件列表要靠 trigger_detail 解释「为什么响/为什么没响」，
	// 只靠 REST 拉取会让刚推来的事件缺这一栏。
	if event.TriggerName != "" {
		message["trigger_name"] = event.TriggerName
	}
	if event.TriggerDetail != "" {
		message["trigger_detail"] = event.TriggerDetail
	}
	if event.ActionsJSON != "" {
		message["actions_json"] = event.ActionsJSON
	}
	if len(plans) > 0 {
		serialized := make([]map[string]interface{}, 0, len(plans))
		var firstSound map[string]interface{}
		var firstSpeech map[string]interface{}
		for _, p := range plans {
			if p == nil {
				continue
			}
			actions := make([]map[string]interface{}, 0, len(p.Actions))
			for _, a := range p.Actions {
				if a.IsEmpty() {
					continue
				}
				m := actionToMap(a)
				actions = append(actions, m)
				if a.Kind == models.ClientActionSound && firstSound == nil {
					firstSound = m
				}
				if a.Kind == models.ClientActionSpeech && firstSpeech == nil {
					firstSpeech = m
				}
			}
			serialized = append(serialized, map[string]interface{}{"id": p.ID, "actions": actions})
		}
		message["audio_plans"] = serialized
		// audio_config 继续保留给还没升级的前端：优先声音，其次语音
		if firstSound != nil {
			message["audio_config"] = map[string]interface{}{
				"kind":  "sound",
				"audio": firstSound["audio"],
			}
		} else if firstSpeech != nil {
			message["audio_config"] = map[string]interface{}{
				"kind":  "speech",
				"text":  firstSpeech["text"],
				"voice": firstSpeech["voice"],
			}
		}
	}

	log.Printf("广播大屏事件到WebSocket: %s", event.Title)

	// 使用全局事件服务发布WebSocket事件
	// 这样可以避免循环依赖
	GlobalEventService.Publish(Event{
		Type: EventTypeWebSocketBroadcast,
		Data: map[string]interface{}{
			"product_id": productID,
			"message":    message,
		},
		Timestamp: time.Now(),
		Source:    "screen_event_service",
	})
}

// actionToMap 把动作转成 WS/事件载荷里的形态
func actionToMap(a models.ClientAction) map[string]interface{} {
	m := map[string]interface{}{"kind": string(a.Kind)}
	switch a.Kind {
	case models.ClientActionSound:
		audio := map[string]interface{}{"kind": a.Audio.Kind}
		if a.Audio.ID != "" {
			audio["id"] = a.Audio.ID
		}
		if a.Audio.URL != "" {
			audio["url"] = a.Audio.URL
		}
		m["audio"] = audio
	case models.ClientActionSpeech:
		m["text"] = a.Text
		m["voice"] = a.Voice
	case models.ClientActionVisual:
		m["intensity"] = a.Intensity
	case models.ClientActionBrowserPing, models.ClientActionToast:
		m["title"] = a.Title
		m["body"] = a.Body
	}
	return m
}

// ActionsFromEventJSON 解析事件里保存的拍平动作列表（回放用）。
func ActionsFromEventJSON(raw string) ([]models.ClientAction, error) {
	if raw == "" {
		return nil, nil
	}
	var actions []models.ClientAction
	if err := json.Unmarshal([]byte(raw), &actions); err != nil {
		return nil, err
	}
	return actions, nil
}

// CleanupOldEvents 清理旧事件
func (s *ScreenEventService) CleanupOldEvents(days int) error {
	cutoffDate := time.Now().AddDate(0, 0, -days)

	result := database.DB.Where("created_at < ?", cutoffDate).Delete(&models.ScreenEvent{})
	if result.Error != nil {
		return result.Error
	}

	log.Printf("清理了 %d 条旧事件", result.RowsAffected)
	return nil
}

// GetEventByID 根据ID获取事件
func (s *ScreenEventService) GetEventByID(eventID uint) (*models.ScreenEvent, error) {
	var event models.ScreenEvent
	if err := database.DB.Preload("Product").Preload("Metric").First(&event, eventID).Error; err != nil {
		return nil, err
	}
	return &event, nil
}

// UpdateEvent 更新事件
func (s *ScreenEventService) UpdateEvent(eventID uint, updates map[string]interface{}) error {
	return database.DB.Model(&models.ScreenEvent{}).Where("id = ?", eventID).Updates(updates).Error
}

// GetEventsByMetric 根据指标获取事件
func (s *ScreenEventService) GetEventsByMetric(metricID uint, limit int) ([]models.ScreenEvent, error) {
	var events []models.ScreenEvent

	query := database.DB.Where("metric_id = ?", metricID).
		Order("created_at DESC")

	if limit > 0 {
		query = query.Limit(limit)
	}

	err := query.Find(&events).Error
	return events, err
}

// GetEventsByType 根据事件类型获取事件
func (s *ScreenEventService) GetEventsByType(productID uint, eventType string, limit int) ([]models.ScreenEvent, error) {
	var events []models.ScreenEvent

	query := database.DB.Where("product_id = ? AND event_type = ?", productID, eventType).
		Order("created_at DESC")

	if limit > 0 {
		query = query.Limit(limit)
	}

	err := query.Find(&events).Error
	return events, err
}

// CrossProductUnreadEvent 是跨产品收件箱里的一条事件，带产品名便于直接展示。
type CrossProductUnreadEvent struct {
	models.ScreenEvent
	ProductName string `json:"product_name"`
}

// GetUnreadEventsForUser 返回该用户可访问的全部产品的未读事件（跨产品收件箱）。
//
// 归属过滤在 SQL 里完成：只查「用户是所有者或成员」的产品，避免把别人的事件
// 带出来；管理员不在这里放行（收件箱是「我的」视角，不是后台审计）。
func (s *ScreenEventService) GetUnreadEventsForUser(userID uint, limit int) ([]CrossProductUnreadEvent, error) {
	if userID == 0 {
		return nil, fmt.Errorf("缺少 user_id")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var rows []CrossProductUnreadEvent
	err := database.DB.
		Table("screen_events e").
		Select("e.*, p.name AS product_name").
		Joins("JOIN products p ON p.id = e.product_id").
		Joins("JOIN users u ON u.id = ?", userID).
		Where("e.is_read = ? AND e.deleted_at IS NULL AND p.deleted_at IS NULL", false).
		Where("p.tenant_id = u.tenant_id").
		Where(`(p.owner_id = ? OR p.id IN (SELECT product_id FROM product_members WHERE user_id = ?))`, userID, userID).
		Order("e.created_at DESC").
		Limit(limit).
		Scan(&rows).Error
	return rows, err
}

// MarkAllEventsReadForUser 把该用户可访问产品的未读事件全部标记为已读。
// 收件箱的「全部已读」必须只影响自己的产品。
func (s *ScreenEventService) MarkAllEventsReadForUser(userID uint) (int64, error) {
	if userID == 0 {
		return 0, fmt.Errorf("缺少 user_id")
	}
	sub := database.DB.Model(&models.ProductMember{}).Select("product_id").Where("user_id = ?", userID)
	res := database.DB.Model(&models.ScreenEvent{}).
		Where("is_read = ?", false).
		Where("product_id IN (?)", database.DB.Model(&models.Product{}).Select("id").
			Where("deleted_at IS NULL").
			Where("owner_id = ? OR id IN (?)", userID, sub)).
		Update("is_read", true)
	return res.RowsAffected, res.Error
}
