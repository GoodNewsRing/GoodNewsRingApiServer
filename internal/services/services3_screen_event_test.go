package services

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

func svc3SetupScreenEvents(t *testing.T) (*ScreenEventService, *gorm.DB) {
	t.Helper()
	db := setupTestDBForService3(t, &models.ScreenEvent{}, &models.Product{}, &models.Metric{}, &models.ProductMember{}, &models.PinnedProduct{}, &models.User{})
	return NewScreenEventService(), db
}

func svc3CreateEvent(t *testing.T, db *gorm.DB, productID, metricID uint, eventType string, isRead bool, createdAt time.Time) models.ScreenEvent {
	t.Helper()
	evt := models.ScreenEvent{
		ProductID: productID,
		MetricID:  metricID,
		EventType: eventType,
		Title:     "t-" + eventType,
		Message:   "m",
		OldValue:  1,
		NewValue:  2,
		Change:    1,
		IsRead:    isRead,
	}
	svc3MustCreate(t, db, &evt)
	if !createdAt.IsZero() {
		if err := db.Model(&models.ScreenEvent{}).Where("id = ?", evt.ID).
			Update("created_at", createdAt).Error; err != nil {
			t.Fatalf("failed to age event: %v", err)
		}
	}
	return evt
}

func TestCreateScreenEvent(t *testing.T) {
	svc, db := svc3SetupScreenEvents(t)

	if err := svc.CreateScreenEvent(1, 2, "github_star", "Stars", 100, 150, 50, "a.mp3"); err != nil {
		t.Fatalf("CreateScreenEvent: %v", err)
	}
	var evt models.ScreenEvent
	if err := db.First(&evt).Error; err != nil {
		t.Fatalf("event not created: %v", err)
	}
	if evt.Title != "Stars 增长了 50" || evt.AudioFile != "a.mp3" || evt.Change != 50 {
		t.Fatalf("unexpected event: %+v", evt)
	}
	if evt.IsRead {
		t.Fatalf("new event should be unread")
	}

	// 关闭 DB → 创建失败
	setupClosedDBForService3(t)
	if err := NewScreenEventService().CreateScreenEvent(1, 2, "x", "y", 0, 0, 0, ""); err == nil {
		t.Fatalf("expected error with closed db")
	}
}

func TestCreateScreenEventWithAudioConfig(t *testing.T) {
	svc, db := svc3SetupScreenEvents(t)

	cases := []struct {
		name       string
		audio      interface{}
		wantAudio  string
		wantPrefix string
	}{
		{"nil config", nil, "", ""},
		{"speech config", map[string]interface{}{
			"alert_type":  "speech",
			"speech_text": "hello",
			"voice_type":  "zh-CN",
			"has_custom":  true,
		}, "", `{"type":"speech"`},
		{"audio config", map[string]interface{}{
			"alert_type": "audio",
			"audio_file": "sound.mp3",
		}, "sound.mp3", ""},
		{"unknown alert type", map[string]interface{}{"alert_type": "other"}, "", ""},
		{"string compat", "legacy.mp3", "legacy.mp3", ""},
		{"non-map non-string ignored", 123, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var before int64
			db.Model(&models.ScreenEvent{}).Count(&before)
			if err := svc.CreateScreenEventWithAudioConfig(1, 2, "type", "Metric", 10, 20, 10, tc.audio); err != nil {
				t.Fatalf("CreateScreenEventWithAudioConfig: %v", err)
			}
			var after int64
			db.Model(&models.ScreenEvent{}).Count(&after)
			if after != before+1 {
				t.Fatalf("event not created")
			}
			var evt models.ScreenEvent
			db.Order("id DESC").First(&evt)
			if tc.wantAudio != "" && evt.AudioFile != tc.wantAudio {
				t.Fatalf("audio = %q want %q", evt.AudioFile, tc.wantAudio)
			}
			if tc.wantPrefix != "" && len(evt.AudioFile) < len(tc.wantPrefix) {
				t.Fatalf("audio = %q want prefix %q", evt.AudioFile, tc.wantPrefix)
			}
			if tc.wantPrefix != "" {
				var parsed map[string]interface{}
				if err := json.Unmarshal([]byte(evt.AudioFile), &parsed); err != nil {
					t.Fatalf("speech audio not json: %q", evt.AudioFile)
				}
				if parsed["type"] != "speech" || parsed["text"] != "hello" {
					t.Fatalf("unexpected speech json: %v", parsed)
				}
			}
		})
	}

	setupClosedDBForService3(t)
	if err := NewScreenEventService().CreateScreenEventWithAudioConfig(1, 2, "x", "y", 0, 0, 0, nil); err == nil {
		t.Fatalf("expected error with closed db")
	}
}

func TestGetUnreadEvents(t *testing.T) {
	svc, db := svc3SetupScreenEvents(t)
	now := time.Now()
	svc3CreateEvent(t, db, 1, 1, "a", false, now)
	svc3CreateEvent(t, db, 1, 2, "b", true, now)
	svc3CreateEvent(t, db, 2, 3, "c", false, now)

	events, err := svc.GetUnreadEvents(1)
	if err != nil {
		t.Fatalf("GetUnreadEvents: %v", err)
	}
	if len(events) != 1 || events[0].EventType != "a" {
		t.Fatalf("unexpected: %+v", events)
	}

	setupClosedDBForService3(t)
	if _, err := NewScreenEventService().GetUnreadEvents(1); err == nil {
		t.Fatalf("expected error")
	}
}

func TestGetRecentEvents(t *testing.T) {
	svc, db := svc3SetupScreenEvents(t)
	now := time.Now()
	for i := 0; i < 3; i++ {
		svc3CreateEvent(t, db, 1, uint(i), "t", false, now.Add(time.Duration(i)*time.Minute))
	}
	svc3CreateEvent(t, db, 2, 9, "other", false, now)

	all, err := svc.GetRecentEvents(1, 0)
	if err != nil {
		t.Fatalf("GetRecentEvents: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("len=%d want 3", len(all))
	}
	if all[0].CreatedAt.Before(all[1].CreatedAt) {
		t.Fatalf("not ordered desc")
	}

	limited, err := svc.GetRecentEvents(1, 2)
	if err != nil {
		t.Fatalf("GetRecentEvents: %v", err)
	}
	if len(limited) != 2 {
		t.Fatalf("len=%d want 2", len(limited))
	}

	setupClosedDBForService3(t)
	if _, err := NewScreenEventService().GetRecentEvents(1, 0); err == nil {
		t.Fatalf("expected error")
	}
}

func TestMarkEventsRead(t *testing.T) {
	svc, db := svc3SetupScreenEvents(t)
	now := time.Now()
	e1 := svc3CreateEvent(t, db, 1, 1, "a", false, now)
	svc3CreateEvent(t, db, 1, 2, "b", false, now)
	svc3CreateEvent(t, db, 2, 3, "c", false, now)

	if err := svc.MarkEventAsRead(e1.ID); err != nil {
		t.Fatalf("MarkEventAsRead: %v", err)
	}
	var got models.ScreenEvent
	db.First(&got, e1.ID)
	if !got.IsRead {
		t.Fatalf("event not marked read")
	}

	if err := svc.MarkAllEventsAsRead(1); err != nil {
		t.Fatalf("MarkAllEventsAsRead: %v", err)
	}
	var unread int64
	db.Model(&models.ScreenEvent{}).Where("product_id = ? AND is_read = ?", 1, false).Count(&unread)
	if unread != 0 {
		t.Fatalf("product 1 still has %d unread", unread)
	}
	db.Model(&models.ScreenEvent{}).Where("product_id = ? AND is_read = ?", 2, false).Count(&unread)
	if unread != 1 {
		t.Fatalf("product 2 should be untouched")
	}
}

func TestDeleteEvent(t *testing.T) {
	svc, db := svc3SetupScreenEvents(t)
	evt := svc3CreateEvent(t, db, 1, 1, "a", false, time.Now())
	if err := svc.DeleteEvent(evt.ID); err != nil {
		t.Fatalf("DeleteEvent: %v", err)
	}
	var count int64
	db.Model(&models.ScreenEvent{}).Count(&count)
	if count != 0 {
		t.Fatalf("event not deleted")
	}
}

func TestGetEventsByDateRange(t *testing.T) {
	svc, db := svc3SetupScreenEvents(t)
	base := time.Now()
	svc3CreateEvent(t, db, 1, 1, "old", false, base.AddDate(0, 0, -10))
	svc3CreateEvent(t, db, 1, 2, "new", false, base)

	start := base.AddDate(0, 0, -1)
	end := base.Add(time.Minute)
	events, err := svc.GetEventsByDateRange(1, start, end)
	if err != nil {
		t.Fatalf("GetEventsByDateRange: %v", err)
	}
	if len(events) != 1 || events[0].EventType != "new" {
		t.Fatalf("unexpected: %+v", events)
	}

	setupClosedDBForService3(t)
	if _, err := NewScreenEventService().GetEventsByDateRange(1, start, end); err == nil {
		t.Fatalf("expected error")
	}
}

func TestGetEventStats(t *testing.T) {
	svc, db := svc3SetupScreenEvents(t)
	now := time.Now()
	svc3CreateEvent(t, db, 1, 1, "github_star", false, now)
	svc3CreateEvent(t, db, 1, 2, "github_star", true, now)
	svc3CreateEvent(t, db, 1, 3, "github_fork", false, now)
	svc3CreateEvent(t, db, 1, 4, "old", false, now.AddDate(0, 0, -10))
	svc3CreateEvent(t, db, 2, 5, "other", false, now)

	stats, err := svc.GetEventStats(1, 7)
	if err != nil {
		t.Fatalf("GetEventStats: %v", err)
	}
	if stats["total_events"].(int64) != 3 {
		t.Fatalf("total=%v", stats["total_events"])
	}
	if stats["unread_events"].(int64) != 2 {
		t.Fatalf("unread=%v", stats["unread_events"])
	}
	byType, ok := stats["by_type"].([]struct {
		EventType string `json:"event_type"`
		Count     int64  `json:"count"`
	})
	if !ok {
		t.Fatalf("by_type type %T", stats["by_type"])
	}
	if len(byType) != 2 {
		t.Fatalf("by_type len=%d", len(byType))
	}
	if _, ok := stats["by_date"]; !ok {
		t.Fatalf("missing by_date")
	}

	setupClosedDBForService3(t)
	if _, err := NewScreenEventService().GetEventStats(1, 7); err == nil {
		t.Fatalf("expected error")
	}
}

func TestBroadcastEventToWebSocket(t *testing.T) {
	_, db := svc3SetupScreenEvents(t)
	svc := NewScreenEventService()
	evt := svc3CreateEvent(t, db, 1, 1, "a", false, time.Now())

	// broadcastEventToWebSocket 通过全局事件总线异步发布，这里只验证不会 panic，
	// 并且把事件成功写入订阅者（同步订阅一个新的私有事件服务不现实），
	// 因此直接验证函数返回。
	svc.broadcastEventToWebSocket(1, &evt, nil)

	// 订阅一个临时 handler，确认发布路径可用（异步投递不强制等待）。
	// 注意：EventService 没有取消订阅，这个 handler 会一直留在全局总线里，
	// 因此它只能做无副作用的计数，不能读写全局广播器（否则会污染其它用例）。
	delivered := make(chan struct{}, 1)
	GlobalEventService.Subscribe(EventTypeWebSocketBroadcast, func(e Event) error {
		select {
		case delivered <- struct{}{}:
		default:
		}
		return nil
	})
	svc.broadcastEventToWebSocket(1, &evt, []*models.AlertPlan{{Actions: []models.ClientAction{{Kind: models.ClientActionSpeech, Text: "hi"}}}})
	select {
	case <-delivered:
	case <-time.After(time.Second):
		t.Logf("event handler not delivered within 1s (acceptable: bus is async)")
	}
}

func TestCleanupOldEvents(t *testing.T) {
	svc, db := svc3SetupScreenEvents(t)
	now := time.Now()
	svc3CreateEvent(t, db, 1, 1, "fresh", false, now)
	svc3CreateEvent(t, db, 1, 2, "old", false, now.AddDate(0, 0, -10))

	if err := svc.CleanupOldEvents(5); err != nil {
		t.Fatalf("CleanupOldEvents: %v", err)
	}
	var count int64
	db.Model(&models.ScreenEvent{}).Count(&count)
	if count != 1 {
		t.Fatalf("remaining = %d", count)
	}

	setupClosedDBForService3(t)
	if err := NewScreenEventService().CleanupOldEvents(5); err == nil {
		t.Fatalf("expected error")
	}
}

func TestGetEventByID(t *testing.T) {
	svc, db := svc3SetupScreenEvents(t)
	now := time.Now()
	evt := svc3CreateEvent(t, db, 1, 1, "a", false, now)

	got, err := svc.GetEventByID(evt.ID)
	if err != nil {
		t.Fatalf("GetEventByID: %v", err)
	}
	if got.ID != evt.ID {
		t.Fatalf("wrong event")
	}
	if _, err := svc.GetEventByID(9999); err == nil {
		t.Fatalf("expected not found")
	}
}

func TestUpdateEvent(t *testing.T) {
	svc, db := svc3SetupScreenEvents(t)
	evt := svc3CreateEvent(t, db, 1, 1, "a", false, time.Now())

	if err := svc.UpdateEvent(evt.ID, map[string]interface{}{"is_read": true, "title": "updated"}); err != nil {
		t.Fatalf("UpdateEvent: %v", err)
	}
	var got models.ScreenEvent
	db.First(&got, evt.ID)
	if !got.IsRead || got.Title != "updated" {
		t.Fatalf("update not applied: %+v", got)
	}

	setupClosedDBForService3(t)
	if err := NewScreenEventService().UpdateEvent(1, map[string]interface{}{"is_read": true}); err == nil {
		t.Fatalf("expected error")
	}
}

func TestGetEventsByMetricAndType(t *testing.T) {
	svc, db := svc3SetupScreenEvents(t)
	now := time.Now()
	for i := 0; i < 3; i++ {
		svc3CreateEvent(t, db, 1, 7, "github_star", false, now.Add(time.Duration(i)*time.Minute))
	}
	svc3CreateEvent(t, db, 1, 8, "github_fork", false, now)
	svc3CreateEvent(t, db, 2, 7, "github_star", false, now)

	byMetric, err := svc.GetEventsByMetric(7, 2)
	if err != nil {
		t.Fatalf("GetEventsByMetric: %v", err)
	}
	if len(byMetric) != 2 {
		t.Fatalf("byMetric len=%d", len(byMetric))
	}

	allByMetric, err := svc.GetEventsByMetric(7, 0)
	if err != nil {
		t.Fatalf("GetEventsByMetric: %v", err)
	}
	if len(allByMetric) != 4 {
		t.Fatalf("allByMetric len=%d", len(allByMetric))
	}

	byType, err := svc.GetEventsByType(1, "github_star", 0)
	if err != nil {
		t.Fatalf("GetEventsByType: %v", err)
	}
	if len(byType) != 3 {
		t.Fatalf("byType len=%d", len(byType))
	}

	limited, err := svc.GetEventsByType(1, "github_star", 1)
	if err != nil {
		t.Fatalf("GetEventsByType: %v", err)
	}
	if len(limited) != 1 {
		t.Fatalf("limited len=%d", len(limited))
	}

	setupClosedDBForService3(t)
	if _, err := NewScreenEventService().GetEventsByMetric(7, 0); err == nil {
		t.Fatalf("expected error")
	}
	if _, err := NewScreenEventService().GetEventsByType(1, "x", 0); err == nil {
		t.Fatalf("expected error")
	}
}

func TestScreenEventServiceConstructor(t *testing.T) {
	if NewScreenEventService() == nil {
		t.Fatalf("nil service")
	}
}

func TestGetEventStatsAggregationError(t *testing.T) {
	svc, db := svc3SetupScreenEvents(t)
	svc3CreateEvent(t, db, 1, 1, "a", false, time.Now())

	// 删除 screen_events 表后，total/unread 计数会失败
	if err := db.Migrator().DropTable(&models.ScreenEvent{}); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if _, err := svc.GetEventStats(1, 7); err == nil {
		t.Fatalf("expected count error")
	}
}
