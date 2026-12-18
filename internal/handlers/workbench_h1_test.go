package handlers

import (
	"encoding/json"
	"net/http"
	"testing"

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
