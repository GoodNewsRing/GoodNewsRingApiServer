package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// webhookJSON 把响应体解析成 map，方便断言 event/action/inserted 等字段。
func webhookJSON(t *testing.T, body []byte) map[string]interface{} {
	t.Helper()
	var payload map[string]interface{}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("parse response body: %v, body = %s", err, string(body))
	}
	return payload
}

// fireGitHubWebhook 发一条 webhook 并返回解析后的响应。
func fireGitHubWebhook(t *testing.T, token, eventType, body string) map[string]interface{} {
	t.Helper()
	h := NewGitHubWebhookHandler()
	c, w := h2NewBodyContext("POST", "/api/webhooks/github/"+token, newReadCloser(body))
	h2SetParams(c, "token", token)
	c.Request.Header.Set("X-GitHub-Event", eventType)
	h.HandleWebhook(c)
	h2ExpectStatus(t, w, http.StatusOK)
	return webhookJSON(t, w.Body.Bytes())
}

// TestGitHubWebhook_UnsupportedEventIsIgnoredWithZeroWrites 锁定验收标准 #1 的前半句：
// unsupported 事件返回 200 + {ignored:true, event, action} 而不是无声丢弃，且不写任何指标。
func TestGitHubWebhook_UnsupportedEventIsIgnoredWithZeroWrites(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ev-unsupported", "ev-unsupported@example.com")
	product := h2CreateProduct(t, db, owner, "ev-unsupported-prod")
	// 故意建好所有快照指标：不支持的 event 不该写任何一条，哪怕指标是齐的。
	h2CreateMetric(t, db, product.ID, "Stars", "github_star", "")
	h2CreateMetric(t, db, product.ID, "Forks", "github_fork", "")

	resp := fireGitHubWebhook(t, product.WebhookToken, "deployment_status", `{"action":"created","deployment_status":{"state":"success"}}`)

	if resp["ignored"] != true {
		t.Fatalf("ignored = %v, want true, resp = %v", resp["ignored"], resp)
	}
	if resp["event"] != "deployment_status" {
		t.Fatalf("event = %v, want deployment_status", resp["event"])
	}
	if resp["action"] != "created" {
		t.Fatalf("action = %v, want created", resp["action"])
	}
	if resp["reason"] != reasonUnsupportedEvent {
		t.Fatalf("reason = %v, want %s", resp["reason"], reasonUnsupportedEvent)
	}
	if resp["inserted"] != false {
		t.Fatalf("inserted = %v, want false", resp["inserted"])
	}

	var reports int64
	db.Model(&models.MetricReport{}).Where("product_id = ?", product.ID).Count(&reports)
	if reports != 0 {
		t.Fatalf("unsupported event must write zero reports, got %d", reports)
	}
	var events int64
	db.Model(&models.ScreenEvent{}).Where("product_id = ?", product.ID).Count(&events)
	if events != 0 {
		t.Fatalf("unsupported event must write zero screen events, got %d", events)
	}
}

// TestGitHubWebhook_StarDeletedDistinguishedFromCreated 锁定验收标准 #1 的中段：
// star 取消与新增分开计——新增走 +1，取消让曲线回落而不是另起一条，且 Message 语义不同。
func TestGitHubWebhook_StarDeletedDistinguishedFromCreated(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ev-star-split", "ev-star-split@example.com")
	product := h2CreateProduct(t, db, owner, "ev-star-split-prod")
	metric := h2CreateMetric(t, db, product.ID, "Stars", "github_star", "")
	// 基线：当前 5 个 star。
	if err := db.Create(&models.MetricReport{
		MetricID: metric.ID, ProductID: product.ID, UserID: owner.ID, Value: 5,
	}).Error; err != nil {
		t.Fatalf("seed report: %v", err)
	}

	created := fireGitHubWebhook(t, product.WebhookToken, "star",
		`{"action":"created","repository":{"stargazers_count":6}}`)
	if created["inserted"] != true {
		t.Fatalf("created: inserted = %v, want true", created["inserted"])
	}
	if created["action"] != "created" {
		t.Fatalf("created: action = %v", created["action"])
	}
	if created["change"] != float64(1) {
		t.Fatalf("created: change = %v, want +1", created["change"])
	}

	deleted := fireGitHubWebhook(t, product.WebhookToken, "star",
		`{"action":"deleted","repository":{"stargazers_count":5}}`)
	if deleted["inserted"] != true {
		t.Fatalf("deleted: inserted = %v, want true", deleted["inserted"])
	}
	if deleted["action"] != "deleted" {
		t.Fatalf("deleted: action = %v", deleted["action"])
	}
	if deleted["change"] != float64(-1) {
		t.Fatalf("deleted: change = %v, want -1", deleted["change"])
	}

	// 两条报告必须都能从 Message 上看出「新增」还是「取消」。
	var reports []models.MetricReport
	if err := db.Where("metric_id = ?", metric.ID).Order("id ASC").Find(&reports).Error; err != nil {
		t.Fatalf("load reports: %v", err)
	}
	if len(reports) != 3 {
		t.Fatalf("expected 3 reports (seed + created + deleted), got %d", len(reports))
	}
	if !strings.Contains(reports[1].Message, "新增") {
		t.Fatalf("created message = %q, want 新增", reports[1].Message)
	}
	if !strings.Contains(reports[2].Message, "取消") {
		t.Fatalf("deleted message = %q, want 取消", reports[2].Message)
	}
}

// TestGitHubWebhook_StarUnsupportedActionIgnored：edited 之类不改 star 数的 action 明确跳过。
func TestGitHubWebhook_StarUnsupportedActionIgnored(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ev-star-edited", "ev-star-edited@example.com")
	product := h2CreateProduct(t, db, owner, "ev-star-edited-prod")
	h2CreateMetric(t, db, product.ID, "Stars", "github_star", "")

	resp := fireGitHubWebhook(t, product.WebhookToken, "star",
		`{"action":"edited","repository":{"stargazers_count":9}}`)

	if resp["ignored"] != true || resp["reason"] != reasonUnsupportedAction {
		t.Fatalf("want ignored/unsupported_action, got %v", resp)
	}
	if resp["inserted"] != false {
		t.Fatalf("inserted = %v, want false", resp["inserted"])
	}
	var reports int64
	db.Model(&models.MetricReport{}).Where("product_id = ?", product.ID).Count(&reports)
	if reports != 0 {
		t.Fatalf("unsupported action must write zero reports, got %d", reports)
	}
}

// TestGitHubWebhook_ReleasePublishedCountsUniqueTags 锁定验收标准 #1 的 release 部分：
// release 事件接入且 payload 解析有测试——published 按 tag 累计，重复投递不重复计数。
func TestGitHubWebhook_ReleasePublishedCountsUniqueTags(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ev-release", "ev-release@example.com")
	product := h2CreateProduct(t, db, owner, "ev-release-prod")
	h2CreateMetric(t, db, product.ID, "Releases", "github_release", "")

	first := fireGitHubWebhook(t, product.WebhookToken, "release",
		`{"action":"published","release":{"tag_name":"v1.0.0"}}`)
	// 首条报告是全平台的基线语义：没有上一条可比较，change=0（与 ReportMetric 一致）。
	if first["inserted"] != true || first["value"] != float64(1) || first["change"] != float64(0) {
		t.Fatalf("first release: want inserted/value=1/change=0 (baseline), got %v", first)
	}
	if first["metric_type"] != "github_release" {
		t.Fatalf("metric_type = %v", first["metric_type"])
	}

	second := fireGitHubWebhook(t, product.WebhookToken, "release",
		`{"action":"published","release":{"tag_name":"v1.1.0"}}`)
	if second["inserted"] != true || second["value"] != float64(2) || second["change"] != float64(1) {
		t.Fatalf("second release: want inserted/value=2/change=1, got %v", second)
	}

	// 同一条 tag 再投一次（GitHub 重试 / 手动 Redeliver）：不能把发布次数刷成 3。
	duplicate := fireGitHubWebhook(t, product.WebhookToken, "release",
		`{"action":"published","release":{"tag_name":"v1.1.0"}}`)
	if duplicate["ignored"] != true || duplicate["reason"] != reasonDuplicateRelease {
		t.Fatalf("duplicate release: want ignored/duplicate_release, got %v", duplicate)
	}
	if duplicate["inserted"] != false {
		t.Fatalf("duplicate release: inserted = %v, want false", duplicate["inserted"])
	}

	// unpublished 不改变发布次数。
	unpublished := fireGitHubWebhook(t, product.WebhookToken, "release",
		`{"action":"unpublished","release":{"tag_name":"v1.1.0"}}`)
	if unpublished["ignored"] != true || unpublished["reason"] != reasonUnsupportedAction {
		t.Fatalf("unpublished: want ignored/unsupported_action, got %v", unpublished)
	}

	var reports []models.MetricReport
	db.Where("product_id = ?", product.ID).Order("id ASC").Find(&reports)
	if len(reports) != 2 {
		t.Fatalf("expected 2 release reports, got %d", len(reports))
	}
	if !strings.Contains(reports[0].Message, "v1.0.0") || !strings.Contains(reports[1].Message, "v1.1.0") {
		t.Fatalf("release messages must carry tag: %q / %q", reports[0].Message, reports[1].Message)
	}
}

// TestGitHubWebhook_ReleaseWithoutMetricIsIgnored：没建 github_release 指标时明确说明原因。
func TestGitHubWebhook_ReleaseWithoutMetricIsIgnored(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ev-release-nometric", "ev-release-nometric@example.com")
	product := h2CreateProduct(t, db, owner, "ev-release-nometric-prod")

	resp := fireGitHubWebhook(t, product.WebhookToken, "release",
		`{"action":"published","release":{"tag_name":"v2.0.0"}}`)
	if resp["ignored"] != true || resp["reason"] != reasonMetricNotConfigured {
		t.Fatalf("want ignored/metric_not_configured, got %v", resp)
	}

	var reports int64
	db.Model(&models.MetricReport{}).Where("product_id = ?", product.ID).Count(&reports)
	if reports != 0 {
		t.Fatalf("must write zero reports, got %d", reports)
	}
}

// TestGitHubWebhook_ResponseCarriesOutcomeForRecentDeliveries 锁定验收标准 #1 的末段：
// 每条请求响应带 event/action/inserted 字段，GitHub Recent Deliveries 可核对。
func TestGitHubWebhook_ResponseCarriesOutcomeForRecentDeliveries(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ev-outcome", "ev-outcome@example.com")
	product := h2CreateProduct(t, db, owner, "ev-outcome-prod")
	h2CreateMetric(t, db, product.ID, "Stars", "github_star", "")

	resp := fireGitHubWebhook(t, product.WebhookToken, "star",
		`{"action":"created","repository":{"stargazers_count":3}}`)

	for _, key := range []string{"event", "action", "inserted", "ignored", "reason", "metric_type", "value", "change", "report_id"} {
		if _, ok := resp[key]; !ok {
			t.Fatalf("response missing %q field: %v", key, resp)
		}
	}
	if resp["event"] != "star" || resp["action"] != "created" || resp["inserted"] != true {
		t.Fatalf("outcome mismatch: %v", resp)
	}
	if resp["report_id"] == nil || resp["report_id"] == float64(0) {
		t.Fatalf("report_id must be the inserted report id, got %v", resp["report_id"])
	}
}

// TestGitHubWebhook_NoMetricIsIgnoredNotError：没建指标是「明确跳过」，不是错误。
func TestGitHubWebhook_NoMetricIsIgnoredNotError(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ev-nometric", "ev-nometric@example.com")
	product := h2CreateProduct(t, db, owner, "ev-nometric-prod")

	resp := fireGitHubWebhook(t, product.WebhookToken, "star",
		`{"action":"created","repository":{"stargazers_count":7}}`)
	if resp["inserted"] != false || resp["ignored"] != true {
		t.Fatalf("want inserted=false/ignored=true, got %v", resp)
	}
	if resp["reason"] != reasonMetricNotConfigured {
		t.Fatalf("reason = %v, want %s", resp["reason"], reasonMetricNotConfigured)
	}
	if resp["metric_type"] != "github_star" {
		t.Fatalf("metric_type = %v, want github_star", resp["metric_type"])
	}
}

// TestGitHubWebhook_PushAndPingAreNoopIgnored：push/ping 不改计数，但要说清楚跳过原因。
func TestGitHubWebhook_PushAndPingAreNoopIgnored(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ev-noop", "ev-noop@example.com")
	product := h2CreateProduct(t, db, owner, "ev-noop-prod")
	h2CreateMetric(t, db, product.ID, "Stars", "github_star", "")

	push := fireGitHubWebhook(t, product.WebhookToken, "push", `{"ref":"refs/heads/main"}`)
	if push["ignored"] != true || push["reason"] != reasonNoopEvent {
		t.Fatalf("push: want ignored/noop_event, got %v", push)
	}

	ping := fireGitHubWebhook(t, product.WebhookToken, "ping", `{"zen":"hi"}`)
	if ping["ignored"] != true || ping["reason"] != reasonPing {
		t.Fatalf("ping: want ignored/ping, got %v", ping)
	}

	var reports int64
	db.Model(&models.MetricReport{}).Where("product_id = ?", product.ID).Count(&reports)
	if reports != 0 {
		t.Fatalf("push/ping must write zero reports, got %d", reports)
	}
}

// TestGitHubWebhook_IssueOpenedStillInserts：回归——收口不能把既有快照型事件改坏。
func TestGitHubWebhook_IssueOpenedStillInserts(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ev-issue-ok", "ev-issue-ok@example.com")
	product := h2CreateProduct(t, db, owner, "ev-issue-ok-prod")
	h2CreateMetric(t, db, product.ID, "Issues", "github_issue", "")

	resp := fireGitHubWebhook(t, product.WebhookToken, "issues",
		`{"action":"opened","repository":{"open_issues_count":4}}`)
	if resp["inserted"] != true || resp["value"] != float64(4) {
		t.Fatalf("issue opened: want inserted/value=4, got %v", resp)
	}
	if resp["action"] != "opened" {
		t.Fatalf("action = %v, want opened", resp["action"])
	}
}

// TestRecordWebhookMetric_MissingMetricSetsReason：直测函数层的 ignored 语义。
func TestRecordWebhookMetric_MissingMetricSetsReason(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ev-direct", "ev-direct@example.com")
	product := h2CreateProduct(t, db, owner, "ev-direct-prod")
	h := NewGitHubWebhookHandler()
	outcome := &webhookOutcome{EventType: "star", Action: "created"}
	if err := h.recordWebhookMetric(&product, "github_star", 3, "x", outcome); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !outcome.Ignored || outcome.Reason != reasonMetricNotConfigured || outcome.MetricType != "github_star" {
		t.Fatalf("outcome = %+v", outcome)
	}
	if outcome.Inserted {
		t.Fatalf("inserted should be false when metric missing")
	}
	_ = fmt.Sprintf("%v", outcome)
}

// TestH2SyncGitHubDataRejectsReleaseMetric：github_release 是事件型指标，
// 手动同步取不到「历史发布总数」，必须明确拒绝而不是写一条 0 把曲线打断。
func TestH2SyncGitHubDataRejectsReleaseMetric(t *testing.T) {
	db := setupTestDBForH2(t)
	owner := h2CreateUser(t, db, "ev-sync-release", "ev-sync-release@example.com")
	product := h2CreateProduct(t, db, owner, "ev-sync-release-prod")
	metric := h2CreateMetric(t, db, product.ID, "Releases", "github_release", "")
	h := NewMetricHandler()
	c, w := h2NewContext("POST", "/api/metrics/1/sync-github")
	h2SetParams(c, "metric_id", h2UintStr(metric.ID))
	h2SetUser(c, owner)
	h.SyncGitHubData(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "事件型") {
		t.Fatalf("error should explain why release cannot be synced, body = %s", w.Body.String())
	}
}
