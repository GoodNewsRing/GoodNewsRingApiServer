package handlers

import (
	"net/http"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// ===== GitHubWebhookHandler =====

// ---------- HandleWebhook ----------

func TestH2GitHubWebhookMissingToken(t *testing.T) {
	setupTestDBForH2(t)
	h := NewGitHubWebhookHandler()
	c, w := h2NewContext("POST", "/api/github/webhook/")
	h2SetParams(c, "token", "")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GitHubWebhookInvalidToken(t *testing.T) {
	setupTestDBForH2(t)
	h := NewGitHubWebhookHandler()
	c, w := h2NewContext("POST", "/api/github/webhook/nope")
	h2SetParams(c, "token", "nope")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2GitHubWebhookMissingEventHeader(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner", "gw@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod")
	h := NewGitHubWebhookHandler()
	bodyReader, _ := h2MultipartFile(t, "x", "y.txt", []byte("{}"))
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken, bodyReader)
	h2SetParams(c, "token", product.WebhookToken)
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GitHubWebhookInvalidJSON(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner2", "gw2@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod2")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken, newReadCloser("{not json"))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "ping")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GitHubWebhookUnsupportedEventNoOp(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner3", "gw3@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod3")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken, newReadCloser(`{}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "unknown_event")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

func TestH2GitHubWebhookPingSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner4", "gw4@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod4")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken, newReadCloser(`{"zen":"x"}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "ping")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

func TestH2GitHubWebhookStarMissingAction(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner5", "gw5@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod5")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken, newReadCloser(`{"repository":{"stargazers_count":5}}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "star")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2GitHubWebhookStarMissingRepository(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner6", "gw6@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod6")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"action":"created"}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "star")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2GitHubWebhookStarMissingStars(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner7", "gw7@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod7")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"action":"created","repository":{}}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "star")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2GitHubWebhookStarNoMetricNoOp(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner8", "gw8@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod8")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"action":"created","repository":{"stargazers_count":5}}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "star")
	h.HandleWebhook(c)
	// 没有 github_star 指标时静默跳过。
	h2ExpectStatus(t, w, http.StatusOK)
}

func TestH2GitHubWebhookStarCreatesReportAndEvent(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner9", "gw9@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod9")
	metric := h2CreateMetric(t, db, product.ID, "stars", "github_star", "")
	// 先有一条历史报告，触发 change != 0 的大屏事件分支。
	if err := db.Create(&models.MetricReport{
		MetricID: metric.ID, ProductID: product.ID, UserID: owner.ID, Value: 3,
	}).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"action":"created","repository":{"stargazers_count":7}}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "star")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusOK)
	var events int64
	if err := db.Model(&models.ScreenEvent{}).Where("product_id = ?", product.ID).Count(&events).Error; err != nil {
		t.Fatalf("count events: %v", err)
	}
	if events != 1 {
		t.Fatalf("expected 1 screen event, got %d", events)
	}
}

func TestH2GitHubWebhookStarReportDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner10", "gw10@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod10")
	metric := h2CreateMetric(t, db, product.ID, "stars", "github_star", "")
	h2AbortTrigger(t, db, "metric_reports", "INSERT")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"action":"created","repository":{"stargazers_count":7}}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "star")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
	_ = metric
}

func TestH2GitHubWebhookForkSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner11", "gw11@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod11")
	metric := h2CreateMetric(t, db, product.ID, "forks", "github_fork", "")
	if err := db.Create(&models.MetricReport{
		MetricID: metric.ID, ProductID: product.ID, UserID: owner.ID, Value: 1,
	}).Error; err != nil {
		t.Fatalf("create report: %v", err)
	}
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"repository":{"forks_count":4}}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "fork")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

func TestH2GitHubWebhookForkMissingRepository(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner12", "gw12@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod12")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken, newReadCloser(`{}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "fork")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2GitHubWebhookForkMissingCount(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner13", "gw13@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod13")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"repository":{}}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "fork")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2GitHubWebhookForkNoMetricNoOp(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner14", "gw14@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod14")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"repository":{"forks_count":1}}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "fork")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

func TestH2GitHubWebhookIssuesSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner15", "gw15@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod15")
	metric := h2CreateMetric(t, db, product.ID, "issues", "github_issue", "")
	_ = metric
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"action":"opened","repository":{"open_issues_count":2}}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "issues")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

func TestH2GitHubWebhookIssuesMissingAction(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner16", "gw16@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod16")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken, newReadCloser(`{}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "issues")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2GitHubWebhookIssuesMissingRepo(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner17", "gw17@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod17")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"action":"opened"}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "issues")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2GitHubWebhookIssuesMissingCount(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner18", "gw18@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod18")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"action":"opened","repository":{}}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "issues")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2GitHubWebhookPullRequestSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner19", "gw19@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod19")
	h2CreateMetric(t, db, product.ID, "prs", "github_pr", "")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"action":"opened","repository":{"open_issues_count":1}}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "pull_request")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

func TestH2GitHubWebhookPullRequestMissingAction(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner20", "gw20@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod20")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken, newReadCloser(`{}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "pull_request")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2GitHubWebhookPullRequestMissingRepo(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner21", "gw21@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod21")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"action":"opened"}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "pull_request")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2GitHubWebhookPullRequestMissingCount(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner22", "gw22@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod22")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"action":"opened","repository":{}}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "pull_request")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2GitHubWebhookPushSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner23", "gw23@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod23")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"ref":"refs/heads/main"}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "push")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

// ---------- 纯函数 ----------

func TestH2GetChangeDescription(t *testing.T) {
	if getChangeDescription(1) != "增长" || getChangeDescription(-1) != "减少" || getChangeDescription(0) != "无变化" {
		t.Fatalf("unexpected change descriptions")
	}
}

func TestH2GetChangeVerb(t *testing.T) {
	if getChangeVerb(1) != "增加了" || getChangeVerb(-1) != "减少了" || getChangeVerb(0) != "无变化" {
		t.Fatalf("unexpected change verbs")
	}
}

func TestH2GitHubWebhookReadBodyError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-owner24", "gw24@example.com")
	product := h2CreateProduct(t, db, owner, "gw-prod24")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken, errorReader{})
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "ping")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

// TestH2GitHubWebhookIssuesNoMetricNoOp 覆盖 issues 事件无指标时静默跳过。
func TestH2GitHubWebhookIssuesNoMetricNoOp(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-issues-nm", "gwinm@example.com")
	product := h2CreateProduct(t, db, owner, "gw-issues-nm-prod")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"action":"opened","repository":{"open_issues_count":3}}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "issues")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

// TestH2GitHubWebhookPullRequestNoMetricNoOp 覆盖 pull_request 事件无指标时静默跳过。
func TestH2GitHubWebhookPullRequestNoMetricNoOp(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-pr-nm", "gwpnm@example.com")
	product := h2CreateProduct(t, db, owner, "gw-pr-nm-prod")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"action":"opened","repository":{"open_issues_count":3}}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "pull_request")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

// TestH2GitHubWebhookIssuesReportDBError 覆盖 issues 创建报告失败的分支。
func TestH2GitHubWebhookIssuesReportDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-issues-db", "gwidb@example.com")
	product := h2CreateProduct(t, db, owner, "gw-issues-db-prod")
	h2CreateMetric(t, db, product.ID, "issues", "github_issue", "")
	h2AbortTrigger(t, db, "metric_reports", "INSERT")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"action":"opened","repository":{"open_issues_count":3}}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "issues")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// TestH2GitHubWebhookIssuesScreenEventDBError 覆盖 issues 报告成功但大屏事件创建失败
// 的分支（事件失败只记日志，仍返回 200）。
func TestH2GitHubWebhookIssuesScreenEventDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-issues-se", "gwise@example.com")
	product := h2CreateProduct(t, db, owner, "gw-issues-se-prod")
	metric := h2CreateMetric(t, db, product.ID, "issues", "github_issue", "")
	_ = metric
	h2AbortTrigger(t, db, "screen_events", "INSERT")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"action":"opened","repository":{"open_issues_count":3}}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "issues")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

// TestH2GitHubWebhookStarScreenEventDBError 覆盖 star 事件创建大屏事件失败分支。
func TestH2GitHubWebhookStarScreenEventDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-star-se", "gwse@example.com")
	product := h2CreateProduct(t, db, owner, "gw-star-se-prod")
	h2CreateMetric(t, db, product.ID, "stars", "github_star", "")
	h2AbortTrigger(t, db, "screen_events", "INSERT")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"action":"created","repository":{"stargazers_count":9}}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "star")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

// TestH2GitHubWebhookForkScreenEventDBError 覆盖 fork 事件创建大屏事件失败分支。
func TestH2GitHubWebhookForkScreenEventDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-fork-se", "gwfse@example.com")
	product := h2CreateProduct(t, db, owner, "gw-fork-se-prod")
	h2CreateMetric(t, db, product.ID, "forks", "github_fork", "")
	h2AbortTrigger(t, db, "screen_events", "INSERT")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"repository":{"forks_count":9}}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "fork")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

// TestH2GitHubWebhookPullRequestScreenEventDBError 覆盖 PR 事件创建大屏事件失败分支。
func TestH2GitHubWebhookPullRequestScreenEventDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "gw-pr-se", "gwpse@example.com")
	product := h2CreateProduct(t, db, owner, "gw-pr-se-prod")
	h2CreateMetric(t, db, product.ID, "prs", "github_pr", "")
	h2AbortTrigger(t, db, "screen_events", "INSERT")
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/github/webhook/"+product.WebhookToken,
		newReadCloser(`{"action":"opened","repository":{"open_issues_count":9}}`))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "pull_request")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

// 产品未绑定仓库时，GitHub webhook 仍然应该按 metric_type 找到对应指标并记录：
// webhook 是「推送」路径，不应依赖产品里配置的 repo URL（那是轮询路径的配置）。
func TestH2GitHubWebhookStarRecordsWithoutProductRepo(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "wh-no-repo", "wh-no-repo@example.com")
	product := h2CreateProduct(t, db, owner, "wh-no-repo-prod")
	// 注意：product.GithubRepo 为空。
	h2CreateMetric(t, db, product.ID, "Stars", "github_star", "")

	h := NewGitHubWebhookHandler()
	body := `{"action":"created","repository":{"stargazers_count":128},"sender":{"login":"u"}}`
	c, w := h2NewBodyContext("POST", "/api/webhooks/github/"+product.WebhookToken, newReadCloser(body))
	h2SetParams(c, "token", product.WebhookToken)
	c.Request.Header.Set("X-GitHub-Event", "star")
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusOK)

	var reports int64
	db.Model(&models.MetricReport{}).Where("product_id = ?", product.ID).Count(&reports)
	if reports != 1 {
		t.Fatalf("webhook should record a report, got %d", reports)
	}
	var report models.MetricReport
	db.Where("product_id = ?", product.ID).First(&report)
	if report.Value != 128 {
		t.Fatalf("value = %v", report.Value)
	}
}
