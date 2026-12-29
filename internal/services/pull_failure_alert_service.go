package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// PullFailureAlertService 解决「数据源坏了，大屏上却看不出」的问题。
//
// 现状：HTTP 拉取失败只在 processPullMetricsConcurrently 里 log.Printf，
// GitHub 同步失败只写 scheduled_task_logs；用户在首页、今日建议、消息中心
// 三个入口里都没有任何提示。大屏上的数字停在几天前，用户以为「最近没什么变化」。
//
// 做法（照抄 ChannelAlertService 的站内信范式，两处告警在同一张消息列表里同构）：
//   - 每次拉取/同步结果落一行 MetricPullFailure，按 产品+指标+来源 累计连续失败；
//   - 连续失败达 PullAlertThreshold 次，或单次「硬失败」（目标 4xx/5xx、超时、
//     仓库 404/401），写一条站内信给产品所有者与成员；
//   - 同一条拉取在告警后恢复成功时写一条「已恢复」，并把旧的失败告警标为已处理，
//     与渠道告警的闭环完全一致（消息中心不会堆一片红）。
//
// 关键取舍：
//   - 告警走站内信而不是外部通知渠道：外部渠道本身可能已经坏了。
//   - 按天去重（24h）：5 分钟一次的拉取任务一天会失败几百次，每次都推等于刷屏；
//     同一条拉取 24 小时内至多一条失败告警。
//   - 计数落库而不是从任务日志推算：任务日志按次记录，需要跨天数连续失败，
//     且日志会被 30 天保留策略清理。
type PullFailureAlertService struct {
	db       *gorm.DB
	messages *MessageService
}

// NewPullFailureAlertService 用全局数据库创建。
func NewPullFailureAlertService() *PullFailureAlertService {
	return NewPullFailureAlertServiceWithDB(database.DB)
}

// NewPullFailureAlertServiceWithDB 用指定数据库创建（测试用）。
func NewPullFailureAlertServiceWithDB(db *gorm.DB) *PullFailureAlertService {
	if db == nil {
		db = database.DB
	}
	return &PullFailureAlertService{db: db, messages: &MessageService{db: db}}
}

const (
	// PullAlertThreshold 连续失败多少次才告警。5 分钟一次的拉取任务连续 3 次失败
	// 约是 15 分钟，足以排除偶发网络抖动，又不会让用户等太久。
	PullAlertThreshold = 3
	// pullFailureDedupeWindow 同一条拉取的失败告警冷却窗口：一天至多一条。
	pullFailureDedupeWindow = 24 * time.Hour

	// PullFailureCode 站内信机器码：拉取/同步失败。
	PullFailureCode = "pull_failure"
	// PullRecoveredCode 站内信机器码：恢复。
	PullRecoveredCode = "pull_recovered"
)

// PullFailureEvent 一次拉取或同步的结果。
//
// MetricID 为 0 表示仓库级（Source=github_sync）：一个仓库坏掉时该产品所有
// GitHub 指标同时停更，按产品记一条比逐指标各发一条更贴近用户的修复动作。
type PullFailureEvent struct {
	ProductID  uint
	MetricID   uint
	MetricName string
	Source     string
	Repo       string
	Err        error
}

// PullTargetError 把「目标端明确拒绝」与「我们自己算错了」区分开。
//
// 4xx/5xx 与超时一次就说明数据源不是暂时抖了一下；而「提取响应值失败」多半是
// 响应的形状变了，也值得立刻说。其余（网络抖动、对端空响应）按连续次数累计。
type PullTargetError struct {
	StatusCode int
	Timeout    bool
	Detail     string
}

func (e *PullTargetError) Error() string {
	if e.Timeout {
		return "请求数据源超时: " + e.Detail
	}
	return fmt.Sprintf("数据源返回错误状态 %d: %s", e.StatusCode, e.Detail)
}

// isHardPullError 判定是否属于「一次就算硬失败」的错误。
func isHardPullError(err error) bool {
	if err == nil {
		return false
	}
	var target *PullTargetError
	if errors.As(err, &target) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return false
}

// isHardGitHubError 判定 GitHub 同步错误是否值得一次就告警。
// 404（仓库改名/私有）与 401/403（token 失效、限流）不会自愈，等连续 3 次只是
// 让用户晚 15 分钟知道；网络类错误交给连续计数。
func isHardGitHubError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{"404", "not found", "401", "403", "bad credentials", "rate limit"} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

type pullFailureKey struct {
	ProductID uint
	MetricID  uint
	Source    string
}

// ReportFailure 记录一次失败，必要时写站内信。返回是否真的写了一条消息。
func (s *PullFailureAlertService) ReportFailure(ev PullFailureEvent) (bool, error) {
	if ev.ProductID == 0 || ev.Source == "" {
		return false, fmt.Errorf("拉取失败事件缺少产品或来源")
	}
	if ev.MetricName == "" && ev.MetricID != 0 {
		var metric models.Metric
		if err := s.db.Select("name").First(&metric, ev.MetricID).Error; err == nil {
			ev.MetricName = metric.Name
		}
	}

	now := time.Now()
	key := pullFailureKey{ProductID: ev.ProductID, MetricID: ev.MetricID, Source: ev.Source}

	var row models.MetricPullFailure
	err := s.db.Where("product_id = ? AND metric_id = ? AND source = ?",
		key.ProductID, key.MetricID, key.Source).First(&row).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return false, err
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		row = models.MetricPullFailure{
			ProductID: ev.ProductID,
			MetricID:  ev.MetricID,
			Source:    ev.Source,
			Repo:      ev.Repo,
		}
	} else if ev.Repo != "" {
		row.Repo = ev.Repo
	}

	row.ConsecutiveFailures++
	row.LastError = truncateRunes(errTextOf(ev.Err), 300)
	row.LastFailureAt = &now
	if err := s.db.Save(&row).Error; err != nil {
		return false, err
	}

	// 硬失败一次就报；其余要连续失败达阈值。已经在告警状态里（row.AlertedAt 非空）
	// 的也不重复进入告警流程，冷却窗口只约束「再次变坏」的场景。
	hard := isHardPullError(ev.Err) || (ev.Source == models.PullSourceGitHubSync && isHardGitHubError(ev.Err))
	if row.AlertedAt != nil {
		return false, nil
	}
	if !hard && row.ConsecutiveFailures < PullAlertThreshold {
		return false, nil
	}

	// 冷却窗口：同一产品+指标+来源 24 小时内已有失败告警就不再写。
	// 只按指标/仓库本体的 extra_data 过滤：related_id 是产品级（恢复消息要用它
	// 找到同产品的全部告警并闭环），在产品里同时有两条断流时不能互相顶掉。
	var recent []models.Message
	if err := s.db.Select("id", "extra_data").Where("type = ? AND related_type = ? AND related_id = ? AND created_at >= ?",
		models.MessageTypeSystem, PullFailureCode, ev.ProductID, now.Add(-pullFailureDedupeWindow)).
		Find(&recent).Error; err != nil {
		return false, err
	}
	for _, m := range recent {
		if pullMessageMatches(m.ExtraData, ev.MetricID, ev.Source) {
			// 已经报过且仍在窗口内：只把状态标成已告警，避免下一轮再走一遍查询。
			s.db.Model(&row).Update("alerted_at", now)
			return false, nil
		}
	}

	wrote := s.writeAlert(ev, &row, now, hard)
	if wrote {
		if err := s.db.Model(&row).Update("alerted_at", now).Error; err != nil {
			log.Printf("[PULL-ALERT] 标记告警时间失败（产品 %d，指标 %d）: %v", ev.ProductID, ev.MetricID, err)
		}
	}
	return wrote, nil
}

// ReportSuccess 记录一次成功。如果之前处于告警状态，写一条恢复消息并闭环旧告警。
func (s *PullFailureAlertService) ReportSuccess(ev PullFailureEvent) (bool, error) {
	if ev.ProductID == 0 || ev.Source == "" {
		return false, fmt.Errorf("拉取成功事件缺少产品或来源")
	}
	var row models.MetricPullFailure
	if err := s.db.Where("product_id = ? AND metric_id = ? AND source = ?",
		ev.ProductID, ev.MetricID, ev.Source).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	now := time.Now()
	wasAlerted := row.AlertedAt != nil
	if err := s.db.Model(&row).Updates(map[string]interface{}{
		"consecutive_failures": 0,
		"last_success_at":      now,
		"alerted_at":           nil,
	}).Error; err != nil {
		return false, err
	}
	if !wasAlerted {
		return false, nil
	}
	return s.writeRecovery(ev, now)
}

// writeAlert 给产品所有者与全部成员写失败告警，返回是否有写入。
func (s *PullFailureAlertService) writeAlert(ev PullFailureEvent, row *models.MetricPullFailure, now time.Time, hard bool) bool {
	var product models.Product
	if err := s.db.Select("id", "name", "owner_id", "tenant_id").First(&product, ev.ProductID).Error; err != nil {
		log.Printf("[PULL-ALERT] 读取产品 %d 失败: %v", ev.ProductID, err)
		return false
	}
	recipients, err := productRecipientsFor(s.db, ev.ProductID)
	if err != nil || len(recipients) == 0 {
		return false
	}

	title := pullFailureTitle(ev, product.Name)
	content := pullFailureContent(ev, product.Name, row, hard)
	path := pullFailurePath(ev)
	extra := pullExtraJSON(PullFailureCode, ev, path, map[string]interface{}{
		"consecutive_failures": row.ConsecutiveFailures,
		"hard":                 hard,
	})

	wrote := false
	for _, userID := range recipients {
		msg := &models.Message{
			Type:        models.MessageTypeSystem,
			ReceiverID:  userID,
			Title:       title,
			Content:     content,
			Status:      models.MessageStatusUnread,
			RelatedID:   uintPtr(ev.ProductID),
			RelatedType: PullFailureCode,
			ExtraData:   extra,
			CreatedAt:   now,
		}
		if err := s.messages.CreateMessage(msg); err != nil {
			log.Printf("[PULL-ALERT] 写入系统消息失败（用户 %d，产品 %d）: %v", userID, ev.ProductID, err)
			continue
		}
		wrote = true
	}
	return wrote
}

// writeRecovery 写「已恢复」并把旧失败告警标为已处理。
// 只发给手上还有未读失败告警的人：没被打扰过的成员不该收到恢复通知。
func (s *PullFailureAlertService) writeRecovery(ev PullFailureEvent, now time.Time) (bool, error) {
	var failures []models.Message
	if err := s.db.Where("type = ? AND related_type = ? AND related_id = ? AND status = ?",
		models.MessageTypeSystem, PullFailureCode, ev.ProductID, models.MessageStatusUnread).
		Find(&failures).Error; err != nil {
		return false, err
	}
	openByUser := map[uint][]models.Message{}
	for _, m := range failures {
		if !pullMessageMatches(m.ExtraData, ev.MetricID, ev.Source) {
			continue
		}
		openByUser[m.ReceiverID] = append(openByUser[m.ReceiverID], m)
	}
	if len(openByUser) == 0 {
		return false, nil
	}

	var product models.Product
	if err := s.db.Select("id", "name").First(&product, ev.ProductID).Error; err != nil {
		return false, err
	}
	recipients, err := productRecipientsFor(s.db, ev.ProductID)
	if err != nil || len(recipients) == 0 {
		return false, err
	}

	title := pullRecoveredTitle(ev, product.Name)
	content := fmt.Sprintf("「%s」重新取到数据了，大屏上的数字又活了。\n之前的拉取失败告警已自动标记为已处理。", pullTargetLabel(ev))
	path := pullFailurePath(ev)
	extra := pullExtraJSON(PullRecoveredCode, ev, path, nil)

	wrote := false
	var oldIDs []uint
	for _, userID := range recipients {
		olds, ok := openByUser[userID]
		if !ok {
			continue
		}
		msg := &models.Message{
			Type:        models.MessageTypeSystem,
			ReceiverID:  userID,
			Title:       title,
			Content:     content,
			Status:      models.MessageStatusUnread,
			RelatedID:   uintPtr(ev.ProductID),
			RelatedType: PullRecoveredCode,
			ExtraData:   extra,
			CreatedAt:   now,
		}
		if err := s.messages.CreateMessage(msg); err != nil {
			log.Printf("[PULL-ALERT] 写入恢复消息失败（用户 %d，产品 %d）: %v", userID, ev.ProductID, err)
			continue
		}
		wrote = true
		for _, old := range olds {
			oldIDs = append(oldIDs, old.ID)
		}
	}
	if len(oldIDs) > 0 {
		resolvedExtra := pullExtraJSON(PullFailureCode, ev, path, map[string]interface{}{
			"resolved":    true,
			"resolved_at": now.Format(time.RFC3339),
		})
		if err := s.db.Model(&models.Message{}).Where("id IN ?", oldIDs).
			Updates(map[string]interface{}{
				"status":     models.MessageStatusRead,
				"extra_data": resolvedExtra,
			}).Error; err != nil {
			log.Printf("[PULL-ALERT] 标记旧告警已处理失败（产品 %d）: %v", ev.ProductID, err)
		}
	}
	return wrote, nil
}

// pullFailureTitle / pullFailureContent 只拼中文摘要（站内信没有多语言渲染），
// 与体检 Message 同口径。
func pullFailureTitle(ev PullFailureEvent, productName string) string {
	if ev.Source == models.PullSourceGitHubSync {
		return fmt.Sprintf("「%s」的 GitHub 同步连续失败", productName)
	}
	return fmt.Sprintf("「%s」的数据拉取连续失败", pullTargetLabel(ev))
}

func pullFailureContent(ev PullFailureEvent, productName string, row *models.MetricPullFailure, hard bool) string {
	label := pullTargetLabel(ev)
	reason := "连续失败"
	if hard {
		reason = "数据源明确报错"
	}
	lastErr := row.LastError
	if lastErr == "" {
		lastErr = "未知错误"
	}
	if ev.Source == models.PullSourceGitHubSync {
		return fmt.Sprintf(
			"产品「%s」的 GitHub 仓库 %s %s %d 次，大屏上这些 GitHub 指标停在最后一次成功同步的时刻。\n最近一次错误：%s\n通常是仓库改名/转私有，或 GitHub Token 失效。请到产品编辑页检查仓库地址与 Token。",
			productName, ev.Repo, reason, row.ConsecutiveFailures, lastErr)
	}
	return fmt.Sprintf(
		"「%s」%s %d 次，大屏上的数字停在最后一次成功拉取的时刻。\n最近一次错误：%s\n请到指标编辑页检查接口地址、鉴权与响应字段。",
		label, reason, row.ConsecutiveFailures, lastErr)
}

func pullRecoveredTitle(ev PullFailureEvent, productName string) string {
	if ev.Source == models.PullSourceGitHubSync {
		return fmt.Sprintf("「%s」的 GitHub 同步已恢复", productName)
	}
	return fmt.Sprintf("「%s」的数据拉取已恢复", pullTargetLabel(ev))
}

// pullTargetLabel 是告警里的主语：指标名，或仓库地址（仓库级）。
func pullTargetLabel(ev PullFailureEvent) string {
	if ev.Source == models.PullSourceGitHubSync {
		if ev.Repo != "" {
			return "仓库 " + ev.Repo
		}
		return "GitHub 仓库"
	}
	if ev.MetricName != "" {
		return ev.MetricName
	}
	return fmt.Sprintf("指标 %d", ev.MetricID)
}

// pullFailurePath 是消息里的直达修复入口。
func pullFailurePath(ev PullFailureEvent) string {
	if ev.MetricID == 0 {
		return fmt.Sprintf("/products/%d/edit", ev.ProductID)
	}
	return fmt.Sprintf("/products/%d/metrics/%d/edit", ev.ProductID, ev.MetricID)
}

// pullExtraJSON 拼消息的 extra_data。字段名与 ChannelAlertService 对齐
// （product_id / record_id 之外多 metric_id、source、path），前端统一按此渲染。
func pullExtraJSON(code string, ev PullFailureEvent, path string, extra map[string]interface{}) string {
	payload := map[string]interface{}{
		"code":       code,
		"product_id": ev.ProductID,
		"metric_id":  ev.MetricID,
		"source":     ev.Source,
		"path":       path,
	}
	if ev.Repo != "" {
		payload["repo"] = ev.Repo
	}
	for k, v := range extra {
		payload[k] = v
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	return string(b)
}

// pullMessageMatches 判断一条旧告警是否是这条拉取产生的。
// ExtraData 是 JSON 文本，解析失败按不匹配处理（宁可不闭环，也不误标别人的告警）。
func pullMessageMatches(extra string, metricID uint, source string) bool {
	if extra == "" {
		return false
	}
	var payload struct {
		MetricID uint   `json:"metric_id"`
		Source   string `json:"source"`
	}
	if err := json.Unmarshal([]byte(extra), &payload); err != nil {
		return false
	}
	return payload.MetricID == metricID && payload.Source == source
}

// ReportPullFailureBestEffort / ReportPullSuccessBestEffort 是任务执行器里的统一钩子：
// 告警是锦上添花，任何错误只记日志，绝不影响任务本身的成功/失败判定。
func ReportPullFailureBestEffort(db *gorm.DB, ev PullFailureEvent) {
	if db == nil {
		return
	}
	if _, err := NewPullFailureAlertServiceWithDB(db).ReportFailure(ev); err != nil {
		log.Printf("[PULL-ALERT] 记录拉取失败告警失败（产品 %d，指标 %d）: %v", ev.ProductID, ev.MetricID, err)
	}
}

// ReportPullSuccessBestEffort 成功路径的对应钩子。
func ReportPullSuccessBestEffort(db *gorm.DB, ev PullFailureEvent) {
	if db == nil {
		return
	}
	if _, err := NewPullFailureAlertServiceWithDB(db).ReportSuccess(ev); err != nil {
		log.Printf("[PULL-ALERT] 记录拉取恢复失败（产品 %d，指标 %d）: %v", ev.ProductID, ev.MetricID, err)
	}
}

func errTextOf(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func uintPtr(v uint) *uint { return &v }

// ProductRecipients 复用渠道告警的收件人规则（所有者 + 成员，同租户、未封禁），
// 这样两条告警发到谁是一致的。
func productRecipientsFor(db *gorm.DB, productID uint) ([]uint, error) {
	return NewChannelAlertServiceWithDB(db).productRecipients(productID)
}
