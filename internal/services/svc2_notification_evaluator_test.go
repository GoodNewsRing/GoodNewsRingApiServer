package services

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

func TestNewNotificationEvaluator_UsesGlobalDB(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	e := NewNotificationEvaluator()
	if e == nil || e.db != db || e.recordService == nil || e.notificationService == nil || e.templateRenderer == nil {
		t.Fatalf("evaluator not wired correctly: %+v", e)
	}
}

func TestEvaluateAndSend_ProductMissing(t *testing.T) {
	db := svc2SetupDB(t)
	e := NewNotificationEvaluatorWithDB(db)

	// 产品不存在，应直接返回且不 panic
	e.EvaluateAndSend(models.Metric{ProductID: 42}, models.MetricReport{Value: 10})
}

func TestEvaluateAndSend_NoNotifications(t *testing.T) {
	db := svc2SetupDB(t)
	e := NewNotificationEvaluatorWithDB(db)

	product := &models.Product{Name: "P", OwnerID: 1}
	db.Create(product)

	e.EvaluateAndSend(models.Metric{ProductID: product.ID, Name: "M"}, models.MetricReport{Value: 10, Change: 5})
}

func TestEvaluateAndSend_SuccessCreatesSuccessRecord(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	db := svc2SetupDB(t)
	e := NewNotificationEvaluatorWithDB(db)

	product := &models.Product{Name: "产品A", OwnerID: 1}
	db.Create(product)
	metric := &models.Metric{ProductID: product.ID, Name: "指标A", Unit: "个"}
	db.Create(metric)
	notification := &models.ProductNotification{
		ProductID:   product.ID,
		Name:        "Webhook 配置",
		Type:        models.NotificationTypeWebHook,
		Enabled:     true,
		Config:      svc2NotificationJSON(WebHookConfig{URL: srv.URL}),
		TriggerType: models.TriggerTypeAnyChange,
	}
	db.Create(notification)

	report := models.MetricReport{ID: 7, MetricID: metric.ID, Value: 150, Change: 50}
	e.EvaluateAndSend(*metric, report)

	var record models.NotificationRecord
	if err := db.First(&record).Error; err != nil {
		t.Fatalf("expected a notification record, got %v", err)
	}
	if record.Status != models.NotificationStatusSuccess {
		t.Fatalf("status = %s, want success", record.Status)
	}
	if record.NotificationConfigID != notification.ID || record.MetricID != metric.ID || record.MetricReportID != report.ID {
		t.Fatalf("record ids mismatch: %+v", record)
	}
	if record.ResponsePayload != "success" {
		t.Fatalf("response payload = %q", record.ResponsePayload)
	}
	if record.RequestPayload == "" || record.RequestPayload == "null" {
		t.Fatalf("request payload should be populated, got %q", record.RequestPayload)
	}
}

func TestEvaluateAndSend_NonRetryableFailureMarksFailed(t *testing.T) {
	db := svc2SetupDB(t)
	e := NewNotificationEvaluatorWithDB(db)

	product := &models.Product{Name: "P", OwnerID: 1}
	db.Create(product)
	metric := &models.Metric{ProductID: product.ID, Name: "M"}
	db.Create(metric)
	// 钉钉配置无法解析 -> "解析" 触发非可重试
	notification := &models.ProductNotification{
		ProductID:   product.ID,
		Name:        "bad dingtalk",
		Type:        models.NotificationTypeDingTalk,
		Enabled:     true,
		Config:      "{not-json",
		TriggerType: models.TriggerTypeAnyChange,
	}
	db.Create(notification)

	e.EvaluateAndSend(*metric, models.MetricReport{Value: 150, Change: 50})

	var record models.NotificationRecord
	db.First(&record)
	if record.Status != models.NotificationStatusFailed {
		t.Fatalf("status = %s, want failed", record.Status)
	}
	if record.ErrorMessage == "" {
		t.Fatal("expected error message set")
	}
	if record.NextRetryAt != nil {
		t.Fatalf("non-retryable failure should clear next retry, got %v", record.NextRetryAt)
	}
}

func TestEvaluateAndSend_RetryableFailureMarksRetrying(t *testing.T) {
	// 用一个立即关闭的服务端地址触发网络错误（可重试）
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()

	db := svc2SetupDB(t)
	e := NewNotificationEvaluatorWithDB(db)

	product := &models.Product{Name: "P", OwnerID: 1}
	db.Create(product)
	metric := &models.Metric{ProductID: product.ID, Name: "M"}
	db.Create(metric)
	notification := &models.ProductNotification{
		ProductID:   product.ID,
		Name:        "webhook",
		Type:        models.NotificationTypeWebHook,
		Enabled:     true,
		Config:      svc2NotificationJSON(WebHookConfig{URL: url}),
		TriggerType: models.TriggerTypeAnyChange,
	}
	db.Create(notification)

	e.EvaluateAndSend(*metric, models.MetricReport{Value: 150, Change: 50})

	var record models.NotificationRecord
	db.First(&record)
	if record.Status != models.NotificationStatusRetrying {
		t.Fatalf("status = %s, want retrying", record.Status)
	}
	if record.NextRetryAt == nil {
		t.Fatal("expected next retry scheduled")
	}
	if record.ErrorMessage == "" {
		t.Fatal("expected error message recorded")
	}
}

func TestEvaluateAndSend_TriggerNotMet(t *testing.T) {
	db := svc2SetupDB(t)
	e := NewNotificationEvaluatorWithDB(db)

	product := &models.Product{Name: "P", OwnerID: 1}
	db.Create(product)
	metric := &models.Metric{ProductID: product.ID, Name: "M"}
	db.Create(metric)

	// 负向变化，any_change 不触发
	db.Create(&models.ProductNotification{
		ProductID: product.ID, Name: "neg", Type: models.NotificationTypeBrowserPush, Enabled: true,
		TriggerType: models.TriggerTypeAnyChange,
	})

	e.EvaluateAndSend(*metric, models.MetricReport{Value: 50, Change: -50})

	var count int64
	db.Model(&models.NotificationRecord{}).Count(&count)
	if count != 0 {
		t.Fatalf("expected no record for non-triggering change, got %d", count)
	}
}

func TestEvaluateAndSend_CooldownSuppresses(t *testing.T) {
	db := svc2SetupDB(t)
	e := NewNotificationEvaluatorWithDB(db)

	product := &models.Product{Name: "P", OwnerID: 1}
	db.Create(product)
	metric := &models.Metric{ProductID: product.ID, Name: "M"}
	db.Create(metric)

	positive := &models.ProductNotification{
		ProductID: product.ID, Name: "pos", Type: models.NotificationTypeBrowserPush, Enabled: true,
		TriggerType: models.TriggerTypeAnyChange, CooldownMinutes: 30,
	}
	db.Create(positive)

	// 预置一条最近的成功记录，使配置处于静默期
	db.Create(&models.NotificationRecord{
		NotificationConfigID: positive.ID, MetricID: metric.ID,
		Status: models.NotificationStatusSuccess, CreatedAt: time.Now().Add(-time.Minute),
	})

	e.EvaluateAndSend(*metric, models.MetricReport{Value: 150, Change: 50})

	// 仍然只有那条预置的静默记录，没有新增
	var count int64
	db.Model(&models.NotificationRecord{}).Count(&count)
	if count != 1 {
		t.Fatalf("expected 1 (cooldown baseline) record, got %d", count)
	}
}

func TestEvaluateAndSend_DisabledNotificationIgnored(t *testing.T) {
	db := svc2SetupDB(t)
	e := NewNotificationEvaluatorWithDB(db)

	product := &models.Product{Name: "P", OwnerID: 1}
	db.Create(product)
	metric := &models.Metric{ProductID: product.ID, Name: "M"}
	db.Create(metric)
	db.Create(&models.ProductNotification{
		ProductID: product.ID, Name: "disabled", Type: models.NotificationTypeBrowserPush,
		Enabled: false, TriggerType: models.TriggerTypeAnyChange,
	})
	// GORM 在 Create 时会把 `default:true` 应用到零值 false，需显式关闭以模拟持久化的禁用配置
	if err := db.Model(&models.ProductNotification{}).Where("product_id = ?", product.ID).
		Update("enabled", false).Error; err != nil {
		t.Fatalf("failed to disable notification: %v", err)
	}

	e.EvaluateAndSend(*metric, models.MetricReport{Value: 150, Change: 50})

	var count int64
	db.Model(&models.NotificationRecord{}).Count(&count)
	if count != 0 {
		t.Fatalf("disabled notification should not create a record, got %d", count)
	}
}

func TestRenderNotificationContent(t *testing.T) {
	e := NewNotificationEvaluatorWithDB(svc2SetupDB(t))
	product := models.Product{Name: "产品"}
	metric := models.Metric{Name: "指标", Unit: "个"}

	t.Run("custom templates", func(t *testing.T) {
		notification := models.ProductNotification{
			TitleTemplate:   "T:${product_name}",
			ContentTemplate: "C:${metric_name}-${old_value}->${new_value}",
		}
		title, content := e.renderNotificationContent(notification, product, metric, 100, 150)
		if title != "T:产品" {
			t.Fatalf("title = %q", title)
		}
		if content != "C:指标-100->150" {
			t.Fatalf("content = %q", content)
		}
	})

	t.Run("default templates", func(t *testing.T) {
		title, content := e.renderNotificationContent(models.ProductNotification{}, product, metric, 100, 150)
		if title == "" || content == "" {
			t.Fatalf("expected default templates rendered, title=%q content=%q", title, content)
		}
	})
}

func TestEvaluatorIsRetryableError(t *testing.T) {
	e := &NotificationEvaluator{}
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"invalid webhook URL", errors.New("invalid webhook URL"), false},
		{"invalid configuration", errors.New("invalid configuration"), false},
		{"parse", errors.New("解析配置失败"), false},
		{"config failure", errors.New("配置失败"), false},
		{"4xx", errors.New("状态码: 400"), false},
		{"429 is retryable", errors.New("状态码: 429"), true},
		{"network", errors.New("network unreachable"), true},
		{"server 500", errors.New("状态码: 500"), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := e.isRetryableError(tc.err); got != tc.want {
				t.Fatalf("isRetryableError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestContainsAndFindSubstring(t *testing.T) {
	cases := []struct {
		name   string
		s      string
		substr string
		want   bool
	}{
		{"equal", "abc", "abc", true},
		{"empty substr", "abc", "", true},
		{"contains", "hello world", "world", true},
		{"not contains", "hello world", "xyz", false},
		{"longer substr", "a", "abc", false},
		{"empty s", "", "a", false},
		{"substring at start", "abcdef", "ab", true},
		{"substring at end", "abcdef", "ef", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := contains(tc.s, tc.substr); got != tc.want {
				t.Fatalf("contains(%q,%q)=%v, want %v", tc.s, tc.substr, got, tc.want)
			}
		})
	}

	if !findSubstring("hello", "ell") {
		t.Fatal("findSubstring should find substring")
	}
	if findSubstring("hello", "xyz") {
		t.Fatal("findSubstring should not find absent substring")
	}
}

func TestSendMetricChangeNotifications_Global(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	product := &models.Product{Name: "P", OwnerID: 1}
	db.Create(product)
	metric := &models.Metric{ProductID: product.ID, Name: "M"}
	db.Create(metric)
	db.Create(&models.ProductNotification{
		ProductID: product.ID, Name: "webhook", Type: models.NotificationTypeWebHook,
		Enabled: true, Config: svc2NotificationJSON(WebHookConfig{URL: srv.URL}),
		TriggerType: models.TriggerTypeAnyChange,
	})

	report := &models.MetricReport{Value: 150, Change: 50}
	SendMetricChangeNotifications(*metric, report, nil)

	var count int64
	db.Model(&models.NotificationRecord{}).Count(&count)
	if count != 1 {
		t.Fatalf("expected 1 record, got %d", count)
	}
}

const (
	modelReasonAny      = "任意正向变化"
	modelReasonNoUp     = "无正向变化"
	modelReasonZeroBase = "基准值为 0，按正向变化判定"
)

func TestCheckTriggerConditionWithDetails_Branches(t *testing.T) {
	e := &NotificationEvaluator{}
	cases := []struct {
		name        string
		config      models.ProductNotification
		oldV, newV  float64
		wantTrigger bool
		wantReason  string
		wantPercent float64
	}{
		{"no change", models.ProductNotification{TriggerType: models.TriggerTypeAnyChange}, 100, 100, false, "无正向变化", 0},
		{"any change positive", models.ProductNotification{TriggerType: models.TriggerTypeAnyChange}, 100, 150, true, modelReasonAny, 50},
		{"any change negative", models.ProductNotification{TriggerType: models.TriggerTypeAnyChange}, 100, 50, false, modelReasonNoUp, -50},
		{"absolute meets", models.ProductNotification{TriggerType: models.TriggerTypeAbsolute, TriggerThreshold: 10}, 100, 120, true, "", 20},
		{"absolute misses", models.ProductNotification{TriggerType: models.TriggerTypeAbsolute, TriggerThreshold: 30}, 100, 120, false, "", 20},
		{"relative meets", models.ProductNotification{TriggerType: models.TriggerTypeRelative, TriggerThreshold: 10}, 100, 120, true, "", 20},
		{"relative misses", models.ProductNotification{TriggerType: models.TriggerTypeRelative, TriggerThreshold: 30}, 100, 120, false, "", 20},
		{"relative zero base", models.ProductNotification{TriggerType: models.TriggerTypeRelative, TriggerThreshold: 10}, 0, 100, true, modelReasonZeroBase, 100},
		{"empty type defaults positive", models.ProductNotification{}, 100, 150, true, modelReasonAny, 50},
		{"unknown type defaults", models.ProductNotification{TriggerType: "weird"}, 100, 150, true, modelReasonAny, 50},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := e.CheckTriggerConditionWithDetails(tc.config, tc.oldV, tc.newV)
			if res.Triggered != tc.wantTrigger {
				t.Fatalf("triggered = %v, want %v", res.Triggered, tc.wantTrigger)
			}
			if tc.wantReason != "" && res.Reason != tc.wantReason {
				t.Fatalf("reason = %q, want %q", res.Reason, tc.wantReason)
			}
			if res.ChangeValue != tc.newV-tc.oldV {
				t.Fatalf("change value = %v", res.ChangeValue)
			}
			if res.ChangePercent != tc.wantPercent {
				t.Fatalf("change percent = %v, want %v", res.ChangePercent, tc.wantPercent)
			}
		})
	}
}

func TestCheckTriggerCondition_UnknownAndRelativeZero(t *testing.T) {
	e := &NotificationEvaluator{}

	// 未知触发类型默认正向变化
	if triggered := e.CheckTriggerCondition(models.ProductNotification{TriggerType: "weird"}, 100, 120); !triggered {
		t.Fatal("unknown type should trigger positive change")
	}
	// relative 且旧值为 0，正向变化触发
	if triggered := e.CheckTriggerCondition(models.ProductNotification{TriggerType: models.TriggerTypeRelative}, 0, 10); !triggered {
		t.Fatal("relative with zero base should trigger positive change")
	}
	// relative 且旧值为 0，无变化不触发（changeValue==0 先被拦截）
	if triggered := e.CheckTriggerCondition(models.ProductNotification{TriggerType: models.TriggerTypeRelative}, 0, 0); triggered {
		t.Fatal("no change should never trigger")
	}
}

// 只绑定某个指标的通知，遇到别的指标变化时必须完全不发送。
// 「Star 涨了推微信」的产品通常还有 Issues/PRs 指标，若通知对全部指标生效，
// Issue 变多也会被推进微信。
func TestEvaluateAndSend_MetricScopedNotificationSkipsOtherMetrics(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	db := svc2SetupDB(t)
	e := NewNotificationEvaluatorWithDB(db)

	product := &models.Product{Name: "P", OwnerID: 1}
	db.Create(product)
	stars := &models.Metric{ProductID: product.ID, Name: "Stars", Type: "github_star"}
	db.Create(stars)
	issues := &models.Metric{ProductID: product.ID, Name: "Issues", Type: "github_issue"}
	db.Create(issues)

	starID := stars.ID
	notification := &models.ProductNotification{
		ProductID:   product.ID,
		Name:        "只推 Star",
		Type:        models.NotificationTypeWebHook,
		Enabled:     true,
		Config:      svc2NotificationJSON(WebHookConfig{URL: srv.URL}),
		TriggerType: models.TriggerTypeAnyChange,
		MetricID:    &starID,
	}
	db.Create(notification)

	// Issues 变化：不发送。
	e.EvaluateAndSend(*issues, models.MetricReport{MetricID: issues.ID, Value: 15, Change: 5})
	var count int64
	db.Model(&models.NotificationRecord{}).Count(&count)
	if count != 0 {
		t.Fatalf("metric-scoped notification must not fire for other metrics, got %d records", count)
	}

	// Stars 变化：发送。
	e.EvaluateAndSend(*stars, models.MetricReport{MetricID: stars.ID, Value: 105, Change: 5})
	db.Model(&models.NotificationRecord{}).Count(&count)
	if count != 1 {
		t.Fatalf("expected 1 record for bound metric, got %d", count)
	}
}
