package handlers

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 首页趋势卡片按 overview.metric_trends.length 渲染。新用户没有任何指标时，
// 这个字段要是序列化成 null，前端会直接 TypeError 白屏——这里锁定空数组。
func TestH1WorkbenchOverviewEmptyListsSerializeAsArrays(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "wb-empty", "wb-empty@example.com")
	h1CreateProduct(t, db, user, "空产品")

	if err := db.AutoMigrate(&models.ScreenEvent{}, &models.ProductNotification{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	handler := NewWorkbenchHandler()
	c, w := h1NewContext("GET", "/api/workbench/overview", nil)
	h1SetUser(c, user)
	handler.GetOverview(c)

	h1ExpectStatus(t, w, http.StatusOK)

	var body map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	var overview map[string]json.RawMessage
	if err := json.Unmarshal(body["overview"], &overview); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	for _, field := range []string{"products", "metric_trends"} {
		if string(overview[field]) == "null" {
			t.Fatalf("%s 序列化成了 null，前端会白屏：%s", field, w.Body.String())
		}
	}
}

// TestH1WorkbenchMetricTrendsFreshness 覆盖首页趋势卡的时效与新用户可见性：
//  1. 一条 5 天前的上报要带 freshness.level=stale 与 age_hours；
//  2. 一个从未上报的指标不能再被 continue 丢掉——卡片要能说「接入后还没数据」；
//  3. 从未上报的排在有数据的后面，不能挤掉今天刚上报的指标。
func TestH1WorkbenchMetricTrendsFreshness(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "wb-fresh", "wb-fresh@example.com")
	product := h1CreateProduct(t, db, user, "时效产品")

	oldMetric := models.Metric{ProductID: product.ID, Name: "老指标", Unit: "个", Type: "custom", Enabled: true}
	if err := db.Create(&oldMetric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	emptyMetric := models.Metric{ProductID: product.ID, Name: "空指标", Unit: "个", Type: "custom", Enabled: true}
	if err := db.Create(&emptyMetric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	if err := db.Create(&models.MetricReport{
		MetricID: oldMetric.ID, ProductID: product.ID, UserID: user.ID,
		Value: 10, Change: 1, CreatedAt: time.Now().Add(-120 * time.Hour),
	}).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}

	if err := db.AutoMigrate(&models.ScreenEvent{}, &models.ProductNotification{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	handler := NewWorkbenchHandler()
	c, w := h1NewContext("GET", "/api/workbench/overview", nil)
	h1SetUser(c, user)
	handler.GetOverview(c)
	h1ExpectStatus(t, w, http.StatusOK)

	var body struct {
		Overview struct {
			MetricTrends []struct {
				MetricID  uint                   `json:"metric_id"`
				HasData   bool                   `json:"has_data"`
				Freshness map[string]interface{} `json:"freshness"`
			} `json:"metric_trends"`
		} `json:"overview"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	trends := body.Overview.MetricTrends
	if len(trends) != 2 {
		t.Fatalf("从未上报的指标不能被丢（首页要能说它一直是空的），got %d trends", len(trends))
	}
	first := trends[0]
	if first.MetricID != oldMetric.ID || !first.HasData {
		t.Fatalf("有数据的指标要排最前，got first=%+v", first)
	}
	if first.Freshness["level"] != "stale" {
		t.Fatalf("5 天前必须 stale，got %v", first.Freshness)
	}
	age, _ := first.Freshness["age_hours"].(float64)
	if age < 119 || age > 121 {
		t.Fatalf("age_hours = %v, want ~120", age)
	}
	second := trends[1]
	if second.MetricID != emptyMetric.ID || second.HasData {
		t.Fatalf("从未上报的应排最后，got %+v", second)
	}
	if second.Freshness["level"] != "never" {
		t.Fatalf("从未上报必须 level=never，got %v", second.Freshness)
	}
}
