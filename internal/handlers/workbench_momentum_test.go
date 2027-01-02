package handlers

// 动量预测在接口层的验收：/workbench/overview 必须返回 momentum，
// 无数据时是可渲染空态（metrics 是空数组），有曲线时给出状态与 ETA。

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

type h1MomentumBody struct {
	Overview struct {
		Momentum struct {
			Code    string `json:"code"`
			Metrics []struct {
				Code             string   `json:"code"`
				MetricID         uint     `json:"metric_id"`
				Current          float64  `json:"current"`
				SampleDays       int      `json:"sample_days"`
				Speed            float64  `json:"speed"`
				PrevSpeed        float64  `json:"prev_speed"`
				TargetValue      float64  `json:"target_value"`
				TargetReached    bool     `json:"target_reached"`
				TargetReachedAt  *string  `json:"target_reached_at"`
				TargetReachedVal *float64 `json:"target_reached_value"`
				Remaining        *float64 `json:"remaining"`
				EtaDays          *int     `json:"eta_days"`
				NextMilestone    float64  `json:"next_milestone"`
				MilestoneEtaDays *int     `json:"milestone_eta_days"`
			} `json:"metrics"`
			Skipped []struct {
				Code       string `json:"code"`
				MetricID   uint   `json:"metric_id"`
				SampleDays int    `json:"sample_days"`
			} `json:"skipped"`
		} `json:"momentum"`
	} `json:"overview"`
}

func h1DecodeMomentum(t *testing.T, body []byte) h1MomentumBody {
	t.Helper()
	var out h1MomentumBody
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode: %v\n%s", err, string(body))
	}
	return out
}

// 新用户没有任何产品 → momentum.code = no_data，metrics 是空数组不是 null（前端按 length 渲染）。
func TestH1WorkbenchMomentumNoProducts(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "wb-mom-new", "wb-mom-new@example.com")

	handler := NewWorkbenchHandler()
	c, w := h1NewContext("GET", "/api/workbench/overview", nil)
	h1SetUser(c, user)
	handler.GetOverview(c)
	h1ExpectStatus(t, w, 200)

	if !strings.Contains(w.Body.String(), `"momentum"`) {
		t.Fatalf("响应里没有 momentum：%s", w.Body.String())
	}
	got := h1DecodeMomentum(t, w.Body.Bytes()).Overview.Momentum
	if got.Code != "no_data" {
		t.Fatalf("code = %q, want no_data", got.Code)
	}
	if got.Metrics == nil {
		t.Fatalf("metrics 不能是 null：%s", w.Body.String())
	}
}

// 一条稳定上升的曲线 → has_data，speed 为正，带下一档与 ETA；目标未达成时给 remaining。
func TestH1WorkbenchMomentumHasData(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "wb-mom-base", "wb-mom-base@example.com")
	product := h1CreateProduct(t, db, user, "动量产品")
	metric := models.Metric{ProductID: product.ID, Name: "成单量", Unit: "单", Type: "custom", Enabled: true, TargetValue: 500}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	// 每天 +10，从 14 天前到昨天，共 14 个样本：100 → 230。
	now := time.Now().In(time.Local)
	day := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.Local)
	for i := 14; i >= 1; i-- {
		if err := db.Create(&models.MetricReport{
			MetricID: metric.ID, ProductID: product.ID, UserID: user.ID,
			Value: 100 + float64(14-i)*10, CreatedAt: day.AddDate(0, 0, -i),
		}).Error; err != nil {
			t.Fatalf("create report: %v", err)
		}
	}

	handler := NewWorkbenchHandler()
	c, w := h1NewContext("GET", "/api/workbench/overview", nil)
	h1SetUser(c, user)
	handler.GetOverview(c)
	h1ExpectStatus(t, w, 200)

	got := h1DecodeMomentum(t, w.Body.Bytes()).Overview.Momentum
	if got.Code != "has_data" {
		t.Fatalf("code = %q, want has_data：%s", got.Code, w.Body.String())
	}
	if len(got.Metrics) != 1 {
		t.Fatalf("metrics len = %d, want 1", len(got.Metrics))
	}
	m := got.Metrics[0]
	if m.Current != 230 {
		t.Fatalf("current = %v, want 230", m.Current)
	}
	if m.SampleDays != 14 {
		t.Fatalf("sample_days = %d, want 14", m.SampleDays)
	}
	if m.Speed <= 0 {
		t.Fatalf("speed = %v, want > 0", m.Speed)
	}
	if m.Remaining == nil || *m.Remaining != 270 {
		t.Fatalf("remaining = %v, want 270（500-230）", m.Remaining)
	}
	// 每天 +10，离目标 270 → 27 天
	if m.EtaDays == nil || *m.EtaDays != 27 {
		t.Fatalf("eta_days = %v, want 27", m.EtaDays)
	}
	if m.NextMilestone != 300 {
		t.Fatalf("next_milestone = %v, want 300", m.NextMilestone)
	}
}

// 目标已达成：接口带 target_reached + 达成时刻 + 达成值，且不再给 remaining/eta。
//
// 这是任务里「达成信息可查（接口或战报字段带达成日与达成值）」的接口侧证据：
// 前端动量卡与建议卡都读这几个字段，缺一个就只能继续显示「还差」。
func TestH1WorkbenchMomentumTargetReached(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "wb-mom-hit", "wb-mom-hit@example.com")
	product := h1CreateProduct(t, db, user, "达成产品")
	metric := models.Metric{ProductID: product.ID, Name: "成单量", Unit: "单", Type: "custom", Enabled: true, TargetValue: 200}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	// 每天 +20，从 14 天前到昨天：100 → 380，中途（第 6 天）越过 200。
	now := time.Now().In(time.Local)
	day := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.Local)
	var crossedAt time.Time
	for i := 14; i >= 1; i-- {
		at := day.AddDate(0, 0, -i)
		value := 100 + float64(14-i)*20
		if crossedAt.IsZero() && value >= 200 {
			crossedAt = at
		}
		if err := db.Create(&models.MetricReport{
			MetricID: metric.ID, ProductID: product.ID, UserID: user.ID,
			Value: value, CreatedAt: at,
		}).Error; err != nil {
			t.Fatalf("create report: %v", err)
		}
	}

	handler := NewWorkbenchHandler()
	c, w := h1NewContext("GET", "/api/workbench/overview", nil)
	h1SetUser(c, user)
	handler.GetOverview(c)
	h1ExpectStatus(t, w, 200)

	got := h1DecodeMomentum(t, w.Body.Bytes()).Overview.Momentum
	if got.Code != "has_data" || len(got.Metrics) != 1 {
		t.Fatalf("code = %q metrics = %d，want has_data/1：%s", got.Code, len(got.Metrics), w.Body.String())
	}
	m := got.Metrics[0]
	if !m.TargetReached {
		t.Fatalf("target_reached = false，want true（当前 380 >= 目标 200）")
	}
	if m.TargetReachedAt == nil {
		t.Fatalf("达成后必须带 target_reached_at")
	}
	if want := crossedAt.In(time.Local).Format(time.RFC3339); *m.TargetReachedAt != want {
		t.Fatalf("target_reached_at = %q, want %q（第一条越过目标的上报）", *m.TargetReachedAt, want)
	}
	if m.TargetReachedVal == nil || *m.TargetReachedVal != 200 {
		t.Fatalf("target_reached_value = %v, want 200（跨越那一刻的值）", m.TargetReachedVal)
	}
	if m.Remaining != nil {
		t.Fatalf("达成后 remaining 必须是 null：%v", *m.Remaining)
	}
	if m.EtaDays != nil {
		t.Fatalf("达成后 eta_days 必须是 null：%v", *m.EtaDays)
	}
}

// 样本不足的指标只进 skipped、不进主列表：不能让「3 天数据」冒充动量结论。
func TestH1WorkbenchMomentumInsufficientSample(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "wb-mom-few", "wb-mom-few@example.com")
	product := h1CreateProduct(t, db, user, "少数据产品")
	metric := models.Metric{ProductID: product.ID, Name: "下载量", Unit: "次", Type: "custom", Enabled: true}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	now := time.Now().In(time.Local)
	day := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.Local)
	for i := 3; i >= 1; i-- {
		if err := db.Create(&models.MetricReport{
			MetricID: metric.ID, ProductID: product.ID, UserID: user.ID,
			Value: 50 + float64(3-i)*5, CreatedAt: day.AddDate(0, 0, -i),
		}).Error; err != nil {
			t.Fatalf("create report: %v", err)
		}
	}

	handler := NewWorkbenchHandler()
	c, w := h1NewContext("GET", "/api/workbench/overview", nil)
	h1SetUser(c, user)
	handler.GetOverview(c)
	h1ExpectStatus(t, w, 200)

	got := h1DecodeMomentum(t, w.Body.Bytes()).Overview.Momentum
	if got.Code != "no_data" {
		t.Fatalf("code = %q, want no_data", got.Code)
	}
	if len(got.Metrics) != 0 {
		t.Fatalf("样本不足不该进主列表：%+v", got.Metrics)
	}
	if len(got.Skipped) != 1 || got.Skipped[0].SampleDays != 3 {
		t.Fatalf("skipped = %+v, want 1 条 sample_days=3", got.Skipped)
	}
}
