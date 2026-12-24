package handlers

// 今日战报在接口层的验收：/workbench/overview 必须返回 today_story，
// 且无数据时是一个可渲染的空态（code=quiet），不是 null、不报错。

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 新用户没有任何产品 → today_story.code = no_products，前端据此渲染引导态。
func TestH1WorkbenchTodayStoryForNewUser(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "wb-story-new", "wb-story-new@example.com")

	handler := NewWorkbenchHandler()
	c, w := h1NewContext("GET", "/api/workbench/overview", nil)
	h1SetUser(c, user)
	handler.GetOverview(c)

	h1ExpectStatus(t, w, 200)

	var body struct {
		Overview struct {
			TodayStory json.RawMessage `json:"today_story"`
		} `json:"overview"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if string(body.Overview.TodayStory) == "null" || len(body.Overview.TodayStory) == 0 {
		t.Fatalf("today_story 不应为空（前端会计数渲染）：%s", w.Body.String())
	}

	var story struct {
		Code  string          `json:"code"`
		Lines json.RawMessage `json:"lines"`
	}
	if err := json.Unmarshal(body.Overview.TodayStory, &story); err != nil {
		t.Fatalf("decode today_story: %v", err)
	}
	if story.Code != "no_products" {
		t.Fatalf("code = %q, want no_products", story.Code)
	}
	if string(story.Lines) == "null" {
		t.Fatalf("today_story.lines 不能是 null：%s", w.Body.String())
	}
}

// 有产品、今天有上报 → today_story 带 code 与统计参数，lines 至少能展开。
func TestH1WorkbenchTodayStoryHasUpdates(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "wb-story-upd", "wb-story-upd@example.com")
	product := h1CreateProduct(t, db, user, "战报产品")
	metric := models.Metric{ProductID: product.ID, Name: "成单量", Unit: "单", Type: "custom", Enabled: true}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	if err := db.Create(&models.MetricReport{
		MetricID: metric.ID, ProductID: product.ID, UserID: user.ID,
		Value: 120, Change: 20, CreatedAt: time.Now(),
	}).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}

	handler := NewWorkbenchHandler()
	c, w := h1NewContext("GET", "/api/workbench/overview", nil)
	h1SetUser(c, user)
	handler.GetOverview(c)

	h1ExpectStatus(t, w, 200)

	var body struct {
		Overview struct {
			TodayStory struct {
				Code   string                 `json:"code"`
				Params map[string]interface{} `json:"params"`
				Lines  []struct {
					Code   string                 `json:"code"`
					Params map[string]interface{} `json:"params"`
				} `json:"lines"`
			} `json:"today_story"`
		} `json:"overview"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	story := body.Overview.TodayStory
	if story.Code == "" {
		t.Fatalf("today_story.code 缺失：%s", w.Body.String())
	}
	if story.Code != "updates_only" && story.Code != "highlights" {
		t.Fatalf("code = %q, 有今天的数据时应是 updates_only/highlights", story.Code)
	}
	if story.Params["updates"] != float64(1) {
		t.Fatalf("params.updates = %v, want 1", story.Params["updates"])
	}
}
