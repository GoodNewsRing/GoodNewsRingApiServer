package handlers

// 进阶清单接口的验收：只认 JWT、零静默期提醒给出可点击的下一步、
// 全部配好时返回 all_configured 的正面结论。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

type h1AdvancedBody struct {
	Advanced struct {
		Code      string `json:"code"`
		Total     int    `json:"total"`
		DoneCount int    `json:"done_count"`
		AllDone   bool   `json:"all_done"`
		NextStep  string `json:"next_step"`
		NextPath  string `json:"next_path"`
		Steps     []struct {
			Code   string                 `json:"code"`
			Done   bool                   `json:"done"`
			Path   string                 `json:"path"`
			Params map[string]interface{} `json:"params"`
		} `json:"steps"`
	} `json:"advanced"`
}

func h1MigrateAdvanced(t *testing.T, db interface {
	AutoMigrate(dst ...interface{}) error
}) {
	t.Helper()
	if err := db.AutoMigrate(&models.ScreenEvent{}, &models.ProductNotification{}, &models.DashboardWidget{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
}

// 没有 JWT 会话 → 401：进阶清单属于当前用户自己的配置，不能匿名取。
func TestH1AdvanceChecklistRequiresJWT(t *testing.T) {
	_ = setupTestDBForH1(t)
	handler := NewAdvanceChecklistHandler()
	c, w := h1NewContext("GET", "/api/onboarding/advanced", nil)
	c.Set("user_id", uint(1)) // 只有 user_id，没有 auth_type=jwt
	handler.GetChecklist(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

// 零静默期提醒 → 第一步「给提醒加静默期」，next_path 直达该提醒编辑页。
func TestH1AdvanceChecklistCooldownFirst(t *testing.T) {
	db := setupTestDBForH1(t)
	h1MigrateAdvanced(t, db)
	user := h1CreateUser(t, db, "adv-advance", "adv-advance@example.com")
	product := h1CreateProduct(t, db, user, "进阶产品")
	metric := models.Metric{ProductID: product.ID, Name: "Stars", Type: "github_star", Enabled: true}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	alert := models.MetricAlert{
		MetricID: metric.ID, Name: "每涨就响", Enabled: true,
		CooldownMinutes: 0, TriggerCondition: `{"type":"any"}`,
	}
	if err := db.Create(&alert).Error; err != nil {
		t.Fatalf("create alert: %v", err)
	}

	handler := NewAdvanceChecklistHandler()
	c, w := h1NewContext("GET", "/api/onboarding/advanced", nil)
	h1SetUser(c, user)
	handler.GetChecklist(c)
	h1ExpectStatus(t, w, http.StatusOK)

	var body h1AdvancedBody
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Advanced.Code != "has_next" {
		t.Fatalf("code = %q, want has_next: %s", body.Advanced.Code, w.Body.String())
	}
	if body.Advanced.NextStep != "quiet_period" {
		t.Fatalf("next_step = %q, want quiet_period", body.Advanced.NextStep)
	}
	wantPath := fmt.Sprintf("/products/%d/metrics/%d/alerts/%d/edit", product.ID, metric.ID, alert.ID)
	if body.Advanced.NextPath != wantPath {
		t.Fatalf("next_path = %q, want %q", body.Advanced.NextPath, wantPath)
	}
	if body.Advanced.Total != 4 {
		t.Fatalf("total = %d, want 4（清单固定四步）", body.Advanced.Total)
	}
}

// 全部配好 → all_configured：四步 done、没有下一步。
func TestH1AdvanceChecklistAllConfigured(t *testing.T) {
	db := setupTestDBForH1(t)
	h1MigrateAdvanced(t, db)
	user := h1CreateUser(t, db, "adv-done", "adv-done@example.com")
	product := h1CreateProduct(t, db, user, "全配好产品")

	stars := models.Metric{ProductID: product.ID, Name: "Stars", Type: "github_star", Enabled: true, TargetValue: 1000}
	forks := models.Metric{ProductID: product.ID, Name: "Forks", Type: "github_fork", Enabled: true}
	for _, m := range []*models.Metric{&stars, &forks} {
		if err := db.Create(m).Error; err != nil {
			t.Fatalf("create metric: %v", err)
		}
		if err := db.Create(&models.MetricAlert{
			MetricID: m.ID, Name: m.Name + "提醒", Enabled: true,
			CooldownMinutes: 10, TriggerCondition: `{"type":"milestone","milestone":100}`,
		}).Error; err != nil {
			t.Fatalf("create alert: %v", err)
		}
	}
	if err := db.Create(&models.DashboardWidget{
		UserID: user.ID, Type: models.WidgetTypeBar, Title: "一屏对比",
		MetricIDs: fmt.Sprintf("[%d,%d]", stars.ID, forks.ID), Span: 6,
	}).Error; err != nil {
		t.Fatalf("create widget: %v", err)
	}

	handler := NewAdvanceChecklistHandler()
	c, w := h1NewContext("GET", "/api/onboarding/advanced", nil)
	h1SetUser(c, user)
	handler.GetChecklist(c)
	h1ExpectStatus(t, w, http.StatusOK)

	var body h1AdvancedBody
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Advanced.Code != "all_configured" || !body.Advanced.AllDone {
		t.Fatalf("code=%q all_done=%v，期望 all_configured/true：%s", body.Advanced.Code, body.Advanced.AllDone, w.Body.String())
	}
	if body.Advanced.DoneCount != body.Advanced.Total {
		t.Fatalf("done = %d/%d", body.Advanced.DoneCount, body.Advanced.Total)
	}
	if body.Advanced.NextPath != "" {
		t.Fatalf("全部完成时不该给下一步路径：%q", body.Advanced.NextPath)
	}
}
