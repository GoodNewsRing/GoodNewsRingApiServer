package services

import (
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

func TestParseFavoriteThemes(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"empty string", "", []string{}},
		{"valid array", `["a","b"]`, []string{"a", "b"}},
		{"empty array", "[]", []string{}},
		{"invalid json", "{not-json", []string{}},
		{"wrong type", `{"x":1}`, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseFavoriteThemes(tc.in)
			if len(got) != len(tc.want) {
				t.Fatalf("parseFavoriteThemes(%q) = %v, want %v", tc.in, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("parseFavoriteThemes(%q) = %v, want %v", tc.in, got, tc.want)
				}
			}
		})
	}
}

func TestSerializeFavoriteThemes(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want string
	}{
		{"nil", nil, "[]"},
		{"empty", []string{}, "[]"},
		{"values", []string{"x", "y"}, `["x","y"]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := serializeFavoriteThemes(tc.in); got != tc.want {
				t.Fatalf("serializeFavoriteThemes(%v) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func svc2DashboardFixture(t *testing.T) (*models.User, *models.User, *models.Product) {
	t.Helper()
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)

	owner := svc2CreateUser(t, db, "owner", "owner@x.com", "dash-owner")
	member := svc2CreateUser(t, db, "member", "member@x.com", "dash-member")
	svc2CreateUser(t, db, "outside", "outside@x.com", "dash-outside")

	product := &models.Product{Name: "P", OwnerID: owner.ID, WebhookToken: "tok-dash"}
	if err := db.Create(product).Error; err != nil {
		t.Fatalf("svc2: create product: %v", err)
	}
	db.Create(&models.ProductMember{ProductID: product.ID, UserID: member.ID, Role: "member"})

	return owner, member, product
}

func TestProductDashboardUserSettings_Get_DefaultsCreated(t *testing.T) {
	svc := NewProductDashboardUserSettingsService()
	owner, member, product := svc2DashboardFixture(t)

	resp, err := svc.GetUserSettings(member.ID, product.ID)
	if err != nil {
		t.Fatalf("GetUserSettings: %v", err)
	}
	if resp.ID == 0 {
		t.Fatal("expected persisted default settings")
	}
	// 产品级设置归属 owner
	if resp.UserID != owner.ID {
		t.Fatalf("expected owner id %d, got %d", owner.ID, resp.UserID)
	}
	if !resp.VoiceEnabled || resp.ThemeID != "tech-blue" || resp.RefreshInterval != 30 || !resp.NotificationEnabled {
		t.Fatalf("unexpected defaults: %+v", resp)
	}
	if len(resp.FavoriteThemes) != 0 {
		t.Fatalf("expected empty favorite themes, got %v", resp.FavoriteThemes)
	}
	if resp.BackgroundOpacity != 0.3 || resp.BackgroundImageEnabled {
		t.Fatalf("unexpected background defaults: %+v", resp)
	}

	// 再次获取应返回同一条记录（产品级共享）
	if _, err := svc.GetUserSettings(owner.ID, product.ID); err != nil {
		t.Fatalf("second GetUserSettings: %v", err)
	}
}

func TestProductDashboardUserSettings_Get_Existing(t *testing.T) {
	svc := NewProductDashboardUserSettingsService()
	owner, _, product := svc2DashboardFixture(t)
	db := svc2GetDB(t)
	if _, err := svc.GetUserSettings(owner.ID, product.ID); err != nil {
		t.Fatalf("GetUserSettings: %v", err)
	}

	// 手动改一条值，再读取应反映持久化值
	db.Model(&models.ProductDashboardUserSettings{}).Where("product_id = ?", product.ID).
		Updates(map[string]interface{}{"theme_id": "dark", "favorite_themes": `["a"]`})

	resp, err := svc.GetUserSettings(owner.ID, product.ID)
	if err != nil {
		t.Fatalf("GetUserSettings: %v", err)
	}
	if resp.ThemeID != "dark" {
		t.Fatalf("theme = %q, want dark", resp.ThemeID)
	}
	if len(resp.FavoriteThemes) != 1 || resp.FavoriteThemes[0] != "a" {
		t.Fatalf("favorite themes = %v", resp.FavoriteThemes)
	}
}

func TestProductDashboardUserSettings_Get_OwnerLookupFallsBack(t *testing.T) {
	db := svc2SetupDB(t)
	svc2UseGlobalDB(t, db)
	svc := NewProductDashboardUserSettingsService()

	// 产品不存在，getProductOwnerID 失败 -> 退回入参 userID
	resp, err := svc.GetUserSettings(777, 8888)
	if err != nil {
		t.Fatalf("GetUserSettings: %v", err)
	}
	if resp.UserID != 777 || resp.ProductID != 8888 {
		t.Fatalf("expected fallback ids, got %+v", resp)
	}
}

func TestProductDashboardUserSettings_Update_CreateThenUpdate(t *testing.T) {
	svc := NewProductDashboardUserSettingsService()
	owner, _, product := svc2DashboardFixture(t)

	// 第一次更新：不存在 -> 创建
	fav := []string{"one", "two"}
	req := &models.ProductDashboardUserSettingsRequest{
		VoiceEnabled:           svc2BoolPtr(false),
		VoiceType:              svc2StrPtr("zh-CN-YunxiNeural"),
		VoiceSpeed:             svc2F32Ptr(1.5),
		VoiceVolume:            svc2F32Ptr(0.8),
		ThemeID:                svc2StrPtr("dark"),
		FavoriteThemes:         &fav,
		AutoRefresh:            svc2BoolPtr(false),
		RefreshInterval:        svc2IntPtr(10),
		NotificationEnabled:    svc2BoolPtr(false),
		BackgroundImageURL:     svc2StrPtr("https://img/x.jpg"),
		BackgroundImageEnabled: svc2BoolPtr(true),
		BackgroundOpacity:      svc2F32Ptr(0.6),
	}
	resp, err := svc.UpdateUserSettings(owner.ID, product.ID, req)
	if err != nil {
		t.Fatalf("UpdateUserSettings create: %v", err)
	}
	if resp.ID == 0 || resp.ThemeID != "dark" || resp.VoiceSpeed != 1.5 || resp.RefreshInterval != 10 {
		t.Fatalf("unexpected created settings: %+v", resp)
	}
	if len(resp.FavoriteThemes) != 2 || resp.FavoriteThemes[0] != "one" {
		t.Fatalf("favorite themes = %v", resp.FavoriteThemes)
	}
	if resp.BackgroundImageURL != "https://img/x.jpg" || !resp.BackgroundImageEnabled || resp.BackgroundOpacity != 0.6 {
		t.Fatalf("unexpected background: %+v", resp)
	}

	// 第二次更新：已存在 -> 仅更新非 nil 字段，保留其余
	newTheme := "ocean"
	resp2, err := svc.UpdateUserSettings(owner.ID, product.ID, &models.ProductDashboardUserSettingsRequest{
		ThemeID: &newTheme,
	})
	if err != nil {
		t.Fatalf("UpdateUserSettings update: %v", err)
	}
	if resp2.ID != resp.ID {
		t.Fatalf("expected same record, ids %d vs %d", resp.ID, resp2.ID)
	}
	if resp2.ThemeID != "ocean" {
		t.Fatalf("theme = %q", resp2.ThemeID)
	}
	// 其余字段保持不变
	if resp2.VoiceSpeed != 1.5 || resp2.RefreshInterval != 10 || len(resp2.FavoriteThemes) != 2 {
		t.Fatalf("untouched fields changed: %+v", resp2)
	}
}

func TestProductDashboardUserSettings_Update_NilRequestKeepsDefaults(t *testing.T) {
	svc := NewProductDashboardUserSettingsService()
	owner, _, product := svc2DashboardFixture(t)

	resp, err := svc.UpdateUserSettings(owner.ID, product.ID, &models.ProductDashboardUserSettingsRequest{})
	if err != nil {
		t.Fatalf("UpdateUserSettings: %v", err)
	}
	if resp.ID == 0 || resp.ThemeID != "tech-blue" || !resp.VoiceEnabled {
		t.Fatalf("expected defaults retained: %+v", resp)
	}
}

func TestProductDashboardUserSettings_Update_EmptyFavoriteThemes(t *testing.T) {
	svc := NewProductDashboardUserSettingsService()
	owner, _, product := svc2DashboardFixture(t)

	empty := []string{}
	resp, err := svc.UpdateUserSettings(owner.ID, product.ID, &models.ProductDashboardUserSettingsRequest{FavoriteThemes: &empty})
	if err != nil {
		t.Fatalf("UpdateUserSettings: %v", err)
	}
	if len(resp.FavoriteThemes) != 0 {
		t.Fatalf("expected empty favorite themes, got %v", resp.FavoriteThemes)
	}
}

func TestValidateProductAccess(t *testing.T) {
	svc := NewProductDashboardUserSettingsService()
	owner, member, product := svc2DashboardFixture(t)

	// owner
	if err := svc.ValidateProductAccess(owner.ID, product.ID); err != nil {
		t.Fatalf("owner should have access: %v", err)
	}
	// 普通成员
	if err := svc.ValidateProductAccess(member.ID, product.ID); err != nil {
		t.Fatalf("member should have access: %v", err)
	}
	// 外部用户
	if err := svc.ValidateProductAccess(9999, product.ID); err == nil ||
		err.Error() != "用户无权限访问该产品" {
		t.Fatalf("expected access denied, got %v", err)
	}
	// 不存在的产品
	if err := svc.ValidateProductAccess(owner.ID, 9999); err == nil {
		t.Fatal("expected access denied for missing product")
	}
}
