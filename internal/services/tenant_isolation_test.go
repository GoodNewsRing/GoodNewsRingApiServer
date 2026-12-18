package services

import (
	"errors"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 跨租户的成员关系不构成访问权限。
func TestIsUserProductMemberRespectsTenant(t *testing.T) {
	svc := NewProductService()
	db := setupTestDBForService3(t)

	tA := models.Tenant{Name: "A", Slug: "a"}
	tB := models.Tenant{Name: "B", Slug: "b"}
	db.Create(&tA)
	db.Create(&tB)

	userA := models.User{Username: "ua", Email: "ua@x", TenantID: tA.ID, ApiToken: "t-a"}
	userB := models.User{Username: "ub", Email: "ub@x", TenantID: tB.ID, ApiToken: "t-b"}
	db.Create(&userA)
	db.Create(&userB)

	prodA := models.Product{Name: "pa", OwnerID: userA.ID, TenantID: tA.ID}
	db.Create(&prodA)
	// 真实创建流程会自动写入 owner 的成员记录。
	db.Create(&models.ProductMember{ProductID: prodA.ID, UserID: userA.ID, Role: "owner"})
	// 恶意/异常数据：B 租户用户在 A 租户产品里也有一条成员记录
	db.Create(&models.ProductMember{ProductID: prodA.ID, UserID: userB.ID, Role: "owner"})

	if svc.IsUserProductMember(prodA.ID, userB.ID) {
		t.Fatalf("cross-tenant member record must not grant access")
	}
	if svc.IsUserProductOwner(prodA.ID, userB.ID) {
		t.Fatalf("cross-tenant user must not be considered owner")
	}
	if !svc.IsUserProductMember(prodA.ID, userA.ID) {
		t.Fatalf("same-tenant member should pass")
	}
	if !svc.IsUserProductOwner(prodA.ID, userA.ID) {
		t.Fatalf("same-tenant owner should pass")
	}
}

// 停用租户的用户不能登录。
func TestLoginExternalRejectsDisabledTenant(t *testing.T) {
	svc := NewUserService()
	db := setupTestDBForService3(t)
	prev := config.AppConfig
	config.AppConfig = &config.Config{DefaultTenantID: 9}
	t.Cleanup(func() { config.AppConfig = prev })
	db.Create(&models.Tenant{ID: 9, Name: "disabled", Slug: "d", Status: "disabled"})

	_, err := svc.LoginExternal(&ExternalIdentity{
		Provider: "oidc:okta", Subject: "u-d", Email: "d@corp", EmailVerified: true,
	})
	if !errors.Is(err, ErrTenantDisabled) {
		t.Fatalf("err = %v, want ErrTenantDisabled", err)
	}
}

// 产品列表只返回同租户产品。
func TestGetUserProductsTenantScoped(t *testing.T) {
	svc := NewProductService()
	db := setupTestDBForService3(t)

	tA := models.Tenant{Name: "A2", Slug: "a2"}
	db.Create(&tA)

	u := models.User{Username: "u", Email: "u@x", TenantID: tA.ID, ApiToken: "tok-u"}
	db.Create(&u)
	db.Create(&models.Product{Name: "own", OwnerID: u.ID, TenantID: tA.ID})
	// 另一个租户的产品，但错误地被授予该用户成员关系
	db.Create(&models.Product{Name: "foreign", OwnerID: 999, TenantID: 1})
	db.Create(&models.ProductMember{ProductID: 2, UserID: u.ID, Role: "member"})

	list, err := svc.GetUserProducts(u.ID)
	if err != nil {
		t.Fatalf("GetUserProducts: %v", err)
	}
	for _, p := range list {
		if p.Name == "foreign" {
			t.Fatalf("foreign-tenant product leaked into list: %+v", p)
		}
	}
}

// 新用户按默认租户落库。
func TestLoginExternalAssignsDefaultTenant(t *testing.T) {
	svc := NewUserService()
	db := setupTestDBForService3(t)
	prev := config.AppConfig
	config.AppConfig = &config.Config{DefaultTenantID: 7}
	t.Cleanup(func() { config.AppConfig = prev })

	if err := db.Create(&models.Tenant{ID: 7, Name: "T7", Slug: "t7", Status: models.TenantStatusActive}).Error; err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	res, err := svc.LoginExternal(&ExternalIdentity{
		Provider: "oidc:okta", Subject: "u-t", Username: "tenantuser",
		Email: "tu@corp", EmailVerified: true,
	})
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	var got models.User
	if err := db.First(&got, res.User.ID).Error; err != nil {
		t.Fatalf("read user: %v", err)
	}
	if got.TenantID != 7 {
		t.Fatalf("tenant id = %d, want 7", got.TenantID)
	}
}
