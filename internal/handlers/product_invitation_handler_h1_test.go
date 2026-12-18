package handlers

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

func h1CreateInvitation(t *testing.T, db *gorm.DB, product models.Product, inviter models.User, inviteeEmail string, status models.InvitationStatus, expiresAt time.Time) models.ProductInvitation {
	t.Helper()
	inv := models.ProductInvitation{
		ProductID:    product.ID,
		InviterID:    inviter.ID,
		InviteeEmail: inviteeEmail,
		Role:         "member",
		Status:       status,
		ExpiresAt:    expiresAt,
	}
	if err := db.Create(&inv).Error; err != nil {
		t.Fatalf("create invitation: %v", err)
	}
	return inv
}

// ---------- CreateInvitation ----------

func TestH1CreateInvitationSuccess(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "invowner", "invowner@example.com")
	invitee := h1CreateUser(t, db, "invitee", "invitee@example.com")
	product := h1CreateProduct(t, db, owner, "invprod")

	handler := NewProductInvitationHandler()
	c, w := h1NewJSONContext("POST", "/api/products/1/invitations",
		`{"invitee_email":"invitee@example.com","role":"admin","message":"join us"}`)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.CreateInvitation(c)

	h1ExpectStatus(t, w, http.StatusCreated)
	body := h1Decode(t, w)
	invObj, _ := body["invitation"].(map[string]interface{})
	if invObj["role"] != "admin" {
		t.Fatalf("unexpected role: %v", invObj)
	}
	_ = invitee
}

func TestH1CreateInvitationInvalidRoleDefaults(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "invowner2", "invowner2@example.com")
	h1CreateUser(t, db, "invitee2", "invitee2@example.com")
	product := h1CreateProduct(t, db, owner, "invprod2")

	handler := NewProductInvitationHandler()
	c, w := h1NewJSONContext("POST", "/api/products/1/invitations",
		`{"invitee_email":"invitee2@example.com","role":"superadmin"}`)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.CreateInvitation(c)

	h1ExpectStatus(t, w, http.StatusCreated)
	body := h1Decode(t, w)
	invObj, _ := body["invitation"].(map[string]interface{})
	if invObj["role"] != "member" {
		t.Fatalf("expected fallback role member, got %v", invObj["role"])
	}
}

func TestH1CreateInvitationNotOwner(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "invowner3", "invowner3@example.com")
	stranger := h1CreateUser(t, db, "invstranger", "invstranger@example.com")
	product := h1CreateProduct(t, db, owner, "invprod3")

	handler := NewProductInvitationHandler()
	c, w := h1NewJSONContext("POST", "/api/products/1/invitations",
		`{"invitee_email":"invstranger@example.com","role":"member"}`)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, stranger)
	handler.CreateInvitation(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
	if body := h1Decode(t, w); body["error"] != "only product owner can invite members" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1CreateInvitationInviteeNotFound(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "invowner4", "invowner4@example.com")
	product := h1CreateProduct(t, db, owner, "invprod4")

	handler := NewProductInvitationHandler()
	c, w := h1NewJSONContext("POST", "/api/products/1/invitations",
		`{"invitee_email":"nobody@example.com","role":"member"}`)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.CreateInvitation(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1CreateInvitationAlreadyMember(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "invowner5", "invowner5@example.com")
	member := h1CreateUser(t, db, "invm", "invm@example.com")
	product := h1CreateProduct(t, db, owner, "invprod5")
	h1AddMember(t, db, product.ID, member.ID)

	handler := NewProductInvitationHandler()
	c, w := h1NewJSONContext("POST", "/api/products/1/invitations",
		`{"invitee_email":"invm@example.com","role":"member"}`)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.CreateInvitation(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
	if body := h1Decode(t, w); body["error"] != "该用户已经是产品成员" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1CreateInvitationDuplicatePending(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "invowner6", "invowner6@example.com")
	h1CreateUser(t, db, "invdup", "invdup@example.com")
	product := h1CreateProduct(t, db, owner, "invprod6")
	h1CreateInvitation(t, db, product, owner, "invdup@example.com", models.InvitationStatusPending, time.Now().Add(time.Hour))

	handler := NewProductInvitationHandler()
	c, w := h1NewJSONContext("POST", "/api/products/1/invitations",
		`{"invitee_email":"invdup@example.com","role":"member"}`)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.CreateInvitation(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
	if body := h1Decode(t, w); body["error"] != "该用户已有待处理的邀请，请勿重复邀请" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1CreateInvitationBadEmail(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductInvitationHandler()
	c, w := h1NewJSONContext("POST", "/api/products/1/invitations",
		`{"invitee_email":"not-an-email","role":"member"}`)
	h1SetParams(c, "id", "1")
	c.Set("user_id", uint(1))
	handler.CreateInvitation(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1CreateInvitationBadProductID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductInvitationHandler()
	c, w := h1NewJSONContext("POST", "/api/products/x/invitations",
		`{"invitee_email":"a@b.com","role":"member"}`)
	h1SetParams(c, "id", "x")
	c.Set("user_id", uint(1))
	handler.CreateInvitation(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1CreateInvitationUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductInvitationHandler()
	c, w := h1NewJSONContext("POST", "/api/products/1/invitations",
		`{"invitee_email":"a@b.com","role":"member"}`)
	h1SetParams(c, "id", "1")
	handler.CreateInvitation(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1CreateInvitationDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "invowner7", "invowner7@example.com")
	product := h1CreateProduct(t, db, owner, "invprod7")
	h1DropTable(t, db, "product_invitations")

	handler := NewProductInvitationHandler()
	c, w := h1NewJSONContext("POST", "/api/products/1/invitations",
		`{"invitee_email":"invowner7@example.com","role":"member"}`)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.CreateInvitation(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

// ---------- GetInvitationByUUID ----------

func TestH1GetInvitationByUUID(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "guowner", "guowner@example.com")
	product := h1CreateProduct(t, db, owner, "guprod")
	inv := h1CreateInvitation(t, db, product, owner, "gu@example.com", models.InvitationStatusPending, time.Now().Add(time.Hour))

	handler := NewProductInvitationHandler()
	c, w := h1NewContext("GET", "/api/invitations/uuid", nil)
	h1SetParams(c, "uuid", inv.UUID)
	// 邀请者本人属于相关方，可以查看。
	h1SetUser(c, owner)
	handler.GetInvitationByUUID(c)

	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	invObj, _ := body["invitation"].(map[string]interface{})
	if invObj["uuid"] != inv.UUID {
		t.Fatalf("unexpected invitation: %v", invObj)
	}
}

func TestH1GetInvitationByUUIDNotFound(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductInvitationHandler()
	c, w := h1NewContext("GET", "/api/invitations/uuid", nil)
	h1SetParams(c, "uuid", "nonexistent")
	c.Set("user_id", uint(1))
	handler.GetInvitationByUUID(c)
	h1ExpectStatus(t, w, http.StatusNotFound)
}

func TestH1GetInvitationByUUIDEmpty(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductInvitationHandler()
	c, w := h1NewContext("GET", "/api/invitations/", nil)
	h1SetParams(c, "uuid", "")
	c.Set("user_id", uint(1))
	handler.GetInvitationByUUID(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

// 未登录不能读邀请（邀请含被邀请者邮箱等隐私信息）。
func TestH1GetInvitationByUUIDUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductInvitationHandler()
	c, w := h1NewContext("GET", "/api/invitations/uuid", nil)
	h1SetParams(c, "uuid", "whatever")
	handler.GetInvitationByUUID(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

// 与邀请无关的第三方不能读邀请详情。
func TestH1GetInvitationByUUIDUnrelatedUser(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "guowner2", "guowner2@example.com")
	product := h1CreateProduct(t, db, owner, "guprod2")
	inv := h1CreateInvitation(t, db, product, owner, "target@example.com", models.InvitationStatusPending, time.Now().Add(time.Hour))
	outsider := h1CreateUser(t, db, "stranger", "stranger@example.com")

	handler := NewProductInvitationHandler()
	c, w := h1NewContext("GET", "/api/invitations/uuid", nil)
	h1SetParams(c, "uuid", inv.UUID)
	h1SetUser(c, outsider)
	handler.GetInvitationByUUID(c)
	h1ExpectStatus(t, w, http.StatusForbidden)
}

// ---------- AcceptInvitation ----------

func TestH1AcceptInvitationSuccess(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "acowner", "acowner@example.com")
	invitee := h1CreateUser(t, db, "acinvitee", "acinvitee@example.com")
	product := h1CreateProduct(t, db, owner, "acprod")
	inv := h1CreateInvitation(t, db, product, owner, "acinvitee@example.com", models.InvitationStatusPending, time.Now().Add(time.Hour))

	handler := NewProductInvitationHandler()
	c, w := h1NewContext("POST", "/api/invitations/uuid/accept", nil)
	h1SetParams(c, "uuid", inv.UUID)
	h1SetUser(c, invitee)
	handler.AcceptInvitation(c)

	h1ExpectStatus(t, w, http.StatusOK)

	var member models.ProductMember
	if err := db.Where("product_id = ? AND user_id = ?", product.ID, invitee.ID).First(&member).Error; err != nil {
		t.Fatalf("member not added: %v", err)
	}

	var updated models.ProductInvitation
	if err := db.First(&updated, inv.ID).Error; err != nil {
		t.Fatalf("query inv: %v", err)
	}
	if updated.Status != models.InvitationStatusAccepted {
		t.Fatalf("expected accepted, got %s", updated.Status)
	}
}

func TestH1AcceptInvitationEmailMismatch(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "acowner2", "acowner2@example.com")
	other := h1CreateUser(t, db, "acother", "acother@example.com")
	product := h1CreateProduct(t, db, owner, "acprod2")
	inv := h1CreateInvitation(t, db, product, owner, "someoneelse@example.com", models.InvitationStatusPending, time.Now().Add(time.Hour))

	handler := NewProductInvitationHandler()
	c, w := h1NewContext("POST", "/api/invitations/uuid/accept", nil)
	h1SetParams(c, "uuid", inv.UUID)
	h1SetUser(c, other)
	handler.AcceptInvitation(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
	if body := h1Decode(t, w); body["error"] != "email does not match invitation" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1AcceptInvitationExpired(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "acowner3", "acowner3@example.com")
	invitee := h1CreateUser(t, db, "acinvitee3", "acinvitee3@example.com")
	product := h1CreateProduct(t, db, owner, "acprod3")
	inv := h1CreateInvitation(t, db, product, owner, "acinvitee3@example.com", models.InvitationStatusPending, time.Now().Add(-time.Hour))

	handler := NewProductInvitationHandler()
	c, w := h1NewContext("POST", "/api/invitations/uuid/accept", nil)
	h1SetParams(c, "uuid", inv.UUID)
	h1SetUser(c, invitee)
	handler.AcceptInvitation(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
	if body := h1Decode(t, w); body["error"] != "invitation has expired" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1AcceptInvitationNotFound(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "acnouser", "acnouser@example.com")
	handler := NewProductInvitationHandler()
	c, w := h1NewContext("POST", "/api/invitations/uuid/accept", nil)
	h1SetParams(c, "uuid", "missing-uuid")
	h1SetUser(c, user)
	handler.AcceptInvitation(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1AcceptInvitationEmptyUUID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductInvitationHandler()
	c, w := h1NewContext("POST", "/api/invitations//accept", nil)
	h1SetParams(c, "uuid", "")
	c.Set("user_id", uint(1))
	handler.AcceptInvitation(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1AcceptInvitationUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductInvitationHandler()
	c, w := h1NewContext("POST", "/api/invitations/uuid/accept", nil)
	h1SetParams(c, "uuid", "u")
	handler.AcceptInvitation(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

// ---------- RejectInvitation ----------

func TestH1RejectInvitationSuccess(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "rejowner", "rejowner@example.com")
	invitee := h1CreateUser(t, db, "rejinvitee", "rejinvitee@example.com")
	product := h1CreateProduct(t, db, owner, "rejprod")
	inv := h1CreateInvitation(t, db, product, owner, "rejinvitee@example.com", models.InvitationStatusPending, time.Now().Add(time.Hour))

	handler := NewProductInvitationHandler()
	c, w := h1NewContext("POST", "/api/invitations/uuid/reject", nil)
	h1SetParams(c, "uuid", inv.UUID)
	h1SetUser(c, invitee)
	handler.RejectInvitation(c)
	h1ExpectStatus(t, w, http.StatusOK)

	var updated models.ProductInvitation
	if err := db.First(&updated, inv.ID).Error; err != nil {
		t.Fatalf("query: %v", err)
	}
	if updated.Status != models.InvitationStatusRejected {
		t.Fatalf("expected rejected, got %s", updated.Status)
	}
}

func TestH1RejectInvitationEmailMismatch(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "rejowner2", "rejowner2@example.com")
	other := h1CreateUser(t, db, "rejother", "rejother@example.com")
	product := h1CreateProduct(t, db, owner, "rejprod2")
	inv := h1CreateInvitation(t, db, product, owner, "rejother2@example.com", models.InvitationStatusPending, time.Now().Add(time.Hour))

	handler := NewProductInvitationHandler()
	c, w := h1NewContext("POST", "/api/invitations/uuid/reject", nil)
	h1SetParams(c, "uuid", inv.UUID)
	h1SetUser(c, other)
	handler.RejectInvitation(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1RejectInvitationAlreadyAccepted(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "rejowner3", "rejowner3@example.com")
	invitee := h1CreateUser(t, db, "rejinvitee3", "rejinvitee3@example.com")
	product := h1CreateProduct(t, db, owner, "rejprod3")
	inv := h1CreateInvitation(t, db, product, owner, "rejinvitee3@example.com", models.InvitationStatusAccepted, time.Now().Add(time.Hour))

	handler := NewProductInvitationHandler()
	c, w := h1NewContext("POST", "/api/invitations/uuid/reject", nil)
	h1SetParams(c, "uuid", inv.UUID)
	h1SetUser(c, invitee)
	handler.RejectInvitation(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1RejectInvitationEmptyUUID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductInvitationHandler()
	c, w := h1NewContext("POST", "/api/invitations//reject", nil)
	h1SetParams(c, "uuid", "")
	c.Set("user_id", uint(1))
	handler.RejectInvitation(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1RejectInvitationUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductInvitationHandler()
	c, w := h1NewContext("POST", "/api/invitations/uuid/reject", nil)
	h1SetParams(c, "uuid", "u")
	handler.RejectInvitation(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

// ---------- CancelInvitation ----------

func TestH1CancelInvitationSuccess(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "canowner", "canowner@example.com")
	h1CreateUser(t, db, "caninvitee", "caninvitee@example.com")
	product := h1CreateProduct(t, db, owner, "canprod")
	inv := h1CreateInvitation(t, db, product, owner, "caninvitee@example.com", models.InvitationStatusPending, time.Now().Add(time.Hour))

	handler := NewProductInvitationHandler()
	c, w := h1NewContext("DELETE", "/api/invitations/1", nil)
	h1SetParams(c, "invitation_id", strconv.FormatUint(uint64(inv.ID), 10))
	h1SetUser(c, owner)
	handler.CancelInvitation(c)
	h1ExpectStatus(t, w, http.StatusOK)

	var updated models.ProductInvitation
	if err := db.First(&updated, inv.ID).Error; err != nil {
		t.Fatalf("query: %v", err)
	}
	if updated.Status != models.InvitationStatusCanceled {
		t.Fatalf("expected canceled, got %s", updated.Status)
	}
}

func TestH1CancelInvitationPermissionDenied(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "canowner2", "canowner2@example.com")
	other := h1CreateUser(t, db, "canother", "canother@example.com")
	product := h1CreateProduct(t, db, owner, "canprod2")
	inv := h1CreateInvitation(t, db, product, owner, "caninvitee2@example.com", models.InvitationStatusPending, time.Now().Add(time.Hour))

	handler := NewProductInvitationHandler()
	c, w := h1NewContext("DELETE", "/api/invitations/1", nil)
	h1SetParams(c, "invitation_id", strconv.FormatUint(uint64(inv.ID), 10))
	h1SetUser(c, other)
	handler.CancelInvitation(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
	if body := h1Decode(t, w); body["error"] != "permission denied" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1CancelInvitationBadID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductInvitationHandler()
	c, w := h1NewContext("DELETE", "/api/invitations/x", nil)
	h1SetParams(c, "invitation_id", "x")
	c.Set("user_id", uint(1))
	handler.CancelInvitation(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1CancelInvitationNotFound(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductInvitationHandler()
	c, w := h1NewContext("DELETE", "/api/invitations/9999", nil)
	h1SetParams(c, "invitation_id", "9999")
	c.Set("user_id", uint(1))
	handler.CancelInvitation(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1CancelInvitationUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductInvitationHandler()
	c, w := h1NewContext("DELETE", "/api/invitations/1", nil)
	h1SetParams(c, "invitation_id", "1")
	handler.CancelInvitation(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

// ---------- GetProductInvitations ----------

func TestH1GetProductInvitationsSuccess(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "gpiowner", "gpiowner@example.com")
	h1CreateUser(t, db, "gpiinvitee", "gpiinvitee@example.com")
	product := h1CreateProduct(t, db, owner, "gpiprod")
	h1CreateInvitation(t, db, product, owner, "gpiinvitee@example.com", models.InvitationStatusPending, time.Now().Add(time.Hour))

	handler := NewProductInvitationHandler()
	c, w := h1NewContext("GET", "/api/products/1/invitations", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.GetProductInvitations(c)
	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	invitations, _ := body["invitations"].([]interface{})
	if len(invitations) != 1 {
		t.Fatalf("expected 1 invitation, got %d", len(invitations))
	}
}

func TestH1GetProductInvitationsPermissionDenied(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "gpiowner2", "gpiowner2@example.com")
	other := h1CreateUser(t, db, "gpiother", "gpiother@example.com")
	product := h1CreateProduct(t, db, owner, "gpiprod2")

	handler := NewProductInvitationHandler()
	c, w := h1NewContext("GET", "/api/products/1/invitations", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, other)
	handler.GetProductInvitations(c)
	h1ExpectStatus(t, w, http.StatusForbidden)
}

func TestH1GetProductInvitationsBadID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductInvitationHandler()
	c, w := h1NewContext("GET", "/api/products/x/invitations", nil)
	h1SetParams(c, "id", "x")
	c.Set("user_id", uint(1))
	handler.GetProductInvitations(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1GetProductInvitationsUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductInvitationHandler()
	c, w := h1NewContext("GET", "/api/products/1/invitations", nil)
	h1SetParams(c, "id", "1")
	handler.GetProductInvitations(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1GetProductInvitationsDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "gpiowner3", "gpiowner3@example.com")
	product := h1CreateProduct(t, db, owner, "gpiprod3")
	h1DropTable(t, db, "product_invitations")

	handler := NewProductInvitationHandler()
	c, w := h1NewContext("GET", "/api/products/1/invitations", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.GetProductInvitations(c)
	h1ExpectStatus(t, w, http.StatusForbidden)
}
