package services

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

func TestEventService_SubscribeAndPublish(t *testing.T) {
	svc := NewEventService()

	var mu sync.Mutex
	calls := 0
	var lastErr error
	done := make(chan struct{})

	svc.Subscribe(EventTypeCustom, func(event Event) error {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls == 1 {
			close(done)
		}
		return nil
	})

	event := Event{Type: EventTypeCustom, Data: map[string]interface{}{"k": "v"}, Timestamp: time.Now()}
	svc.Publish(event)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler was not invoked")
	}

	// 再次发布，确认多次调用
	svc.Publish(event)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := calls
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	got := calls
	mu.Unlock()
	if got < 2 {
		t.Errorf("expected handler called at least twice, got %d", got)
	}

	// 未知事件类型不应panic
	svc.Publish(Event{Type: EventType("unknown")})
	_ = lastErr
}

func TestEventService_Publish_HandlerError(t *testing.T) {
	svc := NewEventService()
	svc.Subscribe(EventTypeCustom, func(event Event) error {
		return errors.New("boom")
	})
	svc.Subscribe(EventTypeCustom, func(event Event) error {
		return nil
	})

	// 处理器返回错误不影响后续处理器，也不panic
	svc.Publish(Event{Type: EventTypeCustom, Timestamp: time.Now()})

	// 等待 goroutine 执行完毕，避免测试提前退出
	time.Sleep(50 * time.Millisecond)
}

func TestEventService_PublishGitHubRepoUpdate(t *testing.T) {
	svc := NewEventService()

	type result struct {
		data map[string]interface{}
	}
	var got atomic.Value

	svc.Subscribe(EventTypeGitHubRepoUpdate, func(event Event) error {
		got.Store(result{data: event.Data})
		return nil
	})

	oldRepo := &models.GitHubRepo{Stars: 10, Forks: 2, Watchers: 5, Issues: 1, PullReqs: 3}
	newRepo := &models.GitHubRepo{ID: 7, Owner: "o", Name: "n", FullName: "o/n", Stars: 12, Forks: 4, Watchers: 5, Issues: 1, PullReqs: 5}
	svc.PublishGitHubRepoUpdate(newRepo, oldRepo)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if v := got.Load(); v != nil {
			r := v.(result)
			if r.data["full_name"] != "o/n" {
				t.Errorf("full_name = %v", r.data["full_name"])
			}
			changes, ok := r.data["changes"].(map[string]interface{})
			if !ok {
				t.Fatal("missing changes map")
			}
			if changes["stars"] != 2 || changes["forks"] != 2 || changes["pull_reqs"] != 2 {
				t.Errorf("unexpected changes: %v", changes)
			}
			previous, ok := r.data["previous"].(map[string]interface{})
			if !ok || previous["stars"] != 10 {
				t.Errorf("unexpected previous: %v", previous)
			}
			current, ok := r.data["current"].(map[string]interface{})
			if !ok || current["stars"] != 12 {
				t.Errorf("unexpected current: %v", current)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("handler not invoked")
}

func TestEventService_PublishGitHubRepoUpdate_NoOldRepo(t *testing.T) {
	svc := NewEventService()
	var got atomic.Value
	svc.Subscribe(EventTypeGitHubRepoUpdate, func(event Event) error {
		got.Store(event)
		return nil
	})

	svc.PublishGitHubRepoUpdate(&models.GitHubRepo{ID: 1, FullName: "a/b", Owner: "a", Name: "b", Stars: 3}, nil)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if v := got.Load(); v != nil {
			event := v.(Event)
			if _, ok := event.Data["changes"]; ok {
				t.Error("changes should not be present without old repo")
			}
			if _, ok := event.Data["previous"]; ok {
				t.Error("previous should not be present without old repo")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("handler not invoked")
}

func TestGitHubRepoUpdateHandler_FindProductsByRepo(t *testing.T) {
	db := newServices1DB(t)
	svc1MustCreate(t, db, &models.Product{Name: "p1", OwnerID: 1, GithubRepo: "https://github.com/octocat/Hello-World", WebhookToken: "wh-1"})
	svc1MustCreate(t, db, &models.Product{Name: "p2", OwnerID: 1, GithubRepo: "https://github.com/other/repo", WebhookToken: "wh-2"})

	h := NewGitHubRepoUpdateHandler()
	products, err := h.findProductsByRepo("octocat/Hello-World")
	if err != nil {
		t.Fatalf("findProductsByRepo: %v", err)
	}
	if len(products) != 1 || products[0].Name != "p1" {
		t.Errorf("unexpected products: %+v", products)
	}
}

func TestGitHubRepoUpdateHandler_FindProductsByRepo_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	h := NewGitHubRepoUpdateHandler()
	if _, err := h.findProductsByRepo("a/b"); err == nil {
		t.Fatal("expected db error")
	}
}

func TestGitHubRepoUpdateHandler_ProcessMetric(t *testing.T) {
	cases := []struct {
		metricType string
		curKey     string
		chgKey     string
		cur        float64
		change     float64
		wantEvent  bool
	}{
		{"github_star", "stars", "stars", 100, 5, true},
		{"github_fork", "forks", "forks", 50, 2, true},
		{"github_watch", "watchers", "watchers", 20, 1, true},
		{"github_issue", "issues", "issues", 4, 1, true},
		{"github_pr", "pull_reqs", "pull_reqs", 9, 3, true},
		// 变化为 0 不应创建事件
		{"github_star", "stars", "stars", 100, 0, false},
		// 负向变化同样会生成事件：下降也是一种需要动作响应的指标变化
		{"github_star", "stars", "stars", 100, -5, true},
		// 非 GitHub 指标直接跳过
		{"custom", "", "", 0, 0, false},
	}

	for _, tc := range cases {
		t.Run(tc.metricType, func(t *testing.T) {
			db := newServices1DB(t)
			product := models.Product{Name: "p", OwnerID: 1}
			svc1MustCreate(t, db, &product)
			metric := models.Metric{ProductID: product.ID, Name: "m", Type: tc.metricType}
			svc1MustCreate(t, db, &metric)

			current := map[string]interface{}{tc.curKey: tc.cur}
			changes := map[string]interface{}{tc.chgKey: tc.change}

			h := NewGitHubRepoUpdateHandler()
			err := h.processMetric(product, metric, current, changes, true)
			if err != nil {
				t.Fatalf("processMetric: %v", err)
			}

			var events int64
			db.Model(&models.ScreenEvent{}).Where("metric_id = ?", metric.ID).Count(&events)
			if tc.wantEvent != (events > 0) {
				t.Errorf("wantEvent=%v, got %d events", tc.wantEvent, events)
			}
		})
	}
}

func TestGitHubRepoUpdateHandler_ProcessMetric_NonNumericCurrent(t *testing.T) {
	db := newServices1DB(t)
	product := models.Product{Name: "p", OwnerID: 1}
	svc1MustCreate(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "m", Type: "github_star"}
	svc1MustCreate(t, db, &metric)

	h := NewGitHubRepoUpdateHandler()
	// current 中没有 float64 值：currentValue=0，仍满足 change>0 -> 生成事件
	err := h.processMetric(product, metric, map[string]interface{}{"stars": "not-a-number"}, map[string]interface{}{"stars": float64(3)}, true)
	if err != nil {
		t.Fatalf("processMetric: %v", err)
	}
	var events int64
	db.Model(&models.ScreenEvent{}).Count(&events)
	if events != 1 {
		t.Errorf("expected 1 event, got %d", events)
	}
}

func TestGitHubRepoUpdateHandler_Handle(t *testing.T) {
	db := newServices1DB(t)

	user := models.User{Username: "u", Email: "u@x.com"}
	svc1MustCreateUser(t, db, &user)
	product := models.Product{Name: "p", OwnerID: user.ID, GithubRepo: "https://github.com/octocat/Hello-World"}
	svc1MustCreate(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "stars", Type: "github_star"}
	svc1MustCreate(t, db, &metric)

	h := NewGitHubRepoUpdateHandler()

	event := Event{
		Type: EventTypeGitHubRepoUpdate,
		Data: map[string]interface{}{
			"full_name": "octocat/Hello-World",
			"current":   map[string]interface{}{"stars": float64(100)},
			"changes":   map[string]interface{}{"stars": float64(5)},
		},
	}
	if err := h.Handle(event); err != nil {
		t.Fatalf("Handle: %v", err)
	}

	var events int64
	db.Model(&models.ScreenEvent{}).Where("metric_id = ?", metric.ID).Count(&events)
	if events != 1 {
		t.Errorf("expected 1 screen event, got %d", events)
	}

	// 无关联产品时返回 nil
	if err := h.Handle(Event{Data: map[string]interface{}{
		"full_name": "nobody/none",
		"current":   map[string]interface{}{"stars": float64(1)},
	}}); err != nil {
		t.Errorf("Handle unknown repo: %v", err)
	}
}

func TestGitHubRepoUpdateHandler_Handle_InvalidData(t *testing.T) {
	tests := []struct {
		name    string
		data    map[string]interface{}
		wantErr string
	}{
		{"no full_name", map[string]interface{}{"current": map[string]interface{}{}}, "无效的仓库名称"},
		{"full_name wrong type", map[string]interface{}{"full_name": 123, "current": map[string]interface{}{}}, "无效的仓库名称"},
		{"no current", map[string]interface{}{"full_name": "a/b"}, "无效的当前数据"},
		{"current wrong type", map[string]interface{}{"full_name": "a/b", "current": "x"}, "无效的当前数据"},
	}
	h := NewGitHubRepoUpdateHandler()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := h.Handle(Event{Data: tt.data})
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want contains %q", err, tt.wantErr)
			}
		})
	}
}

func TestGitHubRepoUpdateHandler_Handle_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	h := NewGitHubRepoUpdateHandler()
	err := h.Handle(Event{Data: map[string]interface{}{
		"full_name": "a/b",
		"current":   map[string]interface{}{"stars": float64(1)},
	}})
	if err == nil || !strings.Contains(err.Error(), "查找关联产品失败") {
		t.Fatalf("expected lookup error, got %v", err)
	}
}

func TestGitHubRepoUpdateHandler_ProcessProductMetrics(t *testing.T) {
	db := newServices1DB(t)
	product := models.Product{Name: "p", OwnerID: 1}
	svc1MustCreate(t, db, &product)
	m1 := models.Metric{ProductID: product.ID, Name: "stars", Type: "github_star"}
	m2 := models.Metric{ProductID: product.ID, Name: "forks", Type: "github_fork"}
	svc1MustCreate(t, db, &m1)
	svc1MustCreate(t, db, &m2)

	h := NewGitHubRepoUpdateHandler()
	err := h.processProductMetrics(product,
		map[string]interface{}{"stars": float64(10), "forks": float64(5)},
		map[string]interface{}{"stars": float64(1), "forks": float64(2)},
		true,
	)
	if err != nil {
		t.Fatalf("processProductMetrics: %v", err)
	}
	var events int64
	db.Model(&models.ScreenEvent{}).Count(&events)
	if events != 2 {
		t.Errorf("expected 2 events, got %d", events)
	}

	// 没有变化时不生成事件
	if err := h.processProductMetrics(product,
		map[string]interface{}{"stars": float64(10)},
		map[string]interface{}{"stars": float64(0)},
		true,
	); err != nil {
		t.Fatalf("processProductMetrics no change: %v", err)
	}
}

func TestWebSocketBroadcastHandler_Handle(t *testing.T) {
	h := NewWebSocketBroadcastHandler()

	var gotProductID uint
	var gotMessage map[string]interface{}
	prevBroadcaster := GlobalWebSocketBroadcaster
	GlobalWebSocketBroadcaster = func(productID uint, message interface{}) {
		gotProductID = productID
		if m, ok := message.(map[string]interface{}); ok {
			gotMessage = m
		}
	}
	defer func() { GlobalWebSocketBroadcaster = prevBroadcaster }()

	// uint 类型 product_id
	err := h.Handle(Event{Data: map[string]interface{}{
		"product_id": uint(5),
		"message":    map[string]interface{}{"hello": "world"},
	}})
	if err != nil {
		t.Fatalf("Handle uint: %v", err)
	}
	if gotProductID != 5 || gotMessage["hello"] != "world" {
		t.Errorf("got productID=%d message=%v", gotProductID, gotMessage)
	}

	// float64 类型 product_id
	err = h.Handle(Event{Data: map[string]interface{}{
		"product_id": float64(9),
		"message":    map[string]interface{}{"x": 1},
	}})
	if err != nil {
		t.Fatalf("Handle float64: %v", err)
	}
	if gotProductID != 9 {
		t.Errorf("got productID=%d", gotProductID)
	}

	// 无效 product_id
	if err := h.Handle(Event{Data: map[string]interface{}{
		"product_id": "bad",
		"message":    map[string]interface{}{},
	}}); err == nil || !strings.Contains(err.Error(), "无效的产品ID") {
		t.Fatalf("expected invalid product id error, got %v", err)
	}

	// 缺少 message
	if err := h.Handle(Event{Data: map[string]interface{}{
		"product_id": uint(1),
	}}); err == nil || !strings.Contains(err.Error(), "无效的消息数据") {
		t.Fatalf("expected invalid message error, got %v", err)
	}

	// 未设置广播器时不报错；结束后恢复原来的广播器，避免影响其它用例
	GlobalWebSocketBroadcaster = nil
	if err := h.Handle(Event{Data: map[string]interface{}{
		"product_id": uint(2),
		"message":    map[string]interface{}{},
	}}); err != nil {
		t.Fatalf("Handle nil broadcaster: %v", err)
	}
	GlobalWebSocketBroadcaster = prevBroadcaster
}

func TestGitHubRepoUpdateHandler_ProcessProductMetrics_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	h := NewGitHubRepoUpdateHandler()
	err := h.processProductMetrics(models.Product{ID: 1}, map[string]interface{}{}, map[string]interface{}{}, false)
	if err == nil || !strings.Contains(err.Error(), "获取产品指标失败") {
		t.Fatalf("expected metrics lookup error, got %v", err)
	}
}

func TestGitHubRepoUpdateHandler_Handle_ScreenEventError(t *testing.T) {
	db := newServices1DB(t)
	product := models.Product{Name: "p", OwnerID: 1, GithubRepo: "octocat/Hello-World", WebhookToken: "wh"}
	svc1MustCreate(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "stars", Type: "github_star"}
	svc1MustCreate(t, db, &metric)

	// 删除大屏事件表，令 CreateScreenEvent 失败，覆盖错误日志分支
	if err := db.Migrator().DropTable(&models.ScreenEvent{}); err != nil {
		t.Fatalf("drop screen_events: %v", err)
	}

	h := NewGitHubRepoUpdateHandler()
	err := h.Handle(Event{
		Type: EventTypeGitHubRepoUpdate,
		Data: map[string]interface{}{
			"full_name": "octocat/Hello-World",
			"current":   map[string]interface{}{"stars": float64(100)},
			"changes":   map[string]interface{}{"stars": float64(5)},
		},
	})
	// Handle 会吞掉单个产品的处理错误，整体返回 nil
	if err != nil {
		t.Fatalf("Handle should not fail when screen event creation fails: %v", err)
	}
}
