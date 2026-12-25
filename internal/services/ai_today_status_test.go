package services

// AI 可读战报的验收：
//   1. 工具表里存在只读工具 today_status / week_compare，且它们不是可执行动作；
//   2. 规划阶段的上下文里真的带上了战报事实（战报/对比按人话翻译，无基准不写 0%）；
//   3. 归属仍由用户凭证决定：别人的产品不会出现在我的战报上下文里。

import (
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 工具表必须登记两个新只读工具，并且 writable=false（它们不能被当成待执行动作）。
func TestAIToolCatalogHasTodayStatusAndWeekCompare(t *testing.T) {
	var today, week bool
	for _, tool := range AvailableTools() {
		switch tool["name"] {
		case "today_status":
			today = true
			if tool["writable"] == true {
				t.Fatalf("today_status 必须是只读工具")
			}
		case "week_compare":
			week = true
			if tool["writable"] == true {
				t.Fatalf("week_compare 必须是只读工具")
			}
		}
	}
	if !today || !week {
		t.Fatalf("工具表缺少只读工具：today_status=%v week_compare=%v", today, week)
	}
}

// 只读工具不能被写进 actions：precheckAction 必须拒绝它们。
func TestAIReadOnlyToolsAreNotActions(t *testing.T) {
	assistant := NewAIAssistantService()
	for _, name := range []string{"today_status", "week_compare"} {
		if _, ok := aiToolByName(name); !ok {
			t.Fatalf("%s 未登记在工具表", name)
		}
		err := assistant.precheckAction(models.User{}, AIAction{Tool: name, Args: []byte(`{}`)})
		if err == nil || !strings.Contains(err.Error(), "只读工具不作为待执行动作") {
			t.Fatalf("%s 必须被拒绝为待执行动作，实际 err=%v", name, err)
		}
	}
}

// 战报一旦有数据，上下文必须带上它的事实；高光按人话翻译，不是机读码。
func TestAIContextCarriesTodayStory(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "ai-today")
	product := models.Product{Name: "战报产品", OwnerID: owner.ID}
	svc1MustCreate(t, db, &product)
	metric := models.Metric{ProductID: product.ID, Name: "成单量", Unit: "单", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &metric)

	// 上周同日基准 1,500，今天 1,600 → 破整百档，战报应出现高光。
	svc1MustCreate(t, db, &models.MetricReport{
		MetricID: metric.ID, ProductID: product.ID, UserID: owner.ID,
		Value: 1500, CreatedAt: time.Now().AddDate(0, 0, -8),
	})
	svc1MustCreate(t, db, &models.MetricReport{
		MetricID: metric.ID, ProductID: product.ID, UserID: owner.ID,
		Value: 1600, CreatedAt: time.Now(),
	})

	assistant := NewAIAssistantService()
	lines, err := assistant.collectContext(owner, newTestPlatformClient(owner),
		AIPlanRequest{Message: "今天有什么值得庆祝的"})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	joined := strings.Join(lines, "\n")

	if !strings.Contains(joined, "今日战报") {
		t.Fatalf("上下文缺少今日战报：\n%s", joined)
	}
	if !strings.Contains(joined, "成单量") {
		t.Fatalf("战报事实里应点名指标：\n%s", joined)
	}
	// 机读码不能原样出现在给模型的上下文里——模型会把 "highlights" 当解释。
	if strings.Contains(joined, "updates_only") || strings.Contains(joined, "no_products") {
		t.Fatalf("机读 code 不应进上下文：\n%s", joined)
	}
	if !strings.Contains(joined, "与上周同日对比") {
		t.Fatalf("上下文缺少上周同日对比：\n%s", joined)
	}
}

// 战报无配置产品时，上下文要明确说「还没有产品」，而不是静默省略。
func TestAIContextTodayStoryNoProducts(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "ai-today-empty")

	assistant := NewAIAssistantService()
	lines, err := assistant.collectContext(owner, newTestPlatformClient(owner),
		AIPlanRequest{Message: "今天怎么样"})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "还没有任何产品") {
		t.Fatalf("无产品时应明确说明：\n%s", joined)
	}
}

// 归属：别人的产品不能出现在我的战报上下文里（today_story 的数字来自我的产品集合）。
func TestAIContextTodayStoryRespectsOwnership(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "ai-today-owner")
	other := models.User{Username: "stranger-today", Email: "stranger-today@local", ApiToken: "tok-stranger-today"}
	svc1MustCreate(t, db, &other)

	otherProduct := models.Product{Name: "别人的产品", OwnerID: other.ID}
	svc1MustCreate(t, db, &otherProduct)
	otherMetric := models.Metric{ProductID: otherProduct.ID, Name: "别人的指标", Unit: "个", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &otherMetric)
	svc1MustCreate(t, db, &models.MetricReport{
		MetricID: otherMetric.ID, ProductID: otherProduct.ID, UserID: other.ID,
		Value: 9999, CreatedAt: time.Now(),
	})

	assistant := NewAIAssistantService()
	lines, err := assistant.collectContext(owner, newTestPlatformClient(owner),
		AIPlanRequest{Message: "今天怎么样"})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	joined := strings.Join(lines, "\n")
	if strings.Contains(joined, "别人的指标") || strings.Contains(joined, "别人的产品") {
		t.Fatalf("跨用户数据泄露进战报上下文：\n%s", joined)
	}
	// 注意：产品列表段会列出「当前用户可访问的产品」，owner 自己没产品时不该有任何人。
	if strings.Contains(joined, "9999") {
		t.Fatalf("别人的数值泄露进上下文：\n%s", joined)
	}
}
