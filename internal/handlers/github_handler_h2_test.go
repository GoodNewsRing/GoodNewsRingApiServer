package handlers

import (
	"net/http"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// ===== GitHubHandler =====

// FetchRepoInfo/RefreshRepoInfo/BatchFetchRepos/TriggerRepoUpdate 都会走
// services.NewGitHubService 的真实外呼（GitHub API 地址不可从 handlers 包注入），
// 因此这里覆盖参数校验与恢复分支；成功路径由 services 包测试覆盖。

// ---------- FetchRepoInfo ----------

func TestH2FetchRepoInfoBadJSON(t *testing.T) {
	h := NewGitHubHandler()
	c, w := h2NewJSONContext("POST", "/api/github/repo", `{`)
	h.FetchRepoInfo(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2FetchRepoInfoMissingURL(t *testing.T) {
	h := NewGitHubHandler()
	c, w := h2NewJSONContext("POST", "/api/github/repo", `{}`)
	h.FetchRepoInfo(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2FetchRepoInfoInvalidURLError(t *testing.T) {
	h := NewGitHubHandler()
	c, w := h2NewJSONContext("POST", "/api/github/repo", `{"repo_url":"not-a-github-url"}`)
	h.FetchRepoInfo(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2FetchRepoInfoSuccess(t *testing.T) {
	setupTestDBForH2(t)
	h2OverrideTransport(t, h2GitHubAPITransport(50, 5, 3, 2, 1))
	h := NewGitHubHandler()
	c, w := h2NewJSONContext("POST", "/api/github/repo",
		`{"repo_url":"https://github.com/mock/repo","token":"ghp_x"}`)
	h.FetchRepoInfo(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	repo, _ := body["repo"].(map[string]interface{})
	if repo["stars"] != float64(50) {
		t.Fatalf("unexpected repo: %v", repo)
	}
}

// ---------- RefreshRepoInfo ----------

func TestH2RefreshRepoInfoBadJSON(t *testing.T) {
	h := NewGitHubHandler()
	c, w := h2NewJSONContext("POST", "/api/github/repo/refresh", `{`)
	h.RefreshRepoInfo(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2RefreshRepoInfoMissingURL(t *testing.T) {
	h := NewGitHubHandler()
	c, w := h2NewJSONContext("POST", "/api/github/repo/refresh", `{}`)
	h.RefreshRepoInfo(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2RefreshRepoInfoInvalidURLError(t *testing.T) {
	h := NewGitHubHandler()
	c, w := h2NewJSONContext("POST", "/api/github/repo/refresh", `{"repo_url":"bad"}`)
	h.RefreshRepoInfo(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

func TestH2RefreshRepoInfoSuccess(t *testing.T) {
	setupTestDBForH2(t)
	h2OverrideTransport(t, h2GitHubAPITransport(7, 1, 1, 0, 0))
	h := NewGitHubHandler()
	c, w := h2NewJSONContext("POST", "/api/github/repo/refresh", `{"repo_url":"https://github.com/mock/repo"}`)
	h.RefreshRepoInfo(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

// ---------- GetRepoHistory ----------

func TestH2GetRepoHistoryBadID(t *testing.T) {
	setupTestDBForH2(t)
	h := NewGitHubHandler()
	c, w := h2NewContext("GET", "/api/github/repos/abc/history")
	h2SetParams(c, "repo_id", "abc")
	h.GetRepoHistory(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetRepoHistoryBadDays(t *testing.T) {
	setupTestDBForH2(t)
	h := NewGitHubHandler()
	c, w := h2NewContext("GET", "/api/github/repos/1/history?days=abc")
	h2SetParams(c, "repo_id", "1")
	h.GetRepoHistory(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetRepoHistoryEmpty(t *testing.T) {
	db := setupTestDBForH2(t)
	h2CreateGitHubRepo(t, db, "owner/repo", 1, 2, 3, 4, 5)
	h := NewGitHubHandler()
	c, w := h2NewContext("GET", "/api/github/repos/1/history")
	h2SetParams(c, "repo_id", "1")
	h.GetRepoHistory(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

func TestH2GetRepoHistorySuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	repo := h2CreateGitHubRepo(t, db, "owner/hist", 10, 0, 0, 0, 0)
	h2CreateHistory(t, db, repo.ID, 10)
	h := NewGitHubHandler()
	c, w := h2NewContext("GET", "/api/github/repos/1/history")
	h2SetParams(c, "repo_id", h2UintStr(repo.ID))
	h.GetRepoHistory(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	history, _ := body["history"].([]interface{})
	if len(history) != 1 {
		t.Fatalf("unexpected history: %v", body["history"])
	}
}

func TestH2GetRepoHistoryDBError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "github_repo_histories")
	h := NewGitHubHandler()
	c, w := h2NewContext("GET", "/api/github/repos/1/history")
	h2SetParams(c, "repo_id", "1")
	h.GetRepoHistory(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// ---------- BatchFetchRepos ----------

func TestH2BatchFetchReposBadJSON(t *testing.T) {
	h := NewGitHubHandler()
	c, w := h2NewJSONContext("POST", "/api/github/repos/batch", `{`)
	h.BatchFetchRepos(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2BatchFetchReposMissingURLs(t *testing.T) {
	h := NewGitHubHandler()
	c, w := h2NewJSONContext("POST", "/api/github/repos/batch", `{}`)
	h.BatchFetchRepos(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2BatchFetchReposReportsErrors(t *testing.T) {
	setupTestDBForH2(t)
	h := NewGitHubHandler()
	// 两个非法 URL：均进入 errors 列表，仍返回 200 + errors。
	c, w := h2NewJSONContext("POST", "/api/github/repos/batch",
		`{"repo_urls":["bad1","bad2"]}`)
	h.BatchFetchRepos(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	errorsList, _ := body["errors"].([]interface{})
	if len(errorsList) != 2 {
		t.Fatalf("expected 2 errors, got %v", body["errors"])
	}
	if repos, _ := body["repos"].([]interface{}); len(repos) != 0 {
		t.Fatalf("expected empty repos, got %v", body["repos"])
	}
}

// ---------- GetRepoByFullName ----------

func TestH2GetRepoByFullNameMissing(t *testing.T) {
	setupTestDBForH2(t)
	h := NewGitHubHandler()
	c, w := h2NewContext("GET", "/api/github/repos/by-name/")
	h2SetParams(c, "full_name", "")
	h.GetRepoByFullName(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2GetRepoByFullNameNotFound(t *testing.T) {
	setupTestDBForH2(t)
	h := NewGitHubHandler()
	c, w := h2NewContext("GET", "/api/github/repos/by-name/nope/nope")
	h2SetParams(c, "full_name", "nope/nope")
	h.GetRepoByFullName(c)
	h2ExpectStatus(t, w, http.StatusNotFound)
}

func TestH2GetRepoByFullNameSuccess(t *testing.T) {
	db := setupTestDBForH2(t)
	repo := h2CreateGitHubRepo(t, db, "owner/full", 1, 2, 3, 4, 5)
	h := NewGitHubHandler()
	c, w := h2NewContext("GET", "/api/github/repos/by-name/owner/full")
	h2SetParams(c, "full_name", repo.FullName)
	h.GetRepoByFullName(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	if body["repo"] == nil {
		t.Fatalf("missing repo: %v", body)
	}
}

// ---------- TriggerRepoUpdate ----------

func TestH2TriggerRepoUpdateBadJSON(t *testing.T) {
	setupTestDBForH2(t)
	h := NewGitHubHandler()
	c, w := h2NewJSONContext("POST", "/api/github/repo/trigger", `{`)
	h.TriggerRepoUpdate(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2TriggerRepoUpdateMissingURL(t *testing.T) {
	setupTestDBForH2(t)
	h := NewGitHubHandler()
	c, w := h2NewJSONContext("POST", "/api/github/repo/trigger", `{}`)
	h.TriggerRepoUpdate(c)
	h2ExpectStatus(t, w, http.StatusBadRequest)
}

func TestH2TriggerRepoUpdateInvalidURLError(t *testing.T) {
	setupTestDBForH2(t)
	h := NewGitHubHandler()
	c, w := h2NewJSONContext("POST", "/api/github/repo/trigger", `{"repo_url":"bad"}`)
	h.TriggerRepoUpdate(c)
	h2ExpectStatus(t, w, http.StatusInternalServerError)
}

// TestH2TriggerRepoUpdateNoHistory 覆盖“刷新成功但无历史记录”时发布事件的分支。
func TestH2TriggerRepoUpdateNoHistory(t *testing.T) {
	db := setupTestDBForH2(t)
	h2OverrideTransport(t, h2GitHubAPITransport(9, 1, 1, 0, 0))
	h := NewGitHubHandler()
	c, w := h2NewJSONContext("POST", "/api/github/repo/trigger",
		`{"repo_url":"https://github.com/mock/repo"}`)
	h.TriggerRepoUpdate(c)
	h2ExpectStatus(t, w, http.StatusOK)
	// 刷新会写入仓库与历史记录。
	var count int64
	if err := db.Model(&models.GitHubRepo{}).Count(&count).Error; err != nil {
		t.Fatalf("count repos: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 repo, got %d", count)
	}
}

// TestH2TriggerRepoUpdateWithPreviousHistory 覆盖“已有历史记录”时比较变化的分支。
func TestH2TriggerRepoUpdateWithPreviousHistory(t *testing.T) {
	db := setupTestDBForH2(t)
	// 预先有一条历史记录，触发 previous != nil 分支。
	repo := h2CreateGitHubRepo(t, db, "mock/repo", 1, 0, 0, 0, 0)
	h2CreateHistory(t, db, repo.ID, 1)
	h2OverrideTransport(t, h2GitHubAPITransport(9, 1, 1, 0, 0))
	h := NewGitHubHandler()
	c, w := h2NewJSONContext("POST", "/api/github/repo/trigger",
		`{"repo_url":"https://github.com/mock/repo"}`)
	h.TriggerRepoUpdate(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

// TestH2FetchRepoInfoWithToken 覆盖提供了 token 时新建 service 的分支。
func TestH2FetchRepoInfoWithToken(t *testing.T) {
	setupTestDBForH2(t)
	h2OverrideTransport(t, h2GitHubAPITransport(1, 1, 1, 0, 0))
	h := NewGitHubHandler()
	c, w := h2NewJSONContext("POST", "/api/github/repo",
		`{"repo_url":"https://github.com/mock/repo","token":"ghp_x"}`)
	h.FetchRepoInfo(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

// TestH2RefreshRepoInfoWithToken 覆盖 refresh 的 token 分支。
func TestH2RefreshRepoInfoWithToken(t *testing.T) {
	setupTestDBForH2(t)
	h2OverrideTransport(t, h2GitHubAPITransport(1, 1, 1, 0, 0))
	h := NewGitHubHandler()
	c, w := h2NewJSONContext("POST", "/api/github/repo/refresh",
		`{"repo_url":"https://github.com/mock/repo","token":"ghp_x"}`)
	h.RefreshRepoInfo(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

// TestH2BatchFetchReposWithToken 覆盖 batch 的 token 分支与成功路径。
func TestH2BatchFetchReposWithToken(t *testing.T) {
	setupTestDBForH2(t)
	h2OverrideTransport(t, h2GitHubAPITransport(1, 1, 1, 0, 0))
	h := NewGitHubHandler()
	c, w := h2NewJSONContext("POST", "/api/github/repos/batch",
		`{"repo_urls":["https://github.com/mock/repo"],"token":"ghp_x"}`)
	h.BatchFetchRepos(c)
	h2ExpectStatus(t, w, http.StatusOK)
	body := h2Decode(t, w)
	repos, _ := body["repos"].([]interface{})
	if len(repos) != 1 {
		t.Fatalf("expected 1 repo, got %v", body["repos"])
	}
}

// TestH2TriggerRepoUpdateWithToken 覆盖 trigger 的 token 分支。
func TestH2TriggerRepoUpdateWithToken(t *testing.T) {
	setupTestDBForH2(t)
	h2OverrideTransport(t, h2GitHubAPITransport(2, 1, 1, 0, 0))
	h := NewGitHubHandler()
	c, w := h2NewJSONContext("POST", "/api/github/repo/trigger",
		`{"repo_url":"https://github.com/mock/repo","token":"ghp_x"}`)
	h.TriggerRepoUpdate(c)
	h2ExpectStatus(t, w, http.StatusOK)
}

// TestH2TriggerRepoUpdateHistoryQueryError 覆盖刷新成功后历史查询失败的分支。
func TestH2TriggerRepoUpdateHistoryQueryError(t *testing.T) {
	db := setupTestDBForH2(t)
	h2DropTable(t, db, "github_repo_histories")
	h2OverrideTransport(t, h2GitHubAPITransport(2, 1, 1, 0, 0))
	h := NewGitHubHandler()
	c, w := h2NewJSONContext("POST", "/api/github/repo/trigger",
		`{"repo_url":"https://github.com/mock/repo"}`)
	h.TriggerRepoUpdate(c)
	h2ExpectStatus(t, w, http.StatusOK)
}
