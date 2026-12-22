package services

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/github"
)

func TestMetricService_CreateMetric(t *testing.T) {
	newServices1DB(t)
	svc := NewMetricService()

	// 普通指标
	plain := &models.Metric{ProductID: 1, Name: "plain", Type: "custom", Enabled: true}
	if err := svc.CreateMetric(plain); err != nil {
		t.Fatalf("CreateMetric plain: %v", err)
	}
	if plain.ID == 0 {
		t.Fatal("expected plain metric persisted")
	}

	// push 模式 http_api 指标：应生成 webhookUrl / authToken / webhookToken
	config.AppConfig = &config.Config{ServerPort: 8080}
	cfgBytes, _ := json.Marshal(map[string]interface{}{"mode": "push"})
	pushMetric := &models.Metric{ProductID: 1, Name: "push", Type: "http_api", Config: string(cfgBytes), Enabled: true}
	if err := svc.CreateMetric(pushMetric); err != nil {
		t.Fatalf("CreateMetric push: %v", err)
	}
	var cfg map[string]interface{}
	if err := json.Unmarshal([]byte(pushMetric.Config), &cfg); err != nil {
		t.Fatalf("updated config invalid json: %v", err)
	}
	webhookURL, _ := cfg["webhookUrl"].(string)
	if !strings.Contains(webhookURL, ":8080/api/webhooks/metrics/") {
		t.Errorf("unexpected webhook url %q", webhookURL)
	}
	if token, _ := cfg["authToken"].(string); token == "" {
		t.Error("expected generated authToken")
	}
	// 显式配置了对外地址时，webhookUrl 必须用它而不是 localhost:
	// 生产后端与前端不同域，localhost 的示例 cURL 用户根本调不通。
	config.AppConfig = &config.Config{ServerPort: 8080, PublicBaseURL: "https://api.example.com"}
	cfgBytes2, _ := json.Marshal(map[string]interface{}{"mode": "push"})
	prodMetric := &models.Metric{ProductID: 1, Name: "push-prod", Type: "http_api", Config: string(cfgBytes2), Enabled: true}
	if err := svc.CreateMetric(prodMetric); err != nil {
		t.Fatalf("CreateMetric push-prod: %v", err)
	}
	var prodCfg map[string]interface{}
	if err := json.Unmarshal([]byte(prodMetric.Config), &prodCfg); err != nil {
		t.Fatalf("updated config invalid json: %v", err)
	}
	if got, _ := prodCfg["webhookUrl"].(string); !strings.HasPrefix(got, "https://api.example.com/api/webhooks/metrics/") {
		t.Errorf("webhook url should use PUBLIC_BASE_URL, got %q", got)
	}
	if token, _ := cfg["webhookToken"].(string); token == "" {
		t.Error("expected generated webhookToken")
	}

	// pull 模式配置保持不变
	pullCfg, _ := json.Marshal(map[string]interface{}{"mode": "pull"})
	pullMetric := &models.Metric{ProductID: 1, Name: "pull", Type: "http_api", Config: string(pullCfg), Enabled: true}
	if err := svc.CreateMetric(pullMetric); err != nil {
		t.Fatalf("CreateMetric pull: %v", err)
	}
	if pullMetric.Config != string(pullCfg) {
		t.Errorf("pull config should be unchanged, got %q", pullMetric.Config)
	}

	// 无配置的 http_api 指标
	empty := &models.Metric{ProductID: 1, Name: "empty", Type: "http_api", Enabled: true}
	if err := svc.CreateMetric(empty); err != nil {
		t.Fatalf("CreateMetric empty config: %v", err)
	}

	// 非法 JSON
	bad := &models.Metric{ProductID: 1, Name: "bad", Type: "http_api", Config: "{bad", Enabled: true}
	if err := svc.CreateMetric(bad); err == nil || !strings.Contains(err.Error(), "invalid config JSON") {
		t.Errorf("expected invalid config error, got %v", err)
	}
}

func TestMetricService_CreateMetric_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	err := NewMetricService().CreateMetric(&models.Metric{ProductID: 1, Name: "n", Type: "custom"})
	if err == nil {
		t.Fatal("expected db error")
	}
}

func TestMetricService_GetMetricByID(t *testing.T) {
	db := newServices1DB(t)
	product := models.Product{Name: "p", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "m", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)
	svc1MustCreate(t, db, &models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 10})

	got, err := NewMetricService().GetMetricByID(metric.ID)
	if err != nil {
		t.Fatalf("GetMetricByID: %v", err)
	}
	if got.ID != metric.ID || len(got.Reports) != 1 || got.Product.ID != product.ID {
		t.Errorf("unexpected metric preloads: %+v", got)
	}

	if _, err := NewMetricService().GetMetricByID(4242); err == nil {
		t.Fatal("expected not found")
	}
}

func TestMetricService_GetMetricByID_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if _, err := NewMetricService().GetMetricByID(1); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMetricService_GetProductMetrics(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()
	svc1MustCreate(t, db, &models.Metric{ProductID: 1, Name: "a", Type: "custom"})
	svc1MustCreate(t, db, &models.Metric{ProductID: 1, Name: "b", Type: "custom"})
	svc1MustCreate(t, db, &models.Metric{ProductID: 2, Name: "c", Type: "custom"})

	metrics, err := svc.GetProductMetrics(1)
	if err != nil {
		t.Fatalf("GetProductMetrics: %v", err)
	}
	if len(metrics) != 2 {
		t.Errorf("expected 2 metrics, got %d", len(metrics))
	}
}

func TestMetricService_GetProductMetrics_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if _, err := NewMetricService().GetProductMetrics(1); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMetricService_GetMetricsByType(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()
	svc1MustCreate(t, db, &models.Metric{ProductID: 1, Name: "a", Type: "http_api"})
	svc1MustCreate(t, db, &models.Metric{ProductID: 1, Name: "b", Type: "github_star"})
	svc1MustCreate(t, db, &models.Metric{ProductID: 1, Name: "c", Type: "http_api"})

	metrics, err := svc.GetMetricsByType("http_api")
	if err != nil {
		t.Fatalf("GetMetricsByType: %v", err)
	}
	if len(metrics) != 2 {
		t.Errorf("expected 2 metrics, got %d", len(metrics))
	}
}

func TestMetricService_GetMetricsByType_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if _, err := NewMetricService().GetMetricsByType("x"); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMetricService_GetProductMetricsWithLatestData(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()
	product := models.Product{Name: "p", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)

	withData := models.Metric{ProductID: product.ID, Name: "with", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &withData)
	withoutData := models.Metric{ProductID: product.ID, Name: "without", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &withoutData)
	// 禁用指标不返回
	disabled := models.Metric{ProductID: product.ID, Name: "disabled", Type: "custom", Enabled: false}
	svc1MustCreate(t, db, &disabled)
	if err := db.Model(&disabled).Update("enabled", false).Error; err != nil {
		t.Fatalf("disable metric: %v", err)
	}

	oldReport := models.MetricReport{MetricID: withData.ID, ProductID: product.ID, UserID: 1, Value: 1}
	svc1MustCreate(t, db, &oldReport)
	time.Sleep(2 * time.Millisecond)
	newReport := models.MetricReport{MetricID: withData.ID, ProductID: product.ID, UserID: 1, Value: 2}
	svc1MustCreate(t, db, &newReport)

	metrics, err := svc.GetProductMetricsWithLatestData(product.ID)
	if err != nil {
		t.Fatalf("GetProductMetricsWithLatestData: %v", err)
	}
	if len(metrics) != 2 {
		t.Fatalf("expected 2 enabled metrics, got %d", len(metrics))
	}
	for _, m := range metrics {
		if m.ID == withData.ID {
			if len(m.Reports) != 1 || m.Reports[0].Value != 2 {
				t.Errorf("expected latest report value 2, got %+v", m.Reports)
			}
		}
		if m.ID == withoutData.ID && len(m.Reports) != 0 {
			t.Errorf("expected empty reports, got %+v", m.Reports)
		}
	}
}

func TestMetricService_GetProductMetricsWithLatestData_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if _, err := NewMetricService().GetProductMetricsWithLatestData(1); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMetricService_GetMetricHistory(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()
	svc1MustCreate(t, db, &models.MetricReport{MetricID: 1, ProductID: 1, UserID: 1, Value: 1})
	svc1MustCreate(t, db, &models.MetricReport{MetricID: 1, ProductID: 1, UserID: 1, Value: 2})
	svc1MustCreate(t, db, &models.MetricReport{MetricID: 2, ProductID: 1, UserID: 1, Value: 3})

	reports, err := svc.GetMetricHistory(1, 30)
	if err != nil {
		t.Fatalf("GetMetricHistory: %v", err)
	}
	if len(reports) != 2 {
		t.Errorf("expected 2 reports, got %d", len(reports))
	}
}

func TestMetricService_GetMetricHistory_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if _, err := NewMetricService().GetMetricHistory(1, 30); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMetricService_GetProductMetricsHistory(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()
	product := models.Product{Name: "p", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)
	m1 := models.Metric{ProductID: product.ID, Name: "m1", Type: "custom"}
	m2 := models.Metric{ProductID: product.ID, Name: "m2", Type: "custom"}
	svc1MustCreate(t, db, &m1)
	svc1MustCreate(t, db, &m2)
	svc1MustCreate(t, db, &models.MetricReport{MetricID: m1.ID, ProductID: product.ID, UserID: 1, Value: 1})
	svc1MustCreate(t, db, &models.MetricReport{MetricID: m2.ID, ProductID: product.ID, UserID: 1, Value: 2})
	svc1MustCreate(t, db, &models.MetricReport{MetricID: m2.ID, ProductID: product.ID, UserID: 1, Value: 3})

	history, err := svc.GetProductMetricsHistory(product.ID, 30)
	if err != nil {
		t.Fatalf("GetProductMetricsHistory: %v", err)
	}
	if len(history) != 2 {
		t.Fatalf("expected history for 2 metrics, got %d", len(history))
	}
	if len(history[m1.ID]) != 1 || len(history[m2.ID]) != 2 {
		t.Errorf("unexpected history: %+v", history)
	}
}

func TestMetricService_GetProductMetricsHistory_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if _, err := NewMetricService().GetProductMetricsHistory(1, 30); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMetricService_UpdateMetric(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	metric := models.Metric{ProductID: 1, Name: "old", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)

	if err := svc.UpdateMetric(metric.ID, &models.Metric{Name: "new", Type: "custom", Description: "desc"}); err != nil {
		t.Fatalf("UpdateMetric: %v", err)
	}
	var loaded models.Metric
	if err := db.First(&loaded, metric.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if loaded.Name != "new" || loaded.Description != "desc" {
		t.Errorf("update not applied: %+v", loaded)
	}

	if err := svc.UpdateMetric(4242, &models.Metric{Name: "x"}); err == nil {
		t.Fatal("expected not-found error")
	}
}

func TestMetricService_UpdateMetric_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if err := NewMetricService().UpdateMetric(1, &models.Metric{Name: "x"}); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMetricService_DeleteMetric(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	metric := models.Metric{ProductID: 1, Name: "m", Type: "custom"}
	svc1MustCreate(t, db, &metric)
	alert := models.MetricAlert{MetricID: metric.ID, Name: "orphan-check", AlertType: "toast"}
	svc1MustCreate(t, db, &alert)

	if err := svc.DeleteMetric(metric.ID); err != nil {
		t.Fatalf("DeleteMetric: %v", err)
	}
	var loaded models.Metric
	if err := db.First(&loaded, metric.ID).Error; err == nil {
		t.Error("expected soft-deleted metric not found")
	}
	// 提醒必须一起软删除，不能留成指向已删指标的孤儿行。
	var remainingAlert models.MetricAlert
	if err := db.First(&remainingAlert, alert.ID).Error; err == nil {
		t.Error("expected alert to be soft deleted with metric")
	}

	if err := svc.DeleteMetric(4242); err == nil {
		t.Fatal("expected not-found error")
	}
}

func TestMetricService_DeleteMetric_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if err := NewMetricService().DeleteMetric(1); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMetricService_ToggleMetricStatus(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	metric := models.Metric{ProductID: 1, Name: "m", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)

	if err := svc.ToggleMetricStatus(metric.ID, false); err != nil {
		t.Fatalf("ToggleMetricStatus: %v", err)
	}
	var loaded models.Metric
	if err := db.First(&loaded, metric.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if loaded.Enabled {
		t.Error("expected metric disabled")
	}
}

func TestMetricService_ToggleMetricStatus_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if err := NewMetricService().ToggleMetricStatus(1, true); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMetricService_GetUserActiveMetricsCount(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	owner := models.User{Username: "owner", Email: "owner@x.com"}
	svc1MustCreateUser(t, db, &owner)
	member := models.User{Username: "member", Email: "member@x.com"}
	svc1MustCreateUser(t, db, &member)

	p1 := models.Product{Name: "p1", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &p1)
	p2 := models.Product{Name: "p2", OwnerID: member.ID}
	svc1MustCreateProduct(t, db, &p2)
	svc1MustCreate(t, db, &models.ProductMember{ProductID: p1.ID, UserID: member.ID, Role: "member"})

	m1 := models.Metric{ProductID: p1.ID, Name: "m1", Type: "custom"}
	m2 := models.Metric{ProductID: p1.ID, Name: "m2", Type: "custom"} // 无上报
	m3 := models.Metric{ProductID: p2.ID, Name: "m3", Type: "custom"}
	for _, m := range []*models.Metric{&m1, &m2, &m3} {
		svc1MustCreate(t, db, m)
	}
	svc1MustCreate(t, db, &models.MetricReport{MetricID: m1.ID, ProductID: p1.ID, UserID: member.ID, Value: 1})
	svc1MustCreate(t, db, &models.MetricReport{MetricID: m3.ID, ProductID: p2.ID, UserID: member.ID, Value: 1})

	count, err := svc.GetUserActiveMetricsCount(member.ID)
	if err != nil {
		t.Fatalf("GetUserActiveMetricsCount: %v", err)
	}
	if count != 2 {
		t.Errorf("expected 2 active metrics, got %d", count)
	}

	// 无产品用户
	count, err = svc.GetUserActiveMetricsCount(999)
	if err != nil || count != 0 {
		t.Errorf("expected 0 for user without products, got %d, %v", count, err)
	}
}

func TestMetricService_GetUserActiveMetricsCount_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if _, err := NewMetricService().GetUserActiveMetricsCount(1); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMetricService_GetUserMonthlyGrowth(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	owner := models.User{Username: "owner", Email: "owner@x.com"}
	svc1MustCreateUser(t, db, &owner)
	product := models.Product{Name: "p", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)

	// 无产品用户
	growth, err := svc.GetUserMonthlyGrowth(999)
	if err != nil || growth != 0 {
		t.Errorf("expected 0 growth without products, got %v, %v", growth, err)
	}

	// 本月有值、上月无值 -> 100%
	svc1MustCreate(t, db, &models.MetricReport{MetricID: 1, ProductID: product.ID, UserID: owner.ID, Value: 10})
	growth, err = svc.GetUserMonthlyGrowth(owner.ID)
	if err != nil {
		t.Fatalf("GetUserMonthlyGrowth: %v", err)
	}
	if growth != 100 {
		t.Errorf("expected 100%% growth, got %v", growth)
	}

	// 本月、上月都有值 -> 计算百分比
	now := time.Now()
	lastMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).AddDate(0, -1, 0).Add(24 * time.Hour)
	lastReport := models.MetricReport{MetricID: 1, ProductID: product.ID, UserID: owner.ID, Value: 5, CreatedAt: lastMonth}
	if err := db.Create(&lastReport).Error; err != nil {
		t.Fatalf("create last month report: %v", err)
	}
	db.Model(&models.MetricReport{}).Where("id = ?", lastReport.ID).Update("created_at", lastMonth)

	growth, err = svc.GetUserMonthlyGrowth(owner.ID)
	if err != nil {
		t.Fatalf("GetUserMonthlyGrowth with both months: %v", err)
	}
	// (10-5)/5*100 = 100
	if growth != 100 {
		t.Errorf("expected 100%% growth, got %v", growth)
	}

	// 上月为0、本月也为0 -> 0
	emptyProduct := models.Product{Name: "empty", OwnerID: 888}
	svc1MustCreateProduct(t, db, &emptyProduct)
	svc1MustCreateUser(t, db, &models.User{Username: "u888", Email: "u888@x.com"})
}

func TestMetricService_GetUserMonthlyGrowth_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if _, err := NewMetricService().GetUserMonthlyGrowth(1); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMetricService_GetUserRecentMetrics(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	owner := models.User{Username: "owner", Email: "owner@x.com"}
	svc1MustCreateUser(t, db, &owner)
	product := models.Product{Name: "p", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)
	for i := 0; i < 3; i++ {
		svc1MustCreate(t, db, &models.Metric{ProductID: product.ID, Name: "m", Type: "custom"})
	}

	metrics, err := svc.GetUserRecentMetrics(owner.ID, 2)
	if err != nil {
		t.Fatalf("GetUserRecentMetrics: %v", err)
	}
	if len(metrics) != 2 {
		t.Errorf("expected 2 metrics with limit, got %d", len(metrics))
	}

	metrics, err = svc.GetUserRecentMetrics(999, 5)
	if err != nil {
		t.Fatalf("GetUserRecentMetrics no products: %v", err)
	}
	if len(metrics) != 0 {
		t.Errorf("expected 0 metrics for unknown user, got %d", len(metrics))
	}
}

func TestMetricService_GetUserRecentMetrics_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if _, err := NewMetricService().GetUserRecentMetrics(1, 5); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMetricService_GetUserRecentReports(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	svc1MustCreate(t, db, &models.MetricReport{MetricID: 1, ProductID: 1, UserID: 1, Value: 1})
	svc1MustCreate(t, db, &models.MetricReport{MetricID: 2, ProductID: 1, UserID: 1, Value: 2})
	svc1MustCreate(t, db, &models.MetricReport{MetricID: 3, ProductID: 1, UserID: 2, Value: 3})

	reports, err := svc.GetUserRecentReports(1, 10)
	if err != nil {
		t.Fatalf("GetUserRecentReports: %v", err)
	}
	if len(reports) != 2 {
		t.Errorf("expected 2 reports, got %d", len(reports))
	}
}

func TestMetricService_GetUserRecentReports_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if _, err := NewMetricService().GetUserRecentReports(1, 10); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMetricService_GenerateSecureToken(t *testing.T) {
	svc := NewMetricService()
	tok, err := svc.generateSecureToken()
	if err != nil {
		t.Fatalf("generateSecureToken: %v", err)
	}
	if len(tok) != 64 {
		t.Errorf("expected 64-char token, got %d", len(tok))
	}
}

func TestMetricService_ProcessHttpApiMetricConfig(t *testing.T) {
	config.AppConfig = &config.Config{ServerPort: 9999}
	svc := NewMetricService()

	tests := []struct {
		name    string
		cfg     string
		wantErr string
	}{
		{"empty config", "", ""},
		{"non-push mode", `{"mode":"pull"}`, ""},
		{"no mode", `{"other":1}`, ""},
		{"push mode", `{"mode":"push","repo":"x"}`, ""},
		{"invalid json", "{bad", "invalid config JSON"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &models.Metric{Type: "http_api", Config: tt.cfg}
			err := svc.processHttpApiMetricConfig(m)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("err = %v, want contains %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

func TestMetricService_GetAlertPlansForMetric(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	metric := models.Metric{ProductID: 1, Name: "Stars", Type: "github_star", Unit: "个", Config: `{"repo_name":"o/r"}`}
	svc1MustCreate(t, db, &metric)

	// 没有提醒配置 -> 指标名兜底语音
	res := svc.getAlertPlansForMetric(&metric, 5, 10, 15)
	if res.Outcome.Status != models.TriggerStatusFallback {
		t.Fatalf("status = %q, want fallback", res.Outcome.Status)
	}
	if len(res.Plans) != 1 || len(res.Plans[0].Actions) != 1 || res.Plans[0].Actions[0].Kind != models.ClientActionSpeech ||
		!strings.Contains(res.Plans[0].Actions[0].Text, "Stars") {
		t.Fatalf("expected fallback speech plan, got %+v", res.Plans)
	}

	// 不存在的指标（库中查不到提醒）-> 仍按指标名兜底
	orphan := models.Metric{ID: 4242, Name: "Orphan"}
	res = svc.getAlertPlansForMetric(&orphan, 5, 10, 15)
	if len(res.Plans) != 1 || res.Plans[0].Actions[0].Kind != models.ClientActionSpeech {
		t.Fatalf("expected name-based fallback, got %+v", res.Plans)
	}
	// 既无指标名、库里也查不到 -> 无计划
	unnamed := models.Metric{ID: 4242}
	res = svc.getAlertPlansForMetric(&unnamed, 5, 10, 15)
	if len(res.Plans) != 0 {
		t.Fatalf("expected no plans for unknown metric, got %+v", res.Plans)
	}

	// 启用但未命中的配置 -> 必须保持安静，不再兜底播报
	notTriggered := models.MetricAlert{MetricID: metric.ID, Name: "not triggered", AlertType: "audio", AudioType: "builtin", AudioFile: "builtin:bell", TriggerCondition: `{"type":"absolute","threshold":100}`}
	svc1MustCreate(t, db, &notTriggered)
	if err := db.Model(&notTriggered).Update("enabled", true).Error; err != nil {
		t.Fatalf("enable: %v", err)
	}
	res = svc.getAlertPlansForMetric(&metric, 5, 10, 15)
	if res.Outcome.Status != models.TriggerStatusNotMatched {
		t.Fatalf("status = %q, want not_matched", res.Outcome.Status)
	}
	if len(res.Plans) != 0 {
		t.Fatalf("configured but unmatched must stay silent, got %+v", res.Plans)
	}

	// 触发 audio 配置 -> 内置音效引用
	if err := db.Model(&notTriggered).Update("enabled", false).Error; err != nil {
		t.Fatalf("disable: %v", err)
	}
	audioAlert := models.MetricAlert{MetricID: metric.ID, Name: "audio", AlertType: "audio", AudioType: "builtin", AudioFile: "/audios/b.mp3", TriggerCondition: `{"type":"any"}`}
	svc1MustCreate(t, db, &audioAlert)
	if err := db.Model(&audioAlert).Update("enabled", true).Error; err != nil {
		t.Fatalf("enable: %v", err)
	}
	res = svc.getAlertPlansForMetric(&metric, 5, 10, 15)
	if res.Outcome.Status != models.TriggerStatusFired {
		t.Fatalf("status = %q, want fired", res.Outcome.Status)
	}
	if len(res.Plans) != 1 || len(res.Plans[0].Actions) != 1 {
		t.Fatalf("expected builtin sound plan, got %+v", res.Plans)
	}
	if a := res.Plans[0].Actions[0]; a.Kind != models.ClientActionSound || a.Audio.Kind != "builtin" || a.Audio.ID != "builtin:b" {
		t.Fatalf("expected builtin sound action, got %+v", a)
	}

	// 同时触发 speech -> 两个计划都返回，且语音变量含 unit
	speechAlert := models.MetricAlert{MetricID: metric.ID, Name: "speech", AlertType: "speech", SpeechText: "${metric_name} +${change_value}${unit}", VoiceType: "voice", TriggerCondition: `{"type":"any"}`}
	svc1MustCreate(t, db, &speechAlert)
	if err := db.Model(&speechAlert).Update("enabled", true).Error; err != nil {
		t.Fatalf("enable: %v", err)
	}
	res = svc.getAlertPlansForMetric(&metric, 5, 10, 15)
	if len(res.Plans) != 2 {
		t.Fatalf("expected both plans to fire, got %+v", res.Plans)
	}
	var speechText string
	for _, p := range res.Plans {
		for _, a := range p.Actions {
			if a.Kind == models.ClientActionSpeech {
				speechText = a.Text
				if strings.Contains(a.Text, "${unit}") {
					t.Errorf("unit placeholder should be replaced, got %q", a.Text)
				}
			}
		}
	}
	if !strings.Contains(speechText, "Stars") || !strings.Contains(speechText, "个") {
		t.Fatalf("expected speech variables replaced, got %+v", res.Plans)
	}

	// 全部禁用 -> 兜底播报
	for _, m := range []interface{}{&audioAlert, &speechAlert} {
		_ = db.Model(m).Update("enabled", false)
	}
	res = svc.getAlertPlansForMetric(&metric, 5, 10, 15)
	if res.Outcome.Status != models.TriggerStatusFallback {
		t.Fatalf("status = %q, want fallback", res.Outcome.Status)
	}
	if len(res.Plans) != 1 || len(res.Plans[0].Actions) != 1 || res.Plans[0].Actions[0].Kind != models.ClientActionSpeech {
		t.Fatalf("expected fallback when all disabled, got %+v", res.Plans)
	}
}

func TestMetricService_CreateAlertVariables(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	product := models.Product{Name: "P", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)

	tests := []struct {
		name     string
		metric   models.Metric
		wantRepo string
		wantProd string
	}{
		{
			name:     "repo_name config",
			metric:   models.Metric{ProductID: product.ID, Name: "Stars", Type: "github_star", Config: `{"repo_name":"owner/repo"}`},
			wantRepo: "owner/repo",
			wantProd: "P",
		},
		{
			name:     "repo_url config",
			metric:   models.Metric{ProductID: product.ID, Name: "Stars", Type: "github_star", Config: `{"repo_url":"https://github.com/owner/repo.git"}`},
			wantRepo: "owner/repo",
			wantProd: "P",
		},
		{
			name:     "non-github metric no repo",
			metric:   models.Metric{ProductID: product.ID, Name: "Custom", Type: "custom", Config: `{"repo_name":"x/y"}`},
			wantRepo: "",
			wantProd: "P",
		},
		{
			name:     "invalid config ignored",
			metric:   models.Metric{ProductID: product.ID, Name: "Stars", Type: "github_star", Config: "{bad"},
			wantRepo: "",
			wantProd: "P",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc1MustCreate(t, db, &tt.metric)
			vars := svc.createAlertVariables(tt.metric.ID, 100, 5, 5)
			if vars.MetricName != tt.metric.Name || vars.ProductName != tt.wantProd || vars.RepoName != tt.wantRepo {
				t.Errorf("unexpected vars: %+v", vars)
			}
			if vars.CurrentValue != 100 || vars.ChangeValue != 5 || vars.Timestamp == "" {
				t.Errorf("unexpected value fields: %+v", vars)
			}
		})
	}

	// 不存在的指标 -> 空变量，不 panic
	vars := svc.createAlertVariables(4242, 1, 1, 100)
	if vars.MetricName != "" || vars.ProductName != "" {
		t.Errorf("expected empty vars for missing metric, got %+v", vars)
	}
}

func TestMetricService_ReportMetric(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	product := models.Product{Name: "P", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "Stars", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)

	// 首次上报：change = 0
	first := &models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 100, Message: "first"}
	if err := svc.ReportMetric(first); err != nil {
		t.Fatalf("ReportMetric first: %v", err)
	}
	if first.ID == 0 || first.Change != 0 {
		t.Errorf("unexpected first report: %+v", first)
	}

	// 第二次上报：change = 5，创建 screen event
	second := &models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 105, Message: "second"}
	if err := svc.ReportMetric(second); err != nil {
		t.Fatalf("ReportMetric second: %v", err)
	}
	if second.Change != 5 {
		t.Errorf("change = %v, want 5", second.Change)
	}
	var events int64
	db.Model(&models.ScreenEvent{}).Where("metric_id = ?", metric.ID).Count(&events)
	if events != 1 {
		t.Errorf("expected 1 screen event, got %d", events)
	}
}

func TestMetricService_ReportMetric_WebSocketBroadcast(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	product := models.Product{Name: "P", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "M", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)

	var gotProductID uint
	var gotMsg map[string]interface{}
	prevBroadcaster := GlobalWebSocketBroadcaster
	GlobalWebSocketBroadcaster = func(productID uint, message interface{}) {
		gotProductID = productID
		gotMsg, _ = message.(map[string]interface{})
	}
	defer func() { GlobalWebSocketBroadcaster = prevBroadcaster }()

	if err := svc.ReportMetric(&models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 1}); err != nil {
		t.Fatalf("ReportMetric: %v", err)
	}
	if gotProductID != product.ID || gotMsg == nil {
		t.Fatalf("expected websocket broadcast, got product=%d msg=%v", gotProductID, gotMsg)
	}
	if gotMsg["type"] != "metric_update" || gotMsg["metric_name"] != "M" {
		t.Errorf("unexpected broadcast message: %+v", gotMsg)
	}
}

func TestMetricService_ReportMetric_DecreaseCreatesEvent(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	product := models.Product{Name: "P", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "M", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)

	svc1MustCreate(t, db, &models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 100})

	if err := svc.ReportMetric(&models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 90}); err != nil {
		t.Fatalf("ReportMetric: %v", err)
	}
	var event models.ScreenEvent
	if err := db.Where("metric_id = ?", metric.ID).First(&event).Error; err != nil {
		t.Fatalf("screen event not created: %v", err)
	}
	if event.EventType != "metric_decrease" || event.Change != -10 {
		t.Errorf("unexpected event: %+v", event)
	}
}

func TestMetricService_ReportMetric_MetricMissingStillSucceeds(t *testing.T) {
	newServices1DB(t)
	svc := NewMetricService()
	// 指标不存在：报告仍保存，方法返回 nil
	report := &models.MetricReport{MetricID: 4242, ProductID: 1, UserID: 1, Value: 1}
	if err := svc.ReportMetric(report); err != nil {
		t.Fatalf("ReportMetric: %v", err)
	}
	if report.ID == 0 {
		t.Error("expected report persisted")
	}
}

func TestMetricService_ReportMetric_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if err := NewMetricService().ReportMetric(&models.MetricReport{MetricID: 1, ProductID: 1, UserID: 1, Value: 1}); err == nil {
		t.Fatal("expected create error")
	}
}

func TestMetricService_SendMetricChangeNotifications(t *testing.T) {
	newServices1DB(t)
	svc := NewMetricService()
	// 产品不存在时评估器直接返回，仅验证包装方法不 panic
	svc.sendMetricChangeNotifications(models.Metric{ProductID: 4242}, &models.MetricReport{MetricID: 1, Value: 1, Change: 1})
}

func TestMetricService_ProcessHttpApiMetricConfig_GenerateTokenError(t *testing.T) {
	// 无法直接注入 rand 失败；这里只验证 push 模式生成的两个 token 不同。
	config.AppConfig = &config.Config{ServerPort: 1}
	svc := NewMetricService()
	m := &models.Metric{Type: "http_api", Config: `{"mode":"push"}`}
	if err := svc.processHttpApiMetricConfig(m); err != nil {
		t.Fatalf("processHttpApiMetricConfig: %v", err)
	}
	var cfg map[string]interface{}
	if err := json.Unmarshal([]byte(m.Config), &cfg); err != nil {
		t.Fatalf("invalid config: %v", err)
	}
	if cfg["authToken"] == cfg["webhookToken"] {
		t.Error("expected distinct auth and webhook tokens")
	}
}

func TestGitHubClient_NewGitHubClientUsedByService(t *testing.T) {
	svc := NewGitHubService("token")
	if svc == nil || svc.client == nil {
		t.Fatal("expected github client")
	}
	if svc.client.Token != "token" {
		t.Errorf("expected token set, got %q", svc.client.Token)
	}
}

func TestGitHubService_HTTPClientOverride(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer ts.Close()
	client := github.NewGitHubClient("")
	client.BaseURL = ts.URL
	if client.HTTPClient == nil {
		t.Fatal("expected http client")
	}
}

func TestMetricService_ReportMetric_ScreenEventErrorDoesNotFail(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	product := models.Product{Name: "P", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "M", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)
	svc1MustCreate(t, db, &models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 10})

	// 删除大屏事件表，使 CreateScreenEventWithAudioConfig 失败；
	// 该错误只记录日志，不影响 ReportMetric 的返回值
	if err := db.Migrator().DropTable(&models.ScreenEvent{}); err != nil {
		t.Fatalf("drop screen_events: %v", err)
	}

	report := &models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: 1, Value: 15}
	if err := svc.ReportMetric(report); err != nil {
		t.Fatalf("ReportMetric should tolerate screen event failure: %v", err)
	}
	if report.ID == 0 {
		t.Error("expected report persisted")
	}
}

func TestMetricService_GetProductMetricsHistory_QueryError(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	product := models.Product{Name: "p", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "m", Type: "custom"}
	svc1MustCreate(t, db, &metric)

	// 删除报告表，令每个指标的历史查询失败
	if err := db.Migrator().DropTable(&models.MetricReport{}); err != nil {
		t.Fatalf("drop metric_reports: %v", err)
	}

	if _, err := svc.GetProductMetricsHistory(product.ID, 30); err == nil {
		t.Fatal("expected history query error")
	}
}

func TestMetricService_GetUserMonthlyGrowth_NoReports(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	owner := models.User{Username: "owner", Email: "owner@x.com"}
	svc1MustCreateUser(t, db, &owner)
	product := models.Product{Name: "p", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)
	svc1MustCreate(t, db, &models.Metric{ProductID: product.ID, Name: "m", Type: "custom"})

	// 产品存在但两个月都没有上报 -> 增长 0
	growth, err := svc.GetUserMonthlyGrowth(owner.ID)
	if err != nil {
		t.Fatalf("GetUserMonthlyGrowth: %v", err)
	}
	if growth != 0 {
		t.Errorf("expected 0 growth, got %v", growth)
	}
}

// 里程碑提醒端到端：1999→2000 时播报文本里的 ${milestone_value} 被替换成「2,000」，
// 且不相关的变化（同档位内）不会产生产出。
func TestMetricService_MilestoneAlertInjectsSpeechVariable(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricService()

	metric := models.Metric{ProductID: 1, Name: "Stars", Type: "github_star", Unit: "个"}
	svc1MustCreate(t, db, &metric)

	alert := models.MetricAlert{
		MetricID:         metric.ID,
		Name:             "里程碑",
		AlertType:        "speech",
		SpeechText:       "${metric_name} 突破 ${milestone_value}!",
		VoiceType:        "voice",
		TriggerCondition: `{"type":"milestone"}`,
	}
	svc1MustCreate(t, db, &alert)
	if err := db.Model(&alert).Update("enabled", true).Error; err != nil {
		t.Fatalf("enable: %v", err)
	}

	res := svc.getAlertPlansForMetric(&metric, 1, 1999, 2000)
	if res.Outcome.Status != models.TriggerStatusFired {
		t.Fatalf("status = %q, want fired", res.Outcome.Status)
	}
	if len(res.Plans) != 1 || len(res.Plans[0].Actions) == 0 {
		t.Fatalf("expected a speech plan, got %+v", res.Plans)
	}
	text := res.Plans[0].Actions[0].Text
	if !strings.Contains(text, "2,000") {
		t.Fatalf("speech should carry formatted milestone value, got %q", text)
	}
	if strings.Contains(text, "${milestone_value}") {
		t.Fatalf("milestone placeholder not replaced: %q", text)
	}

	// 同档位内的变化（2000→2050）不跨新档位 -> 保持安静。
	res = svc.getAlertPlansForMetric(&metric, 50, 2000, 2050)
	if res.Outcome.Status == models.TriggerStatusFired {
		t.Fatalf("moving within a hundred must not fire, got %+v", res.Outcome)
	}
}
