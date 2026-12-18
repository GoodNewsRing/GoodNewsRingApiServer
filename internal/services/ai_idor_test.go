package services

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// AI 写工具的 IDOR 回归集。
//
// 每个用例都覆盖「知道别人的自增 ID」这一最现实的越权路径：攻击者注册一个
// 普通账号，把 product_id / metric_id / alert_id / notification_id 换成受害者的
// 编号，验证系统必须拒绝且不落库。还要覆盖「前端把规划结果篡改后直接
// POST /ai/execute」——Plan 与 Execute 两个阶段都必须挡住。

// idorFixture 建立受害者与攻击者各一个产品，攻击者另有一个自己的产品。
type idorFixture struct {
	db            *gorm.DB
	victim        models.User
	attacker      models.User
	victimProduct models.Product
	attackerProd  models.Product
	victimMetric  models.Metric
}

func newIDORFixture(t *testing.T, suffix string) idorFixture {
	t.Helper()
	db := newServices1DB(t)

	victim := seedScenarioOwner(t, db, "victim-"+suffix)
	attacker := models.User{
		Username: "attacker-" + suffix,
		Email:    "attacker-" + suffix + "@example.com",
		ApiToken: "attacker-api-" + suffix,
		GithubID: "attacker-gh-" + suffix,
	}
	svc1MustCreateUser(t, db, &attacker)

	victimProduct := models.Product{Name: "victim-prod-" + suffix, OwnerID: victim.ID}
	svc1MustCreateProduct(t, db, &victimProduct)
	attackerProd := models.Product{Name: "attacker-prod-" + suffix, OwnerID: attacker.ID}
	svc1MustCreateProduct(t, db, &attackerProd)

	victimMetric := models.Metric{ProductID: victimProduct.ID, Name: "victim-stars-" + suffix, Type: "github_star", Enabled: true}
	svc1MustCreate(t, db, &victimMetric)

	return idorFixture{db: db, victim: victim, attacker: attacker,
		victimProduct: victimProduct, attackerProd: attackerProd, victimMetric: victimMetric}
}

// TestIDORUpdateProductByNonOwner 同产品下的普通成员用 AI 改产品：应拒绝。
// 与手工接口「仅产品所有者可改」保持一致。
func TestIDORUpdateProductByNonOwner(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "idor-uprod-owner")
	member := models.User{
		Username: "idor-uprod-member", Email: "idor-uprod-member@example.com",
		ApiToken: "idor-uprod-member-api", GithubID: "idor-uprod-member-gh",
	}
	svc1MustCreateUser(t, db, &member)
	product := models.Product{Name: "idor-uprod", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)
	db.Create(&models.ProductMember{ProductID: product.ID, UserID: member.ID, Role: "member"})

	res := NewAIAssistantService().executeWithClient(member, newTestPlatformClient(member), []AIAction{{
		Tool: "update_product",
		Args: json.RawMessage(fmt.Sprintf(`{"product_id":%d,"name":"被成员改掉"}`, product.ID)),
	}})
	if len(res.Applied) != 0 {
		t.Fatalf("member must not update product: %+v", res.Applied)
	}
	var reloaded models.Product
	db.First(&reloaded, product.ID)
	if reloaded.Name != "idor-uprod" {
		t.Fatalf("product was modified by member: %q", reloaded.Name)
	}
}

// TestIDORUpdateProductAdminCannotBypass AI 链对管理员也不放行：
// 管理员改非自有产品必须被拒绝（AI 代表本人，不承担批量管理职责）。
func TestIDORUpdateProductAdminCannotBypass(t *testing.T) {
	fx := newIDORFixture(t, "admin")
	fx.attacker.IsAdmin = true
	fx.db.Model(&models.User{}).Where("id = ?", fx.attacker.ID).Update("is_admin", true)

	res := NewAIAssistantService().executeWithClient(fx.attacker, newTestPlatformClient(fx.attacker), []AIAction{{
		Tool: "update_product",
		Args: json.RawMessage(fmt.Sprintf(`{"product_id":%d,"name":"管理员改的"}`, fx.victimProduct.ID)),
	}})
	if len(res.Applied) != 0 {
		t.Fatalf("admin must not update foreign product via AI: %+v", res.Applied)
	}
	var reloaded models.Product
	fx.db.First(&reloaded, fx.victimProduct.ID)
	if reloaded.Name == "管理员改的" {
		t.Fatalf("product modified by admin bypass")
	}
}

// TestIDORCreateAlertOnForeignMetric 用别人的 metric_id 建提醒：应拒绝且不落库。
func TestIDORCreateAlertOnForeignMetric(t *testing.T) {
	fx := newIDORFixture(t, "alert")
	res := NewAIAssistantService().executeWithClient(fx.attacker, newTestPlatformClient(fx.attacker), []AIAction{{
		Tool: "create_alert",
		Args: json.RawMessage(fmt.Sprintf(
			`{"metric_id":%d,"name":"偷加的提醒","alert_type":"audio","audio_id":"gong","condition":{"type":"any"}}`,
			fx.victimMetric.ID)),
	}})
	if len(res.Applied) != 0 {
		t.Fatalf("creating alert on foreign metric must fail: %+v", res.Applied)
	}
	var count int64
	fx.db.Model(&models.MetricAlert{}).Where("metric_id = ?", fx.victimMetric.ID).Count(&count)
	if count != 0 {
		t.Fatalf("alert leaked onto foreign metric: %d", count)
	}
}

// TestIDORUpdateAlertForeign 修改别人的提醒：应拒绝且不落库。
func TestIDORUpdateAlertForeign(t *testing.T) {
	fx := newIDORFixture(t, "ualert")
	alertSvc := NewMetricAlertService()
	alert := &models.MetricAlert{
		MetricID: fx.victimMetric.ID, Name: "受害者提醒", AlertType: "speech",
		Enabled: true, TriggerCondition: `{"type":"any"}`, CooldownMinutes: 5,
	}
	if err := alertSvc.CreateAlert(alert); err != nil {
		t.Fatalf("seed alert: %v", err)
	}

	res := NewAIAssistantService().executeWithClient(fx.attacker, newTestPlatformClient(fx.attacker), []AIAction{{
		Tool: "update_alert",
		Args: json.RawMessage(fmt.Sprintf(`{"alert_id":%d,"name":"被篡改"}`, alert.ID)),
	}})
	if len(res.Applied) != 0 {
		t.Fatalf("foreign alert update must fail: %+v", res.Applied)
	}
	var reloaded models.MetricAlert
	fx.db.First(&reloaded, alert.ID)
	if reloaded.Name != "受害者提醒" {
		t.Fatalf("foreign alert was modified: %q", reloaded.Name)
	}
}

// TestIDORCreateNotificationMetricCrossProduct 通知的 metric_id 指向别的产品：
// 应拒绝。这是「只推 Star」被绑到他人指标上的一条典型 IDOR。
func TestIDORCreateNotificationMetricCrossProduct(t *testing.T) {
	fx := newIDORFixture(t, "notif-xprod")
	res := NewAIAssistantService().executeWithClient(fx.attacker, newTestPlatformClient(fx.attacker), []AIAction{{
		Tool: "create_notification",
		Args: json.RawMessage(fmt.Sprintf(
			`{"product_id":%d,"metric_id":%d,"name":"偷绑","type":"webhook","config":{"url":"http://example.com/hook"}}`,
			fx.attackerProd.ID, fx.victimMetric.ID)),
	}})
	if len(res.Applied) != 0 {
		t.Fatalf("cross-product metric binding must fail: %+v", res.Applied)
	}
	if len(res.Failed) != 1 || !strings.Contains(res.Failed[0].Detail, "不属于该产品") {
		t.Fatalf("unexpected failure detail: %+v", res.Failed)
	}
}

// TestIDORSyncGithubMetricForeign 用别人的 metric_id 触发 GitHub 同步：应拒绝。
func TestIDORSyncGithubMetricForeign(t *testing.T) {
	fx := newIDORFixture(t, "sync")
	res := NewAIAssistantService().executeWithClient(fx.attacker, newTestPlatformClient(fx.attacker), []AIAction{{
		Tool: "sync_github_metric",
		Args: json.RawMessage(fmt.Sprintf(`{"metric_id":%d}`, fx.victimMetric.ID)),
	}})
	if len(res.Applied) != 0 {
		t.Fatalf("foreign metric sync must fail: %+v", res.Applied)
	}
}

// TestIDORTestNotificationForeign 对别人的通知配置发测试消息：应拒绝。
func TestIDORTestNotificationForeign(t *testing.T) {
	fx := newIDORFixture(t, "tnotif")
	victimNotification := models.ProductNotification{
		ProductID: fx.victimProduct.ID, Name: "受害者通知", Type: models.NotificationTypeWebHook,
		Enabled: true, Config: `{"url":"http://example.com/hook"}`,
		TriggerType: models.TriggerTypeAnyChange, MaxRetries: 3, RetryInterval: 30,
	}
	svc1MustCreate(t, fx.db, &victimNotification)

	res := NewAIAssistantService().executeWithClient(fx.attacker, newTestPlatformClient(fx.attacker), []AIAction{{
		Tool: "test_notification",
		Args: json.RawMessage(fmt.Sprintf(`{"notification_id":%d}`, victimNotification.ID)),
	}})
	if len(res.Applied) != 0 {
		t.Fatalf("testing foreign notification must fail: %+v", res.Applied)
	}
}

// TestIDORApplyScenarioForeignProduct 把场景应用到别人的产品：应拒绝。
func TestIDORApplyScenarioForeignProduct(t *testing.T) {
	fx := newIDORFixture(t, "scenario")
	res := NewAIAssistantService().executeWithClient(fx.attacker, newTestPlatformClient(fx.attacker), []AIAction{{
		Tool: "apply_scenario",
		Args: json.RawMessage(fmt.Sprintf(
			`{"scenario_key":"github_star_celebrate","product_id":%d,"github_repo":"https://github.com/x/y"}`,
			fx.victimProduct.ID)),
	}})
	if len(res.Applied) != 0 {
		t.Fatalf("applying scenario to foreign product must fail: %+v", res.Applied)
	}
	var count int64
	fx.db.Model(&models.Metric{}).Where("product_id = ?", fx.victimProduct.ID).Count(&count)
	if count != 1 {
		t.Fatalf("scenario wrote metrics into foreign product: %d", count)
	}
}

// TestIDORPrecheckRejectsBeforeExecute Plan 阶段也要挡：precheckAction 不能放行越权动作。
func TestIDORPrecheckRejectsBeforeExecute(t *testing.T) {
	fx := newIDORFixture(t, "precheck")
	assistant := NewAIAssistantService()
	if err := assistant.precheckAction(fx.attacker, AIAction{
		Tool: "create_github_metrics",
		Args: json.RawMessage(fmt.Sprintf(`{"product_id":%d,"repo_url":"https://github.com/x/y"}`, fx.victimProduct.ID)),
	}); err == nil {
		t.Fatal("precheck must reject foreign product")
	}
}

// TestIDORTamperedExecute 模拟攻击者把前端动作列表改成别人的 id 后直接 POST /ai/execute。
// 逐条重校验必须挡住，且受害者数据不变。
func TestIDORTamperedExecute(t *testing.T) {
	fx := newIDORFixture(t, "tamper")
	res := NewAIAssistantService().executeWithClient(fx.attacker, newTestPlatformClient(fx.attacker), []AIAction{{
		Tool:    "create_custom_metric",
		Summary: "篡改后的动作",
		Args:    json.RawMessage(fmt.Sprintf(`{"product_id":%d,"name":"越权指标"}`, fx.victimProduct.ID)),
	}})
	if len(res.Applied) != 0 {
		t.Fatalf("tampered product_id must be rejected: %+v", res.Applied)
	}
	var count int64
	fx.db.Model(&models.Metric{}).Where("product_id = ? AND name = ?", fx.victimProduct.ID, "越权指标").Count(&count)
	if count != 0 {
		t.Fatalf("tampered action created a metric in victim product")
	}
}

// TestIDORMemberCannotBindRepo 同产品下的普通成员用 AI 绑定/更换仓库：应拒绝。
// create_github_metrics 会写 github_repo，与手工 PUT /products/:id 同权（仅所有者）。
func TestIDORMemberCannotBindRepo(t *testing.T) {
	db := newServices1DB(t)
	owner := seedScenarioOwner(t, db, "idor-memberrepo-owner")
	member := models.User{
		Username: "idor-memberrepo-member", Email: "idor-memberrepo-member@example.com",
		ApiToken: "idor-memberrepo-member-api", GithubID: "idor-memberrepo-member-gh",
	}
	svc1MustCreateUser(t, db, &member)
	// 产品归 owner 所有，member 只是普通成员。
	product := models.Product{Name: "idor-memberrepo", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)
	db.Create(&models.ProductMember{ProductID: product.ID, UserID: member.ID, Role: "member"})

	res := NewAIAssistantService().executeWithClient(member, newTestPlatformClient(member), []AIAction{{
		Tool: "create_github_metrics",
		Args: json.RawMessage(fmt.Sprintf(`{"product_id":%d,"repo_url":"https://github.com/o/r","metrics":["github_star"]}`, product.ID)),
	}})
	if len(res.Applied) != 0 {
		t.Fatalf("member must not bind repo: %+v", res.Applied)
	}
	var reloaded models.Product
	db.First(&reloaded, product.ID)
	if reloaded.GithubRepo == "https://github.com/o/r" {
		t.Fatalf("member bound repo on product: %q", reloaded.GithubRepo)
	}
}

// TestIDORTenantIsolationForeignTenantProduct 跨租户的产品，即便同 ID 也不可写。
// 用租户 A 的用户去改租户 B 的产品，必须被同一套判定挡住。
func TestIDORTenantIsolationForeignTenantProduct(t *testing.T) {
	db := newServices1DB(t)
	tA := models.Tenant{Name: "A-" + "idor", Slug: "a-idor"}
	tB := models.Tenant{Name: "B-" + "idor", Slug: "b-idor"}
	db.Create(&tA)
	db.Create(&tB)

	userA := models.User{Username: "idor-tenant-a", Email: "idor-tenant-a@x", TenantID: tA.ID, ApiToken: "idor-tenant-a-tok"}
	svc1MustCreateUser(t, db, &userA)
	userB := models.User{Username: "idor-tenant-b", Email: "idor-tenant-b@x", TenantID: tB.ID, ApiToken: "idor-tenant-b-tok"}
	svc1MustCreateUser(t, db, &userB)

	prodB := models.Product{Name: "idor-tenantb-prod", OwnerID: userB.ID, TenantID: tB.ID}
	svc1MustCreateProduct(t, db, &prodB)

	// 人工构造一条「跨租户的成员记录」，模拟数据迁移/异常数据。
	db.Create(&models.ProductMember{ProductID: prodB.ID, UserID: userA.ID, Role: "owner"})

	res := NewAIAssistantService().executeWithClient(userA, newTestPlatformClient(userA), []AIAction{{
		Tool: "update_product",
		Args: json.RawMessage(fmt.Sprintf(`{"product_id":%d,"name":"跨租户改的"}`, prodB.ID)),
	}})
	if len(res.Applied) != 0 {
		t.Fatalf("cross-tenant write must fail: %+v", res.Applied)
	}
	var reloaded models.Product
	db.First(&reloaded, prodB.ID)
	if reloaded.Name == "跨租户改的" {
		t.Fatalf("product modified across tenant boundary")
	}
}

// TestNotificationServiceRespectsTenant 通知服务的归属判定必须带租户校验。
// 只按 owner/member 判断时，跨租户的异常成员记录会让别的租户用户通过。
func TestNotificationServiceRespectsTenant(t *testing.T) {
	db := newServices1DB(t)
	tA := models.Tenant{Name: "notif-A", Slug: "notif-a"}
	tB := models.Tenant{Name: "notif-B", Slug: "notif-b"}
	db.Create(&tA)
	db.Create(&tB)

	userA := models.User{Username: "notif-user-a", Email: "notif-a@x", TenantID: tA.ID, ApiToken: "notif-a-tok"}
	svc1MustCreateUser(t, db, &userA)
	userB := models.User{Username: "notif-user-b", Email: "notif-b@x", TenantID: tB.ID, ApiToken: "notif-b-tok"}
	svc1MustCreateUser(t, db, &userB)

	prodB := models.Product{Name: "notif-b-prod", OwnerID: userB.ID, TenantID: tB.ID}
	svc1MustCreateProduct(t, db, &prodB)
	// 异常数据：A 租户用户在 B 租户产品里也有一条成员记录。
	db.Create(&models.ProductMember{ProductID: prodB.ID, UserID: userA.ID, Role: "member"})

	svc := NewProductNotificationService()
	n := &models.ProductNotification{
		ProductID: prodB.ID, Name: "跨租户建通知", Type: models.NotificationTypeWebHook,
		Enabled: true, Config: `{"url":"http://example.com/hook"}`,
		TriggerType: models.TriggerTypeAnyChange, MaxRetries: 3, RetryInterval: 30,
	}
	if err := svc.CreateNotification(n, userA.ID); err == nil {
		t.Fatal("cross-tenant user must not create notification on foreign product")
	}
}
