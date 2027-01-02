package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/auth"
	"github.com/gin-gonic/gin"
)

// h2ImportBody 把 (时间, 值) 拼成交付给接口的 JSON，时间用自家导出格式。
func h2ImportBody(rows ...struct {
	Value float64
	Ts    time.Time
}) string {
	type row struct {
		Value      float64 `json:"value"`
		ReportedAt string  `json:"reported_at"`
	}
	payload := struct {
		Reports []row `json:"reports"`
	}{}
	for _, r := range rows {
		payload.Reports = append(payload.Reports, row{Value: r.Value, ReportedAt: r.Ts.Format("2006-01-02 15:04:05")})
	}
	b, _ := json.Marshal(payload)
	return string(b)
}

// 验收 #1 主体（HTTP 层）：登录用户导入一批历史数据，返回 inserted/skipped/invalid 分桶，
// 且导入的历史行不产生 screen_event。
func TestImportMetricReports_OwnerImportsHistory(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "imp-owner", "imp-owner@example.com")
	product := h2CreateProduct(t, db, owner, "imp-product")
	metric := h2CreateMetric(t, db, product.ID, "Stars", "custom", "")

	token, err := auth.GenerateToken(owner.ID, owner.Username)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	now := time.Now()
	bodies := []struct {
		Value float64
		Ts    time.Time
	}{
		{Value: 30, Ts: now.Add(-3 * time.Hour)},
		{Value: 10, Ts: now.Add(-5 * time.Hour)},
		{Value: 20, Ts: now.Add(-4 * time.Hour)},
	}
	body := h2ImportBody(bodies...)

	r := gin.New()
	SetupRoutes(r, false)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost,
		"/api/metrics/"+uintToStr(metric.ID)+"/reports/import", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	var res services.MetricImportResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode: %v (body=%s)", err, w.Body.String())
	}
	if res.Inserted != 3 || res.Skipped != 0 || len(res.Invalid) != 0 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.Dispatched != 0 {
		t.Errorf("dispatched = %d, want 0 (all rows are historic)", res.Dispatched)
	}

	var events int64
	db.Model(&models.ScreenEvent{}).Where("metric_id = ?", metric.ID).Count(&events)
	if events != 0 {
		t.Fatalf("import created %d screen events, want 0", events)
	}

	// 再提交同一批：全部 skipped
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost,
		"/api/metrics/"+uintToStr(metric.ID)+"/reports/import", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("second status = %d", w.Code)
	}
	var res2 services.MetricImportResult
	if err := json.Unmarshal(w.Body.Bytes(), &res2); err != nil {
		t.Fatalf("decode second: %v", err)
	}
	if res2.Inserted != 0 || res2.Skipped != 3 {
		t.Fatalf("second import inserted=%d skipped=%d, want 0/3", res2.Inserted, res2.Skipped)
	}
}

// 越权：非成员访问别人的指标必须 403（不能靠隐藏按钮，后端要拦）。
func TestImportMetricReports_NonMemberForbidden(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "imp-owner2", "imp-owner2@example.com")
	outsider := h2CreateUser(t, db, "imp-out", "imp-out@example.com")
	product := h2CreateProduct(t, db, owner, "imp-product2")
	metric := h2CreateMetric(t, db, product.ID, "Forks", "custom", "")

	token, err := auth.GenerateToken(outsider.ID, outsider.Username)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	r := gin.New()
	SetupRoutes(r, false)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost,
		"/api/metrics/"+uintToStr(metric.ID)+"/reports/import",
		strings.NewReader(h2ImportBody(struct {
			Value float64
			Ts    time.Time
		}{Value: 1, Ts: time.Now().Add(-time.Hour)})))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("outsider status = %d, want 403, body = %s", w.Code, w.Body.String())
	}
}

// 产品级 API Token 不能导入其它产品的指标：越权 403。
func TestImportMetricReports_ProductTokenCannotCrossProducts(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "imp-owner3", "imp-owner3@example.com")
	productA := h2CreateProduct(t, db, owner, "imp-a")
	productB := h2CreateProduct(t, db, owner, "imp-b")
	metricB := h2CreateMetric(t, db, productB.ID, "B-Metric", "custom", "")

	// 只建一个指向产品 A 的 token，用它去导入产品 B 的指标。
	productAID := productA.ID
	crossToken := models.ApiToken{
		Token: "imp-product-token-a", Type: models.ApiTokenTypeProduct, Name: "a",
		UserID: owner.ID, ProductID: &productAID, IsActive: true,
	}
	if err := db.Create(&crossToken).Error; err != nil {
		t.Fatalf("create cross token: %v", err)
	}

	r := gin.New()
	SetupRoutes(r, false)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost,
		"/api/metrics/"+uintToStr(metricB.ID)+"/reports/import",
		strings.NewReader(h2ImportBody(struct {
			Value float64
			Ts    time.Time
		}{Value: 1, Ts: time.Now().Add(-time.Hour)})))
	req.Header.Set("X-API-Token", "imp-product-token-a")
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("cross-product token status = %d, want 403, body = %s", w.Code, w.Body.String())
	}
}

// 指标级 API Token 指向同一指标时允许导入（证明双模式鉴权不被一体化拦死）。
func TestImportMetricReports_MetricTokenSameMetricAllowed(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "imp-owner4", "imp-owner4@example.com")
	product := h2CreateProduct(t, db, owner, "imp-same")
	metric := h2CreateMetric(t, db, product.ID, "Same", "custom", "")

	metricID := metric.ID
	apiToken := models.ApiToken{
		Token: "imp-metric-token", Type: models.ApiTokenTypeMetric, Name: "m",
		UserID: owner.ID, MetricID: &metricID, IsActive: true,
	}
	if err := db.Create(&apiToken).Error; err != nil {
		t.Fatalf("create api token: %v", err)
	}

	r := gin.New()
	SetupRoutes(r, false)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost,
		"/api/metrics/"+uintToStr(metric.ID)+"/reports/import",
		strings.NewReader(h2ImportBody(struct {
			Value float64
			Ts    time.Time
		}{Value: 7, Ts: time.Now().Add(-2 * time.Hour)})))
	req.Header.Set("X-API-Token", "imp-metric-token")
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("metric token status = %d, want 200, body = %s", w.Code, w.Body.String())
	}
	var count int64
	db.Model(&models.MetricReport{}).Where("metric_id = ?", metric.ID).Count(&count)
	if count != 1 {
		t.Fatalf("reports = %d, want 1", count)
	}
}

// 空批次与超上限都该回 400（不是 500）。
func TestImportMetricReports_EmptyAndOversizedBadRequest(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "imp-owner5", "imp-owner5@example.com")
	product := h2CreateProduct(t, db, owner, "imp-empty")
	metric := h2CreateMetric(t, db, product.ID, "Empty", "custom", "")

	token, err := auth.GenerateToken(owner.ID, owner.Username)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	r := gin.New()
	SetupRoutes(r, false)

	for _, body := range []string{`{"reports":[]}`, `[]`} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost,
			"/api/metrics/"+uintToStr(metric.ID)+"/reports/import", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("empty body %s status = %d, want 400", body, w.Code)
		}
	}

	// 超上限：构造 MaxMetricImportRows+1 条
	var b strings.Builder
	b.WriteString(`{"reports":[`)
	ts := time.Now().Add(-time.Hour).Format("2006-01-02 15:04:05")
	for i := 0; i < services.MaxMetricImportRows+1; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`{"value":1,"reported_at":"` + ts + `"}`)
	}
	b.WriteString(`]}`)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost,
		"/api/metrics/"+uintToStr(metric.ID)+"/reports/import", strings.NewReader(b.String()))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("oversized status = %d, want 400, body = %s", w.Code, w.Body.String())
	}
}

// 也接受直接把数组放在 body 里（curl 试一下时不用包一层 reports）。
func TestImportMetricReports_AcceptsBareArray(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "imp-owner6", "imp-owner6@example.com")
	product := h2CreateProduct(t, db, owner, "imp-bare")
	metric := h2CreateMetric(t, db, product.ID, "Bare", "custom", "")

	token, err := auth.GenerateToken(owner.ID, owner.Username)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	body := `[{"value":5,"reported_at":"` + time.Now().Add(-90*time.Minute).Format("2006-01-02 15:04:05") + `"}]`
	r := gin.New()
	SetupRoutes(r, false)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost,
		"/api/metrics/"+uintToStr(metric.ID)+"/reports/import", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	var res services.MetricImportResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if res.Inserted != 1 {
		t.Fatalf("inserted = %d, want 1", res.Inserted)
	}
}

// uintToStr 把指标 ID 拼进 URL。
func uintToStr(v uint) string {
	return strconv.FormatUint(uint64(v), 10)
}
