package services

// 网关解析：/api/workbench/overview 里的 momentum 与 advice_today 必须被带回上下文。
// 用 httptest 起一个假 /api 服务，验证的是真实 aiGateway 的解码路径，
// 而不是测试桩——测试桩自己会算动量/建议，掩盖不了「网关漏抓字段」这类问题。

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAIGatewayWorkbenchOverviewPullsMomentumAndAdvice(t *testing.T) {
	var gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"overview":{"today_story":{"code":"quiet"},"week_compare":{"metrics":[]},
			"momentum":{"code":"has_data","metrics":[{"code":"decelerating","metric_name":"成单量"}]},
			"advice_today":{"code":"has_advice","advices":[{"code":"broken_channel"}]}}}`))
	}))
	defer server.Close()

	g := &aiGateway{baseURL: server.URL, token: "tok-test", client: server.Client()}
	overview, err := g.getWorkbenchOverview()
	if err != nil {
		t.Fatalf("getWorkbenchOverview: %v", err)
	}
	if gotAuth != "Bearer tok-test" {
		t.Fatalf("网关必须以用户凭证调用，实际 Authorization=%q", gotAuth)
	}
	if overview["momentum"] == nil {
		t.Fatalf("momentum 字段被网关丢弃：%v", overview)
	}
	if overview["advice_today"] == nil {
		t.Fatalf("advice_today 字段被网关丢弃：%v", overview)
	}
	momentum := overview["momentum"].(map[string]interface{})
	if momentum["code"] != "has_data" {
		t.Fatalf("momentum code = %v", momentum["code"])
	}
}

// 老后端没有新字段时不能回填 nil/空对象——否则上下文会误说「今天没有动量」。
func TestAIGatewayWorkbenchOverviewOmitsMissingFields(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"overview":{"today_story":{"code":"quiet"}}}`))
	}))
	defer server.Close()

	g := &aiGateway{baseURL: server.URL, token: "tok-test", client: server.Client()}
	overview, err := g.getWorkbenchOverview()
	if err != nil {
		t.Fatalf("getWorkbenchOverview: %v", err)
	}
	if _, ok := overview["momentum"]; ok {
		t.Fatalf("后端没给 momentum 时不应回填：%v", overview)
	}
	if _, ok := overview["advice_today"]; ok {
		t.Fatalf("后端没给 advice_today 时不应回填：%v", overview)
	}
}
