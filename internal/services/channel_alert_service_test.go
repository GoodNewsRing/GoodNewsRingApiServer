package services

import (
	"fmt"
	"strings"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 渠道永久失败后，产品所有者与成员都要收到一条站内系统消息。
// 此前 MessageTypeSystem 枚举存在但没有任何写入方，渠道坏了没人知道。
func TestChannelAlertFailureNotifiesProductMembers(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := models.User{Username: "owner", Email: "owner@test.local", ApiToken: "tok-owner"}
	member := models.User{Username: "member", Email: "member@test.local", ApiToken: "tok-member"}
	db.Create(&owner)
	db.Create(&member)

	product := models.Product{Name: "p", OwnerID: owner.ID, TenantID: 0}
	db.Create(&product)
	db.Create(&models.ProductMember{ProductID: product.ID, UserID: member.ID})

	n := models.ProductNotification{ProductID: product.ID, Name: "运营群 WebHook", Type: models.NotificationTypeWebHook, Enabled: true, Config: `{"url":"http://x"}`}
	db.Create(&n)

	// 一条重试耗尽的失败记录。
	rec := models.NotificationRecord{
		NotificationConfigID: n.ID,
		Status:               models.NotificationStatusFailed,
		RetryCount:           3,
		ErrorMessage:         "状态码: 401",
	}
	db.Create(&rec)

	svc := NewChannelAlertServiceWithDB(db)
	ok, err := svc.NotifyChannelFailure(rec.ID)
	if err != nil {
		t.Fatalf("notify: %v", err)
	}
	if !ok {
		t.Fatal("expected a system message to be written")
	}

	var msgs []models.Message
	db.Where("type = ? AND related_type = ? AND related_id = ?",
		models.MessageTypeSystem, ChannelAlertCode, product.ID).Find(&msgs)
	if len(msgs) != 2 {
		t.Fatalf("want 2 recipients (owner+member), got %d", len(msgs))
	}
	for _, m := range msgs {
		if m.ReceiverID != owner.ID && m.ReceiverID != member.ID {
			t.Fatalf("unexpected recipient %d", m.ReceiverID)
		}
		if m.Status != models.MessageStatusUnread {
			t.Fatal("channel alerts should be unread")
		}
		if m.Content == "" || m.Title == "" {
			t.Fatal("alert should carry title and content")
		}
	}
}

// 冷却窗口内同一渠道只告警一次，避免每轮重试都刷一条消息。
func TestChannelAlertFailureDeduped(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	user := models.User{Username: "u", Email: "u@test.local", ApiToken: "tok-u"}
	db.Create(&user)
	product := models.Product{Name: "p", OwnerID: user.ID}
	db.Create(&product)
	n := models.ProductNotification{ProductID: product.ID, Name: "ch", Type: models.NotificationTypeWebHook, Enabled: true}
	db.Create(&n)

	rec1 := models.NotificationRecord{NotificationConfigID: n.ID, Status: models.NotificationStatusFailed, ErrorMessage: "e1"}
	rec2 := models.NotificationRecord{NotificationConfigID: n.ID, Status: models.NotificationStatusFailed, ErrorMessage: "e2"}
	db.Create(&rec1)
	db.Create(&rec2)

	svc := NewChannelAlertServiceWithDB(db)
	if ok, err := svc.NotifyChannelFailure(rec1.ID); err != nil || !ok {
		t.Fatalf("first alert should be written: ok=%v err=%v", ok, err)
	}
	if ok, err := svc.NotifyChannelFailure(rec2.ID); err != nil {
		t.Fatalf("second notify: %v", err)
	} else if ok {
		t.Fatal("second alert within dedupe window should be suppressed")
	}
}

// 渠道已恢复（存在更晚的成功）时，「迟到的失败」不再告警。
func TestChannelAlertFailureSkippedWhenRecovered(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	user := models.User{Username: "u", Email: "u@test.local", ApiToken: "tok-u"}
	db.Create(&user)
	product := models.Product{Name: "p", OwnerID: user.ID}
	db.Create(&product)
	n := models.ProductNotification{ProductID: product.ID, Name: "ch", Type: models.NotificationTypeWebHook, Enabled: true}
	db.Create(&n)

	failed := models.NotificationRecord{NotificationConfigID: n.ID, Status: models.NotificationStatusFailed, ErrorMessage: "late"}
	db.Create(&failed)
	// 后发生的成功——用户已经修好了。
	okRec := models.NotificationRecord{NotificationConfigID: n.ID, Status: models.NotificationStatusSuccess}
	db.Create(&okRec)
	db.Model(&okRec).Update("updated_at", failed.UpdatedAt.Add(3600*1e9))

	svc := NewChannelAlertServiceWithDB(db)
	written, err := svc.NotifyChannelFailure(failed.ID)
	if err != nil {
		t.Fatalf("notify: %v", err)
	}
	if written {
		t.Fatal("a failure older than the latest success should not alert")
	}
}

// 跨租户成员不会被误打扰：产品归属租户为准，成员所在租户不同则跳过。
func TestChannelAlertFailureRespectsTenant(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := models.User{Username: "o", Email: "o@test.local", ApiToken: "tok-o", TenantID: 5}
	other := models.User{Username: "x", Email: "x@test.local", ApiToken: "tok-x", TenantID: 9}
	db.Create(&owner)
	db.Create(&other)
	product := models.Product{Name: "p", OwnerID: owner.ID, TenantID: 5}
	db.Create(&product)
	// 成员记录存在但租户不一致
	db.Create(&models.ProductMember{ProductID: product.ID, UserID: other.ID})

	n := models.ProductNotification{ProductID: product.ID, Name: "ch", Type: models.NotificationTypeWebHook, Enabled: true}
	db.Create(&n)
	rec := models.NotificationRecord{NotificationConfigID: n.ID, Status: models.NotificationStatusFailed, ErrorMessage: "e"}
	db.Create(&rec)

	svc := NewChannelAlertServiceWithDB(db)
	if _, err := svc.NotifyChannelFailure(rec.ID); err != nil {
		t.Fatalf("notify: %v", err)
	}
	var msgs []models.Message
	db.Where("type = ?", models.MessageTypeSystem).Find(&msgs)
	if len(msgs) != 1 || msgs[0].ReceiverID != owner.ID {
		t.Fatalf("only the owner (same tenant) should be notified, got %+v", msgs)
	}
}

// 渠道「坏了 → 报过 → 修好了」要闭环：写一条恢复消息，并把旧的失败告警标为已处理。
// 此前失败告警发出后永远停在未读，用户会积累一堆没人处理的红点。
func TestChannelAlertRecoveredClosesTheLoop(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := models.User{Username: "owner", Email: "owner@test.local", ApiToken: "tok-owner"}
	member := models.User{Username: "member", Email: "member@test.local", ApiToken: "tok-member"}
	db.Create(&owner)
	db.Create(&member)
	product := models.Product{Name: "p", OwnerID: owner.ID}
	db.Create(&product)
	db.Create(&models.ProductMember{ProductID: product.ID, UserID: member.ID})

	n := models.ProductNotification{ProductID: product.ID, Name: "运营群 WebHook", Type: models.NotificationTypeWebHook, Enabled: true}
	db.Create(&n)

	failed := models.NotificationRecord{NotificationConfigID: n.ID, Status: models.NotificationStatusFailed, ErrorMessage: "状态码: 401"}
	db.Create(&failed)

	svc := NewChannelAlertServiceWithDB(db)
	if ok, err := svc.NotifyChannelFailure(failed.ID); err != nil || !ok {
		t.Fatalf("failure alert should be written: ok=%v err=%v", ok, err)
	}

	// 用户修好了渠道，下一次发送成功。
	err := db.Model(&models.NotificationRecord{}).Where("id = ?", failed.ID).
		Updates(map[string]interface{}{
			"status":        models.NotificationStatusSuccess,
			"error_message": "",
		}).Error
	if err != nil {
		t.Fatalf("mark success: %v", err)
	}
	// 走真实钩子：MarkAsSuccess 成功之后必须触发恢复消息。
	recordSvc := &NotificationRecordService{db: db}
	if err := recordSvc.MarkAsSuccess(failed.ID, "success"); err != nil {
		t.Fatalf("MarkAsSuccess: %v", err)
	}

	var recovered []models.Message
	db.Where("type = ? AND related_type = ? AND related_id = ?",
		models.MessageTypeSystem, ChannelRecoveredCode, product.ID).Find(&recovered)
	if len(recovered) != 2 {
		t.Fatalf("want 2 recovery messages (owner+member), got %d", len(recovered))
	}
	for _, m := range recovered {
		if m.Status != models.MessageStatusUnread {
			t.Fatalf("recovery message should start unread, got %q", m.Status)
		}
		if m.Title == "" || m.Content == "" {
			t.Fatal("recovery message should carry title and content")
		}
		if messageNotificationID(m.ExtraData) != n.ID {
			t.Fatalf("recovery message should carry channel id, got %q", m.ExtraData)
		}
	}

	// 旧的失败告警必须被标记为已处理，并带上 resolved_at。
	var failures []models.Message
	db.Where("type = ? AND related_type = ? AND related_id = ?",
		models.MessageTypeSystem, ChannelAlertCode, product.ID).Find(&failures)
	if len(failures) != 2 {
		t.Fatalf("want 2 original alerts, got %d", len(failures))
	}
	for _, m := range failures {
		if m.Status != models.MessageStatusRead {
			t.Fatalf("old alert should be marked read, got %q", m.Status)
		}
		if !strings.Contains(m.ExtraData, `"resolved":true`) {
			t.Fatalf("old alert should carry resolved flag, got %q", m.ExtraData)
		}
	}
}

// 同一渠道历史多次失败会在一人名下堆多条未读告警；恢复时必须全部闭环，
// 否则消息中心里「已恢复」和一片红的旧告警并列，且未读没清空会让幂等失效。
func TestChannelAlertRecoveredClosesAllStaleAlerts(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	user := models.User{Username: "u", Email: "u@test.local", ApiToken: "tok-u"}
	db.Create(&user)
	product := models.Product{Name: "p", OwnerID: user.ID}
	db.Create(&product)
	n := models.ProductNotification{ProductID: product.ID, Name: "ch", Type: models.NotificationTypeWebHook, Enabled: true}
	db.Create(&n)

	// 绕过 6h 冷却，直接落三条未读失败告警（模拟冷却窗口过去后又坏）。
	svc := NewChannelAlertServiceWithDB(db)
	for i := 0; i < 3; i++ {
		extra := fmt.Sprintf(`{"code":"channel_failure","notification_id":%d,"product_id":%d}`, n.ID, product.ID)
		msg := &models.Message{
			Type:        models.MessageTypeSystem,
			ReceiverID:  user.ID,
			Title:       "渠道失败",
			Content:     "e",
			Status:      models.MessageStatusUnread,
			RelatedID:   &product.ID,
			RelatedType: ChannelAlertCode,
			ExtraData:   extra,
		}
		if err := svc.messages.CreateMessage(msg); err != nil {
			t.Fatalf("seed alert: %v", err)
		}
	}
	okRec := models.NotificationRecord{NotificationConfigID: n.ID, Status: models.NotificationStatusSuccess}
	db.Create(&okRec)

	if ok, err := svc.NotifyChannelRecovered(okRec.ID); err != nil || !ok {
		t.Fatalf("recovery should be written: ok=%v err=%v", ok, err)
	}

	var recovered int64
	db.Model(&models.Message{}).Where("related_type = ?", ChannelRecoveredCode).Count(&recovered)
	if recovered != 1 {
		t.Fatalf("one user should get exactly 1 recovery message, got %d", recovered)
	}

	var stillUnread int64
	db.Model(&models.Message{}).
		Where("related_type = ? AND status = ?", ChannelAlertCode, models.MessageStatusUnread).Count(&stillUnread)
	if stillUnread != 0 {
		t.Fatalf("all stale alerts should be resolved, %d still unread", stillUnread)
	}

	// 全部清空后，再次成功必须安静（幂等）。
	if ok, err := svc.NotifyChannelRecovered(okRec.ID); err != nil || ok {
		t.Fatalf("repeat recovery after full resolve should be quiet: ok=%v err=%v", ok, err)
	}
}

// 同一渠道反复发送成功，不应重复写恢复消息。
// 幂等靠「未读失败告警」判定：第一条恢复消息写完，旧告警已变已读，
// 后续成功找不到未读告警，自然安静。
func TestChannelAlertRecoveredIsIdempotent(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	user := models.User{Username: "u", Email: "u@test.local", ApiToken: "tok-u"}
	db.Create(&user)
	product := models.Product{Name: "p", OwnerID: user.ID}
	db.Create(&product)
	n := models.ProductNotification{ProductID: product.ID, Name: "ch", Type: models.NotificationTypeWebHook, Enabled: true}
	db.Create(&n)

	failed := models.NotificationRecord{NotificationConfigID: n.ID, Status: models.NotificationStatusFailed, ErrorMessage: "e"}
	db.Create(&failed)

	svc := NewChannelAlertServiceWithDB(db)
	if ok, err := svc.NotifyChannelFailure(failed.ID); err != nil || !ok {
		t.Fatalf("failure alert: ok=%v err=%v", ok, err)
	}
	if ok, err := svc.NotifyChannelRecovered(failed.ID); err != nil || !ok {
		t.Fatalf("first recovery: ok=%v err=%v", ok, err)
	}
	// 再成功两次，都不该再写恢复消息。
	for i := 0; i < 2; i++ {
		if ok, err := svc.NotifyChannelRecovered(failed.ID); err != nil {
			t.Fatalf("repeat recovery: %v", err)
		} else if ok {
			t.Fatalf("repeat recovery #%d should be suppressed", i+1)
		}
	}

	var recovered []models.Message
	db.Where("related_type = ?", ChannelRecoveredCode).Find(&recovered)
	if len(recovered) != 1 {
		t.Fatalf("want exactly 1 recovery message, got %d", len(recovered))
	}
}

// 从没报过失败的渠道，成功是常态，不该写恢复消息打扰用户。
func TestChannelAlertRecoveredSilentWhenNoFailure(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	user := models.User{Username: "u", Email: "u@test.local", ApiToken: "tok-u"}
	db.Create(&user)
	product := models.Product{Name: "p", OwnerID: user.ID}
	db.Create(&product)
	n := models.ProductNotification{ProductID: product.ID, Name: "ch", Type: models.NotificationTypeWebHook, Enabled: true}
	db.Create(&n)
	okRec := models.NotificationRecord{NotificationConfigID: n.ID, Status: models.NotificationStatusSuccess}
	db.Create(&okRec)

	svc := NewChannelAlertServiceWithDB(db)
	if ok, err := svc.NotifyChannelRecovered(okRec.ID); err != nil {
		t.Fatalf("recover: %v", err)
	} else if ok {
		t.Fatal("a channel that never failed should not emit a recovery message")
	}
}

// 恢复只发给「手上有未读失败告警」的人；别人的渠道故障没打扰过他，也不该收到恢复。
func TestChannelAlertRecoveredOnlyForAlertedUsers(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := models.User{Username: "o", Email: "o@test.local", ApiToken: "tok-o"}
	member := models.User{Username: "m", Email: "m@test.local", ApiToken: "tok-m"}
	db.Create(&owner)
	db.Create(&member)
	product := models.Product{Name: "p", OwnerID: owner.ID}
	db.Create(&product)
	db.Create(&models.ProductMember{ProductID: product.ID, UserID: member.ID})

	n := models.ProductNotification{ProductID: product.ID, Name: "ch", Type: models.NotificationTypeWebHook, Enabled: true}
	db.Create(&n)
	failed := models.NotificationRecord{NotificationConfigID: n.ID, Status: models.NotificationStatusFailed, ErrorMessage: "e"}
	db.Create(&failed)

	svc := NewChannelAlertServiceWithDB(db)
	if _, err := svc.NotifyChannelFailure(failed.ID); err != nil {
		t.Fatalf("failure alert: %v", err)
	}
	// 会员把失败告警读掉了（处理过了）。
	db.Model(&models.Message{}).
		Where("related_type = ? AND receiver_id = ?", ChannelAlertCode, member.ID).
		Update("status", models.MessageStatusRead)

	if ok, err := svc.NotifyChannelRecovered(failed.ID); err != nil || !ok {
		t.Fatalf("recovery: ok=%v err=%v", ok, err)
	}

	var recovered []models.Message
	db.Where("related_type = ?", ChannelRecoveredCode).Find(&recovered)
	if len(recovered) != 1 || recovered[0].ReceiverID != owner.ID {
		t.Fatalf("only the owner still had an open alert, got %+v", recovered)
	}
}

// 真实库上 product.ID 与 notification.ID 不相等；旧去重查询拿渠道 ID 去比
// 消息的 related_id（存的是产品 ID），永远不命中，导致同一渠道 6 小时内反复刷告警。
func TestChannelAlertDedupeUsesChannelIdentityNotProductID(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	user := models.User{Username: "dd", Email: "dd@test.local", ApiToken: "tok-dd"}
	db.Create(&user)
	// 故意先造几条产品，让渠道 ID 与产品 ID 必然不等。
	for i := 0; i < 3; i++ {
		// webhook_token 按名字派生且有唯一约束，填充产品必须名字互不相同。
		// webhook_token 是唯一列；空字符串在 SQLite 的唯一约束下也会互相冲突，
		// 必须显式给每个产品不同的 token。
		db.Create(&models.Product{Name: fmt.Sprintf("filler-%d", i), OwnerID: user.ID, WebhookToken: fmt.Sprintf("wh-filler-%d", i)})
	}
	product := models.Product{Name: "真实产品", OwnerID: user.ID, WebhookToken: "wh-real"}
	if err := db.Create(&product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}
	otherProduct := models.Product{Name: "别的产品", OwnerID: user.ID, WebhookToken: "wh-other"}
	if err := db.Create(&otherProduct).Error; err != nil {
		t.Fatalf("create other product: %v", err)
	}

	n := models.ProductNotification{ProductID: product.ID, Name: "备用通道", Type: models.NotificationTypeWebHook, Enabled: true, Config: `{"url":"http://x"}`}
	db.Create(&n)
	other := models.ProductNotification{ProductID: otherProduct.ID, Name: "别的通道", Type: models.NotificationTypeWebHook, Enabled: true, Config: `{"url":"http://x"}`}
	db.Create(&other)
	if n.ID == product.ID {
		t.Fatalf("fixture should make channel id (%d) differ from product id (%d)", n.ID, product.ID)
	}

	rec1 := models.NotificationRecord{NotificationConfigID: n.ID, Status: models.NotificationStatusFailed, ErrorMessage: "e1"}
	db.Create(&rec1)
	rec2 := models.NotificationRecord{NotificationConfigID: n.ID, Status: models.NotificationStatusFailed, ErrorMessage: "e2"}
	db.Create(&rec2)
	// 同产品的另一个渠道在窗口内也失败过，不能被当成「本渠道已告警」。
	otherRec := models.NotificationRecord{NotificationConfigID: other.ID, Status: models.NotificationStatusFailed, ErrorMessage: "e3"}
	db.Create(&otherRec)

	svc := NewChannelAlertServiceWithDB(db)
	if ok, err := svc.NotifyChannelFailure(rec1.ID); err != nil || !ok {
		t.Fatalf("first alert should be written: ok=%v err=%v", ok, err)
	}
	if ok, err := svc.NotifyChannelFailure(rec2.ID); err != nil {
		t.Fatalf("second notify: %v", err)
	} else if ok {
		t.Fatal("same channel within dedupe window must be suppressed")
	}
	// 另一个渠道不应被本渠道的告警压掉。
	if ok, err := svc.NotifyChannelFailure(otherRec.ID); err != nil || !ok {
		t.Fatalf("other channel should still alert: ok=%v err=%v", ok, err)
	}

	// 写入的 related_id 必须仍是产品 ID（前端按产品归档未变）。
	var msgs []models.Message
	db.Where("related_type = ? AND related_id = ?", ChannelAlertCode, product.ID).Find(&msgs)
	if len(msgs) == 0 {
		t.Fatal("alert should be archived under the product id")
	}
}
