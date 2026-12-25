package handlers

// 上周同日对比在接口层的验收：/workbench/overview 必须返回 week_compare，
// 无数据时是可渲染空态（metrics 是空数组），有对照时 percent 是真实数值。

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

type h1WeekCompareBody struct {
	Overview struct {
		WeekCompare struct {
			Code          string `json:"code"`
			ComparedCount int    `json:"compared_count"`
			Metrics       []struct {
				Code     string   `json:"code"`
				MetricID uint     `json:"metric_id"`
				Current  float64  `json:"current"`
				LastWeek *float64 `json:"last_week"`
				Percent  *float64 `json:"percent"`
			} `json:"metrics"`
		} `json:"week_compare"`
	} `json:"overview"`
}

func h1DecodeWeekCompare(t *testing.T, body []byte) h1WeekCompareBody {
	t.Helper()
	var out h1WeekCompareBody
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode: %v\n%s", err, string(body))
	}
	return out
}

// 新用户没有任何产品 → week_compare.code = no_data，metrics 是空数组不是 null。
func TestH1WorkbenchWeekCompareNoProducts(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "wb-week-new", "wb-week-new@example.com")

	handler := NewWorkbenchHandler()
	c, w := h1NewContext("GET", "/api/workbench/overview", nil)
	h1SetUser(c, user)
	handler.GetOverview(c)
	h1ExpectStatus(t, w, 200)

	if !strings.Contains(w.Body.String(), `"week_compare"`) {
		t.Fatalf("响应里没有 week_compare：%s", w.Body.String())
	}
	got := h1DecodeWeekCompare(t, w.Body.Bytes()).Overview.WeekCompare
	if got.Code != "no_data" {
		t.Fatalf("code = %q, want no_data", got.Code)
	}
	if got.Metrics == nil {
		t.Fatalf("metrics 不能是 null：%s", w.Body.String())
	}
	if got.ComparedCount != 0 {
		t.Fatalf("compared_count = %d, want 0", got.ComparedCount)
	}
}

// 有上周同日基准 → code=has_data，percent 是真实百分比。
func TestH1WorkbenchWeekCompareHasBaseline(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "wb-week-base", "wb-week-base@example.com")
	product := h1CreateProduct(t, db, user, "对比产品")
	metric := models.Metric{ProductID: product.ID, Name: "成单量", Unit: "单", Type: "custom", Enabled: true}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	now := time.Now()
	for _, r := range []struct {
		value float64
		at    time.Time
	}{{100, now.AddDate(0, 0, -8)}, {150, now}} {
		if err := db.Create(&models.MetricReport{
			MetricID: metric.ID, ProductID: product.ID, UserID: user.ID,
			Value: r.value, CreatedAt: r.at,
		}).Error; err != nil {
			t.Fatalf("create report: %v", err)
		}
	}

	handler := NewWorkbenchHandler()
	c, w := h1NewContext("GET", "/api/workbench/overview", nil)
	h1SetUser(c, user)
	handler.GetOverview(c)
	h1ExpectStatus(t, w, 200)

	got := h1DecodeWeekCompare(t, w.Body.Bytes()).Overview.WeekCompare
	if got.Code != "has_data" {
		t.Fatalf("code = %q, want has_data：%s", got.Code, w.Body.String())
	}
	if got.ComparedCount != 1 {
		t.Fatalf("compared_count = %d, want 1", got.ComparedCount)
	}
	if len(got.Metrics) != 1 {
		t.Fatalf("metrics len = %d, want 1", len(got.Metrics))
	}
	m := got.Metrics[0]
	if m.Code != "compared" {
		t.Fatalf("metric code = %q, want compared", m.Code)
	}
	if m.LastWeek == nil || *m.LastWeek != 100 {
		t.Fatalf("last_week = %v, want 100", m.LastWeek)
	}
	if m.Percent == nil || *m.Percent != 50 {
		t.Fatalf("percent = %v, want 50", m.Percent)
	}
}

// 只有一周内的数据 → no_baseline，前端必须显示提示而不是 0%。
func TestH1WorkbenchWeekCompareNoBaseline(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "wb-week-nobase", "wb-week-nobase@example.com")
	product := h1CreateProduct(t, db, user, "新上线产品")
	metric := models.Metric{ProductID: product.ID, Name: "注册量", Unit: "人", Type: "custom", Enabled: true}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	if err := db.Create(&models.MetricReport{
		MetricID: metric.ID, ProductID: product.ID, UserID: user.ID,
		Value: 42, CreatedAt: time.Now().AddDate(0, 0, -2),
	}).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}

	handler := NewWorkbenchHandler()
	c, w := h1NewContext("GET", "/api/workbench/overview", nil)
	h1SetUser(c, user)
	handler.GetOverview(c)
	h1ExpectStatus(t, w, 200)

	got := h1DecodeWeekCompare(t, w.Body.Bytes()).Overview.WeekCompare
	if len(got.Metrics) != 1 {
		t.Fatalf("metrics len = %d, want 1", len(got.Metrics))
	}
	m := got.Metrics[0]
	if m.Code != "no_baseline" {
		t.Fatalf("metric code = %q, want no_baseline", m.Code)
	}
	if m.LastWeek != nil {
		t.Fatalf("no_baseline 时 last_week 必须是 null，实际 %v", *m.LastWeek)
	}
	if m.Percent != nil {
		t.Fatalf("no_baseline 时 percent 必须是 null，实际 %v", *m.Percent)
	}
}
