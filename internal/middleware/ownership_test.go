package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// setupOwnershipDB 建一个包含对象归属链路（产品→指标→提醒、产品→通知→记录）的库。
func setupOwnershipDB(t *testing.T) *gorm.DB {
	t.Helper()
	path := t.TempDir() + "/own.db"
	db, err := gorm.Open(sqlite.Open(path+"?_busy_timeout=5000"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(models.GetAllModels()...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	prev := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = prev })
	return db
}

type ownFixture struct {
	User    models.User
	Admin   models.User
	Product models.Product
	Metric  models.Metric
	Alert   models.MetricAlert
	Notif   models.ProductNotification
	Record  models.NotificationRecord
	Event   models.ScreenEvent
}

func seedOwnFixture(t *testing.T, db *gorm.DB) ownFixture {
	t.Helper()
	f := ownFixture{
		User:  models.User{Username: "member", Email: "m@x.com", Provider: "github", Subject: "1", ApiToken: "tok-member"},
		Admin: models.User{Username: "admin", Email: "a@x.com", IsAdmin: true, ApiToken: "tok-admin"},
	}
	if err := db.Create(&f.User).Error; err != nil {
		t.Fatalf("user: %v", err)
	}
	if err := db.Create(&f.Admin).Error; err != nil {
		t.Fatalf("admin: %v", err)
	}
	f.Product = models.Product{Name: "p1", OwnerID: f.User.ID}
	db.Create(&f.Product)
	db.Create(&models.ProductMember{ProductID: f.Product.ID, UserID: f.User.ID, Role: "member"})

	f.Metric = models.Metric{ProductID: f.Product.ID, Name: "m1"}
	db.Create(&f.Metric)
	f.Alert = models.MetricAlert{MetricID: f.Metric.ID}
	db.Create(&f.Alert)
	f.Notif = models.ProductNotification{ProductID: f.Product.ID, Name: "n1"}
	db.Create(&f.Notif)
	f.Record = models.NotificationRecord{NotificationConfigID: f.Notif.ID, MetricID: f.Metric.ID}
	db.Create(&f.Record)
	f.Event = models.ScreenEvent{ProductID: f.Product.ID, MetricID: f.Metric.ID, EventType: "test", Title: "t"}
	db.Create(&f.Event)
	return f
}

func runGuard(t *testing.T, mw gin.HandlerFunc, target string, authType string, user models.User, paramKey, paramVal string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, target, http.NoBody)
	c.Set("auth_type", authType)
	c.Set("user", user)
	c.Set("user_id", user.ID)
	c.Params = gin.Params{{Key: paramKey, Value: paramVal}}
	mw(c)
	return w
}

func TestOwnershipGuardsBlockCrossTenant(t *testing.T) {
	db := setupOwnershipDB(t)
	f := seedOwnFixture(t, db)

	// 另一个与产品无关的用户 / 管理员
	outsider := models.User{Username: "outsider", Email: "o@x.com", ApiToken: "tok-out"}
	db.Create(&outsider)

	cases := []struct {
		name     string
		mw       gin.HandlerFunc
		paramKey string
		paramVal string
	}{
		{"notification", RequireNotificationAccess(), "id", itoa(f.Notif.ID)},
		{"notification record", RequireNotificationRecordAccess(), "id", itoa(f.Record.ID)},
		{"alert", RequireAlertAccess(), "alert_id", itoa(f.Alert.ID)},
		{"screen event", RequireScreenEventAccess(), "event_id", itoa(f.Event.ID)},
	}
	for _, tc := range cases {
		t.Run(tc.name+" blocks outsider", func(t *testing.T) {
			w := runGuard(t, tc.mw, "/x", "jwt", outsider, tc.paramKey, tc.paramVal)
			if w.Code != http.StatusForbidden {
				t.Fatalf("outsider should be 403, got %d: %s", w.Code, w.Body.String())
			}
		})
		t.Run(tc.name+" allows member", func(t *testing.T) {
			w := runGuard(t, tc.mw, "/x", "jwt", f.User, tc.paramKey, tc.paramVal)
			if w.Code != http.StatusOK {
				t.Fatalf("member should pass, got %d: %s", w.Code, w.Body.String())
			}
		})
		t.Run(tc.name+" allows admin", func(t *testing.T) {
			w := runGuard(t, tc.mw, "/x", "jwt", f.Admin, tc.paramKey, tc.paramVal)
			if w.Code != http.StatusOK {
				t.Fatalf("admin should pass, got %d", w.Code)
			}
		})
		t.Run(tc.name+" 404 for missing", func(t *testing.T) {
			w := runGuard(t, tc.mw, "/x", "jwt", f.User, tc.paramKey, "999999")
			if w.Code != http.StatusNotFound {
				t.Fatalf("missing should be 404, got %d", w.Code)
			}
		})
	}
}

// API Token 的跨产品越权必须被拦截。
func TestOwnershipGuardsApiTokenScope(t *testing.T) {
	db := setupOwnershipDB(t)
	f := seedOwnFixture(t, db)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/x", http.NoBody)
	c.Set("auth_type", "api_token")
	c.Set("token_type", "product")
	c.Set("product_id", f.Product.ID+1) // 指向另一个产品
	c.Set("user", f.User)
	c.Set("user_id", f.User.ID)
	c.Params = gin.Params{{Key: "id", Value: itoa(f.Notif.ID)}}
	RequireNotificationAccess()(c)
	if w.Code != http.StatusForbidden {
		t.Fatalf("product token of other product must be blocked, got %d", w.Code)
	}
}

func itoa(v uint) string {
	out := ""
	for v > 0 {
		out = string(rune('0'+v%10)) + out
		v /= 10
	}
	return out
}
