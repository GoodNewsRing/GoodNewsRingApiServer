package services

// 每日可执行建议的验收测试：建议必须由真实数据推导、可直达、有优先级，
// 空态是正面结论 all_clear 而不是空数组。

import (
	"fmt"
	"strings"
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

// completeAdvanceTiers 让进阶清单前三步成立：把该指标的启用提醒改成「跨过整百就响」，
// 目标值则完全靠 metric 上已有的 TargetValue（调用方建指标时给）。
func completeAdvanceTiers(t *testing.T, db *gorm.DB, metric models.Metric, productID uint) {
	t.Helper()
	var alerts []models.MetricAlert
	if err := db.Where("metric_id = ? AND enabled = ?", metric.ID, true).Find(&alerts).Error; err != nil {
		t.Fatalf("find alerts: %v", err)
	}
	if len(alerts) == 0 {
		if err := db.Create(&models.MetricAlert{
			MetricID: metric.ID, Name: metric.Name + "里程碑提醒", Enabled: true,
			CooldownMinutes: 10, TriggerCondition: `{"type":"milestone","milestone":100}`,
		}).Error; err != nil {
			t.Fatalf("create alert: %v", err)
		}
		return
	}
	for _, a := range alerts {
		if err := db.Model(&a).Update("trigger_condition", `{"type":"milestone","milestone":100}`).Error; err != nil {
			t.Fatalf("update alert trigger: %v", err)
		}
	}
}

// completeAdvanceCompare 让进阶第四步成立：再建一个「有提醒、有数据」的指标，
// 并落一张带两个指标的横向对比卡——不能为了凑对比卡顺手制造 no_alerts/stale_metric。
func completeAdvanceCompare(t *testing.T, db *gorm.DB, userID, productID uint, first models.Metric) {
	t.Helper()
	second := models.Metric{ProductID: productID, Name: "Forks", Type: "github_fork", Enabled: true}
	if err := db.Create(&second).Error; err != nil {
		t.Fatalf("create second metric: %v", err)
	}
	if err := db.Create(&models.MetricAlert{
		MetricID: second.ID, Name: "Forks 提醒", Enabled: true,
		CooldownMinutes: 10, TriggerCondition: `{"type":"any"}`,
	}).Error; err != nil {
		t.Fatalf("create second alert: %v", err)
	}
	if err := db.Create(&models.MetricReport{
		MetricID: second.ID, ProductID: productID, UserID: userID,
		Value: 40, Change: 2, CreatedAt: time.Now(),
	}).Error; err != nil {
		t.Fatalf("create second report: %v", err)
	}
	addAdvanceCompareWidget(t, db, userID, first.ID, second.ID)
}

// 目标达成后：不再出「还差 X 到目标 / 照此 N 天后达成」类建议，改说完成态。
//
// 这条锁的是任务里那句「建议层在达成后不再输出『还差 X 到目标』类建议，改为完成态」：
// 同一个指标以前会出 target_near，现在必须只剩 target_reached 一条。
func TestAdviceTargetReachedReplacesTargetNear(t *testing.T) {
	db, userID, productID := adviceSetup(t)
	metric := addAdviceMetric(t, db, productID, "成单量", 100, true)

	// 每天 +10，最近收盘 190：已经越过目标 100（达成态），不再是「1 天后达成」。
	momentumCurve(t, db, metric.ID, productID, 14, 1, 60, 10)

	out := NewAdviceServiceWithDB(db).BuildToday(userID, time.Now())
	var reached *Advice
	for i := range out.Advices {
		switch out.Advices[i].Code {
		case AdviceTargetNear:
			t.Fatalf("达成后不该再出 target_near：%+v", out.Advices[i])
		case AdviceTargetReached:
			reached = &out.Advices[i]
		}
	}
	if reached == nil {
		t.Fatalf("期望有 target_reached 完成态建议：%+v", out.Advices)
	}
	if reached.Params["target"] != float64(100) {
		t.Fatalf("target = %v, want 100", reached.Params["target"])
	}
	if reached.Priority != advicePriorityReached {
		t.Fatalf("priority = %d, want %d", reached.Priority, advicePriorityReached)
	}
	if reached.Path == "" {
		t.Fatalf("完成态建议仍要能点进指标页去改目标值")
	}
	// 前端按 title_code 本地化，code 与 title_code 必须一致。
	if reached.TitleCode != AdviceTargetReached {
		t.Fatalf("title_code = %q, want %q", reached.TitleCode, AdviceTargetReached)
	}
}

// 服务端给日报/AI 拼的中文句子：达成态说「已于 X 月 X 日达成目标」，不说还差。
func TestAdviceSentenceTargetReached(t *testing.T) {
	at := time.Date(2026, 12, 20, 9, 0, 0, 0, time.Local)
	sentence := AdviceSentence(Advice{
		Code: AdviceTargetReached, TitleCode: AdviceTargetReached,
		MetricName: "成单量", Params: map[string]interface{}{
			"target":     float64(100),
			"reached_at": at.Format(time.RFC3339),
		},
	})
	if strings.Contains(sentence, "还差") || strings.Contains(sentence, "天后") {
		t.Fatalf("达成后不该再说还差/几天后：%q", sentence)
	}
	if !strings.Contains(sentence, "12 月 20 日") || !strings.Contains(sentence, "达成目标 100") {
		t.Fatalf("达成句要带达成日与目标值：%q", sentence)
	}
}

// 全绿：产品、指标、提醒、渠道、事件都有，渠道健康 → all_clear 正面结论。
func TestAdviceAllClear(t *testing.T) {
	db, userID, productID := adviceSetup(t)
	// 目标值 + 里程碑档位：进阶清单前三步的完成证据（第四步由 completeAdvanceCompare 补）。
	metric := addAdviceMetric(t, db, productID, "成单量", 1000, true)
	completeAdvanceTiers(t, db, metric, productID)
	completeAdvanceCompare(t, db, userID, productID, metric)
	channel := addAdviceChannel(t, db, productID, "运营群 WebHook")
	// 日报已经开着：否则会多出一条 digest_off（那是正确的新行为，
	// 由 TestAdviceDigestOff 单独覆盖；这条用例要验的是「确实全绿」）。
	if err := db.Model(&channel).Updates(map[string]interface{}{"digest_enabled": true, "digest_time": "09:00"}).Error; err != nil {
		t.Fatalf("enable digest: %v", err)
	}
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
	// 全绿 = 上手检查表与进阶清单都走完 → 结论行升级成 all_configured（更强的正面结论）。
	if len(out.Advices) != 1 || out.Advices[0].Code != AdviceAllConfigured {
		t.Fatalf("全配好时必须返回一条 all_configured 结论，而不是空数组：%+v", out.Advices)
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

// 有启用渠道却一条日报都没开 → 一条带行内动作的 digest_off 建议。
// 这是「留存锚点默认没接」的直接证据：用户什么都不点，就永远收不到昨天的结论。
func TestAdviceDigestOff(t *testing.T) {
	db, userID, productID := adviceSetup(t)
	addAdviceMetric(t, db, productID, "成单量", 0, true)
	ch1 := addAdviceChannel(t, db, productID, "运营群")
	ch2 := addAdviceChannel(t, db, productID, "飞书群")

	out := NewAdviceServiceWithDB(db).BuildToday(userID, time.Now())
	var digestAdvice *Advice
	for i := range out.Advices {
		if out.Advices[i].TitleCode == AdviceDigestOff {
			digestAdvice = &out.Advices[i]
		}
	}
	if digestAdvice == nil {
		t.Fatalf("应给出 digest_off 建议：%+v", out.Advices)
	}
	if digestAdvice.Action != AdviceActionEnableDigest {
		t.Fatalf("action = %q, want %q（点一下就能开）", digestAdvice.Action, AdviceActionEnableDigest)
	}
	if digestAdvice.Path != "/products/1/notifications" {
		t.Fatalf("path = %q，应直达渠道设置页", digestAdvice.Path)
	}
	if got := digestAdvice.Params["channels"]; got != 2 {
		t.Fatalf("channels = %v, want 2（两个启用渠道都该被开）", got)
	}
	if got := digestAdvice.Params["digest_time"]; got != DefaultDigestTime {
		t.Fatalf("digest_time = %v, want %q", got, DefaultDigestTime)
	}

	// 开了一条之后就不再催：同一份摘要发两次只会吵。
	if err := db.Model(&ch1).Updates(map[string]interface{}{"digest_enabled": true, "digest_time": "08:30"}).Error; err != nil {
		t.Fatalf("enable digest: %v", err)
	}
	out = NewAdviceServiceWithDB(db).BuildToday(userID, time.Now())
	for _, a := range out.Advices {
		if a.TitleCode == AdviceDigestOff {
			t.Fatalf("已有渠道开着日报时不该再出 digest_off：%+v", a)
		}
	}
	_ = ch2
}

// 没有任何启用渠道时不出 digest_off：先说「配渠道」，重复报只会是噪音。
func TestAdviceDigestOffRequiresChannel(t *testing.T) {
	db, userID, productID := adviceSetup(t)
	addAdviceMetric(t, db, productID, "成单量", 0, true)

	out := NewAdviceServiceWithDB(db).BuildToday(userID, time.Now())
	for _, a := range out.Advices {
		if a.TitleCode == AdviceDigestOff {
			t.Fatalf("没有启用渠道时不该给 digest_off：%+v", a)
		}
	}
}

// EnableDigest 幂等：第二次调用不再改任何渠道，也不会覆盖用户自定时间。
func TestEnableDigestIdempotent(t *testing.T) {
	db, _, productID := adviceSetup(t)
	ch := addAdviceChannel(t, db, productID, "运营群")

	res, err := NewDigestService().EnableDigest(productID, time.Now())
	if err != nil {
		t.Fatalf("enable: %v", err)
	}
	if res.Enabled != 1 || res.AlreadyOn != 0 || res.DigestTime != DefaultDigestTime {
		t.Fatalf("首次开启结果不对：%+v", res)
	}
	var refreshed models.ProductNotification
	if err := db.First(&refreshed, ch.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !refreshed.DigestEnabled || refreshed.DigestTime != DefaultDigestTime {
		t.Fatalf("渠道未被开启：digest_enabled=%v time=%q", refreshed.DigestEnabled, refreshed.DigestTime)
	}

	// 用户手动改到 08:30 后再次一键开启：不应被覆盖成 09:00。
	if err := db.Model(&ch).Update("digest_time", "08:30").Error; err != nil {
		t.Fatalf("set time: %v", err)
	}
	res, err = NewDigestService().EnableDigest(productID, time.Now())
	if err != nil {
		t.Fatalf("enable twice: %v", err)
	}
	if res.Enabled != 0 || res.AlreadyOn != 1 {
		t.Fatalf("第二次应全部已开：%+v", res)
	}
	db.First(&refreshed, ch.ID)
	if refreshed.DigestTime != "08:30" {
		t.Fatalf("用户自定时间被覆盖：%q", refreshed.DigestTime)
	}
}

// 停用的渠道不被开启：摘要只走「用户启用过的」渠道。
func TestEnableDigestSkipsDisabledChannels(t *testing.T) {
	db, _, productID := adviceSetup(t)
	ch := addAdviceChannel(t, db, productID, "停用渠道")
	if err := db.Model(&ch).Update("enabled", false).Error; err != nil {
		t.Fatalf("disable: %v", err)
	}
	res, err := NewDigestService().EnableDigest(productID, time.Now())
	if err != nil {
		t.Fatalf("enable: %v", err)
	}
	if res.Enabled != 0 || res.AlreadyOn != 0 {
		t.Fatalf("停用渠道不该被开启：%+v", res)
	}
}

// 零静默期提醒（体检 zero_cooldown）不再被建议层丢弃：转成一条可点击的进阶建议，
// params 带上提醒名，直达该提醒的编辑页；优先级排在「会漏响」的问题之后。
func TestAdviceAdvancedCooldown(t *testing.T) {
	db, userID, productID := adviceSetup(t)
	metric := addAdvanceGitHubMetric(t, db, productID, "Stars")
	alert := models.MetricAlert{
		MetricID: metric.ID, Name: "每涨就响", Enabled: true,
		CooldownMinutes: 0, TriggerCondition: `{"type":"any"}`,
	}
	if err := db.Create(&alert).Error; err != nil {
		t.Fatalf("create alert: %v", err)
	}

	out := NewAdviceServiceWithDB(db).BuildToday(userID, time.Now())
	var advanced *Advice
	for i := range out.Advices {
		if out.Advices[i].TitleCode == AdviceZeroCooldown {
			advanced = &out.Advices[i]
		}
	}
	if advanced == nil {
		t.Fatalf("零静默期必须转成建议，而不是被丢弃：%+v", out.Advices)
	}
	wantPath := fmt.Sprintf("/products/%d/metrics/%d/alerts/%d/edit", productID, metric.ID, alert.ID)
	if advanced.Path != wantPath {
		t.Fatalf("path = %q, want %q", advanced.Path, wantPath)
	}
	if got := advanced.Params["alert_name"]; got != "每涨就响" {
		t.Fatalf("alert_name = %v，点下去要知道改的是哪条提醒", advanced.Params["alert_name"])
	}
	if got := advanced.Params["metric_name"]; got != "Stars" {
		t.Fatalf("metric_name = %v", advanced.Params["metric_name"])
	}
	if advanced.Priority != advicePriorityAdvanced {
		t.Fatalf("priority = %d, want %d（排在会漏响的问题之后）", advanced.Priority, advicePriorityAdvanced)
	}
	if s := AdviceSentence(*advanced); !strings.Contains(s, "每涨就响") || !strings.Contains(s, "静默期") {
		t.Fatalf("日报/AI 用的句子应说明是哪条提醒缺静默期：%q", s)
	}
}

// 全部配好（含进阶清单）→ all_clear 的正文换成 all_configured 正面结论，
// 并且总条数与 more 仍按「建议总数」口径给 0。
func TestAdviceAllConfigured(t *testing.T) {
	db, userID, productID := adviceSetup(t)
	metric := models.Metric{
		ProductID: productID, Name: "Stars", Type: "github_star",
		Enabled: true, TargetValue: 1000,
	}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	if err := db.Create(&models.MetricAlert{
		MetricID: metric.ID, Name: "跨过整百就响", Enabled: true,
		CooldownMinutes: 10, TriggerCondition: `{"type":"milestone","milestone":100}`,
	}).Error; err != nil {
		t.Fatalf("create alert: %v", err)
	}
	completeAdvanceCompare(t, db, userID, productID, metric)
	channel := addAdviceChannel(t, db, productID, "运营群 WebHook")
	if err := db.Model(&channel).Updates(map[string]interface{}{"digest_enabled": true, "digest_time": "09:00"}).Error; err != nil {
		t.Fatalf("enable digest: %v", err)
	}
	if err := db.Create(&models.NotificationRecord{
		NotificationConfigID: channel.ID, Status: models.NotificationStatusSuccess,
	}).Error; err != nil {
		t.Fatalf("create success record: %v", err)
	}
	if err := db.Create(&models.MetricReport{
		MetricID: metric.ID, ProductID: productID, UserID: userID,
		Value: 110, Change: 10, CreatedAt: time.Now(),
	}).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}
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
	if len(out.Advices) != 1 || out.Advices[0].Code != AdviceAllConfigured {
		t.Fatalf("全配好时应给 all_configured 正面结论：%+v", out.Advices)
	}
	if got := out.Advices[0].Params["products"]; got != 1 {
		t.Fatalf("products = %v，正面结论要说明检查了几个产品", got)
	}
	if out.Advices[0].Path != "" {
		t.Fatalf("正面结论不该带点击路径：%q", out.Advices[0].Path)
	}
}
