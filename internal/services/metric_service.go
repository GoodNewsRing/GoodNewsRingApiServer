package services

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

type MetricService struct{}

func NewMetricService() *MetricService {
	return &MetricService{}
}

func (s *MetricService) CreateMetric(metric *models.Metric) error {
	// 如果是HTTP API类型的指标，需要处理配置
	if metric.Type == "http_api" {
		if err := s.processHttpApiMetricConfig(metric); err != nil {
			return err
		}
	}

	// 创建指标
	if err := database.DB.Create(metric).Error; err != nil {
		return err
	}

	// 注意：HTTP Pull任务现在由统一的批量任务处理，不再为每个指标单独创建任务

	return nil
}

func (s *MetricService) GetMetricByID(metricID uint) (*models.Metric, error) {
	var metric models.Metric
	if err := database.DB.Preload("Product").Preload("Reports").First(&metric, metricID).Error; err != nil {
		return nil, err
	}
	return &metric, nil
}

func (s *MetricService) GetProductMetrics(productID uint) ([]models.Metric, error) {
	var metrics []models.Metric
	err := database.DB.Preload("Reports").Where("product_id = ?", productID).Find(&metrics).Error
	return metrics, err
}

// GetMetricsByType 根据类型获取指标
func (s *MetricService) GetMetricsByType(metricType string) ([]models.Metric, error) {
	var metrics []models.Metric
	err := database.DB.Where("type = ?", metricType).Find(&metrics).Error
	return metrics, err
}

// GetProductMetricsWithLatestData 获取产品指标及其最新数据
func (s *MetricService) GetProductMetricsWithLatestData(productID uint) ([]models.Metric, error) {
	var metrics []models.Metric

	// 获取产品的所有启用的指标
	err := database.DB.Where("product_id = ? AND enabled = ?", productID, true).Find(&metrics).Error
	if err != nil {
		return nil, err
	}

	// 为每个指标获取最新的报告数据
	for i := range metrics {
		var latestReport models.MetricReport
		err := database.DB.Where("metric_id = ?", metrics[i].ID).
			Order("created_at DESC, id DESC").
			First(&latestReport).Error

		if err == nil {
			// 如果找到了最新报告，将其添加到Reports中
			metrics[i].Reports = []models.MetricReport{latestReport}
		} else {
			// 如果没有找到报告，Reports为空
			metrics[i].Reports = []models.MetricReport{}
		}
	}

	return metrics, nil
}

// alertPlansResult 一次变化的触发求值结果：动作计划 + 可落库的判定摘要。
type alertPlansResult struct {
	Plans   []*models.AlertPlan
	Outcome models.TriggerOutcome
}

// getAlertPlansForMetric 产出该指标本次变化要触发的全部「事件动作计划」。
// 引擎只负责「是否触发」，动作内容由提醒配置决定；新增响应方式只扩动作类型。
//
// 「配了提醒但本次没命中阈值」与「根本没配提醒」是两件事：
//   - 前者说明用户明确表达了「只在满足条件时出声」，必须保持安静，
//     否则阈值形同虚设（此前这里无条件兜底播报，配了 absolute 阈值也会每次都响）。
//   - 后者才是「什么都没配」，用指标名兜底播报，避免大屏完全哑掉。
func (s *MetricService) getAlertPlansForMetric(metric *models.Metric, change, oldValue, newValue float64) alertPlansResult {
	alertService := NewMetricAlertService()
	result := alertPlansResult{}
	alerts, err := alertService.GetAlertsByMetricID(metric.ID)
	if err != nil {
		// 读不到配置时不猜测用户意图，宁可不响也不误响。
		result.Outcome = models.TriggerOutcome{Status: models.TriggerStatusConfigError}
		return result
	}

	ctx := models.AlertActionContext{
		Title: changeTitle(metric.Name, change),
		Body:  changeBody(metric.Name, oldValue, newValue),
	}
	pct := changePercent(oldValue, newValue)
	// 变量只算一次：此前每条命中的提醒都重新查一次 metric + product。
	variables := s.createAlertVariablesForMetric(metric, newValue, change, pct)

	plans := make([]*models.AlertPlan, 0, len(alerts))
	configured := 0
	outcome := models.TriggerOutcome{}
	notMatchedReasons := map[string]models.TriggerReason{}
	suppressedUntil := map[string]time.Time{}
	var milestone float64
	for i := range alerts {
		alert := &alerts[i]
		if !alert.Enabled {
			continue
		}
		configured++
		outcome.Evaluated++

		// 静默期内不产出动作：GitHub 每 5 分钟同步一次，增长提醒会持续触发。
		if alert.InCooldown(time.Now()) {
			outcome.Suppressed = append(outcome.Suppressed, alert.Name)
			if alert.LastTriggeredAt != nil && alert.CooldownMinutes > 0 {
				suppressedUntil[alert.Name] = alert.LastTriggeredAt.Add(
					time.Duration(alert.CooldownMinutes) * time.Minute)
			}
			continue
		}

		triggered, err := alertService.CheckTriggerConditionForMetric(alert.TriggerCondition, newValue, oldValue, metric.TargetValue)
		if err != nil || !triggered {
			outcome.NotMatched = append(outcome.NotMatched, alert.Name)
			// 「未命中」的判定位还不够回答「为什么没响」：把 Evaluate 给出的
			// 具体原因（如「变化量未达阈值」）记下来，事件详情/收件箱用它解释。
			if reason, ok := triggerConditionReason(alert.TriggerCondition, oldValue, newValue, metric.TargetValue); ok {
				notMatchedReasons[alert.Name] = reason
			}
			continue
		}

		plan := &models.AlertPlan{ID: alert.ID, Source: alert.Name}
		// 里程碑 / 目标达成时把「跨过的那个数」注入播报变量，
		// 用户模板里写「突破 ${milestone_value}」就能说成「突破 2,000」而不是「+1」。
		vars := variables
		if ms := alertService.TriggeredMilestone(alert.TriggerCondition, newValue, oldValue, metric.TargetValue); ms > 0 {
			vars.MilestoneValue = ms
			if ms > milestone {
				milestone = ms
			}
		}
		speechText := ""
		if alert.SpeechText != "" {
			speechText = alertService.ReplaceVariables(alert.SpeechText, vars)
		}
		actionCtx := ctx
		actionCtx.SpeechText = speechText
		plan.Append(models.ActionFromAlert(alert, actionCtx)...)
		if plan.HasActions() {
			plans = append(plans, plan)
		}
	}

	if len(plans) > 0 {
		// 只给真正产出了动作的提醒刷新静默期，被抑制的继续沿用旧时间。
		alertService.MarkTriggered(plans, time.Now())
		outcome.Status = models.TriggerStatusFired
		for _, p := range plans {
			if p.Source != "" {
				outcome.Fired = append(outcome.Fired, p.Source)
			}
			outcome.ActionCount += len(p.Actions)
		}
		outcome.Milestone = milestone
		attachOutcomeDetail(&outcome, notMatchedReasons, suppressedUntil)
		result.Plans = plans
		result.Outcome = outcome
		return result
	}

	if configured > 0 {
		// 配了提醒：本次没有命中（或全部处于静默期），保持安静。
		// 状态写清「没命中」还是「被静默期抑制」，事件详情里能直接回答「为什么没响」。
		if len(outcome.Suppressed) > 0 {
			outcome.Status = models.TriggerStatusCooldown
			log.Printf("提醒处于静默期，已抑制: metric=%d", metric.ID)
		} else {
			outcome.Status = models.TriggerStatusNotMatched
		}
		attachOutcomeDetail(&outcome, notMatchedReasons, suppressedUntil)
		result.Outcome = outcome
		return result
	}

	// 没配任何启用的提醒：兜底播报，状态记为 fallback。
	fb := s.fallbackPlans(metric, change)
	if len(fb) > 0 {
		outcome.Status = models.TriggerStatusFallback
		for _, p := range fb {
			outcome.ActionCount += len(p.Actions)
		}
	}
	result.Plans = fb
	result.Outcome = outcome
	return result
}

// attachOutcomeDetail 把「为什么没响」的细节挂到判定摘要上。
// 只写非空 map，避免落库出一个满是 null 的 JSON。
func attachOutcomeDetail(outcome *models.TriggerOutcome, notMatchedReasons map[string]models.TriggerReason, suppressedUntil map[string]time.Time) {
	if len(notMatchedReasons) > 0 {
		outcome.NotMatchedReasons = notMatchedReasons
	}
	if len(suppressedUntil) > 0 {
		outcome.SuppressedUntil = suppressedUntil
	}
}

// triggerConditionReason 取某个提醒对本次变化「没命中」的具体原因。
// 复用 models.TriggerCondition.Evaluate 的同一套判定，避免解释与真实判定漂移。
// 条件非法或类型未知时返回空串（调用方不放原因，只说「未命中」）。
func triggerConditionReason(conditionJSON string, oldValue, newValue, targetValue float64) (models.TriggerReason, bool) {
	if strings.TrimSpace(conditionJSON) == "" {
		return models.TriggerReason{}, false
	}
	var condition models.TriggerCondition
	if err := json.Unmarshal([]byte(conditionJSON), &condition); err != nil {
		return models.TriggerReason{}, false
	}
	if !models.IsTriggerConditionTypeValid(condition.Type) {
		return models.TriggerReason{}, false
	}
	// target 条件要把目标值填进阈值，否则解释会误报「未达阈值」而不说「没设目标」。
	if condition.Type == models.TriggerConditionTypeTarget {
		if targetValue <= 0 {
			return models.TriggerReason{Code: models.ReasonCodeTargetUnset, Text: "指标未设置目标值"}, true
		}
		condition.Threshold = targetValue
	}
	_, reason := condition.EvaluateDetailed(oldValue, newValue)
	return reason, true
}

// fallbackPlans 没配任何提醒时用指标名拼一句兜底播报。
func (s *MetricService) fallbackPlans(metric *models.Metric, change float64) []*models.AlertPlan {
	if metric == nil {
		return nil
	}
	actions := models.FallbackAction(metric.Name, change, defaultVoiceType)
	if len(actions) == 0 {
		return nil
	}
	return []*models.AlertPlan{{Actions: actions}}
}

// changeTitle/changeBody 给通知类动作用的默认文案
func changeTitle(metricName string, change float64) string {
	if change > 0 {
		return metricName + " 增长了 " + models.FormatChange(change)
	}
	return metricName + " 下降了 " + models.FormatChange(-change)
}

func changeBody(metricName string, oldValue, newValue float64) string {
	return metricName + " 从 " + models.FormatChange(oldValue) + " 增长到 " + models.FormatChange(newValue)
}

// defaultVoiceType 兜底播报使用的音色 ID，前端会按语言匹配近似的声音。
const defaultVoiceType = "zh-CN-XiaoxiaoNeural"

// createAlertVariables 创建提醒变量。metricID 版本保留给外部调用；
// 分发链路已在内存里持有 metric，走 createAlertVariablesForMetric 避免重复查询。
func (s *MetricService) createAlertVariables(metricID uint, currentValue, changeValue, changePercent float64) models.AlertVariables {
	var metric models.Metric
	database.DB.Preload("Product").First(&metric, metricID)
	return s.createAlertVariablesForMetric(&metric, currentValue, changeValue, changePercent)
}

// createAlertVariablesForMetric 用已加载的 metric（含 Product）填充播报变量。
func (s *MetricService) createAlertVariablesForMetric(metric *models.Metric, currentValue, changeValue, changePercent float64) models.AlertVariables {
	variables := models.AlertVariables{
		MetricName:    metric.Name,
		ProductName:   "",
		CurrentValue:  currentValue,
		ChangeValue:   changeValue,
		ChangePercent: changePercent,
		Unit:          metric.Unit,
		Timestamp:     time.Now().Format("2006-01-02 15:04:05"),
	}

	// 如果有产品信息，添加产品名称
	if metric.Product.ID != 0 {
		variables.ProductName = metric.Product.Name
	}

	// 如果是GitHub相关指标，尝试从配置中获取仓库名称
	if strings.HasPrefix(metric.Type, "github_") && metric.Config != "" {
		// 尝试解析配置中的仓库信息
		var config map[string]interface{}
		if err := json.Unmarshal([]byte(metric.Config), &config); err == nil {
			if repoName, ok := config["repo_name"].(string); ok && repoName != "" {
				variables.RepoName = repoName
			} else if repoURL, ok := config["repo_url"].(string); ok && repoURL != "" {
				// 从URL中提取仓库名称
				if strings.Contains(repoURL, "github.com/") {
					parts := strings.Split(repoURL, "github.com/")
					if len(parts) > 1 {
						variables.RepoName = strings.TrimSuffix(parts[1], ".git")
					}
				}
			}
		}
	}

	return variables
}

func (s *MetricService) ReportMetric(report *models.MetricReport) error {
	// 同一指标的「查上一条 → 写本条 → 算变化 → 分发」必须串行。
	// 否则两条并发上报（例如 GitHub webhook 与定时同步撞上）会读到同一条旧报告，
	// 得到相同的变化量，同一进度增长被响应两次。锁只覆盖内存临界区，
	// 单实例内即可保证顺序；多实例部署不构成问题（生产为单容器）。
	m := metricReportKeyMutex(report.MetricID)
	m.Lock()
	defer m.Unlock()

	// 获取上一次的报告来计算变化量。
	// 用 created_at + id 双键排序：MySQL 的 DATETIME 只到秒级，同一秒内的两条上报
	// 仅按 created_at 排序结果不确定，可能把「刚写入的那条」当成旧值，变化量算成 0。
	var lastReport models.MetricReport
	if err := database.DB.Where("metric_id = ?", report.MetricID).
		Order("created_at DESC, id DESC").First(&lastReport).Error; err == nil {
		report.Change = report.Value - lastReport.Value
	} else {
		report.Change = 0
	}

	// 保存到数据库
	if err := database.DB.Create(report).Error; err != nil {
		return err
	}

	// 获取指标信息用于事件分发与WebSocket通知
	var metric models.Metric
	if err := database.DB.First(&metric, report.MetricID).Error; err != nil {
		// 如果获取指标信息失败，仍然返回成功（数据已保存）
		return nil
	}

	s.dispatchReport(&metric, report)
	return nil
}

// metricReportKeyMutex 返回按指标 ID 分片的互斥锁（16384 个分片，避免 map 无限增长）。
var metricReportLocks = make([]sync.Mutex, 16384)

func metricReportKeyMutex(metricID uint) *sync.Mutex {
	return &metricReportLocks[metricID%uint(len(metricReportLocks))]
}

// reportUserIDForProduct 返回系统上报（定时同步 / HTTP 拉取 / Push webhook）应记在谁名下。
//
// 历史上这些路径把 user_id 写死成 1，但建库时 1 号用户通常是 Guest（游客）。
// 「游客数据重置任务」按 user_id 清理上报，于是每天零点都会删掉真实产品的历史曲线
// （2026-12-18 线上实测删掉了 107 条真实数据，所有拉取指标的趋势从此为空）。
// 记到产品 owner 名下，归属与租户语义都正确；查到产品失败时才退回历史行为。
func ReportUserIDForProduct(productID uint) uint {
	if productID == 0 {
		return 1
	}
	var product models.Product
	if err := database.DB.Select("owner_id").Where("id = ?", productID).First(&product).Error; err != nil || product.OwnerID == 0 {
		return 1
	}
	return product.OwnerID
}

// DispatchMetricReport 在报告已经落库的前提下，按产品当前配置分发「事件 → 动作」。
// GitHub webhook 等已经自己写库的入口用它复用同一条链路，避免各写一套
// 「查找指标 → 建事件 → 广播 → 通知」的重复实现。
func (s *MetricService) DispatchMetricReport(metric *models.Metric, report *models.MetricReport) {
	if metric == nil || report == nil {
		return
	}
	s.dispatchReport(metric, report)
}

// dispatchReport 上报后的统一分发：建档事件、广播指标更新、扇出外部通知。
func (s *MetricService) dispatchReport(metric *models.Metric, report *models.MetricReport) {
	// 指标被禁用后不再产生事件与通知，只有原始数据继续入库。
	if !metric.Enabled {
		return
	}

	// 播报模板里的 ${product_name} 需要产品名；调用方（GitHub webhook / 手动同步）
	// 传来的 metric 不一定带关联产品，这里按需补一次，避免每条提醒各查一次。
	if metric.Product.ID == 0 {
		var product models.Product
		if err := database.DB.First(&product, metric.ProductID).Error; err == nil {
			metric.Product = product
		}
	}

	oldValue := report.Value - report.Change

	// 记下本次事件 id：外部通知扇出是异步的，「被夜间勿扰推迟」的结论晚到，
	// 要按事件 id 回写（见文件末尾 quietHoursSink）。
	var eventID uint

	// 指标变化时建大屏事件并携带动作。
	if report.Change != 0 {
		eventType := models.EventTypeMetricUpdate
		if report.Change > 0 {
			eventType = models.EventTypeMetricIncrease
		} else {
			eventType = models.EventTypeMetricDecrease
		}

		// 命中本指标的提醒配置。全部命中项都会下发，前端按顺序播放；
		// 一条都没配时用指标名拼一句兜底播报，避免大屏完全哑掉；配了但未命中则保持安静。
		// Outcome 一并落库：事件详情要能解释「这次为什么响 / 为什么没响」。
		result := s.getAlertPlansForMetric(metric, report.Change, oldValue, report.Value)
		created, err := NewScreenEventService().CreateScreenEventRecord(
			metric.ProductID,
			report.MetricID,
			eventType,
			metric.Name,
			oldValue,
			report.Value,
			report.Change,
			result.Plans,
			&result.Outcome,
		)
		if err != nil {
			// 记录错误但不影响主流程
			log.Printf("创建screen event失败: %v", err)
		} else {
			eventID = created.ID
		}
	}

	// 发送WebSocket通知。这里只发指标数据本身：动作（声音/语音/视觉/通知）
	// 已随上面的 screen_event 下发，前端若在 metric_update 上再播一次，
	// 同一次变化会响两遍。
	if GlobalWebSocketBroadcaster != nil {
		updateMsg := map[string]interface{}{
			"type":           "metric_update",
			"metric_id":      report.MetricID,
			"product_id":     metric.ProductID,
			"metric_name":    metric.Name,
			"old_value":      oldValue,
			"new_value":      report.Value,
			"change":         report.Change,
			"change_percent": changePercent(oldValue, report.Value),
			"message":        report.Message,
			"timestamp":      report.CreatedAt,
		}

		GlobalWebSocketBroadcaster(metric.ProductID, updateMsg)
	}

	// 发送外部通知（如果有变化）。异步执行，避免渠道超时阻塞上报请求；
	// 失败由 retry_worker 兜底重试。
	//
	// 但「命中却因夜间勿扰被推迟」这个结论要写进事件表（status=quiet_hours），
	// 否则用户早上收到的补发消息在自己的事件页里查无此条。扇出是异步的，
	// 结论晚到，所以先建好 sink 再起 goroutine，由回调按事件 id 回写。
	// 等待有上限：渠道慢时宁可少一句解释，也不让上报接口被拖住。
	if report.Change != 0 {
		if eventID != 0 {
			sink := newQuietHoursSink(NewScreenEventService())
			SendMetricChangeNotificationsAsync(*metric, report, sink.Report)
			sink.Listen(eventID)
		} else {
			SendMetricChangeNotificationsAsync(*metric, report, nil)
		}
	}
}

// 事件判定的回调等待上限：外部渠道慢时不能把上报接口拖住，超时就放行——
// 拿不到结论时事件表保留原有判定，宁可少说一句，也不让上报超时。
const quietHoursOutcomeWait = 3 * time.Second

// newQuietHoursSink 为一次上报建「扇出结论 → 事件表」的桥。
//
// 通道在构造时就建好（缓冲 1，不会卡住后台 goroutine）；回调与等待方各持一端，
// 因此两侧都必须并发安全。等待方自带超时，最坏情况只是少一句解释。
func newQuietHoursSink(events *ScreenEventService) *quietHoursSink {
	return &quietHoursSink{events: events, ch: make(chan *QuietHoursHold, 1)}
}

// quietHoursSink 收集一个指标变化在所有渠道上的勿扰结论，并回写事件表。
type quietHoursSink struct {
	events *ScreenEventService
	ch     chan *QuietHoursHold
	once   sync.Once
}

// Report 是给扇出的 hook：把本次推迟的渠道汇总送回来。没有推迟时 hold 为 nil。
func (s *quietHoursSink) Report(hold *QuietHoursHold) {
	if s == nil || s.ch == nil {
		return
	}
	select {
	case s.ch <- hold:
	default:
	}
}

// Listen 等异步扇出的结论并在拿到勿扰推迟时回写事件，超时直接返回。
func (s *quietHoursSink) Listen(eventID uint) {
	if s == nil || s.ch == nil || eventID == 0 {
		return
	}
	var hold *QuietHoursHold
	select {
	case hold = <-s.ch:
	case <-time.After(quietHoursOutcomeWait):
		return
	}
	s.once.Do(func() { s.writeBack(eventID, hold) })
}

func (s *quietHoursSink) writeBack(eventID uint, hold *QuietHoursHold) {
	if hold == nil || len(hold.Channels) == 0 {
		return
	}
	outcome := &models.TriggerOutcome{
		Status:             models.TriggerStatusQuietHours,
		Evaluated:          len(hold.Channels),
		QuietHoursChannels: hold.Channels,
	}
	if !hold.ResumeAt.IsZero() {
		resume := hold.ResumeAt
		outcome.ResumeAt = &resume
	}
	if err := s.events.UpdateEventTriggerDetail(eventID, outcome); err != nil {
		log.Printf("回写勿扰判定失败 (事件ID: %d): %v", eventID, err)
	}
}

// changePercent 变化百分比，基准为 0 而新值有增长时按 100 处理，供前端展示。
func changePercent(oldValue, newValue float64) float64 {
	if oldValue == 0 {
		if newValue > 0 {
			return 100
		}
		return 0
	}
	return ((newValue - oldValue) / oldValue) * 100
}

func (s *MetricService) GetMetricHistory(metricID uint, days int) ([]models.MetricReport, error) {
	var reports []models.MetricReport
	startDate := time.Now().AddDate(0, 0, -days)

	err := database.DB.Where("metric_id = ? AND created_at >= ?", metricID, startDate).
		Order("created_at ASC").
		Find(&reports).Error

	return reports, err
}

func (s *MetricService) GetProductMetricsHistory(productID uint, days int) (map[uint][]models.MetricReport, error) {
	// 获取产品的所有指标
	metrics, err := s.GetProductMetrics(productID)
	if err != nil {
		return nil, err
	}

	history := make(map[uint][]models.MetricReport)
	startDate := time.Now().AddDate(0, 0, -days)

	for _, metric := range metrics {
		var reports []models.MetricReport
		err := database.DB.Where("metric_id = ? AND created_at >= ?", metric.ID, startDate).
			Order("created_at ASC").
			Find(&reports).Error
		if err != nil {
			return nil, err
		}
		history[metric.ID] = reports
	}

	return history, nil
}

// UpdateMetric 更新指标信息。
//
// 用**全量字段**更新而不是 model.Updates：后者只写非零值，导致「把目标值/目标日期
// 清空」永远存不进去（0 与 nil 都是零值），而「清空目标」是用户会真实做的操作。
func (s *MetricService) UpdateMetric(metricID uint, metric *models.Metric) error {
	var oldMetric models.Metric
	if err := database.DB.First(&oldMetric, metricID).Error; err != nil {
		return err
	}

	updates := map[string]interface{}{
		"name":         metric.Name,
		"description":  metric.Description,
		"type":         metric.Type,
		"unit":         metric.Unit,
		"audio_file":   metric.AudioFile,
		"enabled":      metric.Enabled,
		"config":       metric.Config,
		"target_value": metric.TargetValue,
		"target_date":  metric.TargetDate,
	}
	if err := database.DB.Model(&models.Metric{}).Where("id = ?", metricID).Updates(updates).Error; err != nil {
		return err
	}
	return nil
}

// DeleteMetric 删除指标（软删除）
func (s *MetricService) DeleteMetric(metricID uint) error {
	// 获取指标信息
	var metric models.Metric
	if err := database.DB.First(&metric, metricID).Error; err != nil {
		return err
	}

	// 注意：HTTP Pull任务现在由统一的批量任务处理，不再为每个指标单独管理任务

	// 在同一事务里连带软删除该指标的提醒：只删指标会把提醒留成孤儿，
	// 它们还挂在已不存在的 metric_id 上，产品页的提醒计数与清理脚本都会看到它们。
	tx := database.DB.Begin()
	if err := tx.Where("metric_id = ?", metricID).Delete(&models.MetricAlert{}).Error; err != nil {
		tx.Rollback()
		return err
	}
	if err := tx.Delete(&models.Metric{}, metricID).Error; err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit().Error
}

// ToggleMetricStatus 切换指标状态（启用/禁用）
func (s *MetricService) ToggleMetricStatus(metricID uint, enabled bool) error {
	return database.DB.Model(&models.Metric{}).Where("id = ?", metricID).Update("enabled", enabled).Error
}

// GetUserActiveMetricsCount 获取用户的活跃指标数量（有数据上报的指标）
func (s *MetricService) GetUserActiveMetricsCount(userID uint) (int, error) {
	var count int64

	// 获取用户参与的所有产品ID。
	// 必须显式过滤 products.deleted_at（与 product_members.deleted_at）：
	// GORM 的软删只作用于 Find 的根模型，JOIN 进来的成员表与 owner_id 判断
	// 都不受保护，少了这一条，已删产品的上报会继续被计入统计。
	var productIDs []uint
	err := database.DB.Model(&models.Product{}).
		Select("products.id").
		Joins("LEFT JOIN product_members ON products.id = product_members.product_id AND product_members.deleted_at IS NULL").
		Where("product_members.user_id = ? OR products.owner_id = ?", userID, userID).
		Where("products.deleted_at IS NULL").
		Group("products.id").
		Pluck("id", &productIDs).Error

	if err != nil {
		return 0, err
	}

	if len(productIDs) == 0 {
		return 0, nil
	}

	// 统计这些产品中有数据上报的指标数量
	err = database.DB.Model(&models.Metric{}).
		Joins("INNER JOIN metric_reports ON metrics.id = metric_reports.metric_id").
		Where("metrics.product_id IN ?", productIDs).
		Group("metrics.id").
		Count(&count).Error

	return int(count), err
}

// GetUserMonthlyGrowth 获取用户的本月增长百分比
func (s *MetricService) GetUserMonthlyGrowth(userID uint) (float64, error) {
	// 获取用户参与的所有产品ID。
	// 必须显式过滤 products.deleted_at（与 product_members.deleted_at）：
	// GORM 的软删只作用于 Find 的根模型，JOIN 进来的成员表与 owner_id 判断
	// 都不受保护，少了这一条，已删产品的上报会继续被计入统计。
	var productIDs []uint
	err := database.DB.Model(&models.Product{}).
		Select("products.id").
		Joins("LEFT JOIN product_members ON products.id = product_members.product_id AND product_members.deleted_at IS NULL").
		Where("product_members.user_id = ? OR products.owner_id = ?", userID, userID).
		Where("products.deleted_at IS NULL").
		Group("products.id").
		Pluck("id", &productIDs).Error

	if err != nil {
		return 0, err
	}

	if len(productIDs) == 0 {
		return 0, nil
	}

	// 计算本月和上月的指标总值
	now := time.Now()
	thisMonthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	lastMonthStart := thisMonthStart.AddDate(0, -1, 0)

	// 本月的指标总值
	var thisMonthSum float64
	err = database.DB.Model(&models.MetricReport{}).
		Where("product_id IN ? AND created_at >= ?", productIDs, thisMonthStart).
		Select("COALESCE(SUM(value), 0)").
		Scan(&thisMonthSum).Error

	if err != nil {
		return 0, err
	}

	// 上月的指标总值
	var lastMonthSum float64
	err = database.DB.Model(&models.MetricReport{}).
		Where("product_id IN ? AND created_at >= ? AND created_at < ?", productIDs, lastMonthStart, thisMonthStart).
		Select("COALESCE(SUM(value), 0)").
		Scan(&lastMonthSum).Error

	if err != nil {
		return 0, err
	}

	// 计算增长百分比
	if lastMonthSum == 0 {
		if thisMonthSum > 0 {
			return 100.0, nil // 从0增长到有值，返回100%
		}
		return 0, nil
	}

	growth := ((thisMonthSum - lastMonthSum) / lastMonthSum) * 100
	return growth, nil
}

// GetUserRecentMetrics 获取用户最近创建的指标
func (s *MetricService) GetUserRecentMetrics(userID uint, limit int) ([]models.Metric, error) {
	var metrics []models.Metric

	// 获取用户参与的所有产品ID。
	// 必须显式过滤 products.deleted_at（与 product_members.deleted_at）：
	// GORM 的软删只作用于 Find 的根模型，JOIN 进来的成员表与 owner_id 判断
	// 都不受保护，少了这一条，已删产品的上报会继续被计入统计。
	var productIDs []uint
	err := database.DB.Model(&models.Product{}).
		Select("products.id").
		Joins("LEFT JOIN product_members ON products.id = product_members.product_id AND product_members.deleted_at IS NULL").
		Where("product_members.user_id = ? OR products.owner_id = ?", userID, userID).
		Where("products.deleted_at IS NULL").
		Group("products.id").
		Pluck("id", &productIDs).Error

	if err != nil {
		return metrics, err
	}

	if len(productIDs) == 0 {
		return metrics, nil
	}

	err = database.DB.Preload("Product").
		Where("product_id IN ?", productIDs).
		Order("created_at DESC").
		Limit(limit).
		Find(&metrics).Error

	return metrics, err
}

// GetUserRecentReports 获取用户最近的指标报告
func (s *MetricService) GetUserRecentReports(userID uint, limit int) ([]models.MetricReport, error) {
	var reports []models.MetricReport

	err := database.DB.Preload("Metric").Preload("Metric.Product").
		Where("user_id = ?", userID).
		Order("created_at DESC").
		Limit(limit).
		Find(&reports).Error

	return reports, err
}

// processHttpApiMetricConfig 处理HTTP API指标的配置
func (s *MetricService) processHttpApiMetricConfig(metric *models.Metric) error {
	if metric.Config == "" {
		return nil
	}

	// 解析配置JSON
	var metricConfig map[string]interface{}
	if err := json.Unmarshal([]byte(metric.Config), &metricConfig); err != nil {
		return fmt.Errorf("invalid config JSON: %v", err)
	}

	// 检查是否是推送模式
	mode, exists := metricConfig["mode"]
	if !exists || mode != "push" {
		// 拉取模式：在保存时先做一次 SSRF 校验，尽早拒绝内网/本机地址，
		// 而不是等到定时拉取时才发现（拉取路径本身也会再校验一次）。
		if mode == "pull" {
			if apiURL, ok := metricConfig["apiUrl"].(string); ok && apiURL != "" {
				if err := validatePullURL(apiURL); err != nil {
					return fmt.Errorf("无效的拉取地址: %v", err)
				}
			}
		}
		return nil // 不是推送模式，不需要处理
	}

	// 生成webhook URL和认证令牌
	webhookToken, err := s.generateSecureToken()
	if err != nil {
		return fmt.Errorf("failed to generate webhook token: %v", err)
	}

	authToken, err := s.generateSecureToken()
	if err != nil {
		return fmt.Errorf("failed to generate auth token: %v", err)
	}

	// 构建webhook URL。
	// 这里是 service 层，可能在单元测试等没有加载配置的场景被调用；
	// config.AppConfig 为 nil 时直接解引用会 panic，退回到服务默认端口。
	//
	// 对外地址优先用显式配置的 PUBLIC_BASE_URL：生产环境后端域名（gnr-api.*）
	// 与前端域名不同，场景结果卡与指标详情里的 cURL 必须是用户真能调通的地址。
	// 未配置时才按本机端口拼（本地开发可用）。
	webhookURL := ""
	if config.AppConfig != nil {
		if base := strings.TrimRight(strings.TrimSpace(config.AppConfig.PublicBaseURL), "/"); base != "" {
			webhookURL = fmt.Sprintf("%s/api/webhooks/metrics/%s", base, webhookToken)
		}
	}
	if webhookURL == "" {
		serverPort := 58306
		if config.AppConfig != nil && config.AppConfig.ServerPort > 0 {
			serverPort = config.AppConfig.ServerPort
		}
		webhookURL = fmt.Sprintf("http://localhost:%d/api/webhooks/metrics/%s", serverPort, webhookToken)
	}

	// 更新配置
	metricConfig["webhookUrl"] = webhookURL
	metricConfig["authToken"] = authToken
	metricConfig["webhookToken"] = webhookToken // 用于URL路径

	// 将更新后的配置转换回JSON
	updatedConfigBytes, err := json.Marshal(metricConfig)
	if err != nil {
		return fmt.Errorf("failed to marshal updated config: %v", err)
	}

	metric.Config = string(updatedConfigBytes)
	return nil
}

// generateSecureToken 生成安全的随机令牌
func (s *MetricService) generateSecureToken() (string, error) {
	bytes := make([]byte, 32) // 256位
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

// sendMetricChangeNotifications 发送指标变更通知（已废弃，保留用于兼容）
// 新代码应使用 SendMetricChangeNotifications 函数（在 notification_evaluator.go 中）
// 该函数支持触发条件、静默期、重试机制等增强功能
func (s *MetricService) sendMetricChangeNotifications(metric models.Metric, report *models.MetricReport) {
	// 调用新的通知评估器
	SendMetricChangeNotifications(metric, report, nil)
}

// 注意：以下方法已废弃，HTTP Pull任务现在由统一的批量任务处理
// 保留这些方法的注释以便理解旧的实现方式
