package services

import (
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// TestUnreadInboxIsScopedToOwnProducts 跨产品收件箱只能看到自己的产品事件，
// 别人的事件与已读事件都不应出现；「全部已读」也只影响自己的产品。
func TestUnreadInboxIsScopedToOwnProducts(t *testing.T) {
	db := newServices1DB(t)
	mine := seedScenarioOwner(t, db, "inbox-mine")

	other := models.User{
		Username: "inbox-other", Email: "inbox-other@example.com",
		ApiToken: "inbox-other-api", GithubID: "inbox-other-gh",
	}
	svc1MustCreateUser(t, db, &other)

	mineProduct := models.Product{Name: "我的产品", OwnerID: mine.ID}
	svc1MustCreate(t, db, &mineProduct)
	otherProduct := models.Product{Name: "别人的产品", OwnerID: other.ID, WebhookToken: "wh-inbox-other"}
	svc1MustCreate(t, db, &otherProduct)

	mineMetric := models.Metric{ProductID: mineProduct.ID, Name: "Stars", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &mineMetric)
	otherMetric := models.Metric{ProductID: otherProduct.ID, Name: "Orders", Type: "custom", Enabled: true}
	svc1MustCreate(t, db, &otherMetric)

	svc1MustCreate(t, db, &models.ScreenEvent{
		ProductID: mineProduct.ID, MetricID: mineMetric.ID, EventType: models.EventTypeMetricIncrease,
		Title: "我的增长", Change: 5, IsRead: false,
	})
	svc1MustCreate(t, db, &models.ScreenEvent{
		ProductID: otherProduct.ID, MetricID: otherMetric.ID, EventType: models.EventTypeMetricIncrease,
		Title: "别人的增长", Change: 9, IsRead: false,
	})
	// 已读事件不应出现在收件箱。
	svc1MustCreate(t, db, &models.ScreenEvent{
		ProductID: mineProduct.ID, MetricID: mineMetric.ID, EventType: models.EventTypeMetricIncrease,
		Title: "已读事件", Change: 1, IsRead: true,
	})

	svc := NewScreenEventService()
	events, err := svc.GetUnreadEventsForUser(mine.ID, 50)
	if err != nil {
		t.Fatalf("inbox: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("want 1 unread event, got %d: %+v", len(events), events)
	}
	if events[0].Title != "我的增长" || events[0].ProductName != "我的产品" {
		t.Fatalf("wrong event surfaced: %+v", events[0])
	}

	// 全部已读只影响自己的产品。
	affected, err := svc.MarkAllEventsReadForUser(mine.ID)
	if err != nil {
		t.Fatalf("mark all: %v", err)
	}
	if affected != 1 {
		t.Fatalf("want 1 affected, got %d", affected)
	}
	var otherUnread int64
	db.Model(&models.ScreenEvent{}).Where("product_id = ? AND is_read = ?", otherProduct.ID, false).Count(&otherUnread)
	if otherUnread != 1 {
		t.Fatalf("other user's event must stay unread, got %d", otherUnread)
	}
}
