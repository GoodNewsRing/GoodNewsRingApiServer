package handlers

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 分享接口是免登录的：不设任何认证中间件，直接 GET 必须拿到 200 与快照。
func TestShareSnapshotIsPublic(t *testing.T) {
	db := setupTestDBForH2(t)

	user := models.User{Username: "u", Email: "u@share.local", ApiToken: "tok-u-share"}
	db.Create(&user)
	product := models.Product{Name: "公开产品", OwnerID: user.ID, WebhookToken: "must-not-leak"}
	db.Create(&product)
	metric := models.Metric{ProductID: product.ID, Name: "Star", Unit: "个", Type: "github_star", Enabled: true}
	db.Create(&metric)
	db.Create(&models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: user.ID, Value: 42})

	h := NewShareHandler()
	c, w := h2NewJSONContext(http.MethodGet, "/api/products/1/share", "")
	h2SetParams(c, "id", "1")

	h.GetProductShareSnapshot(c)

	if w.Code != http.StatusOK {
		t.Fatalf("public share should be 200, got %d: %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if strings.Contains(body, "must-not-leak") || strings.Contains(body, "webhook_token") {
		t.Fatalf("share response leaked secrets: %s", body)
	}

	var resp struct {
		Snapshot struct {
			Product struct {
				Name string `json:"name"`
			} `json:"product"`
			Metrics []struct {
				Name  string  `json:"name"`
				Value float64 `json:"value"`
			} `json:"metrics"`
		} `json:"snapshot"`
	}
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatalf("bad json: %v", err)
	}
	if resp.Snapshot.Product.Name != "公开产品" {
		t.Fatalf("unexpected product: %+v", resp.Snapshot.Product)
	}
	if len(resp.Snapshot.Metrics) != 1 || resp.Snapshot.Metrics[0].Value != 42 {
		t.Fatalf("unexpected metrics: %+v", resp.Snapshot.Metrics)
	}
}

func TestShareSnapshotBadID(t *testing.T) {
	db := setupTestDBForH2(t)
	_ = db
	h := NewShareHandler()

	for _, id := range []string{"abc", "0"} {
		c, w := h2NewJSONContext(http.MethodGet, "/api/products/"+id+"/share", "")
		h2SetParams(c, "id", id)
		h.GetProductShareSnapshot(c)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("id %q should be 400, got %d", id, w.Code)
		}
	}
}

func TestShareSnapshotMissingProductIs404(t *testing.T) {
	db := setupTestDBForH2(t)
	_ = db
	h := NewShareHandler()
	c, w := h2NewJSONContext(http.MethodGet, "/api/products/99/share", "")
	h2SetParams(c, "id", "99")
	h.GetProductShareSnapshot(c)
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing product should be 404, got %d: %s", w.Code, w.Body.String())
	}
}
