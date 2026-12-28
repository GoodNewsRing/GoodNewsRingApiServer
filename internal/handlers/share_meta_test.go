package handlers

import (
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"net/http"
	"strings"
	"testing"
)

// shmCreateProduct 建一个只有公开字段的产品。
func shmCreateProduct(t *testing.T, name string) models.Product {
	t.Helper()
	db := setupTestDBForH2(t)
	user := h1CreateUser(t, db, "shm-"+name, "shm-"+name+"@example.com")
	product := models.Product{Name: name, OwnerID: user.ID, WebhookToken: "wt-shm-" + name, Description: "让增长被听见"}
	if err := db.Create(&product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}
	return product
}

func shmGetPage(t *testing.T, path string) string {
	t.Helper()
	c, w := h2NewContext(http.MethodGet, path)
	h2SetParams(c, "id", strings.TrimPrefix(path, "/share/"))
	NewShareHandler().GetSharePage(c)
	if w.Code != http.StatusOK {
		t.Fatalf("%s 应返回 200，实际 %d：%s", path, w.Code, w.Body.String())
	}
	body := w.Body.String()
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("分享页必须是 HTML，实际 Content-Type=%q", ct)
	}
	return body
}

// 有基准数据时：og:title 是产品名，og:description 是快照那句结论（不是空话）。
func TestShareMetaHasBaseline(t *testing.T) {
	t.Setenv("FRONTEND_URL", "https://gnr.example.com")
	product := shmCreateProduct(t, "星标仓库")
	body := shmGetPage(t, "/share/"+itoa(product.ID))

	for _, want := range []string{
		`property="og:title"`,
		`property="og:description"`,
		`property="og:image"`,
		`name="twitter:card"`,
		"星标仓库",
		"https://gnr.example.com/api/products/" + itoa(product.ID) + "/share/badge.svg",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("分享页 HTML 缺少 %q\n----\n%s", want, body)
		}
	}
}

// 没有任何数据时也要给出合理的 og 文案，而不是空字符串或「undefined」。
func TestShareMetaWithoutMetricsFallsBack(t *testing.T) {
	t.Setenv("PUBLIC_BASE_URL", "https://api.example.com")
	product := shmCreateProduct(t, "空库产品")
	body := shmGetPage(t, "/share/"+itoa(product.ID))

	if !strings.Contains(body, `property="og:description" content="`) {
		t.Fatalf("缺少 og:description")
	}
	if strings.Contains(body, `content=""`) {
		t.Fatalf("og:description 不能为空：%s", body)
	}
	if !strings.Contains(body, "空库产品") {
		t.Fatalf("og:title 应带产品名")
	}
}

// 产品不存在：不要 404 空白页，给一页「这个分享页不存在」的 HTML（带 fallback meta）。
func TestShareMetaNotFoundFallsBack(t *testing.T) {
	setupTestDBForH2(t)

	c, w := h2NewContext(http.MethodGet, "/share/999")
	h2SetParams(c, "id", "999")
	NewShareHandler().GetSharePage(c)

	if w.Code != http.StatusNotFound {
		t.Fatalf("不存在的分享页应 404，实际 %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, `property="og:title"`) {
		t.Fatalf("404 也要有 og:title，实际：%s", body)
	}
	if !strings.Contains(body, "分享页不存在") {
		t.Fatalf("404 页面应有一句人话，实际：%s", body)
	}
}

// 页面底部有来源署名与「自己也做一块」的入口，且指向可用的落地页。
func TestShareMetaHasSignatureAndEntry(t *testing.T) {
	t.Setenv("FRONTEND_URL", "https://gnr.example.com")
	product := shmCreateProduct(t, "署名产品")
	body := shmGetPage(t, "/share/"+itoa(product.ID))

	if !strings.Contains(body, "捷音坊") {
		t.Fatalf("缺少来源署名")
	}
	if !strings.Contains(body, `href="https://gnr.example.com/quickstart"`) {
		t.Fatalf("缺少「自己也做一块」入口，实际：%s", body)
	}
}

// 零外部请求：页面不得引用任何 CDN / 外链字体 / 外部脚本（资金类项目红线，也避免被墙）。
func TestShareMetaHasNoExternalResources(t *testing.T) {
	product := shmCreateProduct(t, "无外链产品")
	body := shmGetPage(t, "/share/"+itoa(product.ID))

	for _, bad := range []string{"cdn.jsdelivr", "unpkg.com", "cdnjs", "fonts.googleapis", "<script"} {
		if strings.Contains(body, bad) {
			t.Fatalf("分享页引用了外部资源 %q", bad)
		}
	}
}

func itoa(v uint) string {
	if v == 0 {
		return "0"
	}
	var b []byte
	for v > 0 {
		b = append([]byte{byte('0' + v%10)}, b...)
		v /= 10
	}
	return string(b)
}
