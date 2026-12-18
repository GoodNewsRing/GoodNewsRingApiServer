package services

import (
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

func svc2InvitationFixture(t *testing.T) (*ProductService, *MessageService, *models.User, *models.User, *models.Product) {
	t.Helper()
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := svc2CreateUser(t, db, "owner", "owner@x.com", "owner")
	invitee := svc2CreateUser(t, db, "invitee", "invitee@x.com", "invitee")

	product := &models.Product{Name: "邀请产品", OwnerID: owner.ID, WebhookToken: "tok-inv"}
	if err := db.Create(product).Error; err != nil {
		t.Fatalf("svc2: create product: %v", err)
	}

	return NewProductService(), NewMessageService(), owner, invitee, product
}

func TestNewProductInvitationService_Wiring(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	svc := NewProductInvitationService()
	if svc == nil || svc.db != db {
		t.Fatalf("service not wired to global db: %+v", svc)
	}
	if svc.messageService == nil || svc.productService == nil {
		t.Fatalf("service dependencies not initialized: %+v", svc)
	}
}

// svc2CreateUser 创建用户并为唯一索引字段（GithubID/ApiToken）填入唯一值，
// 避免多用户同为空串时触发唯一约束冲突。
func svc2CreateUser(t *testing.T, db *gorm.DB, username, email, suffix string) *models.User {
	t.Helper()
	u := &models.User{
		Username: username, Email: email,
		GithubID: "gh-" + suffix, ApiToken: "tok-" + suffix,
	}
	if err := db.Create(u).Error; err != nil {
		t.Fatalf("svc2: create user %s: %v", username, err)
	}
	return u
}

func TestProductInvitationService_CreateInvitation_Permission(t *testing.T) {
	productService, messageService, owner, invitee, product := svc2InvitationFixture(t)
	svc := &ProductInvitationService{
		db:             svc2GetDB(t),
		messageService: messageService,
		productService: productService,
	}

	// 非 owner 邀请
	if _, err := svc.CreateInvitation(product.ID, invitee.ID, owner.Email, "member", ""); err == nil ||
		err.Error() != "only product owner can invite members" {
		t.Fatalf("expected owner-only error, got %v", err)
	}

	// 邀请不存在的邮箱
	if _, err := svc.CreateInvitation(product.ID, owner.ID, "nobody@x.com", "member", ""); err == nil ||
		err.Error() != "该邮箱用户尚未注册，请先邀请用户注册账号" {
		t.Fatalf("expected unregistered error, got %v", err)
	}
}

func TestProductInvitationService_CreateInvitation_SuccessAndDuplicates(t *testing.T) {
	productService, messageService, owner, invitee, product := svc2InvitationFixture(t)
	svc := &ProductInvitationService{
		db:             svc2GetDB(t),
		messageService: messageService,
		productService: productService,
	}

	inv, err := svc.CreateInvitation(product.ID, owner.ID, invitee.Email, "member", "欢迎加入")
	if err != nil {
		t.Fatalf("CreateInvitation: %v", err)
	}
	if inv.UUID == "" || inv.Status != models.InvitationStatusPending || inv.ExpiresAt.IsZero() {
		t.Fatalf("invitation not initialized: %+v", inv)
	}
	if inv.Inviter.Username != "owner" || inv.Product.Name != "邀请产品" {
		t.Fatalf("associations not preloaded: %+v", inv)
	}
	// 消息也应创建
	var msgCount int64
	svc2GetDB(t).Model(&models.Message{}).Where("receiver_id = ?", invitee.ID).Count(&msgCount)
	if msgCount != 1 {
		t.Fatalf("expected 1 invitation message, got %d", msgCount)
	}

	// 重复邀请
	if _, err = svc.CreateInvitation(product.ID, owner.ID, invitee.Email, "member", ""); err == nil ||
		err.Error() != "该用户已有待处理的邀请，请勿重复邀请" {
		t.Fatalf("expected duplicate invitation error, got %v", err)
	}

	// 已经是成员
	svc2GetDB(t).Create(&models.ProductMember{ProductID: product.ID, UserID: invitee.ID, Role: "member"})
	svc2GetDB(t).Where("product_id = ? AND invitee_email = ?", product.ID, invitee.Email).Delete(&models.ProductInvitation{})
	if _, err = svc.CreateInvitation(product.ID, owner.ID, invitee.Email, "member", ""); err == nil ||
		err.Error() != "该用户已经是产品成员" {
		t.Fatalf("expected already-member error, got %v", err)
	}
}

func TestProductInvitationService_GetInvitationByUUID(t *testing.T) {
	productService, messageService, owner, invitee, product := svc2InvitationFixture(t)
	svc := &ProductInvitationService{db: svc2GetDB(t), messageService: messageService, productService: productService}

	inv, err := svc.CreateInvitation(product.ID, owner.ID, invitee.Email, "member", "")
	if err != nil {
		t.Fatalf("CreateInvitation: %v", err)
	}

	got, err := svc.GetInvitationByUUID(inv.UUID)
	if err != nil {
		t.Fatalf("GetInvitationByUUID: %v", err)
	}
	if got.ID != inv.ID || got.Invitee == nil {
		t.Fatalf("got %+v (invitee preload: %v)", got, got.Invitee)
	}

	if _, err := svc.GetInvitationByUUID("does-not-exist"); err == nil {
		t.Fatal("expected not found error")
	}
}

func TestProductInvitationService_AcceptInvitation(t *testing.T) {
	productService, messageService, owner, invitee, product := svc2InvitationFixture(t)
	svc := &ProductInvitationService{db: svc2GetDB(t), messageService: messageService, productService: productService}

	inv, err := svc.CreateInvitation(product.ID, owner.ID, invitee.Email, "member", "")
	if err != nil {
		t.Fatalf("CreateInvitation: %v", err)
	}

	// 邮箱不匹配
	other := svc2CreateUser(t, svc2GetDB(t), "other", "other@x.com", "other")
	if err := svc.AcceptInvitation(inv.UUID, other.ID); err == nil || err.Error() != "email does not match invitation" {
		t.Fatalf("expected email mismatch, got %v", err)
	}

	// 正常接受
	if err := svc.AcceptInvitation(inv.UUID, invitee.ID); err != nil {
		t.Fatalf("AcceptInvitation: %v", err)
	}

	updated, _ := svc.GetInvitationByUUID(inv.UUID)
	if updated.Status != models.InvitationStatusAccepted || updated.AcceptedAt == nil {
		t.Fatalf("invitation not accepted: %+v", updated)
	}
	var member models.ProductMember
	if err := svc2GetDB(t).Where("product_id = ? AND user_id = ?", product.ID, invitee.ID).First(&member).Error; err != nil {
		t.Fatalf("expected membership created, got %v", err)
	}

	// 重复接受 -> cannot be accepted
	if err := svc.AcceptInvitation(inv.UUID, invitee.ID); err == nil || err.Error() != "invitation cannot be accepted" {
		t.Fatalf("expected cannot-accept error, got %v", err)
	}

	// 不存在的 UUID
	if err := svc.AcceptInvitation("missing", invitee.ID); err == nil {
		t.Fatal("expected not found error")
	}
}

func TestProductInvitationService_AcceptInvitation_ExpiredAndAlreadyMember(t *testing.T) {
	productService, messageService, owner, invitee, product := svc2InvitationFixture(t)
	svc := &ProductInvitationService{db: svc2GetDB(t), messageService: messageService, productService: productService}

	// 过期邀请
	expired := &models.ProductInvitation{
		ProductID: product.ID, InviterID: owner.ID, InviteeEmail: invitee.Email,
		Role: "member", Status: models.InvitationStatusPending, ExpiresAt: time.Now().Add(-time.Hour),
	}
	svc2GetDB(t).Create(expired)
	if err := svc.AcceptInvitation(expired.UUID, invitee.ID); err == nil || err.Error() != "invitation has expired" {
		t.Fatalf("expected expired error, got %v", err)
	}

	// 已是成员
	svc2GetDB(t).Create(&models.ProductMember{ProductID: product.ID, UserID: invitee.ID})
	fresh := &models.ProductInvitation{
		ProductID: product.ID, InviterID: owner.ID, InviteeEmail: invitee.Email,
		Role: "member", Status: models.InvitationStatusPending, ExpiresAt: time.Now().Add(time.Hour),
	}
	svc2GetDB(t).Create(fresh)
	if err := svc.AcceptInvitation(fresh.UUID, invitee.ID); err == nil || err.Error() != "user is already a member of this product" {
		t.Fatalf("expected already-member error, got %v", err)
	}

	// 用户不存在
	if err := svc.AcceptInvitation(fresh.UUID, 9999); err == nil {
		t.Fatal("expected user-not-found error")
	}
}

func TestProductInvitationService_RejectInvitation(t *testing.T) {
	productService, messageService, owner, invitee, product := svc2InvitationFixture(t)
	svc := &ProductInvitationService{db: svc2GetDB(t), messageService: messageService, productService: productService}

	inv, err := svc.CreateInvitation(product.ID, owner.ID, invitee.Email, "member", "")
	if err != nil {
		t.Fatalf("CreateInvitation: %v", err)
	}

	// 邮箱不匹配
	other := svc2CreateUser(t, svc2GetDB(t), "other", "other@x.com", "other")
	if err := svc.RejectInvitation(inv.UUID, other.ID); err == nil || err.Error() != "email does not match invitation" {
		t.Fatalf("expected email mismatch, got %v", err)
	}

	// 正常拒绝
	if err := svc.RejectInvitation(inv.UUID, invitee.ID); err != nil {
		t.Fatalf("RejectInvitation: %v", err)
	}
	updated, _ := svc.GetInvitationByUUID(inv.UUID)
	if updated.Status != models.InvitationStatusRejected || updated.RejectedAt == nil {
		t.Fatalf("invitation not rejected: %+v", updated)
	}

	// 重复拒绝
	if err := svc.RejectInvitation(inv.UUID, invitee.ID); err == nil || err.Error() != "invitation cannot be rejected" {
		t.Fatalf("expected cannot-reject error, got %v", err)
	}

	// 不存在
	if err := svc.RejectInvitation("missing", invitee.ID); err == nil {
		t.Fatal("expected not found error")
	}
}

func TestProductInvitationService_RejectInvitation_Expired(t *testing.T) {
	productService, messageService, owner, invitee, product := svc2InvitationFixture(t)
	svc := &ProductInvitationService{db: svc2GetDB(t), messageService: messageService, productService: productService}

	expired := &models.ProductInvitation{
		ProductID: product.ID, InviterID: owner.ID, InviteeEmail: invitee.Email,
		Role: "member", Status: models.InvitationStatusPending, ExpiresAt: time.Now().Add(-time.Hour),
	}
	svc2GetDB(t).Create(expired)
	if err := svc.RejectInvitation(expired.UUID, invitee.ID); err == nil || err.Error() != "invitation has expired" {
		t.Fatalf("expected expired error, got %v", err)
	}
}

func TestProductInvitationService_CancelInvitation(t *testing.T) {
	productService, messageService, owner, invitee, product := svc2InvitationFixture(t)
	svc := &ProductInvitationService{db: svc2GetDB(t), messageService: messageService, productService: productService}

	inv, err := svc.CreateInvitation(product.ID, owner.ID, invitee.Email, "member", "")
	if err != nil {
		t.Fatalf("CreateInvitation: %v", err)
	}

	// 无权限用户取消
	other := svc2CreateUser(t, svc2GetDB(t), "other", "other@x.com", "other")
	if err := svc.CancelInvitation(inv.ID, other.ID); err == nil || err.Error() != "permission denied" {
		t.Fatalf("expected permission denied, got %v", err)
	}

	// 邀请者本人取消
	if err := svc.CancelInvitation(inv.ID, owner.ID); err != nil {
		t.Fatalf("CancelInvitation: %v", err)
	}
	var got models.ProductInvitation
	svc2GetDB(t).First(&got, inv.ID)
	if got.Status != models.InvitationStatusCanceled {
		t.Fatalf("status = %s", got.Status)
	}

	// 已取消的再次取消 -> invalid data
	if err := svc.CancelInvitation(inv.ID, owner.ID); err == nil {
		t.Fatal("expected cancel of non-pending invitation to fail")
	}

	// 不存在
	if err := svc.CancelInvitation(9999, owner.ID); err == nil {
		t.Fatal("expected not found error")
	}
}

func TestProductInvitationService_CancelInvitation_ProductOwner(t *testing.T) {
	productService, messageService, owner, invitee, product := svc2InvitationFixture(t)
	svc := &ProductInvitationService{db: svc2GetDB(t), messageService: messageService, productService: productService}

	// 由另一个成员创建邀请（但 owner 可以取消）
	otherInviter := svc2CreateUser(t, svc2GetDB(t), "inviter", "inviter@x.com", "inviter")
	svc2GetDB(t).Create(&models.ProductMember{ProductID: product.ID, UserID: otherInviter.ID, Role: "member"})
	pending := &models.ProductInvitation{
		ProductID: product.ID, InviterID: otherInviter.ID, InviteeEmail: invitee.Email,
		Role: "member", Status: models.InvitationStatusPending, ExpiresAt: time.Now().Add(time.Hour),
	}
	svc2GetDB(t).Create(pending)

	// owner 取消他人创建的邀请
	if err := svc.CancelInvitation(pending.ID, owner.ID); err != nil {
		t.Fatalf("product owner should be able to cancel: %v", err)
	}
}

func TestProductInvitationService_GetProductInvitations(t *testing.T) {
	productService, messageService, owner, invitee, product := svc2InvitationFixture(t)
	svc := &ProductInvitationService{db: svc2GetDB(t), messageService: messageService, productService: productService}

	if _, err := svc.CreateInvitation(product.ID, owner.ID, invitee.Email, "member", ""); err != nil {
		t.Fatalf("CreateInvitation: %v", err)
	}

	// 非 owner
	other := svc2CreateUser(t, svc2GetDB(t), "other", "other@x.com", "other")
	if _, err := svc.GetProductInvitations(product.ID, other.ID); err == nil || err.Error() != "permission denied" {
		t.Fatalf("expected permission denied, got %v", err)
	}

	list, err := svc.GetProductInvitations(product.ID, owner.ID)
	if err != nil {
		t.Fatalf("GetProductInvitations: %v", err)
	}
	if len(list) != 1 || list[0].Inviter.Username != "owner" {
		t.Fatalf("expected 1 invitation with inviter, got %+v", list)
	}
}

func TestProductInvitationService_UpdateExpiredInvitations(t *testing.T) {
	productService, messageService, owner, invitee, product := svc2InvitationFixture(t)
	svc := &ProductInvitationService{db: svc2GetDB(t), messageService: messageService, productService: productService}

	svc2GetDB(t).Create(&models.ProductInvitation{
		ProductID: product.ID, InviterID: owner.ID, InviteeEmail: invitee.Email,
		Role: "member", Status: models.InvitationStatusPending, ExpiresAt: time.Now().Add(-time.Hour),
	})
	future := &models.ProductInvitation{
		ProductID: product.ID, InviterID: owner.ID, InviteeEmail: invitee.Email,
		Role: "member", Status: models.InvitationStatusPending, ExpiresAt: time.Now().Add(time.Hour),
	}
	svc2GetDB(t).Create(future)
	svc2GetDB(t).Create(&models.ProductInvitation{
		ProductID: product.ID, InviterID: owner.ID, InviteeEmail: invitee.Email,
		Role: "member", Status: models.InvitationStatusAccepted, ExpiresAt: time.Now().Add(-time.Hour),
	})

	if err := svc.UpdateExpiredInvitations(); err != nil {
		t.Fatalf("UpdateExpiredInvitations: %v", err)
	}

	var expiredCount int64
	svc2GetDB(t).Model(&models.ProductInvitation{}).Where("status = ?", models.InvitationStatusExpired).Count(&expiredCount)
	if expiredCount != 1 {
		t.Fatalf("expected 1 expired invitation, got %d", expiredCount)
	}

	var pending models.ProductInvitation
	svc2GetDB(t).First(&pending, future.ID)
	if pending.Status != models.InvitationStatusPending {
		t.Fatalf("future invitation should stay pending, got %s", pending.Status)
	}
}
