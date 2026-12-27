package services

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
)

// aiGateway 让 AI 助手「以用户本人的身份」调用平台自己的 /api 端点。
//
// 设计目标（隔离边界）：
//
//	用户 A 打开对话时，请求里带着 A 的 JWT。Agent 不读数据库、不直接改配置，
//	而是把每个工具翻译成一次 HTTP 调用，用**同一个 A 的 JWT** 打到 /api/*。
//	真正的写权限由 API 的 AuthMiddleware + RequireProductAccess / RequireMetricAccess
//	裁决——与用户在网页上点按钮走的是同一条路。因此：
//	  - Agent 自身没有任何「特权身份」：它没有第二条数据库连接，也没有绕过中间件
//	    的能力，能做什么完全取决于 A 的凭证能过哪些中间件；
//	  - 多用户并发时互不可见：B 的请求带的是 B 的 JWT，agent 拿到的凭证只对 B 的
//	    产品生效；A 的对话不会被 B 的 token 影响，反之亦然；
//	  - 凭证只在本进程内、本次请求的生命周期里使用，不落库、不写日志、不跨请求复用。
//
// baseURL 指向本进程自己的监听地址（默认 127.0.0.1:<SERVER_PORT>），
// 也可以由部署方显式覆盖（例如前后端分离或反向代理场景）。
type aiGateway struct {
	baseURL string
	token   string
	client  *http.Client
}

// platformClient 是 Agent 访问平台能力的唯一入口。
// 真实实现是 httpPlatformClient（以用户凭证调 /api）；测试可注入桩，
// 但它不是「绕过鉴权」的后门——生产只装配 httpPlatformClient。
type platformClient interface {
	listProducts() ([]map[string]interface{}, error)
	getProduct(productID uint) (map[string]interface{}, error)
	// listAlerts / listNotifications / listRecentEvents 是只读上下文来源：
	// 没有它们，模型就看不到提醒的真实 ID，update_alert 只能靠编造 ID（而提示词
	// 又禁止编造），这条工具在真实对话里等于不可用。三者都只读、都以用户凭证
	// 调 /api，由中间件裁决归属。
	listAlerts(metricID uint) ([]map[string]interface{}, error)
	listNotifications(productID uint) (map[string]interface{}, error)
	listRecentEvents(productID uint, limit int) ([]map[string]interface{}, error)
	getMetricHistory(metricID uint) ([]map[string]interface{}, error)
	getEvent(eventID uint) (map[string]interface{}, error)
	// getWorkbenchOverview 读首页聚合（含 today_story / week_compare / momentum / advice_today）。
	// 与其它只读工具同一防线：以用户凭证调 /api，归属由中间件裁决；
	// 今日战报与上周对比的服务本身只接收「已过滤过的产品 ID」，不接触用户身份。
	getWorkbenchOverview() (map[string]interface{}, error)
	createMetric(productID uint, payload map[string]interface{}) (map[string]interface{}, error)
	updateProduct(productID uint, payload map[string]interface{}) (map[string]interface{}, error)
	createAlert(metricID uint, payload map[string]interface{}) (map[string]interface{}, error)
	getAlert(alertID uint) (map[string]interface{}, error)
	updateAlert(alertID uint, payload map[string]interface{}) (map[string]interface{}, error)
	createNotification(productID uint, payload map[string]interface{}) (map[string]interface{}, error)
	testNotification(notificationID uint) (map[string]interface{}, error)
	syncGitHubMetric(metricID uint) (map[string]interface{}, error)
	applyScenario(key string, payload map[string]interface{}) (map[string]interface{}, error)
}

// newAIGateway 用当前请求的原始 JWT 构造一个网关。token 为空时返回 nil 接口，
// 表示这次对话没有可用的用户凭证，所有写工具都必须失败（而不是退回直连数据库）。
//
// 必须返回 interface 且显式 return nil：若返回 (*aiGateway)(nil) 装进接口，
// 接口本身不为 nil，调用方会误以为「有凭证」。
func newAIGateway(rawToken string) platformClient {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return nil
	}
	base := strings.TrimSpace(config.AppConfig.AIGatewayBaseURL)
	if base == "" {
		port := config.AppConfig.ServerPort
		if port == 0 {
			port = 58306
		}
		base = fmt.Sprintf("http://127.0.0.1:%d", port)
	}
	return &aiGateway{
		baseURL: strings.TrimRight(base, "/"),
		token:   rawToken,
		client:  &http.Client{Timeout: 30 * time.Second},
	}
}

// apiResult 是一次 API 调用的结果。status 用来区分「业务拒绝（4xx）」与
// 「成功（2xx）」，调用方据此给出面向用户的错误原文。
type apiResult struct {
	Status int
	Body   []byte
}

// do 发起一次带用户凭证的 API 请求。
func (g *aiGateway) do(method, path string, body interface{}) (*apiResult, error) {
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("参数序列化失败: %v", err)
		}
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequest(method, g.baseURL+path, reader)
	if err != nil {
		return nil, fmt.Errorf("构造请求失败: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+g.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("User-Agent", "GoodNewsRing-AI-Agent/1.0")
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("调用平台接口失败: %v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, fmt.Errorf("读取平台接口响应失败: %v", err)
	}
	return &apiResult{Status: resp.StatusCode, Body: raw}, nil
}

// decode 把响应体解进 out；4xx/5xx 时优先返回服务端的错误文案。
func (r *apiResult) decode(out interface{}) error {
	if r.Status < 200 || r.Status >= 300 {
		var apiErr struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(r.Body, &apiErr) == nil && apiErr.Error != "" {
			return fmt.Errorf("%s", apiErr.Error)
		}
		return fmt.Errorf("平台接口返回 HTTP %d", r.Status)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(r.Body, out); err != nil {
		return fmt.Errorf("解析平台接口响应失败: %v", err)
	}
	return nil
}

// ---- 只读工具 ----

// listProducts 返回当前用户可访问的产品（GET /api/products）。
func (g *aiGateway) listProducts() ([]map[string]interface{}, error) {
	res, err := g.do(http.MethodGet, "/api/products", nil)
	if err != nil {
		return nil, err
	}
	var out struct {
		Products []map[string]interface{} `json:"products"`
	}
	if err := res.decode(&out); err != nil {
		return nil, err
	}
	return out.Products, nil
}

// getProduct 返回单个产品详情（GET /api/products/:id），含指标列表。
func (g *aiGateway) getProduct(productID uint) (map[string]interface{}, error) {
	res, err := g.do(http.MethodGet, fmt.Sprintf("/api/products/%d", productID), nil)
	if err != nil {
		return nil, err
	}
	var out struct {
		Product map[string]interface{} `json:"product"`
	}
	if err := res.decode(&out); err != nil {
		return nil, err
	}
	return out.Product, nil
}

// listAlerts 返回某个指标下的提醒配置（GET /api/metrics/:id/alerts）。
//
// 只读：提醒配置里没有凭据类字段（音频是内置 ID 或公开 slug），可以原样进上下文。
func (g *aiGateway) listAlerts(metricID uint) ([]map[string]interface{}, error) {
	res, err := g.do(http.MethodGet, fmt.Sprintf("/api/metrics/%d/alerts", metricID), nil)
	if err != nil {
		return nil, err
	}
	var out struct {
		Alerts []map[string]interface{} `json:"alerts"`
	}
	if err := res.decode(&out); err != nil {
		return nil, err
	}
	return out.Alerts, nil
}

// listNotifications 返回产品下的通知配置与可用性（GET /api/products/:id/notifications）。
//
// 返回的是整个响应体而不是 []map：可用性摘要（availability）按通知 ID 聚在外面，
// 需要一起带回给上下文生成函数。
func (g *aiGateway) listNotifications(productID uint) (map[string]interface{}, error) {
	res, err := g.do(http.MethodGet, fmt.Sprintf("/api/products/%d/notifications", productID), nil)
	if err != nil {
		return nil, err
	}
	var out map[string]interface{}
	if err := res.decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// listRecentEvents 返回产品最近的大屏事件（GET /api/screen-events/products/:id/recent）。
// 事件的 trigger_detail 是「这次为什么响 / 没响」的唯一事实来源。
func (g *aiGateway) listRecentEvents(productID uint, limit int) ([]map[string]interface{}, error) {
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	res, err := g.do(http.MethodGet,
		fmt.Sprintf("/api/screen-events/products/%d/recent?limit=%d", productID, limit), nil)
	if err != nil {
		return nil, err
	}
	var out struct {
		Events []map[string]interface{} `json:"events"`
	}
	if err := res.decode(&out); err != nil {
		return nil, err
	}
	return out.Events, nil
}

// getMetricHistory 返回指标最近 30 天的上报（GET /api/metrics/:id/history）。
//
// 上下文只取「值 / 变化 / 时间」三列，够模型解释趋势与推荐阈值；把整条历史塞进
// prompt 既撑爆上下文，也没有额外信息量。归属由 RequireMetricAccess 裁决。
func (g *aiGateway) getMetricHistory(metricID uint) ([]map[string]interface{}, error) {
	res, err := g.do(http.MethodGet, fmt.Sprintf("/api/metrics/%d/history?days=30", metricID), nil)
	if err != nil {
		return nil, err
	}
	var out struct {
		History []map[string]interface{} `json:"history"`
	}
	if err := res.decode(&out); err != nil {
		return nil, err
	}
	return out.History, nil
}

// getEvent 返回单条大屏事件（GET /api/screen-events/:id），含触发判定摘要。
// 这是「为什么响 / 为什么没响」解释的事实来源；归属由 RequireScreenEventAccess 裁决。
func (g *aiGateway) getEvent(eventID uint) (map[string]interface{}, error) {
	res, err := g.do(http.MethodGet, fmt.Sprintf("/api/screen-events/%d", eventID), nil)
	if err != nil {
		return nil, err
	}
	var out struct {
		Event map[string]interface{} `json:"event"`
	}
	if err := res.decode(&out); err != nil {
		return nil, err
	}
	return out.Event, nil
}

// getWorkbenchOverview 读首页聚合（GET /api/workbench/overview）。
//
// 只取两个字段而不是整块响应：overview 里还有产品列表、渠道健康度、事件统计，
// 这些已经在其它上下文里有了；给模型多余的字段只会分散它的注意力，
// 也扩大了「数据里夹带指令」的面。归属仍由 /api 中间件按 JWT 裁决。
func (g *aiGateway) getWorkbenchOverview() (map[string]interface{}, error) {
	res, err := g.do(http.MethodGet, "/api/workbench/overview", nil)
	if err != nil {
		return nil, err
	}
	var out struct {
		Overview struct {
			TodayStory  json.RawMessage `json:"today_story"`
			WeekCompare json.RawMessage `json:"week_compare"`
			Momentum    json.RawMessage `json:"momentum"`
			AdviceToday json.RawMessage `json:"advice_today"`
		} `json:"overview"`
	}
	if err := res.decode(&out); err != nil {
		return nil, err
	}
	// 只回填「有值的」字段：老后端还没有 today_story/week_compare 时，
	// 空字段会让模型误以为「今天什么都没有」，而实际是「接口还没提供」。
	patch := map[string]interface{}{}
	for key, raw := range map[string]json.RawMessage{
		"today_story":  out.Overview.TodayStory,
		"week_compare": out.Overview.WeekCompare,
		"momentum":     out.Overview.Momentum,
		"advice_today": out.Overview.AdviceToday,
	} {
		if len(raw) == 0 {
			continue
		}
		var value interface{}
		if json.Unmarshal(raw, &value) == nil && value != nil {
			patch[key] = value
		}
	}
	return patch, nil
}

// ---- 写工具 ----

// createMetric 在指定产品下建指标（POST /api/products/:id/metrics）。
func (g *aiGateway) createMetric(productID uint, payload map[string]interface{}) (map[string]interface{}, error) {
	res, err := g.do(http.MethodPost, fmt.Sprintf("/api/products/%d/metrics", productID), payload)
	if err != nil {
		return nil, err
	}
	var out struct {
		Metric map[string]interface{} `json:"metric"`
	}
	if err := res.decode(&out); err != nil {
		return nil, err
	}
	return out.Metric, nil
}

// updateProduct 更新产品（PUT /api/products/:id）。
func (g *aiGateway) updateProduct(productID uint, payload map[string]interface{}) (map[string]interface{}, error) {
	res, err := g.do(http.MethodPut, fmt.Sprintf("/api/products/%d", productID), payload)
	if err != nil {
		return nil, err
	}
	var out struct {
		Product map[string]interface{} `json:"product"`
	}
	if err := res.decode(&out); err != nil {
		return nil, err
	}
	return out.Product, nil
}

// createAlert 为指标建提醒（POST /api/metrics/:id/alerts）。
func (g *aiGateway) createAlert(metricID uint, alert map[string]interface{}) (map[string]interface{}, error) {
	res, err := g.do(http.MethodPost, fmt.Sprintf("/api/metrics/%d/alerts", metricID), alert)
	if err != nil {
		return nil, err
	}
	var out struct {
		Alert map[string]interface{} `json:"alert"`
	}
	if err := res.decode(&out); err != nil {
		return nil, err
	}
	return out.Alert, nil
}

// updateAlert 修改提醒（PUT /api/alerts/:alert_id）。
func (g *aiGateway) updateAlert(alertID uint, alert map[string]interface{}) (map[string]interface{}, error) {
	res, err := g.do(http.MethodPut, fmt.Sprintf("/api/alerts/%d", alertID), alert)
	if err != nil {
		return nil, err
	}
	var out struct {
		Alert map[string]interface{} `json:"alert"`
	}
	if err := res.decode(&out); err != nil {
		return nil, err
	}
	return out.Alert, nil
}

// getAlert 读取提醒（GET /api/alerts/:alert_id）。
func (g *aiGateway) getAlert(alertID uint) (map[string]interface{}, error) {
	res, err := g.do(http.MethodGet, fmt.Sprintf("/api/alerts/%d", alertID), nil)
	if err != nil {
		return nil, err
	}
	var out struct {
		Alert map[string]interface{} `json:"alert"`
	}
	if err := res.decode(&out); err != nil {
		return nil, err
	}
	return out.Alert, nil
}

// createNotification 建外部通知（POST /api/products/:id/notifications）。
func (g *aiGateway) createNotification(productID uint, payload map[string]interface{}) (map[string]interface{}, error) {
	res, err := g.do(http.MethodPost, fmt.Sprintf("/api/products/%d/notifications", productID), payload)
	if err != nil {
		return nil, err
	}
	var out struct {
		Notification map[string]interface{} `json:"notification"`
	}
	if err := res.decode(&out); err != nil {
		return nil, err
	}
	return out.Notification, nil
}

// testNotification 用真实发送验证通知渠道（POST /api/notifications/:id/test）。
func (g *aiGateway) testNotification(notificationID uint) (map[string]interface{}, error) {
	res, err := g.do(http.MethodPost, fmt.Sprintf("/api/notifications/%d/test", notificationID), nil)
	if err != nil {
		return nil, err
	}
	var out map[string]interface{}
	if err := res.decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// syncGitHubMetric 触发一次 GitHub 同步（POST /api/metrics/:id/sync-github）。
func (g *aiGateway) syncGitHubMetric(metricID uint) (map[string]interface{}, error) {
	res, err := g.do(http.MethodPost, fmt.Sprintf("/api/metrics/%d/sync-github", metricID), nil)
	if err != nil {
		return nil, err
	}
	var out map[string]interface{}
	if err := res.decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// applyScenario 应用预设场景（POST /api/scenarios/:key/apply）。
func (g *aiGateway) applyScenario(key string, payload map[string]interface{}) (map[string]interface{}, error) {
	res, err := g.do(http.MethodPost, "/api/scenarios/"+url.PathEscape(key)+"/apply", payload)
	if err != nil {
		return nil, err
	}
	var out struct {
		Result map[string]interface{} `json:"result"`
	}
	if err := res.decode(&out); err != nil {
		return nil, err
	}
	return out.Result, nil
}
