package services

import (
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

func TestProductService_CreateAndGet(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	svc := NewProductService()

	owner := svc2CreateUser(t, db, "owner", "owner@x.com", "prod-owner")

	product := &models.Product{Name: "P1", OwnerID: owner.ID}
	if err := svc.CreateProduct(product); err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	if product.ID == 0 {
		t.Fatal("expected product id assigned")
	}
	if product.WebhookToken == "" || len(product.WebhookToken) != 64 {
		t.Fatalf("expected generated 64-hex webhook token, got %q", product.WebhookToken)
	}

	got, err := svc.GetProductByID(product.ID)
	if err != nil {
		t.Fatalf("GetProductByID: %v", err)
	}
	if got.Name != "P1" || got.Owner.Username != "owner" {
		t.Fatalf("got %+v", got)
	}

	if _, err := svc.GetProductByID(9999); err == nil {
		t.Fatal("expected not found error")
	}

	// 已有 token 时不再覆盖
	preset := &models.Product{Name: "P2", OwnerID: owner.ID, WebhookToken: "preexisting"}
	if err := svc.CreateProduct(preset); err != nil {
		t.Fatalf("CreateProduct preset: %v", err)
	}
	if preset.WebhookToken != "preexisting" {
		t.Fatalf("token overwritten: %q", preset.WebhookToken)
	}
}

func TestProductService_UpdateProduct(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewProductService()

	product := &models.Product{Name: "old", OwnerID: 1}
	database := db
	if err := database.Create(product).Error; err != nil {
		t.Fatalf("create: %v", err)
	}

	if err := svc.UpdateProduct(product.ID, "new", "desc", "repo", "home"); err != nil {
		t.Fatalf("UpdateProduct: %v", err)
	}

	var got models.Product
	db.First(&got, product.ID)
	if got.Name != "new" || got.Description != "desc" || got.GithubRepo != "repo" || got.HomepageURL != "home" {
		t.Fatalf("got %+v", got)
	}
}

func TestProductService_GetUserProducts(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewProductService()

	owner := svc2CreateUser(t, db, "u1", "u1@x.com", "u1")
	other := svc2CreateUser(t, db, "u2", "u2@x.com", "u2")

	// 拥有的产品
	db.Create(&models.Product{Name: "owned", OwnerID: owner.ID, WebhookToken: "tok-owned"})
	// 作为成员参与的产品
	memberProduct := &models.Product{Name: "joined", OwnerID: other.ID, WebhookToken: "tok-joined"}
	if err := db.Create(memberProduct).Error; err != nil {
		t.Fatalf("create member product: %v", err)
	}
	db.Create(&models.ProductMember{ProductID: memberProduct.ID, UserID: owner.ID, Role: "member"})
	// 无关产品
	db.Create(&models.Product{Name: "unrelated", OwnerID: other.ID, WebhookToken: "tok-unrelated"})

	products, err := svc.GetUserProducts(owner.ID)
	if err != nil {
		t.Fatalf("GetUserProducts: %v", err)
	}
	if len(products) != 2 {
		t.Fatalf("expected 2 products, got %d", len(products))
	}
	for _, p := range products {
		if p.Name == "unrelated" {
			t.Fatal("unrelated product should not be returned")
		}
	}
}

func TestProductService_AddRemoveMember(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewProductService()

	product := &models.Product{Name: "P", OwnerID: 1}
	db.Create(product)

	if err := svc.AddMember(product.ID, 2, "member"); err != nil {
		t.Fatalf("AddMember: %v", err)
	}
	if !svc.IsUserProductMember(product.ID, 2) {
		t.Fatal("expected user 2 to be a member")
	}

	// 重复添加
	if err := svc.AddMember(product.ID, 2, "member"); err == nil || err.Error() != "user is already a member" {
		t.Fatalf("expected duplicate member error, got %v", err)
	}

	if err := svc.AddProductMember(product.ID, 3, "owner"); err != nil {
		t.Fatalf("AddProductMember: %v", err)
	}
	if !svc.IsUserProductMember(product.ID, 3) {
		t.Fatal("expected user 3 to be a member")
	}

	members, err := svc.GetProductMembers(product.ID)
	if err != nil {
		t.Fatalf("GetProductMembers: %v", err)
	}
	if len(members) != 2 {
		t.Fatalf("expected 2 members, got %d", len(members))
	}

	if err := svc.RemoveMember(product.ID, 2); err != nil {
		t.Fatalf("RemoveMember: %v", err)
	}
	if svc.IsUserProductMember(product.ID, 2) {
		t.Fatal("user 2 should have been removed")
	}
}

func TestProductService_IsUserProductOwner(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewProductService()

	product := &models.Product{Name: "P", OwnerID: 10}
	db.Create(product)

	if !svc.IsUserProductOwner(product.ID, 10) {
		t.Fatal("expected user 10 to be owner")
	}
	if svc.IsUserProductOwner(product.ID, 11) {
		t.Fatal("user 11 should not be owner")
	}
	if svc.IsUserProductOwner(9999, 10) {
		t.Fatal("nonexistent product should have no owner match")
	}
}

func TestProductService_GetUserTeamMembersCount(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewProductService()

	// 没有产品
	count, err := svc.GetUserTeamMembersCount(1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected 0, got %d", count)
	}

	// user1 拥有 p1，p1 有成员 u2；user1 是 p2 成员，p2 owner u3
	p1 := &models.Product{Name: "p1", OwnerID: 1, WebhookToken: "tok-p1"}
	db.Create(p1)
	db.Create(&models.ProductMember{ProductID: p1.ID, UserID: 2, Role: "member"})

	p2 := &models.Product{Name: "p2", OwnerID: 3, WebhookToken: "tok-p2"}
	db.Create(p2)
	db.Create(&models.ProductMember{ProductID: p2.ID, UserID: 1, Role: "member"})

	// 去重后应有 {1,2,3}
	count, err = svc.GetUserTeamMembersCount(1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if count != 3 {
		t.Fatalf("expected 3 distinct members, got %d", count)
	}
}

func TestProductService_GetUserRecentProducts(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewProductService()

	for i := 0; i < 3; i++ {
		// created_at 精确到秒，同一秒内用不同名称保证 SQLite 按 rowid 稳定排序
		db.Create(&models.Product{Name: "p" + string(rune('a'+i)), OwnerID: 1, WebhookToken: "tok-" + string(rune('a'+i))})
	}
	db.Create(&models.Product{Name: "other", OwnerID: 2, WebhookToken: "tok-other"})

	products, err := svc.GetUserRecentProducts(1, 2)
	if err != nil {
		t.Fatalf("GetUserRecentProducts: %v", err)
	}
	if len(products) != 2 {
		t.Fatalf("expected 2 limited products, got %d", len(products))
	}
	for _, p := range products {
		if p.OwnerID != 1 {
			t.Fatalf("unexpected owner in result: %+v", p)
		}
	}
}

func TestProductService_DeleteProduct(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewProductService()

	product := &models.Product{Name: "P", OwnerID: 1}
	db.Create(product)
	metric := &models.Metric{ProductID: product.ID, Name: "M", Type: "custom"}
	db.Create(metric)
	db.Create(&models.ProductMember{ProductID: product.ID, UserID: 2})
	db.Create(&models.PinnedProduct{UserID: 2, ProductID: product.ID})
	db.Create(&models.MetricAlert{MetricID: metric.ID, Name: "A", AlertType: "toast"})

	if err := svc.DeleteProduct(product.ID); err != nil {
		t.Fatalf("DeleteProduct: %v", err)
	}

	var count int64
	db.Model(&models.Product{}).Count(&count)
	if count != 0 {
		t.Fatalf("product should be soft deleted, count=%d", count)
	}
	// 软删除后默认查询应看不到关联
	db.Model(&models.Metric{}).Count(&count)
	if count != 0 {
		t.Fatalf("metrics should be soft deleted, count=%d", count)
	}
	db.Model(&models.ProductMember{}).Count(&count)
	if count != 0 {
		t.Fatalf("members should be soft deleted, count=%d", count)
	}
	db.Model(&models.PinnedProduct{}).Count(&count)
	if count != 0 {
		t.Fatalf("pinned products should be removed, count=%d", count)
	}
	// 提醒必须随产品一起软删除，否则会以孤儿行留在库里。
	db.Model(&models.MetricAlert{}).Count(&count)
	if count != 0 {
		t.Fatalf("alerts should be soft deleted with product, count=%d", count)
	}
}

func TestGenerateWebhookToken(t *testing.T) {
	token, err := generateWebhookToken()
	if err != nil {
		t.Fatalf("generateWebhookToken: %v", err)
	}
	if len(token) != 64 {
		t.Fatalf("expected 32-byte hex (64 chars), got %d", len(token))
	}
	second, _ := generateWebhookToken()
	if token == second {
		t.Fatal("expected unique tokens")
	}
}

// TestProductService_GetUserProducts_ExcludesSoftDeleted
// 软删不该被 HAVING/JOIN 掩盖：用户删掉的产品不能再出现在 GetUserProducts，
// 否则仪表板会把已删产品的历史事件与指标一起统计进去。
func TestProductService_GetUserProducts_ExcludesSoftDeleted(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewProductService()

	owner := svc2CreateUser(t, db, "sd1", "sd1@x.com", "sd1")
	other := svc2CreateUser(t, db, "sd2", "sd2@x.com", "sd2")

	live := &models.Product{Name: "live", OwnerID: owner.ID, WebhookToken: "tok-live"}
	db.Create(live)
	deletedOwned := &models.Product{Name: "deleted-owned", OwnerID: owner.ID, WebhookToken: "tok-do"}
	db.Create(deletedOwned)
	deletedJoined := &models.Product{Name: "deleted-joined", OwnerID: other.ID, WebhookToken: "tok-dj"}
	db.Create(deletedJoined)
	db.Create(&models.ProductMember{ProductID: deletedJoined.ID, UserID: owner.ID, Role: "member"})
	// 成员关系本身被软删：不应再算作参与
	softMemberProduct := &models.Product{Name: "soft-member", OwnerID: other.ID, WebhookToken: "tok-sm"}
	db.Create(softMemberProduct)
	m := &models.ProductMember{ProductID: softMemberProduct.ID, UserID: owner.ID, Role: "member"}
	db.Create(m)
	db.Delete(m)

	db.Delete(deletedOwned)
	db.Delete(deletedJoined)

	products, err := svc.GetUserProducts(owner.ID)
	if err != nil {
		t.Fatalf("GetUserProducts: %v", err)
	}
	if len(products) != 1 || products[0].Name != "live" {
		names := make([]string, len(products))
		for i, p := range products {
			names[i] = p.Name
		}
		t.Fatalf("expected only live product, got %v", names)
	}
}
