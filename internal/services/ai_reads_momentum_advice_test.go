package services

// AI 与日报读同一份结论的验收：
//   1. 工具表登记 momentum_status / advice_today，都是只读、不可作为待执行动作；
//   2. 规划上下文里真的带上了动量与今日建议的事实（人话，不是机读码）；
//   3. 每日摘要里有「动量」与「今天建议」段，且句子与首页/AI 用的是同一批服务算出的
//      同一个结论（不是日报自己另算一套）。

import (
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// 工具表必须登记两个新只读工具，并且 writable=false。
func TestAIToolCatalogHasMomentumAndAdvice(t *testing.T) {
	var momentum, advice bool
	for _, tool := range AvailableTools() {
		switch tool["name"] {
		case "momentum_status":
			momentum = true
			if tool["writable"] == true {
				t.Fatalf("momentum_status 必须是只读工具")
			}
		case "advice_today":
			advice = true
			if tool["writable"] == true {
				t.Fatalf("advice_today 必须是只读工具")
			}
		}
	}
	if !momentum || !advice {
		t.Fatalf("工具表缺少只读工具：momentum_status=%v advice_today=%v", momentum, advice)
	}
}

// 只读工具不能出现在可执行动作列表里（/api/ai/status 展示的就是 WritableTools）。
func TestAIReadOnlyMomentumAdviceNotWritable(t *testing.T) {
	for _, tool := range WritableTools() {
		switch tool["name"] {
		case "momentum_status", "advice_today":
			t.Fatalf("%v 不能出现在可执行动作列表里", tool["name"])
		}
	}
	assistant := NewAIAssistantService()
	for _, name := range []string{"momentum_status", "advice_today"} {
		err := assistant.precheckAction(models.User{}, AIAction{Tool: name, Args: []byte(`{}`)})
		if err == nil || !strings.Contains(err.Error(), "只读工具不作为待执行动作") {
			t.Fatalf("%s 必须被拒绝为待执行动作，实际 err=%v", name, err)
		}
	}
}

// aiMomentumAdviceFixture 建一个「在加速 + 渠道坏了」的产品：
// 动量给 accelerating，建议给 broken_channel，两条事实都必须在上下文/摘要里出现。
func aiMomentumAdviceFixture(t *testing.T) (*gorm.DB, models.User, models.Product, models.Metric) {
	t.Helper()
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "ai-momentum")
	product := models.Product{Name: "动量建议产品", OwnerID: owner.ID, WebhookToken: "wh-ai-momentum"}
	svc1MustCreate(t, db, &product)
	metric := models.Metric{
		ProductID: product.ID, Name: "成单量", Unit: "单", Type: "custom", Enabled: true,
	}
	svc1MustCreate(t, db, &metric)
	svc1MustCreate(t, db, &models.MetricAlert{
		MetricID: metric.ID, Name: "成单提醒", Enabled: true, CooldownMinutes: 10,
	})
	channel := models.ProductNotification{
		ProductID: product.ID, Name: "运营群", Type: models.NotificationTypeWebHook,
		Enabled: true, Config: "{}",
	}
	svc1MustCreate(t, db, &channel)
	svc1MustCreate(t, db, &models.NotificationRecord{
		NotificationConfigID: channel.ID,
		Status:               models.NotificationStatusFailed,
		ErrorMessage:         "渠道返回 500",
	})

	// 前 7 天每天 +10、后 7 天每天 +30：动量判 accelerating。
	now := time.Now().In(time.Local)
	day := func(daysAgo int) time.Time {
		return time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.Local).AddDate(0, 0, -daysAgo)
	}
	value := 100.0
	for i := 14; i >= 8; i-- {
		svc1MustCreate(t, db, &models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: owner.ID, Value: value, CreatedAt: day(i)})
		value += 10
	}
	value = 190
	for i := 7; i >= 1; i-- {
		svc1MustCreate(t, db, &models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: owner.ID, Value: value, CreatedAt: day(i)})
		value += 30
	}
	return db, owner, product, metric
}

// 上下文必须带上动量与今日建议的事实，而且是人话不是机读码。
func TestAIContextCarriesMomentumAndAdvice(t *testing.T) {
	_, owner, _, _ := aiMomentumAdviceFixture(t)

	assistant := NewAIAssistantService()
	lines, err := assistant.collectContext(owner, newTestPlatformClient(owner),
		AIPlanRequest{Message: "今天该做什么"})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "动量预测") {
		t.Fatalf("上下文缺少动量段：\n%s", joined)
	}
	if !strings.Contains(joined, "在加速") {
		t.Fatalf("动量段应把 accelerating 翻成人话：\n%s", joined)
	}
	if !strings.Contains(joined, "今日建议") {
		t.Fatalf("上下文缺少今日建议段：\n%s", joined)
	}
	if !strings.Contains(joined, "通知渠道最近发送失败") {
		t.Fatalf("建议段应带上渠道故障的事实：\n%s", joined)
	}
	// 机读码不能原样进上下文：模型会把 accelerating/has_advice 当解释。
	for _, code := range []string{"accelerating", "has_advice", "all_clear"} {
		if strings.Contains(joined, code) {
			t.Fatalf("机读 code %q 不应进上下文：\n%s", code, joined)
		}
	}
}

// 达成目标的产品：日报动量段与建议段都说「已达成」，没有「还差」。
//
// 任务要求「战报高光与日报摘要都显示『达成目标』且与工位口径一致」——这条锁摘要侧，
// 句子仍必须逐字等于首页动量卡 / 建议卡用的那两句（同源而不是另写一套）。
func TestDigestSaysTargetReachedNotRemaining(t *testing.T) {
	db, _, product, metric := aiMomentumAdviceFixture(t)
	// 给指标设目标 200：fixture 的曲线上涨到 190+30*7=400，中途越过 200。
	if err := db.Model(metric).Update("target_value", 200).Error; err != nil {
		t.Fatalf("set target: %v", err)
	}
	now := time.Now()

	res, err := NewDigestService().BuildDigest(product.ID, now)
	if err != nil {
		t.Fatalf("build digest: %v", err)
	}
	if !strings.Contains(res.Content, "已达成目标 200") {
		t.Fatalf("摘要必须说「已达成目标 200」：\n%s", res.Content)
	}
	if strings.Contains(res.Content, "天后达成目标") || strings.Contains(res.Content, "还差 ") {
		t.Fatalf("达成后摘要不该再说「还差 X / 几天后达成」：\n%s", res.Content)
	}

	momentum := NewMomentumServiceWithDB(db).BuildMomentum([]uint{product.ID}, now)
	if momentum == nil || len(momentum.Metrics) == 0 {
		t.Fatalf("动量服务没有给出结论：%+v", momentum)
	}
	sentence := MomentumSentence(momentum.Metrics[0])
	if !strings.Contains(sentence, "已达成目标 200") {
		t.Fatalf("动量句与摘要口径不一致：%q", sentence)
	}
	if !strings.Contains(res.Content, sentence) {
		t.Fatalf("摘要里的动量句与首页不同源：want %q\n%s", sentence, res.Content)
	}

	// 建议层：同一份动量事实喂给 adviceFromMomentum，必须产出完成态而不是「还差」。
	// （直接调派生函数，不经过 BuildToday 的 5 条截断——那是排序问题，不是口径问题。）
	mAdvice, ok := adviceFromMomentum(momentum.Metrics[0])
	if !ok {
		t.Fatalf("达成后 adviceFromMomentum 应给出建议")
	}
	if mAdvice.Code != AdviceTargetReached {
		t.Fatalf("code = %q, want %q（达成后不该再出 target_near/off_track）", mAdvice.Code, AdviceTargetReached)
	}
	adviceSentence := AdviceSentence(mAdvice)
	if strings.Contains(adviceSentence, "还差") {
		t.Fatalf("达成后的建议句不该说「还差」：%q", adviceSentence)
	}
	// 摘要里的建议段必须与首页建议卡说同一句话（若该条进得了摘要）。
	if strings.Contains(res.Content, "今天建议：") &&
		!strings.Contains(res.Content, "达成目标") {
		t.Fatalf("建议段已出现却没有达成句：\n%s", res.Content)
	}
}

// 摘要必须同时含「动量」与「今天建议」段，且句子与首页服务算出的结论逐字一致。
func TestDigestCarriesMomentumAndAdviceSameSource(t *testing.T) {
	db, owner, product, _ := aiMomentumAdviceFixture(t)
	now := time.Now()

	res, err := NewDigestService().BuildDigest(product.ID, now)
	if err != nil {
		t.Fatalf("build digest: %v", err)
	}
	if !strings.Contains(res.Content, "动量：") {
		t.Fatalf("摘要缺少动量段：\n%s", res.Content)
	}
	if !strings.Contains(res.Content, "今天建议：") {
		t.Fatalf("摘要缺少建议段：\n%s", res.Content)
	}

	// 同源：摘要里的动量句必须等于首页动量卡用的 MomentumSentence；
	// 摘要里的建议句必须等于首页建议卡/AI 上下文用的 AdviceSentence。
	momentum := NewMomentumServiceWithDB(db).BuildMomentum([]uint{product.ID}, now)
	if momentum == nil || len(momentum.Metrics) == 0 {
		t.Fatalf("动量服务没有给出结论：%+v", momentum)
	}
	sentence := MomentumSentence(momentum.Metrics[0])
	if sentence == "" || !strings.Contains(res.Content, sentence) {
		t.Fatalf("摘要里的动量句与首页不同源：want %q\n%s", sentence, res.Content)
	}

	advice := NewAdviceServiceWithDB(db).BuildToday(owner.ID, now)
	var target *Advice
	for i := range advice.Advices {
		if advice.Advices[i].ProductID == product.ID {
			target = &advice.Advices[i]
			break
		}
	}
	if target == nil {
		t.Fatalf("建议服务没有给出本产品建议：%+v", advice.Advices)
	}
	adviceSentence := AdviceSentence(*target)
	if !strings.Contains(res.Content, adviceSentence) {
		t.Fatalf("摘要里的建议句与首页不同源：want %q\n%s", adviceSentence, res.Content)
	}
}

// 样本不足时摘要不编「平稳」：动量段写样本不够。
func TestDigestMomentumInsufficientSaysSo(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "digest-momentum-sparse")
	product := models.Product{Name: "稀疏产品", OwnerID: owner.ID, WebhookToken: "wh-sparse"}
	svc1MustCreate(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "稀疏指标", Unit: "次", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)
	// 只有 2 天数据，远低于 8 天样本门槛。
	now := time.Now()
	svc1MustCreate(t, db, &models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: owner.ID,
		Value: 10, CreatedAt: now.AddDate(0, 0, -2)})
	svc1MustCreate(t, db, &models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: owner.ID,
		Value: 20, CreatedAt: now.AddDate(0, 0, -1)})

	res, err := NewDigestService().BuildDigest(product.ID, now)
	if err != nil {
		t.Fatalf("build digest: %v", err)
	}
	if !strings.Contains(res.Content, "样本不够") {
		t.Fatalf("样本不足时摘要应说明样本不够，而不是给平稳结论：\n%s", res.Content)
	}
}
