package services

import (
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// deliveryProofChannels 出一组启用渠道 + 对应可用性，用于各口径用例。
func deliveryProofChannels() ([]models.ProductNotification, map[uint]*models.NotificationStats) {
	now := time.Now()
	ns := []models.ProductNotification{
		{ID: 1, Name: "飞书研发群", Type: models.NotificationTypeFeishu, Enabled: true},
		{ID: 2, Name: "坏通道 A", Type: models.NotificationTypeWebHook, Enabled: true},
		{ID: 3, Name: "坏通道 B", Type: models.NotificationTypeWebHook, Enabled: true},
		{ID: 4, Name: "浏览器提醒", Type: models.NotificationTypeBrowserPush, Enabled: true},
		{ID: 5, Name: "没测过", Type: models.NotificationTypeWebHook, Enabled: true},
		{ID: 6, Name: "关掉的通道", Type: models.NotificationTypeWebHook, Enabled: false},
	}
	av := map[uint]*models.NotificationStats{
		1: {Availability: models.AvailabilityOK, LastSuccessAt: svc2TimePtr(now.Add(-3 * time.Hour))},
		2: {Availability: models.AvailabilityBroken, LastFailureAt: svc2TimePtr(now)},
		3: {Availability: models.AvailabilityDegraded, LastSuccessAt: svc2TimePtr(now.Add(-48 * time.Hour)), LastFailureAt: svc2TimePtr(now)},
		4: {Availability: models.AvailabilityLocal},
		5: {Availability: models.AvailabilityUnknown},
	}
	return ns, av
}

func svc2TimePtr(t time.Time) *time.Time { return &t }

// 全好：可用 + 只在浏览器内送达，都算「会收到」；最近送达只认真实成功时间。
func TestDeliveryProofAllGood(t *testing.T) {
	ns := []models.ProductNotification{
		{ID: 1, Name: "飞书研发群", Type: models.NotificationTypeFeishu, Enabled: true},
		{ID: 4, Name: "浏览器提醒", Type: models.NotificationTypeBrowserPush, Enabled: true},
	}
	// 只有一条真实成功，最近送达就是它。
	later := time.Date(2026, 12, 29, 21, 0, 0, 0, time.Local)
	av := map[uint]*models.NotificationStats{
		1: {Availability: models.AvailabilityOK, LastSuccessAt: &later},
		4: {Availability: models.AvailabilityLocal},
	}
	proof := BuildDeliveryProof(ns, av)
	if proof.Trigger != DeliveryProofAllGood {
		t.Fatalf("want all_good, got %s (%+v)", proof.Trigger, proof)
	}
	if proof.Enabled != 2 || proof.Usable != 1 || proof.LocalOnly != 1 {
		t.Fatalf("counts wrong: %+v", proof)
	}
	if proof.LastDeliveryAt == nil || !proof.LastDeliveryAt.Equal(later) || proof.LastDeliveryChannel != "飞书研发群" {
		t.Fatalf("last delivery wrong: %v / %s", proof.LastDeliveryAt, proof.LastDeliveryChannel)
	}
}

// 部分好：一条可用 + 一整排坏的，仍然算「还收得到」，要把要修的渠道点名。
func TestDeliveryProofPartialNamesFailingChannels(t *testing.T) {
	ns, av := deliveryProofChannels()
	proof := BuildDeliveryProof(ns, av)

	if proof.Trigger != DeliveryProofPartial {
		t.Fatalf("want partial, got %s (%+v)", proof.Trigger, proof)
	}
	if proof.Enabled != 5 {
		t.Fatalf("disabled channel must not count, enabled=%d", proof.Enabled)
	}
	if proof.Usable != 1 || proof.Failed != 1 || proof.Degraded != 1 || proof.Unverified != 1 || proof.LocalOnly != 1 {
		t.Fatalf("counts wrong: %+v", proof)
	}
	// 名字按字典序，刷新不会变序。
	want := []string{"坏通道 A", "坏通道 B"}
	if len(proof.FailingNames) != 2 || proof.FailingNames[0] != want[0] || proof.FailingNames[1] != want[1] {
		t.Fatalf("failing names want %v, got %v", want, proof.FailingNames)
	}
	if len(proof.UnverifiedNames) != 1 || proof.UnverifiedNames[0] != "没测过" {
		t.Fatalf("unverified names got %v", proof.UnverifiedNames)
	}
	// 最近送达取可用渠道的真实成功时间（3 小时前），不是 48 小时前那条降级渠道。
	if proof.LastDeliveryAt == nil || proof.LastDeliveryChannel != "飞书研发群" {
		t.Fatalf("last delivery channel got %q", proof.LastDeliveryChannel)
	}
	if proof.LastDeliveryText() == "还没有一次真实送达记录" {
		t.Fatalf("should have delivery record: %+v", proof)
	}
}

// 全坏：一个服务端渠道都送达不了、也没有浏览器兜底 → 不能给出「你会收到」。
func TestDeliveryProofAllBad(t *testing.T) {
	ns := []models.ProductNotification{
		{ID: 7, Name: "坏通道 A", Type: models.NotificationTypeWebHook, Enabled: true},
		{ID: 8, Name: "坏通道 B", Type: models.NotificationTypeWebHook, Enabled: true},
	}
	now := time.Now()
	av := map[uint]*models.NotificationStats{
		7: {Availability: models.AvailabilityBroken},
		8: {Availability: models.AvailabilityDegraded, LastFailureAt: svc2TimePtr(now)},
	}
	proof := BuildDeliveryProof(ns, av)
	if proof.Trigger != DeliveryProofAllBad {
		t.Fatalf("want all_bad, got %s (%+v)", proof.Trigger, proof)
	}
	if proof.Usable != 0 || proof.Failed != 1 || proof.Degraded != 1 {
		t.Fatalf("counts wrong: %+v", proof)
	}
	if proof.LastDeliveryAt != nil {
		t.Fatalf("degraded-only channel is not a real delivery proof: %v", proof.LastDeliveryAt)
	}
	if proof.LastDeliveryText() != "还没有一次真实送达记录" {
		t.Fatalf("empty delivery sentence got %q", proof.LastDeliveryText())
	}
}

// 只有浏览器推送：服务端没有失败渠道，但也只有本地兜底 → partial，不能报全好。
func TestDeliveryProofBrowserPushOnlyIsPartial(t *testing.T) {
	ns := []models.ProductNotification{
		{ID: 9, Name: "浏览器提醒", Type: models.NotificationTypeBrowserPush, Enabled: true},
	}
	proof := BuildDeliveryProof(ns, map[uint]*models.NotificationStats{})
	if proof.Trigger != DeliveryProofPartial {
		t.Fatalf("want partial, got %s (%+v)", proof.Trigger, proof)
	}
	if proof.LocalOnly != 1 || proof.Usable != 0 {
		t.Fatalf("counts wrong: %+v", proof)
	}
}

// 全都没测过、没有可用渠道、也没有失败渠道：partial（需要去点一次测试），不是全好。
func TestDeliveryProofAllUnverifiedIsPartial(t *testing.T) {
	ns := []models.ProductNotification{
		{ID: 10, Name: "新加的钉钉", Type: models.NotificationTypeDingTalk, Enabled: true},
	}
	proof := BuildDeliveryProof(ns, map[uint]*models.NotificationStats{
		10: {Availability: models.AvailabilityUnknown},
	})
	if proof.Trigger != DeliveryProofPartial {
		t.Fatalf("want partial, got %s (%+v)", proof.Trigger, proof)
	}
	if proof.Unverified != 1 || len(proof.UnverifiedNames) != 1 {
		t.Fatalf("counts wrong: %+v", proof)
	}
}

// 一个启用渠道都没有：unconfigured，页面要说「不会有人告诉你」，不是「全好」。
func TestDeliveryProofAllDisabledIsUnconfigured(t *testing.T) {
	ns := []models.ProductNotification{
		{ID: 11, Name: "关掉的通道", Type: models.NotificationTypeWebHook, Enabled: false},
	}
	proof := BuildDeliveryProof(ns, map[uint]*models.NotificationStats{
		11: {Availability: models.AvailabilityOK, LastSuccessAt: svc2TimePtr(time.Now())},
	})
	if proof.Trigger != DeliveryProofUnconfigured {
		t.Fatalf("want unconfigured, got %s (%+v)", proof.Trigger, proof)
	}
	if proof.Enabled != 0 || proof.LastDeliveryAt != nil {
		t.Fatalf("disabled channel must not count as delivery: %+v", proof)
	}
}

// 手动测试成功算「可用」，但不计入「最近真实送达」——它证明配置通了，不证明你收到过。
func TestDeliveryProofManualTestUsableButNotDelivery(t *testing.T) {
	manualAt := time.Date(2026, 12, 30, 10, 0, 0, 0, time.Local)
	ns := []models.ProductNotification{
		{ID: 12, Name: "刚测通的飞书", Type: models.NotificationTypeFeishu, Enabled: true},
	}
	proof := BuildDeliveryProof(ns, map[uint]*models.NotificationStats{
		12: {
			Availability:      models.AvailabilityVerified,
			LastManualAt:      &manualAt,
			LastManualSuccess: svc2BoolPtr(true),
		},
	})
	if proof.Trigger != DeliveryProofAllGood {
		t.Fatalf("verified channel should count as usable, got %s (%+v)", proof.Trigger, proof)
	}
	if proof.Usable != 1 {
		t.Fatalf("usable got %d", proof.Usable)
	}
	if proof.LastDeliveryAt != nil {
		t.Fatalf("manual test must not be reported as a real delivery: %v", proof.LastDeliveryAt)
	}
}

// 本地执行型渠道即使带了（不可能的）统计，也按 local 计，不参与可用/失败。
func TestDeliveryProofLocalExecStaysLocalEvenWithStats(t *testing.T) {
	ns := []models.ProductNotification{
		{ID: 13, Name: "浏览器提醒", Type: models.NotificationTypeBrowserPush, Enabled: true},
		{ID: 14, Name: "飞书研发群", Type: models.NotificationTypeFeishu, Enabled: true},
	}
	av := map[uint]*models.NotificationStats{
		13: {Availability: models.AvailabilityBroken},
		14: {Availability: models.AvailabilityOK, LastSuccessAt: svc2TimePtr(time.Now())},
	}
	proof := BuildDeliveryProof(ns, av)
	if proof.LocalOnly != 1 || proof.Failed != 0 || proof.Usable != 1 {
		t.Fatalf("local channel must not be judged broken: %+v", proof)
	}
	if proof.Trigger != DeliveryProofAllGood {
		t.Fatalf("want all_good, got %s", proof.Trigger)
	}
}
