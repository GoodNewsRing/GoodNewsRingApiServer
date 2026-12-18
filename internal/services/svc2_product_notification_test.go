package services

import (
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

func svc2NotificationFixture(t *testing.T) (*models.User, *models.User, *models.Product) {
	t.Helper()
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := svc2CreateUser(t, db, "owner", "owner@x.com", "notif-owner")
	member := svc2CreateUser(t, db, "member", "member@x.com", "notif-member")
	svc2CreateUser(t, db, "outsider", "outsider@x.com", "notif-outsider")

	product := &models.Product{Name: "P", OwnerID: owner.ID, WebhookToken: "tok-notif"}
	if err := db.Create(product).Error; err != nil {
		t.Fatalf("svc2: create product: %v", err)
	}
	db.Create(&models.ProductMember{ProductID: product.ID, UserID: member.ID, Role: "member"})

	return owner, member, product
}

func TestProductNotificationService_HasProductAccess(t *testing.T) {
	svc := NewProductNotificationService()
	owner, member, product := svc2NotificationFixture(t)

	// 重置全局库为 fixture 使用的库（fixture 已设置，无需重复）
	if !svc.hasProductAccess(product.ID, owner.ID) {
		t.Fatal("owner should have access")
	}
	if !svc.hasProductAccess(product.ID, member.ID) {
		t.Fatal("member should have access")
	}
	if svc.hasProductAccess(product.ID, 424242) {
		t.Fatal("outsider should not have access")
	}
	if svc.hasProductAccess(9999, owner.ID) {
		t.Fatal("missing product should deny access")
	}
}

func TestProductNotificationService_GetProductNotifications(t *testing.T) {
	svc := NewProductNotificationService()
	owner, member, product := svc2NotificationFixture(t)
	db := svc2GetDB(t)

	db.Create(&models.ProductNotification{
		ProductID: product.ID, Name: "n1", Type: models.NotificationTypeWorkWechat,
		Enabled: true, Config: `{"webhook_url":"http://x"}`,
	})

	// 无权限
	if _, err := svc.GetProductNotifications(product.ID, 424242); err == nil ||
		err.Error() != "无权限访问该产品" {
		t.Fatalf("expected permission error, got %v", err)
	}

	// owner 与 member 均可读
	for _, uid := range []uint{owner.ID, member.ID} {
		list, err := svc.GetProductNotifications(product.ID, uid)
		if err != nil {
			t.Fatalf("GetProductNotifications(uid=%d): %v", uid, err)
		}
		if len(list) != 1 || list[0].Name != "n1" {
			t.Fatalf("unexpected list: %+v", list)
		}
	}
}

func TestProductNotificationService_GetNotificationByID(t *testing.T) {
	svc := NewProductNotificationService()
	owner, member, product := svc2NotificationFixture(t)
	db := svc2GetDB(t)

	n := &models.ProductNotification{ProductID: product.ID, Name: "n", Type: models.NotificationTypeWorkWechat, Config: `{"webhook_url":"http://x"}`}
	db.Create(n)

	got, err := svc.GetNotificationByID(n.ID, owner.ID)
	if err != nil {
		t.Fatalf("GetNotificationByID: %v", err)
	}
	if got.ID != n.ID || got.Name != "n" {
		t.Fatalf("got %+v", got)
	}

	// 成员可读
	if _, err := svc.GetNotificationByID(n.ID, member.ID); err != nil {
		t.Fatalf("member should read: %v", err)
	}

	// 不存在
	if _, err := svc.GetNotificationByID(9999, owner.ID); err == nil || err.Error() != "通知配置不存在" {
		t.Fatalf("expected not-found error, got %v", err)
	}

	// 无权限
	if _, err := svc.GetNotificationByID(n.ID, 424242); err == nil || err.Error() != "无权限访问该通知配置" {
		t.Fatalf("expected access denied, got %v", err)
	}
}

func TestProductNotificationService_CreateNotification(t *testing.T) {
	svc := NewProductNotificationService()
	owner, _, product := svc2NotificationFixture(t)

	// 无权限
	bad := &models.ProductNotification{ProductID: product.ID, Name: "x", Type: models.NotificationTypeWorkWechat, Config: `{"webhook_url":"http://x"}`}
	if err := svc.CreateNotification(bad, 424242); err == nil || err.Error() != "无权限访问该产品" {
		t.Fatalf("expected permission error, got %v", err)
	}

	// 成功
	ok := &models.ProductNotification{ProductID: product.ID, Name: "valid", Type: models.NotificationTypeWorkWechat, Config: `{"webhook_url":"http://x"}`}
	if err := svc.CreateNotification(ok, owner.ID); err != nil {
		t.Fatalf("CreateNotification: %v", err)
	}
	if ok.ID == 0 {
		t.Fatal("expected id assigned")
	}
}

func TestProductNotificationService_UpdateNotification(t *testing.T) {
	svc := NewProductNotificationService()
	owner, _, product := svc2NotificationFixture(t)
	db := svc2GetDB(t)

	n := &models.ProductNotification{ProductID: product.ID, Name: "old", Type: models.NotificationTypeWorkWechat, Config: `{"webhook_url":"http://x"}`}
	db.Create(n)

	updates := &models.ProductNotification{
		Name: "new", Type: models.NotificationTypeWorkWechat, Enabled: true,
		Config: `{"webhook_url":"http://y"}`, Description: "desc",
	}
	if err := svc.UpdateNotification(n.ID, updates, owner.ID); err != nil {
		t.Fatalf("UpdateNotification: %v", err)
	}

	var got models.ProductNotification
	db.First(&got, n.ID)
	if got.Name != "new" || got.Description != "desc" || got.Config != `{"webhook_url":"http://y"}` {
		t.Fatalf("got %+v", got)
	}

	// 无权限（GetNotificationByID 先失败）
	if err := svc.UpdateNotification(n.ID, updates, 424242); err == nil || err.Error() != "无权限访问该通知配置" {
		t.Fatalf("expected access denied, got %v", err)
	}

	// 不存在的 id
	if err := svc.UpdateNotification(9999, updates, owner.ID); err == nil || err.Error() != "通知配置不存在" {
		t.Fatalf("expected not-found error, got %v", err)
	}
}

func TestProductNotificationService_DeleteNotification(t *testing.T) {
	svc := NewProductNotificationService()
	owner, _, product := svc2NotificationFixture(t)
	db := svc2GetDB(t)

	n := &models.ProductNotification{ProductID: product.ID, Name: "n", Type: models.NotificationTypeWorkWechat, Config: `{"webhook_url":"http://x"}`}
	db.Create(n)

	if err := svc.DeleteNotification(n.ID, owner.ID); err != nil {
		t.Fatalf("DeleteNotification: %v", err)
	}
	var count int64
	db.Model(&models.ProductNotification{}).Count(&count)
	if count != 0 {
		t.Fatalf("expected notification deleted, count=%d", count)
	}

	// 无权限
	// 重新创建后尝试越权删除
	n2 := &models.ProductNotification{ProductID: product.ID, Name: "n2", Type: models.NotificationTypeWorkWechat, Config: `{"webhook_url":"http://x"}`}
	db.Create(n2)
	if err := svc.DeleteNotification(n2.ID, 424242); err == nil || err.Error() != "无权限访问该通知配置" {
		t.Fatalf("expected access denied, got %v", err)
	}

	// 不存在
	if err := svc.DeleteNotification(9999, owner.ID); err == nil || err.Error() != "通知配置不存在" {
		t.Fatalf("expected not-found error, got %v", err)
	}
}

func TestProductNotificationService_ValidateNotificationConfig(t *testing.T) {
	svc := NewProductNotificationService()
	cases := []struct {
		name    string
		notif   *models.ProductNotification
		wantErr string
	}{
		{"empty name", &models.ProductNotification{Config: `{}`, Type: models.NotificationTypeWorkWechat}, "通知配置名称不能为空"},
		{"empty config", &models.ProductNotification{Name: "n", Config: "", Type: models.NotificationTypeWorkWechat}, "通知配置不能为空"},
		{"workwechat bad json", &models.ProductNotification{Name: "n", Config: "{not-json", Type: models.NotificationTypeWorkWechat}, "企业微信通知配置格式错误"},
		{"workwechat missing url", &models.ProductNotification{Name: "n", Config: `{}`, Type: models.NotificationTypeWorkWechat}, "企业微信Webhook URL不能为空"},
		{"workwechat ok", &models.ProductNotification{Name: "n", Config: `{"webhook_url":"http://x"}`, Type: models.NotificationTypeWorkWechat}, ""},
		{"dingtalk bad json", &models.ProductNotification{Name: "n", Config: "{not-json", Type: models.NotificationTypeDingTalk}, "钉钉通知配置格式错误"},
		{"dingtalk missing url", &models.ProductNotification{Name: "n", Config: `{}`, Type: models.NotificationTypeDingTalk}, "钉钉Webhook URL不能为空"},
		{"dingtalk ok", &models.ProductNotification{Name: "n", Config: `{"webhook_url":"http://x"}`, Type: models.NotificationTypeDingTalk}, ""},
		{"feishu bad json", &models.ProductNotification{Name: "n", Config: "{not-json", Type: models.NotificationTypeFeishu}, "飞书通知配置格式错误"},
		{"feishu missing url", &models.ProductNotification{Name: "n", Config: `{}`, Type: models.NotificationTypeFeishu}, "飞书Webhook URL不能为空"},
		{"feishu ok", &models.ProductNotification{Name: "n", Config: `{"webhook_url":"http://x"}`, Type: models.NotificationTypeFeishu}, ""},
		{"serverchan bad json", &models.ProductNotification{Name: "n", Config: "{not-json", Type: models.NotificationTypeServerChan}, "Server酱通知配置格式错误"},
		{"serverchan missing key", &models.ProductNotification{Name: "n", Config: `{}`, Type: models.NotificationTypeServerChan}, "Server酱SendKey不能为空"},
		{"serverchan ok", &models.ProductNotification{Name: "n", Config: `{"send_key":"k"}`, Type: models.NotificationTypeServerChan}, ""},
		{"email missing recipients", &models.ProductNotification{Name: "n", Config: `{}`, Type: models.NotificationTypeEmail}, "邮件收件人不能为空"},
		{"email ok", &models.ProductNotification{Name: "n", Config: `{"recipients":["a@x.com"]}`, Type: models.NotificationTypeEmail}, ""},
		{"webhook missing url", &models.ProductNotification{Name: "n", Config: `{}`, Type: models.NotificationTypeWebHook}, "WebHook URL不能为空"},
		{"webhook ok", &models.ProductNotification{Name: "n", Config: `{"url":"http://x"}`, Type: models.NotificationTypeWebHook}, ""},
		{"telegram missing token", &models.ProductNotification{Name: "n", Config: `{}`, Type: models.NotificationTypeTelegram}, "Telegram Bot Token不能为空"},
		{"telegram ok", &models.ProductNotification{Name: "n", Config: `{"bot_token":"t","chat_id":"c"}`, Type: models.NotificationTypeTelegram}, ""},
		{"slack missing url", &models.ProductNotification{Name: "n", Config: `{}`, Type: models.NotificationTypeSlack}, "Slack Webhook URL不能为空"},
		{"discord missing url", &models.ProductNotification{Name: "n", Config: `{}`, Type: models.NotificationTypeDiscord}, "Discord Webhook URL不能为空"},
		{"slack ok", &models.ProductNotification{Name: "n", Config: `{"webhook_url":"http://x"}`, Type: models.NotificationTypeSlack}, ""},
		{"discord ok", &models.ProductNotification{Name: "n", Config: `{"webhook_url":"http://x"}`, Type: models.NotificationTypeDiscord}, ""},
		{"browser push ok", &models.ProductNotification{Name: "n", Config: `{}`, Type: models.NotificationTypeBrowserPush}, ""},
		{"unknown type", &models.ProductNotification{Name: "n", Config: `{}`, Type: models.NotificationType("nope")}, "不支持的通知类型"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := svc.validateNotificationConfig(tc.notif)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("error = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestNewProductNotificationService(t *testing.T) {
	if svc := NewProductNotificationService(); svc == nil {
		t.Fatal("NewProductNotificationService returned nil")
	}
}
