package services

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

func TestHttpPullService_New(t *testing.T) {
	svc := newHttpPullServiceForTest()
	if svc == nil || svc.metricService == nil {
		t.Fatal("expected initialized http pull service")
	}
}

func TestHttpPullService_PullMetricData(t *testing.T) {
	db := newServices1DB(t)
	svc := newHttpPullServiceForTest()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"value":42},"value":7}`))
	}))
	defer server.Close()

	product := models.Product{Name: "p", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)

	cfg, _ := json.Marshal(HttpPullConfig{Mode: "pull", ApiUrl: server.URL, ResponseValuePath: "data.value"})
	metric := models.Metric{ProductID: product.ID, Name: "m", Type: "http_api", Config: string(cfg), Enabled: true}
	svc1MustCreate(t, db, &metric)

	if err := svc.PullMetricData(metric.ID); err != nil {
		t.Fatalf("PullMetricData: %v", err)
	}

	var report models.MetricReport
	if err := db.Where("metric_id = ?", metric.ID).First(&report).Error; err != nil {
		t.Fatalf("expected report saved: %v", err)
	}
	if report.Value != 42 || report.ProductID != product.ID || report.UserID != 1 {
		t.Errorf("unexpected report: %+v", report)
	}
}

func TestHttpPullService_PullMetricData_Errors(t *testing.T) {
	db := newServices1DB(t)
	srv := newHttpPullServiceForTest()
	product := models.Product{Name: "p", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)

	tests := []struct {
		name    string
		metric  func() *models.Metric
		wantErr string
	}{
		{
			name:    "missing metric",
			metric:  nil,
			wantErr: "获取指标信息失败",
		},
		{
			name: "disabled metric",
			metric: func() *models.Metric {
				cfg, _ := json.Marshal(HttpPullConfig{Mode: "pull", ApiUrl: "http://x", ResponseValuePath: "v"})
				return &models.Metric{ProductID: product.ID, Name: "m", Type: "custom", Config: string(cfg), Enabled: false}
			},
			wantErr: "指标已禁用",
		},
		{
			name: "wrong metric type",
			metric: func() *models.Metric {
				cfg, _ := json.Marshal(HttpPullConfig{Mode: "pull", ApiUrl: "http://x", ResponseValuePath: "v"})
				return &models.Metric{ProductID: product.ID, Name: "m", Type: "custom", Config: string(cfg), Enabled: true}
			},
			wantErr: "指标类型不是http_api",
		},
		{
			name: "invalid config json",
			metric: func() *models.Metric {
				return &models.Metric{ProductID: product.ID, Name: "m", Type: "http_api", Config: "{not json", Enabled: true}
			},
			wantErr: "解析指标配置失败",
		},
		{
			name: "not pull mode",
			metric: func() *models.Metric {
				cfg, _ := json.Marshal(HttpPullConfig{Mode: "push", ApiUrl: "http://x", ResponseValuePath: "v"})
				return &models.Metric{ProductID: product.ID, Name: "m", Type: "http_api", Config: string(cfg), Enabled: true}
			},
			wantErr: "指标不是pull模式",
		},
		{
			name: "unreachable api",
			metric: func() *models.Metric {
				cfg, _ := json.Marshal(HttpPullConfig{Mode: "pull", ApiUrl: "http://127.0.0.1:1/none", ResponseValuePath: "v"})
				return &models.Metric{ProductID: product.ID, Name: "m", Type: "http_api", Config: string(cfg), Enabled: true}
			},
			wantErr: "拉取API数据失败",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var metricID uint
			if tt.metric != nil {
				m := tt.metric()
				if m.Type == "http_api" && m.ProductID == 0 {
					m.ProductID = product.ID
				}
				svc1MustCreate(t, db, m)
				// gorm 对 bool 零值会套用 default:true；构造 Enabled:false 的指标时需显式写回
				if tt.wantErr == "指标已禁用" {
					if err := db.Model(m).Update("enabled", false).Error; err != nil {
						t.Fatalf("disable metric: %v", err)
					}
					m.Enabled = false
				}
				metricID = m.ID
			} else {
				metricID = 9999
			}

			err := srv.PullMetricData(metricID)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want contains %q", err, tt.wantErr)
			}
		})
	}
}

func TestHttpPullService_PullMetricData_ReportMetricDBError(t *testing.T) {
	db := newServices1DB(t)
	svc := newHttpPullServiceForTest()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"value": 1}`))
	}))
	defer server.Close()

	product := models.Product{Name: "p", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)
	cfg, _ := json.Marshal(HttpPullConfig{Mode: "pull", ApiUrl: server.URL, ResponseValuePath: "value"})
	metric := models.Metric{ProductID: product.ID, Name: "m", Type: "http_api", Config: string(cfg), Enabled: true}
	svc1MustCreate(t, db, &metric)

	// 通过 gorm create 回调强制 metric_reports 写入失败，
	// 而指标查询（含 Preload）仍然成功，从而命中"保存指标数据失败"分支。
	if err := db.Callback().Create().Before("gorm:create").Register("svc1_fail_metric_report", func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "metric_reports" {
			tx.AddError(errors.New("forced metric report failure"))
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	err := svc.PullMetricData(metric.ID)
	if err == nil || !strings.Contains(err.Error(), "保存指标数据失败") {
		t.Fatalf("expected save error, got %v", err)
	}
}

func TestHttpPullService_PullMetricData_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := newHttpPullServiceForTest()
	if err := svc.PullMetricData(1); err == nil || !strings.Contains(err.Error(), "获取指标信息失败") {
		t.Fatalf("expected metric lookup error, got %v", err)
	}
}

func TestHttpPullService_FetchDataFromAPI(t *testing.T) {
	svc := newHttpPullServiceForTest()

	tests := []struct {
		name    string
		handler http.HandlerFunc
		cfg     HttpPullConfig
		wantVal float64
		wantErr string
	}{
		{
			name: "float value",
			handler: func(w http.ResponseWriter, r *http.Request) {
				// 校验默认头与认证头
				if r.Header.Get("Content-Type") != "application/json" {
					t.Errorf("missing content-type header")
				}
				if r.Header.Get("User-Agent") != "GoodNewsRing-HttpPull/1.0" {
					t.Errorf("missing user-agent header")
				}
				if r.Header.Get("Authorization") != "Bearer secret" {
					t.Errorf("missing auth header, got %q", r.Header.Get("Authorization"))
				}
				if r.Header.Get("X-Custom") != "yes" {
					t.Errorf("missing custom header")
				}
				_, _ = w.Write([]byte(`{"value": 3.5}`))
			},
			cfg:     HttpPullConfig{AuthToken: "secret", Headers: map[string]string{"X-Custom": "yes"}},
			wantVal: 3.5,
		},
		{
			name: "string numeric value",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"value": "12.25"}`))
			},
			wantVal: 12.25,
		},
		{
			name: "non-ok status",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte("boom"))
			},
			wantErr: "API返回错误状态: 500",
		},
		{
			name: "empty body",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			},
			wantErr: "API返回空响应",
		},
		{
			name: "invalid json",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte("not json"))
			},
			wantErr: "解析JSON响应失败",
		},
		{
			name: "missing path",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"other": 1}`))
			},
			wantErr: "提取响应值失败",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(tt.handler)
			defer server.Close()

			cfg := tt.cfg
			cfg.ApiUrl = server.URL + "/api"
			cfg.Mode = "pull"
			if cfg.ResponseValuePath == "" {
				cfg.ResponseValuePath = "value"
			}

			val, err := svc.fetchDataFromAPI(cfg)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("err = %v, want contains %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if val != tt.wantVal {
				t.Errorf("value = %v, want %v", val, tt.wantVal)
			}
		})
	}
}

func TestHttpPullService_FetchDataFromAPI_InvalidURL(t *testing.T) {
	svc := newHttpPullServiceForTest()
	_, err := svc.fetchDataFromAPI(HttpPullConfig{ApiUrl: ":/bad url"})
	if err == nil || !strings.Contains(err.Error(), "创建HTTP请求失败") {
		t.Fatalf("expected request error, got %v", err)
	}
}

func TestHttpPullService_ExtractValueFromResponse(t *testing.T) {
	svc := newHttpPullServiceForTest()

	tests := []struct {
		name    string
		data    interface{}
		path    string
		want    float64
		wantErr string
	}{
		{"empty path", map[string]interface{}{"v": 1}, "", 0, "响应值路径为空"},
		{"top level float", map[string]interface{}{"v": float64(5)}, "v", 5, ""},
		{"nested float", map[string]interface{}{"a": map[string]interface{}{"b": float64(2)}}, "a.b", 2, ""},
		{"int value", map[string]interface{}{"v": 7}, "v", 7, ""},
		{"string numeric", map[string]interface{}{"v": "9.5"}, "v", 9.5, ""},
		{"string non-numeric", map[string]interface{}{"v": "abc"}, "v", 0, "无法将字符串"},
		{"bool value", map[string]interface{}{"v": true}, "v", 0, "无法将类型"},
		{"nil value", map[string]interface{}{"v": nil}, "v", 0, "无法将类型"},
		{"missing key", map[string]interface{}{"a": 1}, "b", 0, "路径 b 不存在"},
		{"traverse non-map", map[string]interface{}{"a": float64(1)}, "a.b", 0, "无法访问路径 b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			val, err := svc.extractValueFromResponse(tt.data, tt.path)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("err = %v, want contains %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || val != tt.want {
				t.Errorf("got (%v, %v), want (%v, nil)", val, err, tt.want)
			}
		})
	}
}

func TestHttpPullService_GetHttpPullMetrics(t *testing.T) {
	db := newServices1DB(t)
	svc := newHttpPullServiceForTest()

	pullCfg, _ := json.Marshal(HttpPullConfig{Mode: "pull", ApiUrl: "http://x", ResponseValuePath: "v"})
	pushCfg, _ := json.Marshal(HttpPullConfig{Mode: "push", ApiUrl: "http://x"})

	svc1MustCreate(t, db, &models.Metric{ProductID: 1, Name: "pull", Type: "http_api", Config: string(pullCfg), Enabled: true})
	svc1MustCreate(t, db, &models.Metric{ProductID: 1, Name: "push", Type: "http_api", Config: string(pushCfg), Enabled: true})
	disabledMetric := models.Metric{ProductID: 1, Name: "disabled", Type: "http_api", Config: string(pullCfg)}
	svc1MustCreate(t, db, &disabledMetric)
	if err := db.Model(&disabledMetric).Update("enabled", false).Error; err != nil {
		t.Fatalf("disable metric: %v", err)
	}
	svc1MustCreate(t, db, &models.Metric{ProductID: 1, Name: "bad config", Type: "http_api", Config: "{bad", Enabled: true})
	svc1MustCreate(t, db, &models.Metric{ProductID: 1, Name: "custom", Type: "custom", Config: string(pullCfg), Enabled: true})

	metrics, err := svc.GetHttpPullMetrics()
	if err != nil {
		t.Fatalf("GetHttpPullMetrics: %v", err)
	}
	if len(metrics) != 1 || metrics[0].Name != "pull" {
		t.Errorf("unexpected metrics: %+v", metrics)
	}
}

func TestHttpPullService_GetHttpPullMetrics_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := newHttpPullServiceForTest()
	if _, err := svc.GetHttpPullMetrics(); err == nil || !strings.Contains(err.Error(), "查询HTTP Pull指标失败") {
		t.Fatalf("expected query error, got %v", err)
	}
}

func TestHttpPullService_ParsePullInterval(t *testing.T) {
	svc := newHttpPullServiceForTest()

	tests := []struct {
		name    string
		input   string
		want    time.Duration
		wantErr string
	}{
		{"empty default", "", 5 * time.Minute, ""},
		{"hours", "5hour", 5 * time.Hour, ""},
		{"minutes", "30min", 30 * time.Minute, ""},
		{"seconds", "10s", 10 * time.Second, ""},
		{"invalid hour", "xhour", 0, "无效的小时格式"},
		{"invalid minute", "abcmin", 0, "无效的分钟格式"},
		{"invalid second", "zs", 0, "无效的秒格式"},
		{"unknown format", "1day", 0, "无效的间隔格式"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := svc.ParsePullInterval(tt.input)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("err = %v, want contains %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("got (%v, %v), want (%v, nil)", got, err, tt.want)
			}
		})
	}
}

func TestValidatePullURLBlocksInternalTargets(t *testing.T) {
	cases := []struct {
		name string
		url  string
	}{
		{"loopback v4", "http://127.0.0.1:8080/x"},
		{"localhost name", "http://localhost/x"},
		{"private 10", "http://10.0.0.5/x"},
		{"private 192", "http://192.168.1.1/x"},
		{"link-local metadata", "http://169.254.169.254/latest/meta-data"},
		{"ipv6 loopback", "http://[::1]/x"},
		{"file scheme", "file:///etc/passwd"},
		{"gopher scheme", "gopher://127.0.0.1/x"},
		{"empty host", "http:///x"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validatePullURL(tc.url); err == nil {
				t.Errorf("validatePullURL(%q) should be rejected", tc.url)
			}
		})
	}

	if err := validatePullURL("https://api.github.com/repos/x/y"); err != nil {
		t.Errorf("public https URL should pass: %v", err)
	}
}

func TestFetchDataFromAPISSRFGuard(t *testing.T) {
	svc := NewHttpPullService()
	// 生产构造默认开启防护：指向本机应直接失败，不发请求。
	if _, err := svc.fetchDataFromAPI(HttpPullConfig{ApiUrl: "http://127.0.0.1:1/x"}); err == nil {
		t.Error("fetchDataFromAPI should block loopback target")
	}
}
