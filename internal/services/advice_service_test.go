package services

// 每日可执行建议的验收测试：建议必须由真实数据推导、可直达、有优先级，
// 空态是正面结论 all_clear 而不是空数组。

import (
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// adviceSetup 建库 + 用户 + 产品，返回 db / userID / productID。
func adviceSetup(t *testing.T) (*gorm.DB, uint, uint) {
	t.Helper()
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := models.User{Username: "advice-owner", Email: "advice@local", ApiToken: "tok-advice"}
	db.Create(&owner)
	product := models.Product{Name: "建议产品", OwnerID: owner.ID, WebhookToken: "wh-advice"}
	db.Create(&product)
	return db, owner.ID, product.ID
}

// addAdviceMetric 建一个启用指标，可选目标值与启用提醒。
func addAdviceMetric(t *testing.T, db *gorm.DB, productID uint, name string, target float64, withAlert bool) models.Metric {
	t.Helper()
	m := models.Metric{
		ProductID: productID, Name: name, Unit: "单", Type: "custom",
		Enabled: true, TargetValue: target,
	}
	if err := db.Create(&m).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	if withAlert {
		a := models.MetricAlert{MetricID: m.ID, Name: name + "提醒", Enabled: true, CooldownMinutes: 10}
		if err := db.Create(&a).Error; err != nil {
			t.Fatalf("create alert: %v", err)
		}
	}
	return m
}

// addAdviceChannel 建一个通知渠道。
func addAdviceChannel(t *testing.T, db *gorm.DB, productID uint, name string) models.ProductNotification {
	t.Helper()
	n := models.ProductNotification{
		ProductID: productID, Name: name, Type: models.NotificationTypeWebHook,
		Enabled: true, Config: "{}",
	}
	if err := db.Create(&n).Error; err != nil {
		t.Fatalf("create channel: %v", err)
	}
	return n
}

// failChannel 写一条失败记录，让渠道判定成 broken。
func failChannel(t *testing.T, db *gorm.DB, configID uint) {
	t.Helper()
	if err := db.Create(&models.NotificationRecord{
		NotificationConfigID: configID,
		Status:               models.NotificationStatusFailed,
		ErrorMessage:         "渠道返回 500",
	}).Error; err != nil {
		t.Fatalf("create failed record: %v", err)
	}
}

// 渠道故障 → 优先级最高的建议，且带可点击的修复入口。
func TestAdviceChannelBroken(t *testing.T) {
	db, userID, productID := adviceSetup(t)
	metric := addAdviceMetric(t, db, productID, "成单量", 0, true)
	_ = metric
	channel := addAdviceChannel(t, db, productID, "运营群 WebHook")
	failChannel(t, db, channel.ID)

	out := NewAdviceServiceWithDB(db).BuildToday(userID, time.Now())
	if out.Code != AdviceHasAdvice {
		t.Fatalf("code = %q, want %q: %+v", out.Code, AdviceHasAdvice, out)
	}
	var broken *Advice
	for i := range out.Advices {
		if out.Advices[i].Code == HealthBrokenChannel {
			broken = &out.Advices[i]
		}
	}
	if broken == nil {
		t.Fatalf("期望有渠道故障建议：%+v", out.Advices)
	}
	if broken.Priority != advicePriorityChannel {
		t.Fatalf("priority = %d, want %d（渠道故障要排最前）", broken.Priority, advicePriorityChannel)
	}
	if broken.Path == "" || broken.Path[0] != '/' {
		t.Fatalf("path = %q，必须是一个可直达的相对路径", broken.Path)
	}
	if broken.TitleCode != HealthBrokenChannel {
		t.Fatalf("title_code = %q, want %q", broken.TitleCode, HealthBrokenChannel)
	}
}

// 检查表未完成 → onboarding_step 建议，且只给下一步。
func TestAdviceOnboardingStep(t *testing.T) {
	db, userID, _ := adviceSetup(t)
	// 只有产品，没有指标/提醒/渠道/事件：下一步应该是 metric。
	out := NewAdviceServiceWithDB(db).BuildToday(userID, time.Now())

	var step *Advice
	for i := range out.Advices {
		if out.Advices[i].Code == AdviceOnboardingStep {
			step = &out.Advices[i]
		}
	}
	if step == nil {
		t.Fatalf("期望有上手步骤建议：%+v", out.Advices)
	}
	if got := step.Params["step"]; got != OnboardingMetric {
		t.Fatalf("step = %v, want %q", got, OnboardingMetric)
	}
	if step.Path == "" {
		t.Fatal("上手步骤建议必须带路径")
	}
}

// 指标失速 → momentum_falling 建议，参数里有速度变化。
func TestAdviceMomentumFalling(t *testing.T) {
	db, userID, productID := adviceSetup(t)
	metric := addAdviceMetric(t, db, productID, "日活用户", 0, true)

	// 前 7 天每天 +10，后 7 天每天 +2：速度明显下滑（失速）。
	momentumCurve(t, db, metric.ID, productID, 14, 8, 1000, 10)
	momentumCurve(t, db, metric.ID, productID, 7, 1, 1070, 2)

	out := NewAdviceServiceWithDB(db).BuildToday(userID, time.Now())
	var falling *Advice
	for i := range out.Advices {
		if out.Advices[i].Code == AdviceMomentumFalling {
			falling = &out.Advices[i]
		}
	}
	if falling == nil {
		t.Fatalf("期望有失速建议：%+v", out.Advices)
	}
	if falling.MetricName != "日活用户" {
		t.Fatalf("metric_name = %q", falling.MetricName)
	}
	if _, ok := falling.Params["speed"]; !ok {
		t.Fatalf("缺少 speed 参数：%+v", falling.Params)
	}
}

// 临近里程碑：没有目标、按速度 2 天内跨过整百 → momentum_milestone。
func TestAdviceMomentumMilestone(t *testing.T) {
	db, userID, productID := adviceSetup(t)
	metric := addAdviceMetric(t, db, productID, "注册量", 0, true)

	// 每天 +10、最近收盘 1,990：1 天就跨过 2,000 这一档。
	momentumCurve(t, db, metric.ID, productID, 14, 1, 1860, 10)

	out := NewAdviceServiceWithDB(db).BuildToday(userID, time.Now())
	var found *Advice
	for i := range out.Advices {
		if out.Advices[i].Code == AdviceMomentumMilestone {
			found = &out.Advices[i]
		}
	}
	if found == nil {
		t.Fatalf("期望有里程碑临门建议：%+v", out.Advices)
	}
	if found.Params["milestone"] != float64(2000) {
		t.Fatalf("milestone = %v, want 2000", found.Params["milestone"])
	}
	if found.Priority != advicePriorityMilestone {
		t.Fatalf("priority = %d, want %d", found.Priority, advicePriorityMilestone)
	}
}

// 全绿：产品、指标、提醒、渠道、事件都有，渠道健康 → all_clear 正面结论。
func TestAdviceAllClear(t *testing.T) {
	db, userID, productID := adviceSetup(t)
	metric := addAdviceMetric(t, db, productID, "成单量", 0, true)
	channel := addAdviceChannel(t, db, productID, "运营群 WebHook")
	// 成功的发送记录 → 渠道判定为 ok。
	if err := db.Create(&models.NotificationRecord{
		NotificationConfigID: channel.ID,
		Status:               models.NotificationStatusSuccess,
	}).Error; err != nil {
		t.Fatalf("create success record: %v", err)
	}
	// 指标今天有数据：否则会被判定成「长期无数据」（stale_metric）。
	if err := db.Create(&models.MetricReport{
		MetricID: metric.ID, ProductID: productID, UserID: userID,
		Value: 110, Change: 10, CreatedAt: time.Now(),
	}).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}
	// 一条大屏事件：检查表的「第一声锣」也算完成。
	if err := db.Create(&models.ScreenEvent{
		ProductID: productID, MetricID: metric.ID,
		EventType: models.EventTypeMetricIncrease,
		OldValue:  100, NewValue: 110, Change: 10,
		CreatedAt: time.Now(),
	}).Error; err != nil {
		t.Fatalf("create event: %v", err)
	}

	out := NewAdviceServiceWithDB(db).BuildToday(userID, time.Now())
	if out.Code != AdviceAllClear {
		t.Fatalf("code = %q, want %q: %+v", out.Code, AdviceAllClear, out.Advices)
	}
	if len(out.Advices) != 1 || out.Advices[0].Code != AdviceAllClearCode {
		t.Fatalf("全绿必须返回一条 all_clear 结论，而不是空数组：%+v", out.Advices)
	}
	if out.Total != 0 || out.More != 0 {
		t.Fatalf("total/more 应为 0：total=%d more=%d", out.Total, out.More)
	}
	if out.Advices[0].Path != "" {
		t.Fatalf("all_clear 不该带点击路径：%q", out.Advices[0].Path)
	}
}

// 没有产品 → no_products，且 advices 是空数组而不是 null。
func TestAdviceNoProducts(t *testing.T) {
	db, userID, _ := adviceSetup(t)
	// 删掉产品，让这个用户变成新用户。
	if err := db.Where("owner_id = ?", userID).Delete(&models.Product{}).Error; err != nil {
		t.Fatalf("delete products: %v", err)
	}
	out := NewAdviceServiceWithDB(db).BuildToday(userID, time.Now())
	if out.Code != AdviceNoProducts {
		t.Fatalf("code = %q, want %q", out.Code, AdviceNoProducts)
	}
	if out.Advices == nil {
		t.Fatal("advices 不能是 nil：前端会按 length 渲染")
	}
}

// 建议超过 5 条时只展示 5 条，more 记下剩余条数。
func TestAdviceLimitAndMore(t *testing.T) {
	db, userID, productID := adviceSetup(t)
	// 造 6 个问题：每个指标都没有提醒（no_alerts）。
	for i := 0; i < 6; i++ {
		addAdviceMetric(t, db, productID, "指标"+string(rune('A'+i)), 0, false)
	}
	out := NewAdviceServiceWithDB(db).BuildToday(userID, time.Now())
	if out.Code != AdviceHasAdvice {
		t.Fatalf("code = %q, want %q", out.Code, AdviceHasAdvice)
	}
	if len(out.Advices) != adviceLimit {
		t.Fatalf("展示条数 = %d, want %d", len(out.Advices), adviceLimit)
	}
	if out.More <= 0 {
		t.Fatalf("more = %d，期望 >0（发现的问题多于展示条数）", out.More)
	}
}
