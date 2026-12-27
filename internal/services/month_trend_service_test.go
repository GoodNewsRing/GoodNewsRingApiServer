package services

// 月度趋势的验收测试（TDD red 阶段先写，实现放 month_trend_service.go）。
//
// 口径：「本月同期」= 本月 1 日零点到**当前时刻**；「上月同期」= 上月 1 日零点
// 到上月对应日/时的同一位置。按月同日对齐才能回答「这个月比上个月怎么样」，
// 用整月总量比半个月总量是假结论。
//
// 四类必须区分：
//   - 有基准且上涨 → direction=up，percent 有值；
//   - 有基准但下降 → direction=down；
//   - 有基准但持平 → direction=flat，percent=0；
//   - 上月同期无数据 → direction=no_baseline，percent 必须为 nil（绝不写 0%）。

import (
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// monthTrendSetup 建库 + 产品 + 指标，并把 database.DB 指过去。
func monthTrendSetup(t *testing.T) (*gorm.DB, uint, uint) {
	t.Helper()
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := models.User{Username: "month-owner", Email: "month@local", ApiToken: "tok-month"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	product := models.Product{Name: "月趋势产品", OwnerID: owner.ID}
	if err := db.Create(&product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}
	metric := models.Metric{ProductID: product.ID, Name: "月活用户", Unit: "人", Type: "custom", Enabled: true}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	return db, product.ID, metric.ID
}

// createMonthReport 在「当前时刻往前 offset 个月的同一天同一时刻」写一条上报。
// 用 AddDate(0, -n, 0) 而不是固定 30 天：月度口径必须按月对齐。
func createMonthReport(t *testing.T, db *gorm.DB, metricID, productID uint, value float64, monthsAgo int) {
	t.Helper()
	now := time.Now()
	at := now.AddDate(0, -monthsAgo, 0)
	if err := db.Create(&models.MetricReport{
		MetricID: metricID, ProductID: productID, UserID: 1,
		Value: value, Change: 0, CreatedAt: at,
	}).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}
}

// 有基准且上涨：本月 1200 vs 上月同期 1000 → +20%，direction=up，整体 code=has_data。
func TestMonthTrendWithBaselineUp(t *testing.T) {
	db, productID, metricID := monthTrendSetup(t)
	createMonthReport(t, db, metricID, productID, 1000, 1)
	createMonthReport(t, db, metricID, productID, 1200, 0)

	got := NewMonthTrendServiceWithDB(db).BuildMonthTrend([]uint{productID}, time.Now())
	if got == nil {
		t.Fatal("BuildMonthTrend 不能返回 nil：前端按 month_trend 判断是否渲染整卡")
	}
	if got.Code != MonthTrendHasData {
		t.Fatalf("code = %q, want %q：%+v", got.Code, MonthTrendHasData, got)
	}
	if got.Metrics == nil {
		t.Fatal("metrics 不能是 nil（会序列化成 null，前端 length 判断炸）")
	}
	if len(got.Metrics) != 1 {
		t.Fatalf("metrics len = %d, want 1：%+v", len(got.Metrics), got.Metrics)
	}
	m := got.Metrics[0]
	if m.Direction != MonthTrendUp {
		t.Fatalf("direction = %q, want %q", m.Direction, MonthTrendUp)
	}
	if m.Current != 1200 || m.LastMonth != 1000 {
		t.Fatalf("current/last_month = %v/%v, want 1200/1000", m.Current, m.LastMonth)
	}
	if m.Percent == nil {
		t.Fatal("有基准时必须给出 percent")
	}
	if *m.Percent < 19.9 || *m.Percent > 20.1 {
		t.Fatalf("1000 → 1200 应为 +20%%，实际 %v", *m.Percent)
	}
	if m.Change != 200 {
		t.Fatalf("change = %v, want 200", m.Change)
	}
}

// 下降：本月 800 vs 上月 1000 → -20%，direction=down。
func TestMonthTrendDown(t *testing.T) {
	db, productID, metricID := monthTrendSetup(t)
	createMonthReport(t, db, metricID, productID, 1000, 1)
	createMonthReport(t, db, metricID, productID, 800, 0)

	got := NewMonthTrendServiceWithDB(db).BuildMonthTrend([]uint{productID}, time.Now())
	m := got.Metrics[0]
	if m.Direction != MonthTrendDown {
		t.Fatalf("direction = %q, want %q", m.Direction, MonthTrendDown)
	}
	if m.Percent == nil || *m.Percent < -20.1 || *m.Percent > -19.9 {
		t.Fatalf("1000 → 800 应为 -20%%，实际 %v", m.Percent)
	}
	if got.Code != MonthTrendHasData {
		t.Fatalf("下降也算有结论，code 应为 %q，实际 %q", MonthTrendHasData, got.Code)
	}
}

// 持平：本月与上月同期相同 → direction=flat，percent=0（有基准，所以不是 no_baseline）。
func TestMonthTrendFlat(t *testing.T) {
	db, productID, metricID := monthTrendSetup(t)
	createMonthReport(t, db, metricID, productID, 500, 1)
	createMonthReport(t, db, metricID, productID, 500, 0)

	got := NewMonthTrendServiceWithDB(db).BuildMonthTrend([]uint{productID}, time.Now())
	m := got.Metrics[0]
	if m.Direction != MonthTrendFlat {
		t.Fatalf("direction = %q, want %q", m.Direction, MonthTrendFlat)
	}
	if m.Percent == nil || *m.Percent != 0 {
		t.Fatalf("持平时 percent 应为 0（不是 nil），实际 %v", m.Percent)
	}
}

// 无基准：只有本月数据 → direction=no_baseline、percent=nil，整体 code 仍然是 no_data
// （一个能下结论的指标都没有；前端据此不渲染整卡）。
func TestMonthTrendNoBaseline(t *testing.T) {
	db, productID, metricID := monthTrendSetup(t)
	createMonthReport(t, db, metricID, productID, 1500, 0)

	got := NewMonthTrendServiceWithDB(db).BuildMonthTrend([]uint{productID}, time.Now())
	if got.Code != MonthTrendNoData {
		t.Fatalf("没有任何基准时 code 应为 %q，实际 %q", MonthTrendNoData, got.Code)
	}
	if len(got.Metrics) != 1 {
		t.Fatalf("仍要给出该指标的当前值（卡片要显示本月数字）：%+v", got.Metrics)
	}
	m := got.Metrics[0]
	if m.Direction != MonthTrendNoBaseline {
		t.Fatalf("direction = %q, want %q", m.Direction, MonthTrendNoBaseline)
	}
	if m.Percent != nil {
		t.Fatalf("无基准时 percent 必须 nil（不能写 0%%），实际 %v", *m.Percent)
	}
	if m.Current != 1500 {
		t.Fatalf("current = %v, want 1500", m.Current)
	}
}

// 上月基准为 0：有基准但除不了 → direction=no_baseline、percent=nil。
func TestMonthTrendZeroBaseline(t *testing.T) {
	db, productID, metricID := monthTrendSetup(t)
	createMonthReport(t, db, metricID, productID, 0, 1)
	createMonthReport(t, db, metricID, productID, 300, 0)

	got := NewMonthTrendServiceWithDB(db).BuildMonthTrend([]uint{productID}, time.Now())
	m := got.Metrics[0]
	if m.Direction != MonthTrendNoBaseline {
		t.Fatalf("基准为 0 时 direction = %q, want %q", m.Direction, MonthTrendNoBaseline)
	}
	if m.Percent != nil {
		t.Fatalf("基准为 0 时 percent 必须 nil，实际 %v", *m.Percent)
	}
}

// 没有产品：返回 no_data，metrics 是空数组而不是 nil。
func TestMonthTrendNoProducts(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	got := NewMonthTrendServiceWithDB(db).BuildMonthTrend(nil, time.Now())
	if got.Code != MonthTrendNoData {
		t.Fatalf("code = %q, want %q", got.Code, MonthTrendNoData)
	}
	if got.Metrics == nil || len(got.Metrics) != 0 {
		t.Fatalf("metrics 必须是空数组，实际 %+v", got.Metrics)
	}
}
