package handlers

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// ---------- CreateProduct ----------

func TestH1CreateProduct(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "produser", "produser@example.com")

	handler := NewProductHandler()
	c, w := h1NewJSONContext("POST", "/api/products", `{"name":"New Product","description":"desc"}`)
	h1SetUser(c, user)
	handler.CreateProduct(c)

	h1ExpectStatus(t, w, http.StatusCreated)
	body := h1Decode(t, w)
	prodObj, _ := body["product"].(map[string]interface{})
	if prodObj["name"] != "New Product" {
		t.Fatalf("unexpected product: %v", prodObj)
	}
	if prodObj["owner_id"].(float64) != float64(user.ID) {
		t.Fatalf("unexpected owner: %v", prodObj)
	}
	if prodObj["webhook_token"].(string) == "" {
		t.Fatalf("expected webhook token generated")
	}
}

func TestH1CreateProductWithGithubRepo(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "prodgh", "prodgh@example.com")

	handler := NewProductHandler()
	c, w := h1NewJSONContext("POST", "/api/products",
		`{"name":"GH Product","github_repo":"https://github.com/owner/repo"}`)
	h1SetUser(c, user)
	handler.CreateProduct(c)
	h1ExpectStatus(t, w, http.StatusCreated)

	var metrics []models.Metric
	if err := db.Where("type IN ?", []string{"github_star", "github_fork", "github_issue", "github_pr"}).
		Find(&metrics).Error; err != nil {
		t.Fatalf("query metrics: %v", err)
	}
	if len(metrics) != 4 {
		t.Fatalf("expected 4 github metrics created, got %d", len(metrics))
	}
}

func TestH1CreateProductBadJSON(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductHandler()
	c, w := h1NewJSONContext("POST", "/api/products", `{`)
	c.Set("user_id", uint(1))
	handler.CreateProduct(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1CreateProductUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductHandler()
	c, w := h1NewJSONContext("POST", "/api/products", `{"name":"x"}`)
	handler.CreateProduct(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1CreateProductDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	h1DropTable(t, db, "products")
	handler := NewProductHandler()
	c, w := h1NewJSONContext("POST", "/api/products", `{"name":"x"}`)
	c.Set("user_id", uint(1))
	handler.CreateProduct(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- GetUserProducts ----------

func TestH1GetUserProducts(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "gpowner", "gpowner@example.com")
	product := h1CreateProduct(t, db, owner, "gp")
	// 缓存仓库数据，触发 getCachedGitHubStars 找到记录分支
	if err := db.Model(&models.Product{}).Where("id = ?", product.ID).
		Update("github_repo", "https://github.com/owner/repo").Error; err != nil {
		t.Fatalf("update: %v", err)
	}
	cache := models.GitHubRepo{Owner: "owner", Name: "repo", FullName: "owner/repo", Stars: 42}
	if err := db.Create(&cache).Error; err != nil {
		t.Fatalf("create cache: %v", err)
	}

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products", nil)
	h1SetUser(c, owner)
	handler.GetUserProducts(c)

	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	products, _ := body["products"].([]interface{})
	if len(products) != 1 {
		t.Fatalf("expected 1 product, got %d", len(products))
	}
	prodMap, _ := products[0].(map[string]interface{})
	if prodMap["github_stars"].(float64) != 42 {
		t.Fatalf("expected cached stars 42, got %v", prodMap["github_stars"])
	}
}

func TestH1GetUserProductsNoCache(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "gpowner2", "gpowner2@example.com")
	product := h1CreateProduct(t, db, owner, "gp2")
	if err := db.Model(&models.Product{}).Where("id = ?", product.ID).
		Update("github_repo", "https://github.com/owner2/repo2").Error; err != nil {
		t.Fatalf("update: %v", err)
	}

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products", nil)
	h1SetUser(c, owner)
	handler.GetUserProducts(c)
	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	products, _ := body["products"].([]interface{})
	prodMap, _ := products[0].(map[string]interface{})
	if prodMap["github_stars"].(float64) != 0 {
		t.Fatalf("expected 0 stars, got %v", prodMap["github_stars"])
	}
}

func TestH1GetUserProductsUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products", nil)
	handler.GetUserProducts(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1GetUserProductsDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	h1DropTable(t, db, "products")
	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products", nil)
	c.Set("user_id", uint(1))
	handler.GetUserProducts(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- GetProduct ----------

func TestH1GetProductOwner(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "gpo", "gpo@example.com")
	product := h1CreateProduct(t, db, owner, "gpownerprod")
	metric := models.Metric{ProductID: product.ID, Name: "m", Type: "custom"}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	report := models.MetricReport{MetricID: metric.ID, ProductID: product.ID, UserID: owner.ID, Value: 10}
	if err := db.Create(&report).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/1", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.GetProduct(c)

	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	prodObj, _ := body["product"].(map[string]interface{})
	metrics, _ := prodObj["metrics"].([]interface{})
	if len(metrics) != 1 {
		t.Fatalf("expected 1 metric, got %d", len(metrics))
	}
	metricMap, _ := metrics[0].(map[string]interface{})
	if metricMap["current_value"].(float64) != 10 {
		t.Fatalf("expected current value 10, got %v", metricMap["current_value"])
	}
}

func TestH1GetProductAdmin(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "gpoadmower", "gpoadmower@example.com")
	admin := h1CreateUser(t, db, "gpoadmin", "gpoadmin@example.com")
	if err := db.Model(&models.User{}).Where("id = ?", admin.ID).Update("is_admin", true).Error; err != nil {
		t.Fatalf("set admin: %v", err)
	}
	product := h1CreateProduct(t, db, owner, "gpadminprod")

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/1", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	admin.IsAdmin = true
	h1SetUser(c, admin)
	handler.GetProduct(c)
	h1ExpectStatus(t, w, http.StatusOK)
}

func TestH1GetProductMember(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "gpmowner", "gpmowner@example.com")
	member := h1CreateUser(t, db, "gpmember", "gpmember@example.com")
	product := h1CreateProduct(t, db, owner, "gpmemberprod")
	h1AddMember(t, db, product.ID, member.ID)

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/1", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, member)
	handler.GetProduct(c)
	h1ExpectStatus(t, w, http.StatusOK)
}

func TestH1GetProductForbidden(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "gpfowner", "gpfowner@example.com")
	other := h1CreateUser(t, db, "gpother", "gpother@example.com")
	product := h1CreateProduct(t, db, owner, "gpfprod")

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/1", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, other)
	handler.GetProduct(c)
	h1ExpectStatus(t, w, http.StatusForbidden)
}

func TestH1GetProductBadID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/x", nil)
	h1SetParams(c, "id", "x")
	c.Set("user_id", uint(1))
	handler.GetProduct(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1GetProductUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/1", nil)
	h1SetParams(c, "id", "1")
	handler.GetProduct(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1GetProductMissingUserContext(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "gpmu", "gpmu@example.com")
	product := h1CreateProduct(t, db, owner, "gpmuprod")

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/1", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	c.Set("user_id", owner.ID)
	handler.GetProduct(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1GetProductBadUserType(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "gpbty", "gpbty@example.com")
	product := h1CreateProduct(t, db, owner, "gpbtyprod")

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/1", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	c.Set("user_id", owner.ID)
	c.Set("user", "not-a-user")
	handler.GetProduct(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH1GetProductNotFound(t *testing.T) {
	db := setupTestDBForH1(t)
	// 让权限检查通过但产品实际不存在：owner 判断按产品行，产品不存在则 IsUserProductOwner 为 false，
	// 因此改用管理员绕过权限检查。
	admin := h1CreateUser(t, db, "gpadmin2", "gpadmin2@example.com")
	if err := db.Model(&models.User{}).Where("id = ?", admin.ID).Update("is_admin", true).Error; err != nil {
		t.Fatalf("set admin: %v", err)
	}
	admin.IsAdmin = true

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/999", nil)
	h1SetParams(c, "id", "999")
	h1SetUser(c, admin)
	handler.GetProduct(c)
	h1ExpectStatus(t, w, http.StatusNotFound)
}

// ---------- UpdateProduct ----------

func TestH1UpdateProductSuccess(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "upowner", "upowner@example.com")
	product := h1CreateProduct(t, db, owner, "upprod")

	handler := NewProductHandler()
	c, w := h1NewJSONContext("PUT", "/api/products/1",
		`{"name":"Updated","description":"new desc","github_repo":"https://github.com/o/r","homepage_url":"https://x"}`)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.UpdateProduct(c)

	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	prodObj, _ := body["product"].(map[string]interface{})
	if prodObj["name"] != "Updated" {
		t.Fatalf("unexpected: %v", prodObj)
	}
}

func TestH1UpdateProductNotOwner(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "upowner2", "upowner2@example.com")
	other := h1CreateUser(t, db, "upother", "upother@example.com")
	product := h1CreateProduct(t, db, owner, "upprod2")

	handler := NewProductHandler()
	c, w := h1NewJSONContext("PUT", "/api/products/1", `{"name":"Hacked"}`)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, other)
	handler.UpdateProduct(c)
	h1ExpectStatus(t, w, http.StatusForbidden)
}

func TestH1UpdateProductBadID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductHandler()
	c, w := h1NewJSONContext("PUT", "/api/products/x", `{}`)
	h1SetParams(c, "id", "x")
	c.Set("user_id", uint(1))
	handler.UpdateProduct(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1UpdateProductBadJSON(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "upowner3", "upowner3@example.com")
	product := h1CreateProduct(t, db, owner, "upprod3")

	handler := NewProductHandler()
	c, w := h1NewJSONContext("PUT", "/api/products/1", `{`)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.UpdateProduct(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1UpdateProductUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductHandler()
	c, w := h1NewJSONContext("PUT", "/api/products/1", `{}`)
	h1SetParams(c, "id", "1")
	handler.UpdateProduct(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1UpdateProductPermissionCheckError(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "upowner4", "upowner4@example.com")
	product := h1CreateProduct(t, db, owner, "upprod4")
	// products 表被删后 IsUserProductOwner 查询失败并返回 false，handler 按无权限处理。
	if err := db.Exec("DROP TABLE products").Error; err != nil {
		t.Fatalf("drop: %v", err)
	}

	handler := NewProductHandler()
	c, w := h1NewJSONContext("PUT", "/api/products/1", `{"name":"y"}`)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.UpdateProduct(c)
	h1ExpectStatus(t, w, http.StatusForbidden)
}

// ---------- AddMember ----------

func TestH1AddMemberSuccess(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "amowner", "amowner@example.com")
	invitee := h1CreateUser(t, db, "aminvitee", "aminvitee@example.com")
	product := h1CreateProduct(t, db, owner, "amprod")

	handler := NewProductHandler()
	c, w := h1NewJSONContext("POST", "/api/products/1/members",
		`{"user_id":`+strconv.FormatUint(uint64(invitee.ID), 10)+`,"role":"member"}`)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.AddMember(c)
	h1ExpectStatus(t, w, http.StatusOK)

	var count int64
	if err := db.Model(&models.ProductMember{}).
		Where("product_id = ? AND user_id = ?", product.ID, invitee.ID).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected member added")
	}
}

func TestH1AddMemberNotOwner(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "amowner2", "amowner2@example.com")
	other := h1CreateUser(t, db, "amother", "amother@example.com")
	product := h1CreateProduct(t, db, owner, "amprod2")

	handler := NewProductHandler()
	c, w := h1NewJSONContext("POST", "/api/products/1/members", `{"user_id":2,"role":"member"}`)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, other)
	handler.AddMember(c)
	h1ExpectStatus(t, w, http.StatusForbidden)
}

func TestH1AddMemberDuplicate(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "amowner3", "amowner3@example.com")
	member := h1CreateUser(t, db, "amdup", "amdup@example.com")
	product := h1CreateProduct(t, db, owner, "amprod3")
	h1AddMember(t, db, product.ID, member.ID)

	handler := NewProductHandler()
	c, w := h1NewJSONContext("POST", "/api/products/1/members",
		`{"user_id":`+strconv.FormatUint(uint64(member.ID), 10)+`,"role":"member"}`)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.AddMember(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH1AddMemberBadID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductHandler()
	c, w := h1NewJSONContext("POST", "/api/products/x/members", `{"user_id":1}`)
	h1SetParams(c, "id", "x")
	c.Set("user_id", uint(1))
	handler.AddMember(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1AddMemberBadJSON(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "amowner4", "amowner4@example.com")
	product := h1CreateProduct(t, db, owner, "amprod4")

	handler := NewProductHandler()
	c, w := h1NewJSONContext("POST", "/api/products/1/members", `{`)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.AddMember(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1AddMemberUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductHandler()
	c, w := h1NewJSONContext("POST", "/api/products/1/members", `{}`)
	h1SetParams(c, "id", "1")
	handler.AddMember(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

// ---------- RemoveMember ----------

func TestH1RemoveMemberSuccess(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "rmowner", "rmowner@example.com")
	member := h1CreateUser(t, db, "rmmember", "rmmember@example.com")
	product := h1CreateProduct(t, db, owner, "rmprod")
	h1AddMember(t, db, product.ID, member.ID)

	handler := NewProductHandler()
	c, w := h1NewContext("DELETE", "/api/products/1/members/2", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10),
		"member_id", strconv.FormatUint(uint64(member.ID), 10))
	h1SetUser(c, owner)
	handler.RemoveMember(c)
	h1ExpectStatus(t, w, http.StatusOK)

	var count int64
	if err := db.Model(&models.ProductMember{}).
		Where("product_id = ? AND user_id = ?", product.ID, member.ID).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected member removed")
	}
}

func TestH1RemoveMemberNotOwner(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "rmowner2", "rmowner2@example.com")
	other := h1CreateUser(t, db, "rmother", "rmother@example.com")
	product := h1CreateProduct(t, db, owner, "rmprod2")

	handler := NewProductHandler()
	c, w := h1NewContext("DELETE", "/api/products/1/members/1", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10), "member_id", "1")
	h1SetUser(c, other)
	handler.RemoveMember(c)
	h1ExpectStatus(t, w, http.StatusForbidden)
}

func TestH1RemoveMemberBadProductID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductHandler()
	c, w := h1NewContext("DELETE", "/api/products/x/members/1", nil)
	h1SetParams(c, "id", "x", "member_id", "1")
	c.Set("user_id", uint(1))
	handler.RemoveMember(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1RemoveMemberBadMemberID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductHandler()
	c, w := h1NewContext("DELETE", "/api/products/1/members/x", nil)
	h1SetParams(c, "id", "1", "member_id", "x")
	c.Set("user_id", uint(1))
	handler.RemoveMember(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1RemoveMemberUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductHandler()
	c, w := h1NewContext("DELETE", "/api/products/1/members/2", nil)
	h1SetParams(c, "id", "1", "member_id", "2")
	handler.RemoveMember(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1RemoveMemberDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "rmowner3", "rmowner3@example.com")
	product := h1CreateProduct(t, db, owner, "rmprod3")
	h1DropTable(t, db, "product_members")

	handler := NewProductHandler()
	c, w := h1NewContext("DELETE", "/api/products/1/members/2", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10), "member_id", "2")
	h1SetUser(c, owner)
	handler.RemoveMember(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- GetProductMembers ----------

func TestH1GetProductMembers(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "gmowner", "gmowner@example.com")
	member := h1CreateUser(t, db, "gmmember", "gmmember@example.com")
	product := h1CreateProduct(t, db, owner, "gmprod")
	h1AddMember(t, db, product.ID, member.ID)

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/1/members", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.GetProductMembers(c)
	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	members, _ := body["members"].([]interface{})
	if len(members) != 1 {
		t.Fatalf("expected 1 member, got %d", len(members))
	}
}

func TestH1GetProductMembersAsMember(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "gmowner2", "gmowner2@example.com")
	member := h1CreateUser(t, db, "gmmember2", "gmmember2@example.com")
	product := h1CreateProduct(t, db, owner, "gmprod2")
	h1AddMember(t, db, product.ID, member.ID)

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/1/members", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, member)
	handler.GetProductMembers(c)
	h1ExpectStatus(t, w, http.StatusOK)
}

func TestH1GetProductMembersPermissionDenied(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "gmowner3", "gmowner3@example.com")
	other := h1CreateUser(t, db, "gmother", "gmother@example.com")
	product := h1CreateProduct(t, db, owner, "gmprod3")

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/1/members", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, other)
	handler.GetProductMembers(c)
	h1ExpectStatus(t, w, http.StatusForbidden)
}

func TestH1GetProductMembersBadID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/x/members", nil)
	h1SetParams(c, "id", "x")
	c.Set("user_id", uint(1))
	handler.GetProductMembers(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1GetProductMembersUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/1/members", nil)
	h1SetParams(c, "id", "1")
	handler.GetProductMembers(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1GetProductMembersDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "gmowner4", "gmowner4@example.com")
	product := h1CreateProduct(t, db, owner, "gmprod4")
	member := h1CreateUser(t, db, "gmmember4", "gmmember4@example.com")
	h1AddMember(t, db, product.ID, member.ID)
	// 删除 member 表会让 owner/member 校验 false -> 403；改删 product_members 让列表查询报错的同时
	// IsUserProductOwner 为 true（因为只看 products 表）。
	if err := db.Exec("DROP TABLE product_members").Error; err != nil {
		t.Fatalf("drop: %v", err)
	}

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/1/members", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.GetProductMembers(c)
	// IsUserProductMember 查询报错被 Count 吞掉返回 0，但 IsUserProductOwner 为 true，所以进入列表查询，
	// 列表查询因表不存在返回错误 -> 500。
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- DeleteProduct ----------

func TestH1DeleteProductSuccess(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "delowner", "delowner@example.com")
	product := h1CreateProduct(t, db, owner, "delprod")
	metric := models.Metric{ProductID: product.ID, Name: "m", Type: "custom"}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}

	handler := NewProductHandler()
	c, w := h1NewContext("DELETE", "/api/products/1", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.DeleteProduct(c)
	h1ExpectStatus(t, w, http.StatusOK)

	var count int64
	if err := db.Model(&models.Metric{}).Where("product_id = ?", product.ID).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected metrics deleted")
	}
}

func TestH1DeleteProductNotOwner(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "delowner2", "delowner2@example.com")
	other := h1CreateUser(t, db, "delother", "delother@example.com")
	product := h1CreateProduct(t, db, owner, "delprod2")

	handler := NewProductHandler()
	c, w := h1NewContext("DELETE", "/api/products/1", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, other)
	handler.DeleteProduct(c)
	h1ExpectStatus(t, w, http.StatusForbidden)
}

func TestH1DeleteProductBadID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductHandler()
	c, w := h1NewContext("DELETE", "/api/products/x", nil)
	h1SetParams(c, "id", "x")
	c.Set("user_id", uint(1))
	handler.DeleteProduct(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1DeleteProductUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductHandler()
	c, w := h1NewContext("DELETE", "/api/products/1", nil)
	h1SetParams(c, "id", "1")
	handler.DeleteProduct(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

func TestH1DeleteProductDBError(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "delowner3", "delowner3@example.com")
	product := h1CreateProduct(t, db, owner, "delprod3")
	h1DropTable(t, db, "metrics")

	handler := NewProductHandler()
	c, w := h1NewContext("DELETE", "/api/products/1", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.DeleteProduct(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- GetWebhookURL ----------

func TestH1GetWebhookURL(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "whowner", "whowner@example.com")
	product := h1CreateProduct(t, db, owner, "whprod")

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/1/webhook-url", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	c.Request.Header.Set("X-Forwarded-Proto", "https")
	c.Request.Header.Set("X-Forwarded-Host", "api.example.com")
	handler.GetWebhookURL(c)

	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	if !strings.Contains(body["webhook_url"].(string), "https://api.example.com/api/webhooks/github/") {
		t.Fatalf("unexpected webhook url: %v", body)
	}
	if body["webhook_token"] != product.WebhookToken {
		t.Fatalf("unexpected token: %v", body)
	}
}

func TestH1GetWebhookURLFrontendHeader(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "whowner2", "whowner2@example.com")
	product := h1CreateProduct(t, db, owner, "whprod2")

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/1/webhook-url", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	c.Request.Header.Set("X-Frontend-URL", "http://frontend.local")
	handler.GetWebhookURL(c)
	h1ExpectStatus(t, w, http.StatusOK)
	body := h1Decode(t, w)
	if !strings.HasPrefix(body["webhook_url"].(string), "http://frontend.local/api/webhooks/github/") {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1GetWebhookURLNotMember(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "whowner3", "whowner3@example.com")
	other := h1CreateUser(t, db, "whother", "whother@example.com")
	product := h1CreateProduct(t, db, owner, "whprod3")

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/1/webhook-url", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, other)
	handler.GetWebhookURL(c)
	h1ExpectStatus(t, w, http.StatusForbidden)
}

func TestH1GetWebhookURLNotFound(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "whowner4", "whowner4@example.com")
	product := h1CreateProduct(t, db, owner, "whprod4")
	// 先确认 owner 有权限，再删除产品后查询 -> NotFound
	h1DropTable(t, db, "products")

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/1/webhook-url", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.GetWebhookURL(c)
	// 产品表不存在时，IsUserProductMember/Owner 都返回 false -> 403
	h1ExpectStatus(t, w, http.StatusForbidden)
}

func TestH1GetWebhookURLBadID(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/x/webhook-url", nil)
	h1SetParams(c, "id", "x")
	c.Set("user_id", uint(1))
	handler.GetWebhookURL(c)
	h1ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH1GetWebhookURLUnauthenticated(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/1/webhook-url", nil)
	h1SetParams(c, "id", "1")
	handler.GetWebhookURL(c)
	h1ExpectStatus(t, w, http.StatusUnauthorized)
}

// ---------- 辅助：getBaseURL / getCachedGitHubStars / addCurrentValuesToProduct ----------

func TestH1GetBaseURL(t *testing.T) {
	setupTestDBForH1(t)
	c, _ := h1NewContext("GET", "http://host.local/x", nil)
	c.Request.Host = "host.local"
	if got := getBaseURL(c); got != "http://host.local" {
		t.Fatalf("unexpected base url: %q", got)
	}
}

func TestH1GetCachedGitHubStarsInvalidFormat(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductHandler()
	if stars := handler.getCachedGitHubStars("owner-only"); stars != -1 {
		t.Fatalf("expected -1, got %d", stars)
	}
}

func TestH1GetCachedGitHubStarsCacheHit(t *testing.T) {
	db := setupTestDBForH1(t)
	cache := models.GitHubRepo{Owner: "o", Name: "r", FullName: "o/r", Stars: 7}
	if err := db.Create(&cache).Error; err != nil {
		t.Fatalf("create cache: %v", err)
	}
	handler := NewProductHandler()
	if stars := handler.getCachedGitHubStars("github.com/o/r"); stars != 7 {
		t.Fatalf("expected 7, got %d", stars)
	}
}

func TestH1AddCurrentValuesToProductNoMetrics(t *testing.T) {
	setupTestDBForH1(t)
	handler := NewProductHandler()
	product := &models.Product{ID: 1, Name: "p"}
	out := handler.addCurrentValuesToProduct(product)
	metrics, _ := out["metrics"].([]interface{})
	if len(metrics) != 0 {
		t.Fatalf("expected empty metrics, got %v", out)
	}
}

func TestH1GetUserProductsBadRepoURL(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "gpbbo", "gpbbo@example.com")
	product := h1CreateProduct(t, db, owner, "gpbbo")
	if err := db.Model(&models.Product{}).Where("id = ?", product.ID).
		Update("github_repo", "invalid").Error; err != nil {
		t.Fatalf("update: %v", err)
	}

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products", nil)
	h1SetUser(c, owner)
	handler.GetUserProducts(c)
	h1ExpectStatus(t, w, http.StatusOK)
	products, _ := h1Decode(t, w)["products"].([]interface{})
	prodMap, _ := products[0].(map[string]interface{})
	if prodMap["github_stars"].(float64) != 0 {
		t.Fatalf("expected 0, got %v", prodMap["github_stars"])
	}
}

// ---------- 补充：错误分支 ----------

func TestH1GetUserProductsNoRepo(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "gpnoerepo", "gpnoerepo@example.com")
	h1CreateProduct(t, db, owner, "gpnoerepo")

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products", nil)
	h1SetUser(c, owner)
	handler.GetUserProducts(c)
	h1ExpectStatus(t, w, http.StatusOK)
	products, _ := h1Decode(t, w)["products"].([]interface{})
	prodMap, _ := products[0].(map[string]interface{})
	if prodMap["github_stars"].(float64) != 0 {
		t.Fatalf("expected 0, got %v", prodMap["github_stars"])
	}
}

func TestH1UpdateProductDBErrorOnUpdate(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "updbo", "updbo@example.com")
	product := h1CreateProduct(t, db, owner, "updbo")
	// 用触发器在 UPDATE 时抛错，命中 Update 失败分支。
	if err := db.Exec(`CREATE TRIGGER up_fail BEFORE UPDATE ON products BEGIN SELECT RAISE(ABORT, 'boom'); END;`).Error; err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	handler := NewProductHandler()
	c, w := h1NewJSONContext("PUT", "/api/products/1", `{"name":"x"}`)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.UpdateProduct(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
	if body := h1Decode(t, w); body["error"] != "Failed to update product" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1UpdateProductRefetchError(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "uprf", "uprf@example.com")
	product := h1CreateProduct(t, db, owner, "uprf")
	// 先让 Update 成功、再让 GetProductByID 失败：用触发器在 UPDATE 成功后删除产品行。
	if err := db.Exec(`CREATE TRIGGER up_delete AFTER UPDATE ON products BEGIN DELETE FROM products WHERE id = NEW.id; END;`).Error; err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	handler := NewProductHandler()
	c, w := h1NewJSONContext("PUT", "/api/products/1", `{"name":"x"}`)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.UpdateProduct(c)
	h1ExpectStatus(t, w, http.StatusInternalServerError)
	if body := h1Decode(t, w); body["error"] != "Failed to get updated product" {
		t.Fatalf("unexpected: %v", body)
	}
}

func TestH1CreateProductAddMemberFail(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "addmf", "addmf@example.com")
	// product_members 表缺失 -> AddProductMember 失败，但产品创建成功。
	h1DropTable(t, db, "product_members")

	handler := NewProductHandler()
	c, w := h1NewJSONContext("POST", "/api/products", `{"name":"addmf"}`)
	h1SetUser(c, user)
	handler.CreateProduct(c)
	h1ExpectStatus(t, w, http.StatusCreated)
}

func TestH1CreateProductGithubMetricsFail(t *testing.T) {
	db := setupTestDBForH1(t)
	user := h1CreateUser(t, db, "ghmf", "ghmf@example.com")
	// metrics 表缺失 -> createGitHubMetrics 失败，但产品创建成功。
	h1DropTable(t, db, "metrics")

	handler := NewProductHandler()
	c, w := h1NewJSONContext("POST", "/api/products",
		`{"name":"ghmf","github_repo":"https://github.com/o/r"}`)
	h1SetUser(c, user)
	handler.CreateProduct(c)
	h1ExpectStatus(t, w, http.StatusCreated)
}

func TestH1AddCurrentValuesReportError(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "acv", "acv@example.com")
	product := h1CreateProduct(t, db, owner, "acv")
	metric := models.Metric{ProductID: product.ID, Name: "m", Type: "custom"}
	if err := db.Create(&metric).Error; err != nil {
		t.Fatalf("create metric: %v", err)
	}
	h1DropTable(t, db, "metric_reports")

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/1", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.GetProduct(c)
	h1ExpectStatus(t, w, http.StatusOK)
	prodObj, _ := h1Decode(t, w)["product"].(map[string]interface{})
	metrics, _ := prodObj["metrics"].([]interface{})
	metricMap, _ := metrics[0].(map[string]interface{})
	if metricMap["current_value"].(float64) != 0 {
		t.Fatalf("expected 0, got %v", metricMap["current_value"])
	}
}

func TestH1GetWebhookURLProductNotFound(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "whnf", "whnf@example.com")
	product := h1CreateProduct(t, db, owner, "whnf")
	// 删除产品成员表不影响 owner 权限；随后软删除产品本身，使 GetProductByID 失败。
	if err := db.Delete(&models.Product{}, product.ID).Error; err != nil {
		t.Fatalf("delete: %v", err)
	}

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/1/webhook-url", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.GetWebhookURL(c)
	// 产品已软删除 -> owner 检查 false -> 403（而非 404）。
	h1ExpectStatus(t, w, http.StatusForbidden)
}

// TestH1GetWebhookURLProductNotFoundPreload 让权限校验通过、但 GetProductByID 的 Preload 失败，
// 覆盖 404 分支。
func TestH1GetWebhookURLProductNotFoundPreload(t *testing.T) {
	db := setupTestDBForH1(t)
	owner := h1CreateUser(t, db, "whpl", "whpl@example.com")
	product := h1CreateProduct(t, db, owner, "whpl")
	h1DropTable(t, db, "metrics")

	handler := NewProductHandler()
	c, w := h1NewContext("GET", "/api/products/1/webhook-url", nil)
	h1SetParams(c, "id", strconv.FormatUint(uint64(product.ID), 10))
	h1SetUser(c, owner)
	handler.GetWebhookURL(c)
	h1ExpectStatus(t, w, http.StatusNotFound)
}
