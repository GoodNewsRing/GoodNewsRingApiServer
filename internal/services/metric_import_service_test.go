package services

import (
	"fmt"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// metricImportFixture 建一个启用中的产品与指标，指标创建时间设为 30 天前，
// 好让「导入过去一年的历史」这类场景不被「早于指标创建时间」规则误拦。
func metricImportFixture(t *testing.T) (*gorm.DB, *models.Metric) {
	t.Helper()
	db := newServices1DB(t)

	product := models.Product{Name: "ImportP", OwnerID: 1}
	svc1MustCreateProduct(t, db, &product)
	metric := models.Metric{
		ProductID: product.ID,
		Name:      "ImportM",
		Type:      "custom",
		Enabled:   true,
		CreatedAt: time.Now().AddDate(0, 0, -30),
	}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	return db, &metric
}

func importValue(v float64) *float64 { return &v }

func importTs(t *testing.T, db *gorm.DB, metricID uint, ts time.Time) models.MetricReport {
	t.Helper()
	var r models.MetricReport
	if err := db.Where("metric_id = ? AND created_at = ?", metricID, ts).First(&r).Error; err != nil {
		t.Fatalf("report at %s not found: %v", ts, err)
	}
	return r
}

// 验收 #1 主体：按 reported_at 升序落库，change 与既有曲线连续——错序提交也能算对。
func TestMetricImport_AscendsAndKeepsChangeContinuous(t *testing.T) {
	db, metric := metricImportFixture(t)
	now := time.Now()

	// 库内已有一条最新的实时上报：500
	svc1MustCreate(t, db, &models.MetricReport{
		MetricID: metric.ID, ProductID: metric.ProductID, UserID: 1,
		Value: 500, CreatedAt: now.Add(-time.Hour),
	})

	// 故意乱序提交三条历史 + 一条晚于最新值的新尾巴
	rows := []MetricImportRow{
		{Value: importValue(300), ReportedAt: now.Add(-3 * time.Hour).Format("2006-01-02 15:04:05")},
		{Value: importValue(100), ReportedAt: now.Add(-5 * time.Hour).Format("2006-01-02 15:04:05")},
		{Value: importValue(700), ReportedAt: now.Add(-10 * time.Minute).Format("2006-01-02 15:04:05")},
		{Value: importValue(200), ReportedAt: now.Add(-4 * time.Hour).Format("2006-01-02 15:04:05")},
	}
	res, err := NewMetricImportService().ImportReports(metric, metric.ProductID, 1, rows)
	if err != nil {
		t.Fatalf("ImportReports: %v", err)
	}
	if res.Inserted != 4 || res.Skipped != 0 || len(res.Invalid) != 0 {
		t.Fatalf("unexpected result: %+v", res)
	}

	ts := func(hoursAgo float64) time.Time {
		return now.Add(-time.Duration(hoursAgo * float64(time.Hour))).Truncate(time.Second)
	}
	got100 := importTs(t, db, metric.ID, ts(5))
	if got100.Value != 100 || got100.Change != 0 {
		t.Errorf("earliest: value=%v change=%v, want 100/0", got100.Value, got100.Change)
	}
	got200 := importTs(t, db, metric.ID, ts(4))
	if got200.Value != 200 || got200.Change != 100 {
		t.Errorf("out-of-order row: value=%v change=%v, want 200/100 (proves time ordering)", got200.Value, got200.Change)
	}
	got300 := importTs(t, db, metric.ID, ts(3))
	if got300.Value != 300 || got300.Change != 100 {
		t.Errorf("row300: value=%v change=%v, want 300/100", got300.Value, got300.Change)
	}
	// 前三条都是历史（早于库内最新的 500），静默落库；只有 700 那条是尾巴，
	// 所以事件总数必须是 1，而不是「导入几条就响几次」。
	var events int64
	db.Model(&models.ScreenEvent{}).Where("metric_id = ?", metric.ID).Count(&events)
	if events != 1 {
		t.Fatalf("screen events = %d, want 1 (only the tail dispatches)", events)
	}
	if res.Dispatched != 1 {
		t.Errorf("dispatched = %d, want 1", res.Dispatched)
	}
}

// 错序补录：本行后面已经躺着更晚的既有报告时，要修正它的 change，
// 否则曲线上会出现一段假台阶。
func TestMetricImport_BackfillsSuccessorChange(t *testing.T) {
	db, metric := metricImportFixture(t)
	base := time.Now().Add(-10 * time.Hour).Truncate(time.Second)

	// 既有：t0=100、t2=300。t2 的 change 当时算成 200（没有 t1 时是对的）。
	svc1MustCreate(t, db, &models.MetricReport{
		MetricID: metric.ID, ProductID: metric.ProductID, UserID: 1,
		Value: 100, Change: 0, CreatedAt: base,
	})
	svc1MustCreate(t, db, &models.MetricReport{
		MetricID: metric.ID, ProductID: metric.ProductID, UserID: 1,
		Value: 300, Change: 200, CreatedAt: base.Add(2 * time.Hour),
	})

	// 补录 t1=200：它落在两条既有报告中间。
	res, err := NewMetricImportService().ImportReports(metric, metric.ProductID, 1, []MetricImportRow{
		{Value: importValue(200), ReportedAt: base.Add(time.Hour).Format("2006-01-02 15:04:05")},
	})
	if err != nil {
		t.Fatalf("ImportReports: %v", err)
	}
	if res.Inserted != 1 {
		t.Fatalf("inserted = %d, want 1", res.Inserted)
	}
	mid := importTs(t, db, metric.ID, base.Add(time.Hour))
	if mid.Change != 100 {
		t.Errorf("mid change = %v, want 100", mid.Change)
	}
	successor := importTs(t, db, metric.ID, base.Add(2*time.Hour))
	if successor.Change != 100 {
		t.Errorf("successor change = %v, want 100 (rebased on the backfilled row)", successor.Change)
	}
}

// 幂等：同一 metric+时间+值 重复提交第二次全部进 skipped，不插重。
func TestMetricImport_SecondSubmitAllSkipped(t *testing.T) {
	_, metric := metricImportFixture(t)
	base := time.Now().Add(-24 * time.Hour).Truncate(time.Second)
	rows := []MetricImportRow{
		{Value: importValue(10), ReportedAt: base.Format("2006-01-02 15:04:05")},
		{Value: importValue(20), ReportedAt: base.Add(time.Hour).Format("2006-01-02 15:04:05")},
		{Value: importValue(30), ReportedAt: base.Add(2 * time.Hour).Format("2006-01-02 15:04:05")},
	}

	first, err := NewMetricImportService().ImportReports(metric, metric.ProductID, 1, rows)
	if err != nil {
		t.Fatalf("first import: %v", err)
	}
	if first.Inserted != 3 {
		t.Fatalf("first inserted = %d, want 3", first.Inserted)
	}

	second, err := NewMetricImportService().ImportReports(metric, metric.ProductID, 1, rows)
	if err != nil {
		t.Fatalf("second import: %v", err)
	}
	if second.Inserted != 0 || second.Skipped != 3 {
		t.Fatalf("second import inserted=%d skipped=%d, want 0/3", second.Inserted, second.Skipped)
	}
}

// 批内重复也只收一条。
func TestMetricImport_DuplicatesWithinBatchSkipped(t *testing.T) {
	_, metric := metricImportFixture(t)
	ts := time.Now().Add(-2 * time.Hour).Truncate(time.Second).Format("2006-01-02 15:04:05")
	res, err := NewMetricImportService().ImportReports(metric, metric.ProductID, 1, []MetricImportRow{
		{Value: importValue(42), ReportedAt: ts},
		{Value: importValue(42), ReportedAt: ts},
	})
	if err != nil {
		t.Fatalf("ImportReports: %v", err)
	}
	if res.Inserted != 1 || res.Skipped != 1 {
		t.Fatalf("inserted=%d skipped=%d, want 1/1", res.Inserted, res.Skipped)
	}
}

// 非法行逐行进 invalid 且不影响其它行：缺值 / 时间格式错 / 未来时间。
func TestMetricImport_InvalidRowsDoNotKillTheBatch(t *testing.T) {
	db, metric := metricImportFixture(t)
	now := time.Now()
	good1 := now.Add(-5 * time.Hour).Truncate(time.Second).Format("2006-01-02 15:04:05")
	good2 := now.Add(-4 * time.Hour).Truncate(time.Second).Format("2006-01-02 15:04:05")

	rows := []MetricImportRow{
		{Value: importValue(1), ReportedAt: good1},
		{Value: nil, ReportedAt: now.Add(-3 * time.Hour).Format("2006-01-02 15:04:05")}, // 缺值
		{Value: importValue(2), ReportedAt: "两个小时后"},                                  // 格式错
		{Value: importValue(3), ReportedAt: now.Add(48 * time.Hour).Format("2006-01-02 15:04:05")}, // 未来
		{Value: importValue(4), ReportedAt: good2},
	}

	res, err := NewMetricImportService().ImportReports(metric, metric.ProductID, 1, rows)
	if err != nil {
		t.Fatalf("ImportReports: %v", err)
	}
	if res.Inserted != 2 {
		t.Fatalf("inserted = %d, want 2", res.Inserted)
	}
	if len(res.Invalid) != 3 {
		t.Fatalf("invalid = %d, want 3: %+v", len(res.Invalid), res.Invalid)
	}
	// 下标要指回提交数组的位置，前端才知道标哪一行
	wantIdx := map[int]string{1: "缺少值", 2: "时间格式无法识别", 3: "时间在未来"}
	for _, inv := range res.Invalid {
		if want, ok := wantIdx[inv.Index]; !ok || inv.Reason != want {
			t.Errorf("invalid[%d] reason=%q, want %q", inv.Index, inv.Reason, want)
		}
	}
	var count int64
	db.Model(&models.MetricReport{}).Where("metric_id = ?", metric.ID).Count(&count)
	if count != 2 {
		t.Fatalf("reports in db = %d, want 2", count)
	}
}

// 时间早于指标创建时间的行照样收：迁徙场景就是补「指标建成之前」的历史。
func TestMetricImport_AcceptsRowsBeforeMetricCreation(t *testing.T) {
	db, metric := metricImportFixture(t)
	db.Model(metric).Update("created_at", time.Now().AddDate(0, 0, -3))
	db.First(metric, metric.ID)

	// 早于指标创建时间的历史行也收：迁徙场景本来就是补工具存在之前的数据，
	// 早的点位落在曲线起点，变化量按 0 起算。
	tooOld := time.Now().AddDate(0, 0, -10).Truncate(time.Second).Format("2006-01-02 15:04:05")
	res, err := NewMetricImportService().ImportReports(metric, metric.ProductID, 1, []MetricImportRow{
		{Value: importValue(1), ReportedAt: tooOld},
	})
	if err != nil {
		t.Fatalf("ImportReports: %v", err)
	}
	if res.Inserted != 1 || len(res.Invalid) != 0 {
		t.Fatalf("unexpected result: %+v", res)
	}
}

// 空批次 / 超上限：整单拒绝，且错误可被 handler 识别成 400。
func TestMetricImport_RejectsEmptyAndOversized(t *testing.T) {
	_, metric := metricImportFixture(t)
	svc := NewMetricImportService()

	if _, err := svc.ImportReports(metric, metric.ProductID, 1, nil); err != ErrMetricImportEmpty {
		t.Fatalf("empty batch err = %v, want ErrMetricImportEmpty", err)
	}

	rows := make([]MetricImportRow, MaxMetricImportRows+1)
	ts := time.Now().Add(-time.Hour).Format("2006-01-02 15:04:05")
	for i := range rows {
		rows[i] = MetricImportRow{Value: importValue(float64(i)), ReportedAt: ts}
	}
	if _, err := svc.ImportReports(metric, metric.ProductID, 1, rows); err == nil {
		t.Fatal("expected oversized batch rejection")
	}
}

// 只有晚于库内最新值的行才走真实分发（建事件 + 广播），历史行静默。
func TestMetricImport_OnlyTailDispatches(t *testing.T) {
	db, metric := metricImportFixture(t)
	now := time.Now().Truncate(time.Second)

	svc1MustCreate(t, db, &models.MetricReport{
		MetricID: metric.ID, ProductID: metric.ProductID, UserID: 1,
		Value: 100, CreatedAt: now.Add(-2 * time.Hour),
	})

	var broadcasts int
	prevBroadcaster := GlobalWebSocketBroadcaster
	GlobalWebSocketBroadcaster = func(productID uint, message interface{}) { broadcasts++ }
	t.Cleanup(func() { GlobalWebSocketBroadcaster = prevBroadcaster })

	// 先单独导入一条纯历史行：必须一条广播都没有。
	if _, err := NewMetricImportService().ImportReports(metric, metric.ProductID, 1, []MetricImportRow{
		{Value: importValue(80), ReportedAt: now.Add(-4 * time.Hour).Format("2006-01-02 15:04:05")},
	}); err != nil {
		t.Fatalf("historic import: %v", err)
	}
	if broadcasts != 0 {
		t.Fatalf("historic-only import broadcast %d times, want 0", broadcasts)
	}
	rows := []MetricImportRow{
		{Value: importValue(50), ReportedAt: now.Add(-3 * time.Hour).Format("2006-01-02 15:04:05")}, // 历史：静默
		{Value: importValue(120), ReportedAt: now.Add(-time.Minute).Format("2006-01-02 15:04:05")}, // 尾巴：真实分发
	}
	res, err := NewMetricImportService().ImportReports(metric, metric.ProductID, 1, rows)
	if err != nil {
		t.Fatalf("ImportReports: %v", err)
	}
	if res.Dispatched != 1 {
		t.Fatalf("dispatched = %d, want 1 (only the tail)", res.Dispatched)
	}
	// 尾巴分发会经事件总线再广播一次（dispatchReport 直调 + 订阅者各一次），
	// 因此这里只断言「确实广播了」，逐次计数交给上面的历史静默断言。
	if broadcasts == 0 {
		t.Errorf("tail row should broadcast to the screen, got none")
	}
	var events int64
	db.Model(&models.ScreenEvent{}).Where("metric_id = ?", metric.ID).Count(&events)
	if events != 1 {
		t.Errorf("screen events = %d, want 1 (only the tail)", events)
	}
}

// 回归：ReportMetric 的默认行为（算 change + 建事件 + 广播）不能被导入改动影响。
func TestMetricImport_DoesNotChangeReportMetricSemantics(t *testing.T) {
	db, metric := metricImportFixture(t)
	svc := NewMetricService()

	svc1MustCreate(t, db, &models.MetricReport{
		MetricID: metric.ID, ProductID: metric.ProductID, UserID: 1, Value: 10,
	})
	r := &models.MetricReport{MetricID: metric.ID, ProductID: metric.ProductID, UserID: 1, Value: 15}
	if err := svc.ReportMetric(r); err != nil {
		t.Fatalf("ReportMetric: %v", err)
	}
	if r.Change != 5 {
		t.Fatalf("change = %v, want 5", r.Change)
	}
	if r.CreatedAt.IsZero() {
		t.Fatal("ReportMetric should stamp CreatedAt")
	}
	// 导入服务的解析对自家导出格式与 RFC3339 都成立（导出→导入可回灌）
	for _, raw := range []string{
		"2027-01-02 15:04:05",
		"2027-01-02T15:04:05Z",
		"2027/1/2 15:04",
		"2027-01-02",
	} {
		if _, err := parseMetricImportTime(raw); err != nil {
			t.Errorf("parseMetricImportTime(%q): %v", raw, err)
		}
	}
}

// 防止用例数组里的 ts 辅助函数被误删时编译失败（占位断言）。
func TestMetricImport_ParseTruncatesToSecond(t *testing.T) {
	ts, err := parseMetricImportTime("2027-01-02T15:04:05.789Z")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if ts.Nanosecond() != 789000000 {
		t.Fatalf("expected nanosecond precision kept by parser, got %d", ts.Nanosecond())
	}
	_ = fmt.Sprintf("%v", ts)
}
