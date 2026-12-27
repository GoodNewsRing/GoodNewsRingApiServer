package handlers

// 每日建议接口的验收测试：只认 JWT、空态是结论不是空数组、建议可直达。

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

type h1AdviceBody struct {
	Advice struct {
		Code    string `json:"code"`
		Advices []struct {
			Code      string                 `json:"code"`
			TitleCode string                 `json:"title_code"`
			Params    map[string]interface{} `json:"params"`
			Path      string                 `json:"path"`
			Priority  int                    `json:"priority"`
		} `json:"advices"`
		Total int `json:"total"`
		More  int `json:"more"`
	} `json:"advice"`
}

// 没有 JWT 会话 → 401：建议属于当前用户自己的产品，不能匿名取。
func TestH1AdviceTodayRequiresJWT(t *testing.T) {
	db := setupTestDBForH1(t)
	_ = db

	handler := NewAdviceHandler()
	c, w := h1NewContext("GET", "/api/advice/today", nil)
	// 只有 user_id、没有 auth_type=jwt：与 API token 身份同一种情况。
	c.Set("user_id", uint(1))

	handler.GetToday(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

// 新用户（无产品）→ no_products，且 advices 是 []不是 null。
func TestH1AdviceTodayNoProducts(t *testing.T) {
	db := setupTestDBForH1(t)
	if err := db.AutoMigrate(&models.ScreenEvent{}, &models.ProductNotification{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	user := h1CreateUser(t, db, "adv-empty", "adv-empty@example.com")

	handler := NewAdviceHandler()
	c, w := h1NewContext("GET", "/api/advice/today", nil)
	h1SetUser(c, user)
	handler.GetToday(c)

	h1ExpectStatus(t, w, http.StatusOK)

	var body map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	var advice struct {
		Code    string          `json:"code"`
		Advices json.RawMessage `json:"advices"`
	}
	if err := json.Unmarshal(body["advice"], &advice); err != nil {
		t.Fatalf("decode advice: %v", err)
	}
	if advice.Code != "no_products" {
		t.Fatalf("code = %q, want no_products", advice.Code)
	}
	if string(advice.Advices) == "null" {
		t.Fatalf("advices 序列化成了 null，前端会按 length 渲染：%s", w.Body.String())
	}
}

// 有问题的产品 → has_advice，至少一条建议带 title_code 与可直达 path。
func TestH1AdviceTodayHasAdvice(t *testing.T) {
	db := setupTestDBForH1(t)
	if err := db.AutoMigrate(&models.ScreenEvent{}, &models.ProductNotification{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	user := h1CreateUser(t, db, "adv-owner", "adv-owner@example.com")
	product := h1CreateProduct(t, db, user, "有问题的产品")
	// 一个启用指标、没有任何提醒 → no_alerts。
	metric := models.Metric{ProductID: product.ID, Name: "成单量", Unit: "单", Type: "custom", Enabled: true}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}

	handler := NewAdviceHandler()
	c, w := h1NewContext("GET", "/api/advice/today", nil)
	h1SetUser(c, user)
	handler.GetToday(c)

	h1ExpectStatus(t, w, http.StatusOK)

	var body h1AdviceBody
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Advice.Code != "has_advice" {
		t.Fatalf("code = %q, want has_advice: %s", body.Advice.Code, w.Body.String())
	}
	if len(body.Advice.Advices) == 0 {
		t.Fatal("has_advice 至少要有 1 条建议")
	}
	first := body.Advice.Advices[0]
	if first.TitleCode == "" {
		t.Fatalf("title_code 不能为空：%+v", first)
	}
	if first.Path == "" || first.Path[0] != '/' {
		t.Fatalf("path = %q，每条建议都要能直达", first.Path)
	}
	if first.Priority <= 0 {
		t.Fatalf("priority = %d，应大于 0（越小越靠前）", first.Priority)
	}
}

// workbench overview 必须挂上 advice_today，且与 /api/advice/today 同源（同一个服务）。
func TestH1WorkbenchOverviewCarriesAdvice(t *testing.T) {
	db := setupTestDBForH1(t)
	if err := db.AutoMigrate(&models.ScreenEvent{}, &models.ProductNotification{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	user := h1CreateUser(t, db, "wb-advice", "wb-advice@example.com")
	h1CreateProduct(t, db, user, "首页产品")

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
	raw, ok := overview["advice_today"]
	if !ok || string(raw) == "null" {
		t.Fatalf("overview.advice_today 缺失或为 null：%s", w.Body.String())
	}
	var advice struct {
		Code    string `json:"code"`
		Advices []struct {
			Path string `json:"path"`
		} `json:"advices"`
		CheckedAt time.Time `json:"checked_at"`
	}
	if err := json.Unmarshal(raw, &advice); err != nil {
		t.Fatalf("decode advice: %v", err)
	}
	if advice.Code == "" {
		t.Fatalf("advice_today.code 不能为空：%s", raw)
	}
}
