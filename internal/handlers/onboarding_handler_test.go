package handlers

// 新手上手检查表在接口层的验收：5 步状态、路径与空态都必须可直接渲染。

import (
	"encoding/json"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

type h1OnboardingBody struct {
	Checklist struct {
		Steps []struct {
			Code   string            `json:"code"`
			Done   bool              `json:"done"`
			Path   string            `json:"path"`
			Params map[string]string `json:"params"`
		} `json:"steps"`
		Total        int    `json:"total"`
		DoneCount    int    `json:"done_count"`
		AllDone      bool   `json:"all_done"`
		NextStep     string `json:"next_step"`
		NextPath     string `json:"next_path"`
		ProductCount int    `json:"product_count"`
	} `json:"checklist"`
}

func h1DecodeOnboarding(t *testing.T, body []byte) h1OnboardingBody {
	t.Helper()
	var out h1OnboardingBody
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode: %v\n%s", err, string(body))
	}
	return out
}

// 新用户：200、5 步、全未完成、每步给路径、next 指向建产品。
func TestH1OnboardingChecklistNewUser(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "ob-new", "ob-new@example.com")

	handler := NewOnboardingHandler()
	c, w := h1NewContext("GET", "/api/onboarding/checklist", nil)
	h1SetUser(c, user)
	handler.GetChecklist(c)
	h1ExpectStatus(t, w, 200)

	got := h1DecodeOnboarding(t, w.Body.Bytes()).Checklist
	if got.Total != 5 || len(got.Steps) != 5 {
		t.Fatalf("want 5 steps, got total=%d len=%d", got.Total, len(got.Steps))
	}
	if got.AllDone || got.DoneCount != 0 {
		t.Fatalf("new user must not be done: %+v", got)
	}
	if got.NextStep != "product" || got.NextPath != "/products/create" {
		t.Fatalf("next = %q %q", got.NextStep, got.NextPath)
	}
	for _, s := range got.Steps {
		if s.Done {
			t.Fatalf("new user step should be pending: %+v", s)
		}
		if s.Path == "" {
			t.Fatalf("pending step must carry a path: %+v", s)
		}
	}
}

// 已有产品与指标时，第③步的路径必须带上产品/指标的 ID，直接可点。
func TestH1OnboardingChecklistPathsCarryIDs(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "ob-mid", "ob-mid@example.com")
	product := h1CreateProduct(t, db, user, "ob-product")
	metric := models.Metric{ProductID: product.ID, Name: "成单量", Type: "custom", Unit: "单", Enabled: true}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}

	handler := NewOnboardingHandler()
	c, w := h1NewContext("GET", "/api/onboarding/checklist", nil)
	h1SetUser(c, user)
	handler.GetChecklist(c)
	h1ExpectStatus(t, w, 200)

	got := h1DecodeOnboarding(t, w.Body.Bytes()).Checklist
	if got.ProductCount != 1 {
		t.Fatalf("product_count = %d, want 1", got.ProductCount)
	}
	var alertPath, channelPath string
	for _, s := range got.Steps {
		switch s.Code {
		case "alert":
			if s.Done {
				t.Fatalf("alert should be pending")
			}
			alertPath = s.Path
		case "channel":
			if s.Done {
				t.Fatalf("channel should be pending")
			}
			channelPath = s.Path
		}
	}
	if want := "/products/" + h1Itoa(product.ID) + "/metrics/" + h1Itoa(metric.ID) + "/alerts/create"; alertPath != want {
		t.Fatalf("alert path = %q, want %q", alertPath, want)
	}
	if want := "/products/" + h1Itoa(product.ID) + "/notifications"; channelPath != want {
		t.Fatalf("channel path = %q, want %q", channelPath, want)
	}
}

// 非 JWT（例如产品 token）访问必须 401：检查表是用户级只读视图。
func TestH1OnboardingChecklistRequiresJWT(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "ob-tok", "ob-tok@example.com")

	handler := NewOnboardingHandler()
	c, w := h1NewContext("GET", "/api/onboarding/checklist", nil)
	c.Set("user_id", user.ID)
	c.Set("auth_type", "api_token")
	handler.GetChecklist(c)
	h1ExpectStatus(t, w, 401)
}
