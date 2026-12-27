package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// testPlatformClient 是 services 包内的测试桩，语义对齐 handlers（含归属校验）。
//
// 为什么需要它：生产装配的是 httpPlatformClient（真的把请求发给 API 中间件）。
// handlers 包已有一组「真 gin 路由 + 真 JWT」的端到端用例验证凭证隔离；
// 这里只验证「工具参数 → 平台操作」的映射与预检，不重复证明一次中间件。
//
// 它同样执行归属校验（owner/member），所以越权用例在它上面依然会被拒——
// 也就是说桩不会把安全问题掩盖掉。
type testPlatformClient struct {
	user models.User
}

func newTestPlatformClient(user models.User) *testPlatformClient {
	return &testPlatformClient{user: user}
}

// productOwned 校验「是否可写产品」：成员或所有者，且同租户（复用服务层判定）。
func (t *testPlatformClient) writableProduct(productID uint) error {
	svc := NewProductService()
	if !svc.IsUserProductOwner(productID, t.user.ID) && !svc.IsUserProductMember(productID, t.user.ID) {
		return errors.New("无权访问该产品")
	}
	return nil
}

func (t *testPlatformClient) ownerOnlyProduct(productID uint) error {
	if !NewProductService().IsUserProductOwner(productID, t.user.ID) {
		return errors.New("只有产品所有者可以修改产品")
	}
	return nil
}

func (t *testPlatformClient) writableMetric(metricID uint) error {
	var metric models.Metric
	if err := database.DB.Select("id", "product_id").First(&metric, metricID).Error; err != nil {
		return errors.New("指标不存在")
	}
	return t.writableProduct(metric.ProductID)
}

// ---- platformClient 实现 ----

func (t *testPlatformClient) listProducts() ([]map[string]interface{}, error) {
	products, err := NewProductService().GetUserProducts(t.user.ID)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]interface{}, 0, len(products))
	for _, p := range products {
		out = append(out, map[string]interface{}{
			"id": p.ID, "name": p.Name, "github_repo": p.GithubRepo,
			"metrics": len(p.Metrics),
		})
	}
	return out, nil
}

func (t *testPlatformClient) getProduct(productID uint) (map[string]interface{}, error) {
	if err := t.writableProduct(productID); err != nil {
		return nil, err
	}
	product, err := NewProductService().GetProductByID(productID)
	if err != nil {
		return nil, errors.New("产品不存在")
	}
	metrics := make([]interface{}, 0, len(product.Metrics))
	for _, m := range product.Metrics {
		metrics = append(metrics, map[string]interface{}{
			"id": m.ID, "name": m.Name, "type": m.Type, "enabled": m.Enabled,
			"config": m.Config,
		})
	}
	return map[string]interface{}{
		"id": product.ID, "name": product.Name, "description": product.Description,
		"github_repo": product.GithubRepo, "homepage_url": product.HomepageURL,
		"metrics": metrics,
	}, nil
}

// ---- 只读上下文工具：与真实网关同语义（只读 + 归属校验），
// 生产由 /api 中间件裁决，桩在这里用服务层判定，保证越权用例不被桩掩盖。 ----

func (t *testPlatformClient) listAlerts(metricID uint) ([]map[string]interface{}, error) {
	if err := t.writableMetric(metricID); err != nil {
		return nil, err
	}
	alerts, err := NewMetricAlertService().GetAlertsByMetricID(metricID)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]interface{}, 0, len(alerts))
	for _, a := range alerts {
		out = append(out, map[string]interface{}{
			"id": a.ID, "name": a.Name, "alert_type": a.AlertType,
			"enabled": a.Enabled, "trigger_condition": a.TriggerCondition,
			"cooldown_minutes": a.CooldownMinutes,
		})
	}
	return out, nil
}

func (t *testPlatformClient) listNotifications(productID uint) (map[string]interface{}, error) {
	if err := t.writableProduct(productID); err != nil {
		return nil, err
	}
	notifications, err := NewProductNotificationService().GetProductNotifications(productID, t.user.ID)
	if err != nil {
		return nil, err
	}
	list := make([]interface{}, 0, len(notifications))
	ids := make([]uint, 0, len(notifications))
	for _, n := range notifications {
		// 与真实接口一致：返回结构里不带 config（凭据不出服务端）。
		list = append(list, map[string]interface{}{
			"id": n.ID, "name": n.Name, "type": string(n.Type),
			"metric_id": n.MetricID, "trigger_type": n.TriggerType,
			"enabled": n.Enabled,
		})
		ids = append(ids, n.ID)
	}
	availability := map[string]interface{}{}
	for id, stat := range NewNotificationRecordService().GetAvailabilityForConfigs(ids) {
		if stat == nil {
			continue
		}
		availability[fmt.Sprintf("%d", id)] = map[string]interface{}{
			"availability": stat.Availability,
		}
	}
	return map[string]interface{}{
		"notifications": list,
		"availability":  availability,
	}, nil
}

func (t *testPlatformClient) listRecentEvents(productID uint, limit int) ([]map[string]interface{}, error) {
	if err := t.writableProduct(productID); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	events, err := NewScreenEventService().GetRecentEvents(productID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]interface{}, 0, len(events))
	for _, e := range events {
		out = append(out, map[string]interface{}{
			"id": e.ID, "metric_name": e.Title, "event_type": e.EventType,
			"change": e.Change, "created_at": e.CreatedAt, "trigger_detail": e.TriggerDetail,
		})
	}
	return out, nil
}

func (t *testPlatformClient) getMetricHistory(metricID uint) ([]map[string]interface{}, error) {
	if err := t.writableMetric(metricID); err != nil {
		return nil, err
	}
	reports, err := NewMetricService().GetMetricHistory(metricID, 30)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]interface{}, 0, len(reports))
	for _, r := range reports {
		out = append(out, map[string]interface{}{
			"id": r.ID, "value": r.Value, "change": r.Change, "created_at": r.CreatedAt,
		})
	}
	return out, nil
}

func (t *testPlatformClient) getEvent(eventID uint) (map[string]interface{}, error) {
	event, err := NewScreenEventService().GetEventByID(eventID)
	if err != nil {
		return nil, errors.New("事件不存在")
	}
	if err := t.writableProduct(event.ProductID); err != nil {
		return nil, errors.New("无权访问该事件")
	}
	return map[string]interface{}{
		"id": event.ID, "product_id": event.ProductID, "metric_id": event.MetricID,
		"title": event.Title, "event_type": event.EventType,
		"old_value": event.OldValue, "new_value": event.NewValue, "change": event.Change,
		"created_at": event.CreatedAt, "trigger_name": event.TriggerName,
		"trigger_detail": event.TriggerDetail,
	}, nil
}

// getWorkbenchOverview 桩：按当前用户归属重算战报/周对比，与真实网关语义一致。
// 真实网关走 /api/workbench/overview（归属由中间件裁决），桩这里复用服务层
// 的 GetUserProducts，保证「跨用户看不到别人战报」的用例不被桩掩盖。
func (t *testPlatformClient) getWorkbenchOverview() (map[string]interface{}, error) {
	productIDs, err := t.ownedProductIDs()
	if err != nil {
		return nil, err
	}
	out := map[string]interface{}{}
	if story := NewTodayStoryService().BuildTodayStory(productIDs, time.Now()); story != nil {
		out["today_story"] = asMap(story)
	}
	if compare := NewWeeklyCompareService().BuildWeekCompare(productIDs, time.Now()); compare != nil {
		out["week_compare"] = asMap(compare)
	}
	// 动量与今日建议：与真实网关一样，用首页同一批服务计算后回填，
	// 让「上下文里有动量/建议事实」的用例走的是真实口径而不是手写 map。
	if momentum := NewMomentumService().BuildMomentum(productIDs, time.Now()); momentum != nil {
		out["momentum"] = asMap(momentum)
	}
	if advice := NewAdviceService().BuildToday(t.user.ID, time.Now()); advice != nil {
		out["advice_today"] = asMap(advice)
	}
	return out, nil
}

// asMap 把服务层结构体转成与真实接口一致的 map（经一次 JSON 往返，
// 保证字段名/零值与线上响应同形，避免桩比真实实现"更宽容"）。
func asMap(v interface{}) map[string]interface{} {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out map[string]interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

// ownedProductIDs 当前用户可访问的产品 ID（与 GetUserProducts 同一归属口径）。
func (t *testPlatformClient) ownedProductIDs() ([]uint, error) {
	products, err := NewProductService().GetUserProducts(t.user.ID)
	if err != nil {
		return nil, err
	}
	ids := make([]uint, 0, len(products))
	for _, p := range products {
		ids = append(ids, p.ID)
	}
	return ids, nil
}

func (t *testPlatformClient) createMetric(productID uint, payload map[string]interface{}) (map[string]interface{}, error) {
	if err := t.writableProduct(productID); err != nil {
		return nil, err
	}
	metric := models.Metric{
		ProductID:   productID,
		Name:        stringOf(payload["name"]),
		Type:        stringOf(payload["type"]),
		Unit:        stringOf(payload["unit"]),
		Description: stringOf(payload["description"]),
		Enabled:     true,
		Config:      stringOf(payload["config"]),
	}
	if err := NewMetricService().CreateMetric(&metric); err != nil {
		return nil, err
	}
	return map[string]interface{}{
		"id": metric.ID, "name": metric.Name, "type": metric.Type, "config": metric.Config,
	}, nil
}

func (t *testPlatformClient) updateProduct(productID uint, payload map[string]interface{}) (map[string]interface{}, error) {
	if err := t.ownerOnlyProduct(productID); err != nil {
		return nil, err
	}
	if err := NewProductService().UpdateProduct(productID,
		stringOf(payload["name"]), stringOf(payload["description"]),
		stringOf(payload["github_repo"]), stringOf(payload["homepage_url"])); err != nil {
		return nil, err
	}
	return map[string]interface{}{"id": productID, "name": payload["name"]}, nil
}

func (t *testPlatformClient) createAlert(metricID uint, payload map[string]interface{}) (map[string]interface{}, error) {
	if err := t.writableMetric(metricID); err != nil {
		return nil, err
	}
	alert := &models.MetricAlert{
		MetricID:         metricID,
		Name:             stringOf(payload["name"]),
		AlertType:        stringOf(payload["alert_type"]),
		Enabled:          boolOf(payload["enabled"]),
		TriggerCondition: stringOf(payload["trigger_condition"]),
		SpeechText:       stringOf(payload["speech_text"]),
		AudioFile:        stringOf(payload["audio_file"]),
		AudioType:        stringOf(payload["audio_type"]),
		VoiceType:        stringOf(payload["voice_type"]),
		CooldownMinutes:  intOf(payload["cooldown_minutes"]),
	}
	if err := NewMetricAlertService().CreateAlert(alert); err != nil {
		return nil, err
	}
	return map[string]interface{}{"id": alert.ID, "name": alert.Name}, nil
}

func (t *testPlatformClient) getAlert(alertID uint) (map[string]interface{}, error) {
	alert, err := NewMetricAlertService().GetAlertByID(alertID)
	if err != nil {
		return nil, errors.New("提醒不存在")
	}
	if err := t.writableMetric(alert.MetricID); err != nil {
		return nil, errors.New("无权访问该提醒")
	}
	return map[string]interface{}{
		"id": alert.ID, "name": alert.Name, "alert_type": alert.AlertType,
		"enabled": alert.Enabled, "trigger_condition": alert.TriggerCondition,
		"speech_text": alert.SpeechText, "audio_file": alert.AudioFile,
		"audio_type": alert.AudioType, "voice_type": alert.VoiceType,
		"cooldown_minutes": alert.CooldownMinutes,
	}, nil
}

func (t *testPlatformClient) updateAlert(alertID uint, payload map[string]interface{}) (map[string]interface{}, error) {
	existing, err := NewMetricAlertService().GetAlertByID(alertID)
	if err != nil {
		return nil, errors.New("提醒不存在")
	}
	if err := t.writableMetric(existing.MetricID); err != nil {
		return nil, errors.New("无权访问该提醒")
	}
	alert := *existing
	alert.Name = stringOf(payload["name"])
	alert.AlertType = stringOf(payload["alert_type"])
	alert.Enabled = boolOf(payload["enabled"])
	alert.TriggerCondition = stringOf(payload["trigger_condition"])
	alert.SpeechText = stringOf(payload["speech_text"])
	alert.AudioFile = stringOf(payload["audio_file"])
	alert.AudioType = stringOf(payload["audio_type"])
	alert.VoiceType = stringOf(payload["voice_type"])
	alert.CooldownMinutes = intOf(payload["cooldown_minutes"])
	if err := NewMetricAlertService().UpdateAlert(alertID, &alert); err != nil {
		return nil, err
	}
	return map[string]interface{}{"id": alertID, "name": alert.Name}, nil
}

func (t *testPlatformClient) createNotification(productID uint, payload map[string]interface{}) (map[string]interface{}, error) {
	if err := t.writableProduct(productID); err != nil {
		return nil, err
	}
	var metricID *uint
	if v, ok := payload["metric_id"].(*uint); ok && v != nil && *v != 0 {
		id := *v
		if !metricBelongsToProduct(id, productID) {
			return nil, errors.New("绑定的指标不属于该产品")
		}
		metricID = &id
	}
	cfg := "{}"
	switch v := payload["config"].(type) {
	case json.RawMessage:
		cfg = string(v)
	case []byte:
		cfg = string(v)
	case string:
		cfg = v
	case map[string]interface{}:
		b, _ := json.Marshal(v)
		cfg = string(b)
	}
	if cfg == "" || cfg == "null" || cfg == "{}" {
		return nil, errors.New("通知渠道配置为空：请让用户在通知表单里填写 Webhook / Token / SendKey 等凭据")
	}
	notification := &models.ProductNotification{
		ProductID:        productID,
		Name:             stringOf(payload["name"]),
		Type:             models.NotificationType(stringOf(payload["type"])),
		Enabled:          true,
		Config:           cfg,
		MetricID:         metricID,
		TriggerType:      stringOf(payload["trigger_type"]),
		TriggerThreshold: floatOf(payload["trigger_threshold"]),
		CooldownMinutes:  intOf(payload["cooldown_minutes"]),
		MaxRetries:       3,
		RetryInterval:    30,
	}
	if err := NewProductNotificationService().CreateNotification(notification, t.user.ID); err != nil {
		return nil, err
	}
	return map[string]interface{}{"id": notification.ID, "name": notification.Name}, nil
}

func (t *testPlatformClient) testNotification(notificationID uint) (map[string]interface{}, error) {
	notification, err := NewProductNotificationService().GetNotificationByID(notificationID, t.user.ID)
	if err != nil {
		return nil, errors.New("通知配置不存在")
	}
	if notification.Type == models.NotificationTypeBrowserPush {
		return nil, errors.New("浏览器推送只能在前端本地测试，请让用户打开通知页点击测试")
	}
	if err := NewNotificationService().SendTestNotification(notification); err != nil {
		return nil, fmt.Errorf("测试通知发送失败: %v", err)
	}
	return map[string]interface{}{"test_success": true, "availability": "verified"}, nil
}

func (t *testPlatformClient) syncGitHubMetric(metricID uint) (map[string]interface{}, error) {
	if err := t.writableMetric(metricID); err != nil {
		return nil, errors.New("无权访问该指标")
	}
	metric, err := NewMetricService().GetMetricByID(metricID)
	if err != nil {
		return nil, errors.New("指标不存在")
	}
	if !strings.HasPrefix(metric.Type, "github_") {
		return nil, errors.New("该指标不是 GitHub 指标")
	}
	var cfg struct {
		RepositoryURL string `json:"repositoryUrl"`
	}
	if err := json.Unmarshal([]byte(metric.Config), &cfg); err != nil || cfg.RepositoryURL == "" {
		return nil, errors.New("该指标未配置仓库地址")
	}
	repo, err := NewGitHubService("").RefreshRepoInfoWithUserToken(cfg.RepositoryURL, metric.ProductID)
	if err != nil {
		return nil, fmt.Errorf("同步失败: %v", err)
	}
	value := githubRepoValue(metric.Type, repo)
	report := &models.MetricReport{
		MetricID: metric.ID, ProductID: metric.ProductID, UserID: t.user.ID,
		Value: value, Message: "AI assistant synced from GitHub",
	}
	if err := NewMetricService().ReportMetric(report); err != nil {
		return nil, fmt.Errorf("保存同步结果失败: %v", err)
	}
	return map[string]interface{}{"message": fmt.Sprintf("%.0f", value)}, nil
}

func (t *testPlatformClient) applyScenario(key string, payload map[string]interface{}) (map[string]interface{}, error) {
	req := ScenarioApplyRequest{
		ProductID:            uintOf(payload["product_id"]),
		ProductName:          stringOf(payload["product_name"]),
		GithubRepo:           stringOf(payload["github_repo"]),
		HomepageURL:          stringOf(payload["homepage_url"]),
		Description:          stringOf(payload["description"]),
		MetricName:           stringOf(payload["metric_name"]),
		MetricUnit:           stringOf(payload["metric_unit"]),
		NotifyType:           stringOf(payload["notify_type"]),
		NotifyConfig:         stringOf(payload["notify_config"]),
		NotifyOnlyStars:      boolOf(payload["notify_only_stars"]),
		NotifyChannel:        stringOf(payload["notify_channel"]),
		SendKey:              stringOf(payload["send_key"]),
		StarStep:             stringOf(payload["star_step"]),
		CooldownMinutesInput: stringOf(payload["cooldown_minutes"]),
	}
	result, err := NewScenarioService().ApplyScenario(t.user.ID, t.user.TenantID, key, req)
	if err != nil {
		return nil, err
	}
	metricIDs := make([]interface{}, 0, len(result.MetricIDs))
	for _, id := range result.MetricIDs {
		metricIDs = append(metricIDs, id)
	}
	alertIDs := make([]interface{}, 0, len(result.AlertIDs))
	for _, id := range result.AlertIDs {
		alertIDs = append(alertIDs, id)
	}
	warnings := make([]interface{}, 0, len(result.Warnings))
	for _, w := range result.Warnings {
		warnings = append(warnings, w)
	}
	return map[string]interface{}{
		"product_id": result.ProductID, "product_name": result.ProductName,
		"metric_ids": metricIDs, "alert_ids": alertIDs, "warnings": warnings,
	}, nil
}

// ---- 小工具 ----

func stringOf(v interface{}) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func boolOf(v interface{}) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return false
}

func intOf(v interface{}) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	return 0
}

func floatOf(v interface{}) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	}
	return 0
}

func uintOf(v interface{}) uint {
	switch n := v.(type) {
	case uint:
		return n
	case int:
		return uint(n)
	case float64:
		return uint(n)
	}
	return 0
}
