package services

import (
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

func TestDashboardWidgetService_CRUD(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewDashboardWidgetService()

	user := svc2CreateUser(t, db, "dw1", "dw1@x.com", "dw1")
	met := &models.Metric{ProductID: 1, Name: "m", Type: "custom"}
	db.Create(met)

	w, err := svc.CreateWidget(user.ID, DashboardWidgetInput{
		Type: "line", Title: "  趋势  ", MetricIDs: []uint{met.ID}, Span: 6, TimeRange: 30,
	})
	if err != nil {
		t.Fatalf("CreateWidget: %v", err)
	}
	if w.Title != "趋势" {
		t.Fatalf("title 应去空白，got %q", w.Title)
	}
	if w.MetricIDs != "[1]" {
		t.Fatalf("metric_ids 应为 JSON 数组，got %q", w.MetricIDs)
	}

	list, err := svc.GetUserWidgets(user.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("GetUserWidgets: %v %d", err, len(list))
	}

	if _, err := svc.UpdateWidget(user.ID, w.ID, DashboardWidgetInput{
		Type: "bar", Title: "对比", MetricIDs: []uint{met.ID}, Span: 12, Order: 3,
	}); err != nil {
		t.Fatalf("UpdateWidget: %v", err)
	}

	if err := svc.DeleteWidget(user.ID, w.ID); err != nil {
		t.Fatalf("DeleteWidget: %v", err)
	}
	if list, _ := svc.GetUserWidgets(user.ID); len(list) != 0 {
		t.Fatalf("删除后应为空，got %d", len(list))
	}
}

// 用户级隔离：A 看不到、也改不到 B 的卡片。
func TestDashboardWidgetService_UserScoped(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewDashboardWidgetService()

	a := svc2CreateUser(t, db, "dwa", "dwa@x.com", "dwa")
	b := svc2CreateUser(t, db, "dwb", "dwb@x.com", "dwb")

	wb, err := svc.CreateWidget(b.ID, DashboardWidgetInput{Type: "stat", MetricIDs: []uint{1}})
	if err != nil {
		t.Fatalf("B CreateWidget: %v", err)
	}

	if list, _ := svc.GetUserWidgets(a.ID); len(list) != 0 {
		t.Fatalf("A 不应看到 B 的卡片，got %d", len(list))
	}
	if _, err := svc.UpdateWidget(a.ID, wb.ID, DashboardWidgetInput{Type: "line", MetricIDs: []uint{1}}); err == nil {
		t.Fatal("A 不应能改 B 的卡片")
	}
	if err := svc.DeleteWidget(a.ID, wb.ID); err == nil {
		t.Fatal("A 不应能删 B 的卡片")
	}
}

// 类型白名单与最少指标约束。
func TestDashboardWidgetService_Validation(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewDashboardWidgetService()
	user := svc2CreateUser(t, db, "dwv", "dwv@x.com", "dwv")

	cases := []struct {
		name    string
		in      DashboardWidgetInput
		wantErr bool
	}{
		{"未知类型被拒", DashboardWidgetInput{Type: "radar", MetricIDs: []uint{1}}, true},
		{"图表缺指标被拒", DashboardWidgetInput{Type: "line"}, true},
		{"事件卡不需要指标", DashboardWidgetInput{Type: "events"}, false},
		{"跨度越界回落 6", DashboardWidgetInput{Type: "stat", MetricIDs: []uint{1}, Span: 99}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w, err := svc.CreateWidget(user.ID, c.in)
			if c.wantErr {
				if err == nil {
					t.Fatal("期望报错")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if c.in.Type == "stat" && c.in.Span == 99 && w.Span != 6 {
				t.Fatalf("越界 span 应回落 6，got %d", w.Span)
			}
		})
	}
}

// 卡片数量上限。
func TestDashboardWidgetService_MaxWidgets(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewDashboardWidgetService()
	user := svc2CreateUser(t, db, "dwm", "dwm@x.com", "dwm")

	for i := 0; i < MaxDashboardWidgets; i++ {
		if _, err := svc.CreateWidget(user.ID, DashboardWidgetInput{Type: "stat", MetricIDs: []uint{1}}); err != nil {
			t.Fatalf("第 %d 张创建失败: %v", i+1, err)
		}
	}
	if _, err := svc.CreateWidget(user.ID, DashboardWidgetInput{Type: "stat", MetricIDs: []uint{1}}); err == nil {
		t.Fatal("超过上限应报错")
	}
}

// 颜色白名单：非法色值回落空值。
func TestNormalizeWidgetColor(t *testing.T) {
	if NormalizeWidgetColor("#FF4D4F") != "#ff4d4f" {
		t.Fatal("合法色值应转小写")
	}
	if NormalizeWidgetColor("red") != "" {
		t.Fatal("非法色值应回落空值")
	}
}

// TestValidateWidgets 校验 AI 接入前的自检：错误要挡住，警告只提示。
func TestValidateWidgets(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewDashboardWidgetService()
	user := svc2CreateUser(t, db, "dwval", "dwval@x.com", "dwval")
	other := svc2CreateUser(t, db, "dwother", "dwother@x.com", "dwother")

	mine := &models.Product{Name: "mine", OwnerID: user.ID, WebhookToken: "t1"}
	db.Create(mine)
	m1 := &models.Metric{ProductID: mine.ID, Name: "m1", Type: "custom"}
	db.Create(m1)
	notMine := &models.Product{Name: "theirs", OwnerID: other.ID, WebhookToken: "t2"}
	db.Create(notMine)
	m2 := &models.Metric{ProductID: notMine.ID, Name: "m2", Type: "custom"}
	db.Create(m2)

	issues := svc.ValidateWidgets(user.ID, []DashboardWidgetInput{
		{Type: "line", MetricIDs: []uint{m1.ID}},               // ok
		{Type: "radar", MetricIDs: []uint{m1.ID}},              // 未知类型 error
		{Type: "stat", MetricIDs: nil},                         // 单指标类型缺指标 error
		{Type: "stat", MetricIDs: []uint{m1.ID, m1.ID}},        // 多余指标 warn
		{Type: "events", MetricIDs: []uint{m1.ID}},             // 事件卡忽略指标 warn
		{Type: "line", MetricIDs: []uint{m2.ID}},               // 别人的指标 error
		{Type: "line", MetricIDs: []uint{m1.ID}, Color: "red"}, // 非法颜色 warn
	})

	var errs, warns int
	for _, i := range issues {
		if i.Level == "error" {
			errs++
		} else {
			warns++
		}
	}
	if errs != 3 {
		t.Fatalf("expected 3 errors, got %d (issues=%+v)", errs, issues)
	}
	if warns != 3 {
		t.Fatalf("expected 3 warnings, got %d (issues=%+v)", warns, issues)
	}
}

// TestWidgetTypeCatalogMatchesAllowed 目录与白名单必须一致，否则 AI 会读到用不了的类型。
func TestWidgetTypeCatalogMatchesAllowed(t *testing.T) {
	if len(WidgetTypeCatalog) != len(widgetAllowedTypes) {
		t.Fatalf("catalog %d != allowed %d", len(WidgetTypeCatalog), len(widgetAllowedTypes))
	}
	for _, m := range WidgetTypeCatalog {
		if !widgetAllowedTypes[m.Type] {
			t.Fatalf("catalog type %q 不在白名单里", m.Type)
		}
	}
}
