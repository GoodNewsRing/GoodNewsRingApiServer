package services

// 进阶清单：上手检查表回答「怎么让锣响第一次」，进阶清单回答「响了之后怎么让它更聪明」。
// 四步固定顺序：给提醒加静默期 → 加里程碑档位 → 给指标设目标 → 加多指标对比卡。
//
// 这组用例钉住三件事：
//   1. 体检的 zero_cooldown 事实必须原样进入第一步（同一个事实不能有两套判定）；
//   2. 下一步永远只有一个（一次只催一件事，全部做完才是 all_configured）；
//   3. 没有产品时是 no_products，而不是一个「全配好了」的假结论。

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// addAdvanceGitHubMetric 建一个高频同步（github_*）指标：体检的静默期规则只对这类指标生效。
func addAdvanceGitHubMetric(t *testing.T, db *gorm.DB, productID uint, name string) models.Metric {
	t.Helper()
	m := models.Metric{ProductID: productID, Name: name, Type: "github_star", Enabled: true}
	if err := db.Create(&m).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	return m
}

// addAdvanceCompareWidget 建一张「多指标横向对比」卡片：进阶第四步的完成证据。
func addAdvanceCompareWidget(t *testing.T, db *gorm.DB, userID uint, metricIDs ...uint) {
	t.Helper()
	idsJSON, err := json.Marshal(metricIDs)
	if err != nil {
		t.Fatalf("marshal metric ids: %v", err)
	}
	w := models.DashboardWidget{
		UserID: userID, Type: models.WidgetTypeBar, Title: "一屏对比",
		MetricIDs: string(idsJSON), Span: 6,
	}
	if err := db.Create(&w).Error; err != nil {
		t.Fatalf("create widget: %v", err)
	}
}

// TestAdvanceChecklistCooldownStepFirst 有零静默期提醒时，第一步必须是「给提醒加静默期」，
// 且带着 metric_name / alert_name / 提醒编辑页路径——用户在建议卡上点一下就能去改。
func TestAdvanceChecklistCooldownStepFirst(t *testing.T) {
	db, userID, productID := adviceSetup(t)
	metric := addAdvanceGitHubMetric(t, db, productID, "Stars")
	alert := models.MetricAlert{
		MetricID: metric.ID, Name: "每涨就响", Enabled: true,
		CooldownMinutes: 0, TriggerCondition: `{"type":"any"}`,
	}
	if err := db.Create(&alert).Error; err != nil {
		t.Fatalf("create alert: %v", err)
	}

	cl := NewAdvanceChecklistServiceWithDB(db).Build(userID, time.Now())
	if cl.Code != AdvanceChecklistHasNext {
		t.Fatalf("code = %q, want %q: %+v", cl.Code, AdvanceChecklistHasNext, cl)
	}
	if cl.NextStep != AdvanceStepCooldown {
		t.Fatalf("next_step = %q, want %q（静默期排第一）", cl.NextStep, AdvanceStepCooldown)
	}
	wantPath := fmt.Sprintf("/products/%d/metrics/%d/alerts/%d/edit", productID, metric.ID, alert.ID)
	if cl.NextPath != wantPath {
		t.Fatalf("next_path = %q, want %q", cl.NextPath, wantPath)
	}

	var cooldown *AdvanceStep
	for i := range cl.Steps {
		if cl.Steps[i].Code == AdvanceStepCooldown {
			cooldown = &cl.Steps[i]
		}
	}
	if cooldown == nil || cooldown.Done {
		t.Fatalf("静默期这一步应当未完成：%+v", cl.Steps)
	}
	if got := cooldown.Params["metric_name"]; got != "Stars" {
		t.Fatalf("metric_name = %v, want Stars", got)
	}
	if got := cooldown.Params["alert_name"]; got != "每涨就响" {
		t.Fatalf("alert_name = %v, want 每涨就响", got)
	}
	if got := cooldown.Params["path"]; got != wantPath {
		t.Fatalf("params.path = %v, want %q", got, wantPath)
	}
}

// TestAdvanceChecklistNextIsMilestone 静默期补齐后，下一步推进到里程碑档位（一次只催一件事）。
func TestAdvanceChecklistNextIsMilestone(t *testing.T) {
	db, userID, productID := adviceSetup(t)
	metric := addAdvanceGitHubMetric(t, db, productID, "Stars")
	alert := models.MetricAlert{
		MetricID: metric.ID, Name: "有静默期的提醒", Enabled: true,
		CooldownMinutes: 15, TriggerCondition: `{"type":"any"}`,
	}
	if err := db.Create(&alert).Error; err != nil {
		t.Fatalf("create alert: %v", err)
	}

	cl := NewAdvanceChecklistServiceWithDB(db).Build(userID, time.Now())
	if cl.NextStep != AdvanceStepMilestone {
		t.Fatalf("next_step = %q, want %q: %+v", cl.NextStep, AdvanceStepMilestone, cl.Steps)
	}
	wantPath := fmt.Sprintf("/products/%d/metrics/%d/alerts/create", productID, metric.ID)
	if cl.NextPath != wantPath {
		t.Fatalf("next_path = %q, want %q（直达这条指标的建提醒页）", cl.NextPath, wantPath)
	}
	if got := cl.NextParams["metric_name"]; got != "Stars" {
		t.Fatalf("metric_name = %v, want Stars", got)
	}
}

// TestAdvanceChecklistAllConfigured 四步齐了 → all_configured 正面结论，不剩下一步。
func TestAdvanceChecklistAllConfigured(t *testing.T) {
	db, userID, productID := adviceSetup(t)
	metric := models.Metric{
		ProductID: productID, Name: "Stars", Type: "github_star",
		Enabled: true, TargetValue: 1000,
	}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	alert := models.MetricAlert{
		MetricID: metric.ID, Name: "跨过整百就响", Enabled: true,
		CooldownMinutes: 10, TriggerCondition: `{"type":"milestone","milestone":100}`,
	}
	if err := db.Create(&alert).Error; err != nil {
		t.Fatalf("create alert: %v", err)
	}
	// 对比卡需要至少两个指标：再建一个，并落一张 bar 卡片。
	second := models.Metric{ProductID: productID, Name: "Forks", Type: "github_fork", Enabled: true}
	if err := db.Create(&second).Error; err != nil {
		t.Fatalf("create second metric: %v", err)
	}
	addAdvanceCompareWidget(t, db, userID, metric.ID, second.ID)

	cl := NewAdvanceChecklistServiceWithDB(db).Build(userID, time.Now())
	if cl.Code != AdvanceChecklistAllConfigured {
		t.Fatalf("code = %q, want %q: %+v", cl.Code, AdvanceChecklistAllConfigured, cl.Steps)
	}
	if cl.DoneCount != cl.Total || cl.Total == 0 {
		t.Fatalf("done = %d/%d，期望全部完成", cl.DoneCount, cl.Total)
	}
	if cl.NextStep != "" || cl.NextPath != "" {
		t.Fatalf("全部完成时不该再有下一步：step=%q path=%q", cl.NextStep, cl.NextPath)
	}
}

// TestAdvanceChecklistNoProducts 空用户是 no_products：不能给一个「全配好了」的假结论。
func TestAdvanceChecklistNoProducts(t *testing.T) {
	db, userID, _ := adviceSetup(t)
	if err := db.Where("owner_id = ?", userID).Delete(&models.Product{}).Error; err != nil {
		t.Fatalf("delete products: %v", err)
	}
	cl := NewAdvanceChecklistServiceWithDB(db).Build(userID, time.Now())
	if cl.Code != AdvanceChecklistNoProducts {
		t.Fatalf("code = %q, want %q", cl.Code, AdvanceChecklistNoProducts)
	}
	if len(cl.Steps) != 0 {
		t.Fatalf("没有产品时不该有步骤：%+v", cl.Steps)
	}
}
