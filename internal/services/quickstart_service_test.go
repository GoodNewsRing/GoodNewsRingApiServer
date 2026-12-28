package services

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// 这一组用例锁的是「第一个 90 秒」的契约：
//   用户只给一个名字和一个数字，系统要一次建好 产品+指标+提醒+事件，
//   并且「第一次响」必须是正式链路产物（screen_events 有真实记录、trigger_detail 命中提醒），
//   不是 dry-run 那种预览。
//   同时给出可对外分享的成果页与可嵌入的 badge。

func quickstartMigrate(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.AutoMigrate(&models.User{}, &models.Product{}, &models.ProductMember{}, &models.Metric{},
		&models.MetricReport{}, &models.MetricAlert{}, &models.ScreenEvent{}, &models.Message{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
}

func quickstartUser(t *testing.T, db *gorm.DB) models.User {
	t.Helper()
	u := models.User{Username: "qs-user-" + strconv.FormatInt(time.Now().UnixNano(), 10), TenantID: 1}
	if err := db.Create(&u).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	return u
}

// quickstartApply 在独立 DB 上把查询切换到该库，跑完后恢复。
func quickstartApply(t *testing.T, db *gorm.DB, userID uint, name string, value float64) *QuickstartResult {
	t.Helper()
	prev := database.DB
	database.DB = db
	defer func() { database.DB = prev }()

	svc := NewQuickstartServiceWithDB(db)
	res, err := svc.Start(userID, QuickstartRequest{Name: name, Value: value})
	if err != nil {
		t.Fatalf("quickstart start: %v", err)
	}
	return res
}

// 一次调用把产品、指标、提醒、事件全部建出来，并返回四个可用 URL。
func TestQuickstartCreatesEverythingInOneCall(t *testing.T) {
	db := svc2SetupDB(t)
	t.Setenv("FRONTEND_URL", "https://gnr.example.com")
	quickstartMigrate(t, db)
	user := quickstartUser(t, db)

	res := quickstartApply(t, db, user.ID, "我的产品", 42)

	if res.ProductID == 0 || res.MetricID == 0 {
		t.Fatalf("expected product/metric ids, got %+v", res)
	}
	if res.AlertID == 0 {
		t.Fatalf("expected an alert to be created, got %+v", res)
	}
	if res.Ring == nil || !res.Ring.AlreadySounded {
		t.Fatalf("expected the first ring to have happened, got %+v", res.Ring)
	}
	// 推送入口必须真能收数：webhook 端点只认 http_api + push + valueField 配置。
	if res.WebhookURL == "" || res.AuthToken == "" {
		t.Errorf("quickstart must hand out a push endpoint, got %q / %q", res.WebhookURL, res.AuthToken)
	}
	var metric models.Metric
	if err := db.First(&metric, res.MetricID).Error; err != nil {
		t.Fatalf("metric row: %v", err)
	}
	if metric.Type != "http_api" || !strings.Contains(metric.Config, `"mode":"push"`) ||
		!strings.Contains(metric.Config, `"valueField":"value"`) {
		t.Errorf("metric = %s %s, want a pushable http_api metric", metric.Type, metric.Config)
	}

	// 前端据此直接播声音：引用必须是一个前端认得的内置音效 ID。
	if res.Ring.Sound != "builtin:gong" {
		t.Errorf("ring sound = %q, want builtin:gong", res.Ring.Sound)
	}
	if res.Ring.EventID == 0 {
		t.Errorf("ring should carry the real event id")
	}
	// 四个 URL 都要能拼出来，缺一个「下一步」就断了。
	for label, got := range map[string]string{
		"dashboard_url": res.DashboardURL,
		"share_url":     res.ShareURL,
		"badge_url":     res.BadgeURL,
	} {
		if got == "" || !strings.HasPrefix(got, "http") {
			t.Errorf("%s = %q, want absolute URL", label, got)
		}
	}

	var alert models.MetricAlert
	if err := db.First(&alert, res.AlertID).Error; err != nil {
		t.Fatalf("alert row: %v", err)
	}
	if alert.MetricID != res.MetricID || !alert.Enabled {
		t.Errorf("alert = %+v, want enabled alert on metric %d", alert, res.MetricID)
	}
	// 第一次上报不该被静默期吞掉；默认给一个合理的静默期，避免连点刷屏。
	if alert.CooldownMinutes <= 0 {
		t.Errorf("cooldown = %d, want > 0 (默认静默期)", alert.CooldownMinutes)
	}
}

// 「第一次响」必须是正式链路：事件表有真实记录，trigger_detail 标明命中哪条提醒。
func TestQuickstartFirstRingIsRealEventNotDryRun(t *testing.T) {
	db := svc2SetupDB(t)
	quickstartMigrate(t, db)
	user := quickstartUser(t, db)

	res := quickstartApply(t, db, user.ID, "产品", 10)

	var events []models.ScreenEvent
	if err := db.Where("product_id = ?", res.ProductID).Find(&events).Error; err != nil {
		t.Fatalf("events: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("events = %d, want exactly 1", len(events))
	}
	ev := events[0]
	if ev.TriggerDetail == "" {
		t.Fatalf("event has empty trigger_detail; 事件详情要能解释为什么响")
	}
	var detail map[string]interface{}
	if err := json.Unmarshal([]byte(ev.TriggerDetail), &detail); err != nil {
		t.Fatalf("trigger_detail is not JSON: %q", ev.TriggerDetail)
	}
	// trigger_detail 就是 TriggerOutcome 的序列化：status=fired 且 fired 里点名了哪条提醒。
	if fmt.Sprint(detail["status"]) != "fired" {
		t.Errorf("trigger_detail status = %v, want fired (%v)", detail["status"], detail)
	}
	fired, _ := detail["fired"].([]interface{})
	if len(fired) == 0 || fmt.Sprint(fired[0]) != res.Ring.AlertName || res.Ring.AlertName == "" {
		t.Errorf("detail fired = %v, ring alert = %q; 应命中刚建的提醒", detail["fired"], res.Ring.AlertName)
	}

	// 正式链路要落库：真实值必须有一条报告，且事件里的新旧值与它一致。
	// （非零值的第一次响会先写一条 0 起点基准，让「从 0 涨上来」成为真实变化；
	// 这条基准是曲线的一部分，不是 dry-run 预览。）
	var latest models.MetricReport
	if err := db.Where("metric_id = ?", res.MetricID).
		Order("created_at DESC, id DESC").First(&latest).Error; err != nil {
		t.Fatalf("latest report: %v", err)
	}
	if latest.Value != 10 || latest.Change != 10 {
		t.Errorf("latest report = %+v, want value 10 change 10（正式链路要落库真实值）", latest)
	}
	if ev.OldValue != 0 || ev.NewValue != 10 {
		t.Errorf("event values = %v→%v, want 0→10", ev.OldValue, ev.NewValue)
	}
}

// 数值为 0 也合法（很多指标从 0 起）。
func TestQuickstartAcceptsZeroValue(t *testing.T) {
	db := svc2SetupDB(t)
	quickstartMigrate(t, db)
	user := quickstartUser(t, db)

	res := quickstartApply(t, db, user.ID, "零起步的产品", 0)
	if res.MetricID == 0 || res.Ring == nil {
		t.Fatalf("zero value must still create metric + ring, got %+v", res)
	}
	if res.CurrentValue != 0 {
		t.Errorf("current = %v, want 0", res.CurrentValue)
	}
}

// 空名字要拒绝，别把一个叫「  」的产品塞进用户的列表。
func TestQuickstartRejectsEmptyName(t *testing.T) {
	db := svc2SetupDB(t)
	quickstartMigrate(t, db)
	user := quickstartUser(t, db)

	prev := database.DB
	database.DB = db
	defer func() { database.DB = prev }()

	if _, err := NewQuickstartServiceWithDB(db).Start(user.ID, QuickstartRequest{Name: "   ", Value: 1}); err == nil {
		t.Fatal("empty name must be rejected")
	}
}

// badge 是纯 SVG，含产品名与当前值；嵌入任何页面都不需要登录。
func TestQuickstartBadgeRendersSVG(t *testing.T) {
	db := svc2SetupDB(t)
	quickstartMigrate(t, db)
	user := quickstartUser(t, db)
	res := quickstartApply(t, db, user.ID, "星标仓库", 1234)

	prev := database.DB
	database.DB = db
	defer func() { database.DB = prev }()

	svc := NewQuickstartServiceWithDB(db)
	svg, err := svc.Badge(res.ProductID)
	if err != nil {
		t.Fatalf("badge: %v", err)
	}
	if !strings.HasPrefix(svg, "<svg") || !strings.Contains(svg, "</svg>") {
		t.Errorf("badge is not an SVG document: %.60q", svg)
	}
	if !strings.Contains(svg, "星标仓库") {
		t.Errorf("badge should contain the product name")
	}
	if !strings.Contains(svg, "1,234") {
		t.Errorf("badge should contain the formatted current value; got %.200s", svg)
	}
	// SVG 里裸 & < > 会直接破图。
	if strings.Contains(svg, "&amp;amp;") {
		t.Errorf("double-escaped entity in badge")
	}
}

// badge 端点不需要登录，且 Content-Type 必须是 image/svg+xml。
