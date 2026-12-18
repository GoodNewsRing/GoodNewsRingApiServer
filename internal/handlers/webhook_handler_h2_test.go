package handlers

import (
	"net/http"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// ===== WebhookHandler =====

// ---------- HandleMetricWebhook ----------

func TestH2HandleMetricWebhookMissingToken(t *testing.T) {
	setupTestDBForH2(t)
	h := NewWebhookHandler()
	c, w := h2NewContext("POST", "/api/webhook/")
	h2SetParams(c, "token", "")
	h.HandleMetricWebhook(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

// TestH2HandleMetricWebhookInvalidToken 覆盖“无匹配 token”返回 404 的分支。
func TestH2HandleMetricWebhookInvalidToken(t *testing.T) {
	setupTestDBForH2(t)
	h := NewWebhookHandler()
	c, w := h2NewContext("POST", "/api/webhook/nope")
	h2SetParams(c, "token", "nope")
	c.Request.Header.Set("Authorization", "Bearer x")
	h.HandleMetricWebhook(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2HandleMetricWebhookMissingAuthHeader(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "wm-owner", "wm@example.com")
	product := h2CreateProduct(t, db, owner, "wm-prod")
	h2CreateMetric(t, db, product.ID, "api", "http_api",
		`{"webhookToken":"tok1","authToken":"secret","valueField":"value"}`)
	h := NewWebhookHandler()
	c, w := h2NewContext("POST", "/api/webhook/tok1")
	h2SetParams(c, "token", "tok1")
	h.HandleMetricWebhook(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2HandleMetricWebhookInvalidAuthToken(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "wm-owner2", "wm2@example.com")
	product := h2CreateProduct(t, db, owner, "wm-prod2")
	h2CreateMetric(t, db, product.ID, "api", "http_api",
		`{"webhookToken":"tok2","authToken":"secret","valueField":"value"}`)
	h := NewWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/webhook/tok2", newReadCloser(`{"value":1}`))
	h2SetParams(c, "token", "tok2")
	c.Request.Header.Set("Authorization", "Bearer wrong")
	h.HandleMetricWebhook(c)
	h2ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH2HandleMetricWebhookUnsupportedMethod(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "wm-owner3", "wm3@example.com")
	product := h2CreateProduct(t, db, owner, "wm-prod3")
	h2CreateMetric(t, db, product.ID, "api", "http_api",
		`{"webhookToken":"tok3","authToken":"secret","valueField":"value"}`)
	h := NewWebhookHandler()
	c, w := h2NewContext("PUT", "/api/webhook/tok3")
	h2SetParams(c, "token", "tok3")
	c.Request.Header.Set("Authorization", "Bearer secret")
	h.HandleMetricWebhook(c)
	h2ExpectStatus(t, w, http.StatusMethodNotAllowed)
}

func TestH2HandleMetricWebhookPOSTBadJSON(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "wm-owner4", "wm4@example.com")
	product := h2CreateProduct(t, db, owner, "wm-prod4")
	h2CreateMetric(t, db, product.ID, "api", "http_api",
		`{"webhookToken":"tok4","authToken":"secret","valueField":"value"}`)
	h := NewWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/webhook/tok4", newReadCloser(`{`))
	h2SetParams(c, "token", "tok4")
	c.Request.Header.Set("Authorization", "secret")
	h.HandleMetricWebhook(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2HandleMetricWebhookPOSTMissingValueFieldConfig(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "wm-owner5", "wm5@example.com")
	product := h2CreateProduct(t, db, owner, "wm-prod5")
	h2CreateMetric(t, db, product.ID, "api", "http_api",
		`{"webhookToken":"tok5","authToken":"secret"}`)
	h := NewWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/webhook/tok5", newReadCloser(`{"value":1}`))
	h2SetParams(c, "token", "tok5")
	c.Request.Header.Set("Authorization", "secret")
	h.HandleMetricWebhook(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2HandleMetricWebhookPOSTValueNotFound(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "wm-owner6", "wm6@example.com")
	product := h2CreateProduct(t, db, owner, "wm-prod6")
	h2CreateMetric(t, db, product.ID, "api", "http_api",
		`{"webhookToken":"tok6","authToken":"secret","valueField":"value"}`)
	h := NewWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/webhook/tok6", newReadCloser(`{"other":1}`))
	h2SetParams(c, "token", "tok6")
	c.Request.Header.Set("Authorization", "secret")
	h.HandleMetricWebhook(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2HandleMetricWebhookPOSTBadValueType(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "wm-owner7", "wm7@example.com")
	product := h2CreateProduct(t, db, owner, "wm-prod7")
	h2CreateMetric(t, db, product.ID, "api", "http_api",
		`{"webhookToken":"tok7","authToken":"secret","valueField":"value"}`)
	h := NewWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/webhook/tok7", newReadCloser(`{"value":{"nested":1}}`))
	h2SetParams(c, "token", "tok7")
	c.Request.Header.Set("Authorization", "Bearer secret")
	h.HandleMetricWebhook(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2HandleMetricWebhookPOSTSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "wm-owner8", "wm8@example.com")
	product := h2CreateProduct(t, db, owner, "wm-prod8")
	h2CreateMetric(t, db, product.ID, "api", "http_api",
		`{"webhookToken":"tok8","authToken":"secret","valueField":"value"}`)
	h := NewWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/webhook/tok8",
		newReadCloser(`{"value":"12.5","message":"hi"}`))
	h2SetParams(c, "token", "tok8")
	c.Request.Header.Set("Authorization", "Bearer secret")
	h.HandleMetricWebhook(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	data, _ := body["data"].(map[string]interface{})
	if data["value"] != float64(12.5) || data["message"] != "hi" {
		t.Fatalf("unexpected data: %v", data)
	}
}

func TestH2HandleMetricWebhookPOSTNestedPathAndInt(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "wm-owner9", "wm9@example.com")
	product := h2CreateProduct(t, db, owner, "wm-prod9")
	h2CreateMetric(t, db, product.ID, "api", "http_api",
		`{"webhookToken":"tok9","authToken":"secret","valueField":"data.metrics.count"}`)
	h := NewWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/webhook/tok9",
		newReadCloser(`{"data":{"metrics":{"count":42}}}`))
	h2SetParams(c, "token", "tok9")
	c.Request.Header.Set("Authorization", "Bearer secret")
	h.HandleMetricWebhook(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	data, _ := body["data"].(map[string]interface{})
	if data["value"] != float64(42) {
		t.Fatalf("unexpected data: %v", data)
	}
}

func TestH2HandleMetricWebhookGETSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "wm-owner10", "wm10@example.com")
	product := h2CreateProduct(t, db, owner, "wm-prod10")
	h2CreateMetric(t, db, product.ID, "api", "http_api",
		`{"webhookToken":"tok10","authToken":"secret","valueParam":"v"}`)
	h := NewWebhookHandler()
	c, w := h2NewContext("GET", "/api/webhook/tok10?v=9&message=ok")
	h2SetParams(c, "token", "tok10")
	c.Request.Header.Set("Authorization", "secret")
	h.HandleMetricWebhook(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	data, _ := body["data"].(map[string]interface{})
	if data["value"] != float64(9) || data["message"] != "ok" {
		t.Fatalf("unexpected data: %v", data)
	}
}

func TestH2HandleMetricWebhookGETMissingParamConfig(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "wm-owner11", "wm11@example.com")
	product := h2CreateProduct(t, db, owner, "wm-prod11")
	h2CreateMetric(t, db, product.ID, "api", "http_api",
		`{"webhookToken":"tok11","authToken":"secret"}`)
	h := NewWebhookHandler()
	c, w := h2NewContext("GET", "/api/webhook/tok11?v=1")
	h2SetParams(c, "token", "tok11")
	c.Request.Header.Set("Authorization", "secret")
	h.HandleMetricWebhook(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2HandleMetricWebhookGETMissingParam(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "wm-owner12", "wm12@example.com")
	product := h2CreateProduct(t, db, owner, "wm-prod12")
	h2CreateMetric(t, db, product.ID, "api", "http_api",
		`{"webhookToken":"tok12","authToken":"secret","valueParam":"v"}`)
	h := NewWebhookHandler()
	c, w := h2NewContext("GET", "/api/webhook/tok12")
	h2SetParams(c, "token", "tok12")
	c.Request.Header.Set("Authorization", "secret")
	h.HandleMetricWebhook(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2HandleMetricWebhookGETBadFormat(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "wm-owner13", "wm13@example.com")
	product := h2CreateProduct(t, db, owner, "wm-prod13")
	h2CreateMetric(t, db, product.ID, "api", "http_api",
		`{"webhookToken":"tok13","authToken":"secret","valueParam":"v"}`)
	h := NewWebhookHandler()
	c, w := h2NewContext("GET", "/api/webhook/tok13?v=not-number")
	h2SetParams(c, "token", "tok13")
	c.Request.Header.Set("Authorization", "secret")
	h.HandleMetricWebhook(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2HandleMetricWebhookInvalidMetricConfigSkipped(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "wm-owner14", "wm14@example.com")
	product := h2CreateProduct(t, db, owner, "wm-prod14")
	// config 非法 JSON 的指标应被跳过，最终 token 未匹配 -> 404。
	h2CreateMetric(t, db, product.ID, "api", "http_api", `{invalid`)
	h := NewWebhookHandler()
	c, w := h2NewContext("POST", "/api/webhook/whatever")
	h2SetParams(c, "token", "whatever")
	c.Request.Header.Set("Authorization", "secret")
	h.HandleMetricWebhook(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

// TestH2HandleMetricWebhookFindMetricDBError 覆盖指标查询本身失败的分支。
func TestH2HandleMetricWebhookFindMetricDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "metrics")
	h := NewWebhookHandler()
	c, w := h2NewContext("POST", "/api/webhook/nope")
	h2SetParams(c, "token", "nope")
	c.Request.Header.Set("Authorization", "Bearer x")
	h.HandleMetricWebhook(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2HandleMetricWebhookSaveReportDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "wm-owner15", "wm15@example.com")
	product := h2CreateProduct(t, db, owner, "wm-prod15")
	h2CreateMetric(t, db, product.ID, "api", "http_api",
		`{"webhookToken":"tok15","authToken":"secret","valueField":"value"}`)
	h2AbortTrigger(t, db, "metric_reports", "INSERT")
	h := NewWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/webhook/tok15", newReadCloser(`{"value":1}`))
	h2SetParams(c, "token", "tok15")
	c.Request.Header.Set("Authorization", "secret")
	h.HandleMetricWebhook(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
	_ = models.Metric{}
}

// ---------- 纯函数：extractValueFromPath ----------

func TestH2ExtractValueFromPathTopLevel(t *testing.T) {
	h := NewWebhookHandler()
	v, ok := h.extractValueFromPath(map[string]interface{}{"a": 1}, "a")
	if !ok || v != 1 {
		t.Fatalf("got %v ok=%v", v, ok)
	}
}

func TestH2ExtractValueFromPathNested(t *testing.T) {
	h := NewWebhookHandler()
	data := map[string]interface{}{"a": map[string]interface{}{"b": map[string]interface{}{"c": 3}}}
	v, ok := h.extractValueFromPath(data, "a.b.c")
	if !ok || v != 3 {
		t.Fatalf("got %v ok=%v", v, ok)
	}
}

func TestH2ExtractValueFromPathMissingIntermediate(t *testing.T) {
	h := NewWebhookHandler()
	if _, ok := h.extractValueFromPath(map[string]interface{}{}, "a.b"); ok {
		t.Fatalf("expected not found")
	}
}

func TestH2ExtractValueFromPathIntermediateNotMap(t *testing.T) {
	h := NewWebhookHandler()
	data := map[string]interface{}{"a": "not-a-map"}
	if _, ok := h.extractValueFromPath(data, "a.b"); ok {
		t.Fatalf("expected not found")
	}
}

// ---------- 纯函数：convertToFloat64 ----------

func TestH2ConvertToFloat64Types(t *testing.T) {
	h := NewWebhookHandler()
	cases := []struct {
		in   interface{}
		want float64
		ok   bool
	}{
		{float64(1), 1, true},
		{float32(2), 2, true},
		{int(3), 3, true},
		{int64(4), 4, true},
		{"5", 5, true},
		{true, 0, false},
	}
	for _, tc := range cases {
		got, err := h.convertToFloat64(tc.in)
		if tc.ok {
			if err != nil || got != tc.want {
				t.Errorf("convertToFloat64(%v) = (%v,%v), want (%v,nil)", tc.in, got, err, tc.want)
			}
		} else if err == nil {
			t.Errorf("convertToFloat64(%v) expected error", tc.in)
		}
	}
}

// ---------- 纯函数：parseFloat64 ----------

func TestH2ParseFloat64(t *testing.T) {
	h := NewWebhookHandler()
	if _, err := h.parseFloat64("3.14"); err != nil {
		t.Fatalf("float parse failed")
	}
	if _, err := h.parseFloat64("42"); err != nil {
		t.Fatalf("int parse failed")
	}
	if _, err := h.parseFloat64("abc"); err == nil {
		t.Fatalf("expected parse error")
	}
}

// ---------- 纯函数：validateAuthToken ----------

func TestH2ValidateAuthTokenMissingConfig(t *testing.T) {
	h := NewWebhookHandler()
	metric := &models.Metric{Config: `{}`}
	if h.validateAuthToken(metric, "x") {
		t.Fatalf("missing authToken should not validate")
	}
}

func TestH2ValidateAuthTokenBadConfig(t *testing.T) {
	h := NewWebhookHandler()
	metric := &models.Metric{Config: `{invalid`}
	if h.validateAuthToken(metric, "x") {
		t.Fatalf("invalid config should not validate")
	}
}

func TestH2ValidateAuthTokenMatch(t *testing.T) {
	h := NewWebhookHandler()
	metric := &models.Metric{Config: `{"authToken":"secret"}`}
	if !h.validateAuthToken(metric, "secret") {
		t.Fatalf("expected match")
	}
	if h.validateAuthToken(metric, "wrong") {
		t.Fatalf("did not expect match")
	}
}

// TestH2FindMetricByWebhookTokenNonStringToken 覆盖 config 中 webhookToken 非字符串的分支。
func TestH2FindMetricByWebhookTokenNonStringToken(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "wm-nonstr-owner", "wmn@example.com")
	product := h2CreateProduct(t, db, owner, "wm-nonstr-prod")
	h2CreateMetric(t, db, product.ID, "api", "http_api", `{"webhookToken":123}`)
	h := NewWebhookHandler()
	_, err := h.findMetricByWebhookToken("123")
	if err == nil {
		t.Fatalf("expected not found error for non-string token")
	}
}

// TestH2FindMetricByWebhookTokenMatch 覆盖匹配成功分支。
func TestH2FindMetricByWebhookTokenMatch(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "wm-match-owner", "wmm@example.com")
	product := h2CreateProduct(t, db, owner, "wm-match-prod")
	h2CreateMetric(t, db, product.ID, "api", "http_api", `{"webhookToken":"match-token"}`)
	h := NewWebhookHandler()
	metric, err := h.findMetricByWebhookToken("match-token")
	if err != nil || metric == nil {
		t.Fatalf("expected match, got metric=%v err=%v", metric, err)
	}
}

// TestH2FindMetricByWebhookTokenQueryError 覆盖指标查询失败分支。
func TestH2FindMetricByWebhookTokenQueryError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "metrics")
	h := NewWebhookHandler()
	if _, err := h.findMetricByWebhookToken("x"); err == nil {
		t.Fatalf("expected query error")
	}
}

// TestH2ExtractValueFromPOSTInvalidConfig 覆盖 POST 时指标配置非法 JSON 的分支。
func TestH2ExtractValueFromPOSTInvalidConfig(t *testing.T) {
	h := NewWebhookHandler()
	c, _ := h2NewJSONContext("POST", "/x", `{"value":1}`)
	metric := &models.Metric{Config: `{invalid`}
	if _, _, err := h.extractValueFromPOST(c, metric); err == nil {
		t.Fatalf("expected config error")
	}
}

// TestH2ExtractValueFromGETInvalidConfig 覆盖 GET 时指标配置非法 JSON 的分支。
func TestH2ExtractValueFromGETInvalidConfig(t *testing.T) {
	h := NewWebhookHandler()
	c, _ := h2NewContext("GET", "/x?v=1")
	metric := &models.Metric{Config: `{invalid`}
	if _, _, err := h.extractValueFromGET(c, metric); err == nil {
		t.Fatalf("expected config error")
	}
}

// TestH2ExtractValueFromGETIntFormat 覆盖 GET 值先用 ParseInt 解析的分支已可由 "9" 覆盖；
// 这里显式覆盖超大整数字符串回退到 ParseFloat 成功的情况。
func TestH2ParseFloat64Fallbacks(t *testing.T) {
	h := NewWebhookHandler()
	if _, err := h.parseFloat64("1e3"); err != nil {
		t.Fatalf("scientific notation should parse as float")
	}
	if _, err := h.parseFloat64("-7"); err != nil {
		t.Fatalf("negative int should parse")
	}
}
