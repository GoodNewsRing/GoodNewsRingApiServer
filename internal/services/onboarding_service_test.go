package services

import (
	"strconv"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

func itoa(id uint) string { return strconv.FormatUint(uint64(id), 10) }

// 新手检查表的验收：5 步状态必须由真实数据推导，空用户不能报错，
// 未完成步骤的直达路径必须指向「现在点进去能做事」的地方。

func onboardingStep(t *testing.T, list *OnboardingChecklist, code string) OnboardingStep {
	t.Helper()
	for _, s := range list.Steps {
		if s.Code == code {
			return s
		}
	}
	return OnboardingStep{}
}

// 新用户：5 步全未完成、不报错、每步都有空态引导路径。
func TestOnboardingNewUserAllStepsPending(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "onboarding-new")

	list := NewOnboardingService().BuildChecklist(owner.ID)
	if list.Total != 5 || len(list.Steps) != 5 {
		t.Fatalf("want 5 steps, got total=%d len=%d", list.Total, len(list.Steps))
	}
	for _, s := range list.Steps {
		if s.Done {
			t.Fatalf("new user should have nothing done: %+v", s)

		}
		if s.Path == "" {
			t.Fatalf("pending step must carry a path: %+v", s)
		}
	}
	if list.AllDone || list.DoneCount != 0 {
		t.Fatalf("new user must not be all done: %+v", list)
	}
	if list.NextStep != OnboardingProduct || list.NextPath != "/products/create" {
		t.Fatalf("next step should be create product, got %q %q", list.NextStep, list.NextPath)
	}
}

// 只有产品：第①步完成，第②步直接指向建指标，而不是指向需要 metric_id 的提醒页。
func TestOnboardingProductOnlyPointsMetricToCreatePage(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "onboarding-product")
	product := models.Product{Name: "上手产品", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)

	list := NewOnboardingService().BuildChecklist(owner.ID)
	if s := onboardingStep(t, list, OnboardingProduct); !s.Done || s.Path != "" {
		t.Fatalf("product step should be done without a path: %+v", s)
	}
	metric := onboardingStep(t, list, OnboardingMetric)
	if metric.Done {
		t.Fatalf("metric step should be pending")
	}
	want := "/products/" + itoa(product.ID) + "/metrics/create"
	if metric.Path != want {
		t.Fatalf("metric path = %q, want %q", metric.Path, want)
	}
	// 没有指标时，「配提醒」应退回建指标，而不是带用户去一个 404 的提醒表单。
	if got := onboardingStep(t, list, OnboardingAlert).Path; got != want {
		t.Fatalf("alert path = %q, want %q", got, want)
	}
	if list.DoneCount != 1 {
		t.Fatalf("done_count = %d, want 1", list.DoneCount)
	}
}

// 产品 + 指标 + 提醒 + 渠道 + 事件：全部完成，进入完成态且不再给任何路径。
func TestOnboardingAllDone(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "onboarding-full")

	product := models.Product{Name: "完成产品", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "成单量", Type: "custom", Unit: "单", Enabled: true}
	svc1MustCreate(t, db, &metric)
	svc1MustCreate(t, db, &models.MetricAlert{
		MetricID: metric.ID, Name: "每涨就响", AlertType: "audio", Enabled: true,
		AudioFile: "builtin:gong", TriggerCondition: `{"type":"any"}`,
	})
	svc1MustCreate(t, db, &models.ProductNotification{
		ProductID: product.ID, Name: "运营群", Type: models.NotificationTypeWebHook, Enabled: true,
		Config: `{"url":"https://example.com/hook"}`,
	})
	svc1MustCreate(t, db, &models.ScreenEvent{
		ProductID: product.ID, MetricID: metric.ID,
		EventType: models.EventTypeMetricIncrease,
		Title:     "成单量 增长了 10",
	})

	list := NewOnboardingService().BuildChecklist(owner.ID)
	if !list.AllDone || list.DoneCount != 5 {
		t.Fatalf("want all done, got %+v", list)
	}
	for _, s := range list.Steps {
		if !s.Done || s.Path != "" {
			t.Fatalf("done step must not carry a path: %+v", s)
		}
	}
	if list.NextStep != "" || list.NextPath != "" {
		t.Fatalf("all done must clear next step, got %q %q", list.NextStep, list.NextPath)
	}
}

// 完成判定的跨产品口径：用老产品配好提醒/渠道，最新产品是空的，
// 检查表不能把已经做过的步骤重新标成未完成。
func TestOnboardingDoneStateSpansAllProducts(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "onboarding-span")

	first := models.Product{Name: "老产品", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &first)
	m := models.Metric{ProductID: first.ID, Name: "Stars", Type: "github_star", Enabled: true}
	svc1MustCreate(t, db, &m)
	svc1MustCreate(t, db, &models.MetricAlert{
		MetricID: m.ID, Name: "星标提醒", AlertType: "audio", Enabled: true,
		AudioFile: "builtin:gong", TriggerCondition: `{"type":"any"}`,
	})
	svc1MustCreate(t, db, &models.ProductNotification{
		ProductID: first.ID, Name: "老渠道", Type: models.NotificationTypeWebHook, Enabled: true,
		Config: `{"url":"https://example.com/hook"}`,
	})
	svc1MustCreate(t, db, &models.ScreenEvent{
		ProductID: first.ID, MetricID: m.ID,
		EventType: models.EventTypeMetricIncrease, Title: "Stars 增长了 1",
	})

	// 后建的新产品：没有指标、没有提醒。
	// 注意：已经完成的那几步不会被「最新产品是空的」重新标成未完成。
	second := models.Product{Name: "新产品", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &second)

	list := NewOnboardingService().BuildChecklist(owner.ID)
	if !list.AllDone {
		t.Fatalf("老产品已配全套，应判全部完成: %+v", list)
	}
	for _, code := range []string{OnboardingProduct, OnboardingMetric, OnboardingAlert, OnboardingChannel, OnboardingFirstRin} {
		if s := onboardingStep(t, list, code); !s.Done {
			t.Fatalf("step %q 在任一产品上已完成，不应被重标为未完成: %+v", code, s)
		}
	}
}

// 停用的渠道与停用的提醒都不算数：检查表说的是「能响」，不是「填过」。
func TestOnboardingIgnoresDisabledConfigs(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "onboarding-disabled")

	product := models.Product{Name: "停用产品", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "成单量", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)
	// GORM 对带 default 标签的 bool 字段，零值会落成默认值 true，
	// 所以停用状态必须在落库后显式改，否则测试其实建的是「启用」的配置。
	disabledAlert := models.MetricAlert{
		MetricID: metric.ID, Name: "停用提醒", AlertType: "audio",
		AudioFile: "builtin:gong", TriggerCondition: `{"type":"any"}`,
	}
	svc1MustCreate(t, db, &disabledAlert)
	if err := db.Model(&models.MetricAlert{}).Where("id = ?", disabledAlert.ID).
		Update("enabled", false).Error; err != nil {
		t.Fatalf("disable alert: %v", err)
	}

	disabledChannel := models.ProductNotification{
		ProductID: product.ID, Name: "停用渠道", Type: models.NotificationTypeWebHook,
		Config: `{"url":"https://example.com/hook"}`,
	}
	svc1MustCreate(t, db, &disabledChannel)
	if err := db.Model(&models.ProductNotification{}).Where("id = ?", disabledChannel.ID).
		Update("enabled", false).Error; err != nil {
		t.Fatalf("disable channel: %v", err)
	}

	list := NewOnboardingService().BuildChecklist(owner.ID)
	if s := onboardingStep(t, list, OnboardingAlert); s.Done {
		t.Fatalf("disabled alert must not count: %+v", s)
	}
	if s := onboardingStep(t, list, OnboardingChannel); s.Done {
		t.Fatalf("disabled channel must not count: %+v", s)
	}
	if list.AlertCount != 0 || list.ChannelCount != 0 {
		t.Fatalf("counts should be 0, got alert=%d channel=%d", list.AlertCount, list.ChannelCount)
	}
}

// 他人产品不进入检查表：归属过滤必须与首页/体检一致。
func TestOnboardingRespectsOwnership(t *testing.T) {
	db := newServices1DB(t)
	mine := seedScenarioOwner(t, db, "onboarding-mine")
	other := seedScenarioOwner(t, db, "onboarding-other")

	theirProduct := models.Product{Name: "别人的产品", OwnerID: other.ID}
	svc1MustCreateProduct(t, db, &theirProduct)
	m := models.Metric{ProductID: theirProduct.ID, Name: "别人的指标", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &m)
	svc1MustCreate(t, db, &models.ScreenEvent{
		ProductID: theirProduct.ID, MetricID: m.ID,
		EventType: models.EventTypeMetricIncrease, Title: "别人的事件",
	})

	list := NewOnboardingService().BuildChecklist(mine.ID)
	if list.ProductCount != 0 || list.MetricCount != 0 || list.EventCount != 0 {
		t.Fatalf("must not see other user's data: %+v", list)
	}
	if list.AllDone {
		t.Fatalf("must not be all done by borrowing others' data")
	}
}
