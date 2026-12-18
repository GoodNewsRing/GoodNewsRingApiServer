package services

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	githublib "github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/github"
)

// fakeGitHubServer 模拟 GitHub API：/repos/{owner}/{repo} 与 /search/issues
func fakeGitHubServer(t *testing.T, repoBody string, status int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/search/issues"):
			w.Header().Set("X-RateLimit-Limit", "60")
			w.Header().Set("X-RateLimit-Remaining", "59")
			w.Header().Set("X-RateLimit-Reset", "0")
			w.Header().Set("X-RateLimit-Used", "1")
			_, _ = w.Write([]byte(`{"total_count": 3}`))
		default:
			w.Header().Set("X-RateLimit-Limit", "60")
			w.Header().Set("X-RateLimit-Remaining", "59")
			w.Header().Set("X-RateLimit-Reset", "0")
			w.Header().Set("X-RateLimit-Used", "1")
			if status != http.StatusOK {
				w.WriteHeader(status)
			}
			_, _ = w.Write([]byte(repoBody))
		}
	}))
}

// newTestGitHubService 创建指向 mock 服务器的 GitHubService
func newTestGitHubService(url string) *GitHubService {
	svc := NewGitHubService("")
	svc.client.BaseURL = url
	return svc
}

func TestGitHubService_NewGitHubService(t *testing.T) {
	svc := NewGitHubService("tok")
	if svc == nil || svc.client == nil || svc.client.Token != "tok" {
		t.Fatal("expected initialized github service")
	}
}

func TestGitHubService_FetchRepoInfo_NewRecord(t *testing.T) {
	db := newServices1DB(t)
	body := `{
		"stargazers_count": 100,
		"forks_count": 20,
		"watchers_count": 50,
		"size": 1024,
		"language": "Go",
		"description": "desc",
		"default_branch": "main",
		"private": false,
		"fork": false,
		"archived": false,
		"created_at": "2020-01-01T00:00:00Z",
		"updated_at": "2026-01-01T00:00:00Z"
	}`
	ts := fakeGitHubServer(t, body, http.StatusOK)
	defer ts.Close()

	repo, err := newTestGitHubService(ts.URL).FetchRepoInfo("https://github.com/octocat/Hello-World")
	if err != nil {
		t.Fatalf("FetchRepoInfo: %v", err)
	}
	if repo.ID == 0 || repo.FullName != "octocat/Hello-World" {
		t.Fatalf("unexpected repo: %+v", repo)
	}
	if repo.Stars != 100 || repo.Forks != 20 || repo.Watchers != 50 || repo.Issues != 3 || repo.PullReqs != 3 {
		t.Errorf("unexpected counts: %+v", repo)
	}
	if repo.Language != "Go" || repo.Description != "desc" || repo.DefaultBranch != "main" || repo.Size != 1024 {
		t.Errorf("unexpected metadata: %+v", repo)
	}
	if repo.CreatedAt.IsZero() || repo.FetchCount != 1 || repo.LastFetchAt.IsZero() {
		t.Errorf("expected timestamps and fetch count: %+v", repo)
	}
	if repo.IsNotFound {
		t.Error("new repo should not be marked 404")
	}

	var history int64
	db.Model(&models.GitHubRepoHistory{}).Where("repo_id = ?", repo.ID).Count(&history)
	if history != 1 {
		t.Errorf("expected 1 history row, got %d", history)
	}
}

func TestGitHubService_FetchRepoInfo_Skips404(t *testing.T) {
	db := newServices1DB(t)
	lastCheck := time.Now()
	repo := models.GitHubRepo{
		Owner: "octocat", Name: "Hello-World", FullName: "octocat/Hello-World",
		IsNotFound: true, NotFoundCount: 5, LastCheckAt: &lastCheck,
	}
	svc1MustCreate(t, db, &repo)

	// 不发起网络请求（客户端 URL 指向不可达地址也不会被调用）
	svc := newTestGitHubService("http://127.0.0.1:1")
	_, err := svc.FetchRepoInfo("https://github.com/octocat/Hello-World")
	if err == nil || !strings.Contains(err.Error(), "仓库不存在或无法访问") {
		t.Fatalf("expected skip error, got %v", err)
	}
}

func TestGitHubService_FetchRepoInfo_UsesCache(t *testing.T) {
	db := newServices1DB(t)
	cached := models.GitHubRepo{
		Owner: "octocat", Name: "Hello-World", FullName: "octocat/Hello-World",
		Stars: 7, LastFetchAt: time.Now(),
	}
	svc1MustCreate(t, db, &cached)

	svc := newTestGitHubService("http://127.0.0.1:1")
	got, err := svc.FetchRepoInfo("https://github.com/octocat/Hello-World")
	if err != nil {
		t.Fatalf("FetchRepoInfo cache: %v", err)
	}
	if got.ID != cached.ID || got.Stars != 7 {
		t.Errorf("expected cached repo, got %+v", got)
	}
}

func TestGitHubService_FetchRepoInfo_UpdatesExisting(t *testing.T) {
	db := newServices1DB(t)
	oldFetch := time.Now().Add(-2 * time.Hour)
	existing := models.GitHubRepo{
		Owner: "octocat", Name: "Hello-World", FullName: "octocat/Hello-World",
		Stars: 1, FetchCount: 2, LastFetchAt: oldFetch,
	}
	svc1MustCreate(t, db, &existing)

	body := `{"stargazers_count": 10, "forks_count": 2}`
	ts := fakeGitHubServer(t, body, http.StatusOK)
	defer ts.Close()

	repo, err := newTestGitHubService(ts.URL).FetchRepoInfo("https://github.com/octocat/Hello-World")
	if err != nil {
		t.Fatalf("FetchRepoInfo: %v", err)
	}
	if repo.ID != existing.ID || repo.FetchCount != 3 || repo.Stars != 10 {
		t.Errorf("unexpected updated repo: %+v", repo)
	}
}

func TestGitHubService_FetchRepoInfo_NotFoundError(t *testing.T) {
	db := newServices1DB(t)
	ts := fakeGitHubServer(t, `{"message":"Not Found"}`, http.StatusNotFound)
	defer ts.Close()

	_, err := newTestGitHubService(ts.URL).FetchRepoInfo("https://github.com/octocat/Hello-World")
	if err == nil || !strings.Contains(err.Error(), "获取GitHub仓库信息失败") {
		t.Fatalf("expected fetch error, got %v", err)
	}

	var repo models.GitHubRepo
	if err := db.Where("full_name = ?", "octocat/Hello-World").First(&repo).Error; err != nil {
		t.Fatalf("expected 404 record created: %v", err)
	}
	if !repo.IsNotFound || repo.NotFoundCount != 1 {
		t.Errorf("expected repo marked not found, got %+v", repo)
	}
}

func TestGitHubService_FetchRepoInfo_NotFoundExisting(t *testing.T) {
	db := newServices1DB(t)
	existing := models.GitHubRepo{
		Owner: "octocat", Name: "Hello-World", FullName: "octocat/Hello-World",
		LastFetchAt: time.Now().Add(-2 * time.Hour),
	}
	svc1MustCreate(t, db, &existing)

	ts := fakeGitHubServer(t, `{"message":"404"}`, http.StatusNotFound)
	defer ts.Close()

	_, err := newTestGitHubService(ts.URL).FetchRepoInfo("https://github.com/octocat/Hello-World")
	if err == nil {
		t.Fatal("expected error")
	}
	var loaded models.GitHubRepo
	if err := db.First(&loaded, existing.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !loaded.IsNotFound || loaded.NotFoundCount != 1 {
		t.Errorf("expected existing repo marked not found, got %+v", loaded)
	}
}

func TestGitHubService_FetchRepoInfo_InvalidURL(t *testing.T) {
	svc := NewGitHubService("")
	if _, err := svc.FetchRepoInfo("not-a-valid-repo-url"); err == nil || !strings.Contains(err.Error(), "解析仓库URL失败") {
		t.Fatalf("expected parse error, got %v", err)
	}
}

func TestGitHubService_FetchRepoInfo_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	ts := fakeGitHubServer(t, `{"stargazers_count":1}`, http.StatusOK)
	defer ts.Close()
	_, err := newTestGitHubService(ts.URL).FetchRepoInfo("https://github.com/octocat/Hello-World")
	// 关闭连接后，查询缓存与保存都会失败
	if err == nil {
		t.Fatal("expected db error")
	}
}

func TestGitHubService_ConvertStatsToRepo(t *testing.T) {
	svc := NewGitHubService("")

	stats := map[string]any{
		"stars":          float64(5),
		"forks":          float64(3),
		"watchers":       float64(2),
		"issues":         float64(1),
		"pull_requests":  float64(4),
		"size":           float64(100),
		"description":    "d",
		"language":       "Go",
		"default_branch": "main",
		"private":        true,
		"fork":           true,
		"archived":       true,
		"created_at":     "2020-01-01T00:00:00Z",
		"updated_at":     "2026-01-01T00:00:00Z",
	}

	repo := svc.convertStatsToRepo("o", "r", "o/r", stats)
	if repo.Owner != "o" || repo.Name != "r" || repo.FullName != "o/r" {
		t.Errorf("unexpected identity: %+v", repo)
	}
	if repo.Stars != 5 || repo.Forks != 3 || repo.Watchers != 2 || repo.Issues != 1 || repo.PullReqs != 4 || repo.Size != 100 {
		t.Errorf("unexpected counts: %+v", repo)
	}
	if repo.Description != "d" || repo.Language != "Go" || repo.DefaultBranch != "main" {
		t.Errorf("unexpected strings: %+v", repo)
	}
	if !repo.IsPrivate || !repo.IsFork || !repo.IsArchived {
		t.Errorf("expected bool flags: %+v", repo)
	}
	if repo.CreatedAt.IsZero() || repo.UpdatedAt.IsZero() {
		t.Errorf("expected parsed times: %+v", repo)
	}

	// 错误类型的时间格式被忽略
	repo = svc.convertStatsToRepo("o", "r", "o/r", map[string]any{
		"created_at": "not-a-time",
		"updated_at": 123,
		"stars":      "5",
	})
	if !repo.CreatedAt.IsZero() || repo.Stars != 0 {
		t.Errorf("expected ignored invalid values, got %+v", repo)
	}

	// 空 stats 不 panic
	repo = svc.convertStatsToRepo("o", "r", "o/r", map[string]any{})
	if repo.FullName != "o/r" {
		t.Errorf("unexpected repo: %+v", repo)
	}

	// statsInt 兼容 int / int64 / int32 / float32 等数值类型
	repo = svc.convertStatsToRepo("o", "r", "o/r", map[string]any{
		"stars":         int(11),
		"forks":         int64(12),
		"watchers":      int32(13),
		"issues":        float32(14),
		"pull_requests": uint(15),
		"size":          "not-number",
	})
	if repo.Stars != 11 || repo.Forks != 12 || repo.Watchers != 13 || repo.Issues != 14 {
		t.Errorf("statsInt numeric conversion failed: %+v", repo)
	}
	if repo.PullReqs != 0 || repo.Size != 0 {
		t.Errorf("unsupported numeric types should be ignored: %+v", repo)
	}
}

func TestGitHubService_GetRepoByFullName(t *testing.T) {
	db := newServices1DB(t)
	repo := models.GitHubRepo{Owner: "o", Name: "r", FullName: "o/r", Stars: 3}
	svc1MustCreate(t, db, &repo)

	got, err := NewGitHubService("").GetRepoByFullName("o/r")
	if err != nil {
		t.Fatalf("GetRepoByFullName: %v", err)
	}
	if got.ID != repo.ID || got.Stars != 3 {
		t.Errorf("unexpected repo: %+v", got)
	}

	if _, err := NewGitHubService("").GetRepoByFullName("missing/x"); err == nil {
		t.Fatal("expected not found")
	}
}

func TestGitHubService_GetRepoByFullName_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if _, err := NewGitHubService("").GetRepoByFullName("o/r"); err == nil {
		t.Fatal("expected db error")
	}
}

func TestGitHubService_GetRepoHistory(t *testing.T) {
	db := newServices1DB(t)
	repo := models.GitHubRepo{Owner: "o", Name: "r", FullName: "o/r"}
	svc1MustCreate(t, db, &repo)

	old := models.GitHubRepoHistory{RepoID: repo.ID, Stars: 1}
	svc1MustCreate(t, db, &old)
	db.Model(&models.GitHubRepoHistory{}).Where("id = ?", old.ID).Update("created_at", time.Now().Add(-10*24*time.Hour))
	recent := models.GitHubRepoHistory{RepoID: repo.ID, Stars: 2}
	svc1MustCreate(t, db, &recent)

	history, err := NewGitHubService("").GetRepoHistory(repo.ID, 3)
	if err != nil {
		t.Fatalf("GetRepoHistory: %v", err)
	}
	if len(history) != 1 || history[0].Stars != 2 {
		t.Errorf("expected only recent history, got %+v", history)
	}
}

func TestGitHubService_GetRepoHistory_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if _, err := NewGitHubService("").GetRepoHistory(1, 3); err == nil {
		t.Fatal("expected db error")
	}
}

func TestGitHubService_GetRepoChanges(t *testing.T) {
	db := newServices1DB(t)
	svc := NewGitHubService("")

	// 无记录
	if _, _, err := svc.GetRepoChanges(1); err == nil || !strings.Contains(err.Error(), "没有足够的历史记录") {
		t.Errorf("expected insufficient history error, got %v", err)
	}

	repo := models.GitHubRepo{Owner: "o", Name: "r", FullName: "o/r"}
	svc1MustCreate(t, db, &repo)
	h1 := models.GitHubRepoHistory{RepoID: repo.ID, Stars: 1}
	svc1MustCreate(t, db, &h1)
	time.Sleep(2 * time.Millisecond)
	h2 := models.GitHubRepoHistory{RepoID: repo.ID, Stars: 2}
	svc1MustCreate(t, db, &h2)

	// 两条记录：返回最新和前一条
	latest, previous, err := svc.GetRepoChanges(repo.ID)
	if err != nil {
		t.Fatalf("GetRepoChanges: %v", err)
	}
	if latest.Stars != 2 || previous.Stars != 1 {
		t.Errorf("unexpected changes: latest=%+v previous=%+v", latest, previous)
	}

	// 只有一条记录：previous 为 nil
	db.Where("id = ?", h2.ID).Delete(&models.GitHubRepoHistory{})
	only, prev, err := svc.GetRepoChanges(repo.ID)
	if err != nil {
		t.Fatalf("GetRepoChanges single: %v", err)
	}
	if only == nil || prev != nil {
		t.Errorf("unexpected single result: only=%+v prev=%+v", only, prev)
	}
}

func TestGitHubService_GetRepoChanges_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if _, _, err := NewGitHubService("").GetRepoChanges(1); err == nil {
		t.Fatal("expected db error")
	}
}

func TestGitHubService_BatchFetchRepos(t *testing.T) {
	newServices1DB(t)
	ts := fakeGitHubServer(t, `{"stargazers_count":1}`, http.StatusOK)
	defer ts.Close()
	svc := newTestGitHubService(ts.URL)

	repos, errs := svc.BatchFetchRepos([]string{"https://github.com/o/r1", "not-valid"})
	if len(repos) != 1 || len(errs) != 1 {
		t.Errorf("expected 1 repo and 1 error, got %d repos %d errors", len(repos), len(errs))
	}
	if len(errs) > 0 && (!strings.Contains(errs[0].Error(), "not-valid") || !strings.Contains(errs[0].Error(), "失败")) {
		t.Errorf("unexpected error: %v", errs[0])
	}

	// 空输入
	repos, errs = svc.BatchFetchRepos(nil)
	if len(repos) != 0 || len(errs) != 0 {
		t.Errorf("expected empty results, got %d/%d", len(repos), len(errs))
	}
}

func TestGitHubService_RefreshRepoInfo(t *testing.T) {
	newServices1DB(t)
	ts := fakeGitHubServer(t, `{"stargazers_count":10}`, http.StatusOK)
	defer ts.Close()
	svc := newTestGitHubService(ts.URL)

	repo, err := svc.RefreshRepoInfo("https://github.com/o/r")
	if err != nil {
		t.Fatalf("RefreshRepoInfo new: %v", err)
	}
	if repo.ID == 0 || repo.FetchCount != 1 || repo.Stars != 10 {
		t.Errorf("unexpected repo: %+v", repo)
	}

	// 已存在则更新
	repo2, err := svc.RefreshRepoInfo("https://github.com/o/r")
	if err != nil {
		t.Fatalf("RefreshRepoInfo existing: %v", err)
	}
	if repo2.ID != repo.ID || repo2.FetchCount != 2 {
		t.Errorf("unexpected updated repo: %+v", repo2)
	}

	// 解析错误
	if _, err := svc.RefreshRepoInfo("bad-url"); err == nil || !strings.Contains(err.Error(), "解析仓库URL失败") {
		t.Errorf("expected parse error, got %v", err)
	}

	// API 错误
	badTS := fakeGitHubServer(t, `{"message":"oops"}`, http.StatusBadRequest)
	defer badTS.Close()
	if _, err := newTestGitHubService(badTS.URL).RefreshRepoInfo("https://github.com/o/r"); err == nil || !strings.Contains(err.Error(), "获取GitHub仓库信息失败") {
		t.Errorf("expected api error, got %v", err)
	}
}

func TestGitHubService_RefreshRepoInfo_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	ts := fakeGitHubServer(t, `{"stargazers_count":1}`, http.StatusOK)
	defer ts.Close()
	if _, err := newTestGitHubService(ts.URL).RefreshRepoInfo("https://github.com/o/r"); err == nil {
		t.Fatal("expected db error")
	}
}

func TestGitHubService_SaveRepoHistory_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	err := NewGitHubService("").saveRepoHistory(&models.GitHubRepo{ID: 1, Stars: 1})
	if err == nil {
		t.Fatal("expected db error")
	}
}

func TestGitHubService_FetchRepoInfoWithUserToken_NoToken(t *testing.T) {
	db := newServices1DB(t)
	owner := models.User{Username: "owner", Email: "owner@x.com"}
	svc1MustCreateUser(t, db, &owner)
	product := models.Product{Name: "p", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)

	ts := fakeGitHubServer(t, `{"stargazers_count":3}`, http.StatusOK)
	defer ts.Close()
	withFakeGitHubBaseURL(t, ts.URL)

	svc := NewGitHubService("")
	repo, err := svc.FetchRepoInfoWithUserToken("https://github.com/o/r", product.ID)
	if err != nil {
		t.Fatalf("expected unauthenticated fallback to succeed: %v", err)
	}
	if repo == nil || repo.FullName != "o/r" || repo.Stars != 3 {
		t.Errorf("unexpected repo: %+v", repo)
	}
}

func TestGitHubService_FetchRepoInfoWithUserToken_MissingProduct(t *testing.T) {
	newServices1DB(t)
	svc := NewGitHubService("")
	if _, err := svc.FetchRepoInfoWithUserToken("https://github.com/o/r", 4242); err == nil || !strings.Contains(err.Error(), "获取产品信息失败") {
		t.Fatalf("expected product lookup error, got %v", err)
	}
}

func TestGitHubService_FetchRepoInfoWithUserToken_WithValidToken(t *testing.T) {
	db := newServices1DB(t)
	owner := models.User{Username: "owner", Email: "owner@x.com"}
	svc1MustCreateUser(t, db, &owner)

	product := models.Product{Name: "p", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)

	ts := fakeGitHubServer(t, `{"stargazers_count":3}`, http.StatusOK)
	defer ts.Close()
	withFakeGitHubBaseURL(t, ts.URL)

	tokenSvc := NewGitHubApiTokenService()
	enc, err := tokenSvc.encrypt("ghp_plain")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	ghToken := models.GitHubApiToken{UserID: owner.ID, Name: "t", Token: enc, IsActive: true, TestStatus: "success"}
	if err := db.Create(&ghToken).Error; err != nil {
		t.Fatalf("create token: %v", err)
	}

	svc := NewGitHubService("")
	repo, err := svc.FetchRepoInfoWithUserToken("https://github.com/o/r", product.ID)
	if err != nil {
		t.Fatalf("FetchRepoInfoWithUserToken: %v", err)
	}
	if repo == nil || repo.FullName != "o/r" || repo.Stars != 3 {
		t.Errorf("unexpected repo: %+v", repo)
	}

	var usage models.GitHubApiTokenUsageLog
	if err := db.Where("token_id = ? AND action = ?", ghToken.ID, "fetch_repo").First(&usage).Error; err != nil {
		t.Fatalf("expected usage log: %v", err)
	}
	if usage.UserID != owner.ID || usage.RepoURL != "https://github.com/o/r" || !usage.Success {
		t.Errorf("unexpected usage log: %+v", usage)
	}

	var loaded models.GitHubApiToken
	if err := db.First(&loaded, ghToken.ID).Error; err != nil {
		t.Fatalf("reload token: %v", err)
	}
	if loaded.LastUsedAt == nil {
		t.Error("expected token marked used")
	}
}

func TestGitHubService_RefreshRepoInfoWithUserToken_MissingProduct(t *testing.T) {
	newServices1DB(t)
	svc := NewGitHubService("")
	if _, err := svc.RefreshRepoInfoWithUserToken("https://github.com/o/r", 4242); err == nil || !strings.Contains(err.Error(), "获取产品信息失败") {
		t.Fatalf("expected product lookup error, got %v", err)
	}
}

func TestGitHubService_RefreshRepoInfoWithUserToken_NoTokenFallsBack(t *testing.T) {
	db := newServices1DB(t)
	owner := models.User{Username: "owner", Email: "owner@x.com"}
	svc1MustCreateUser(t, db, &owner)
	product := models.Product{Name: "p", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)

	ts := fakeGitHubServer(t, `{"stargazers_count":4}`, http.StatusOK)
	defer ts.Close()
	withFakeGitHubBaseURL(t, ts.URL)

	svc := newTestGitHubService(ts.URL)
	repo, err := svc.RefreshRepoInfoWithUserToken("https://github.com/o/r", product.ID)
	if err != nil {
		t.Fatalf("RefreshRepoInfoWithUserToken fallback: %v", err)
	}
	if repo == nil || repo.Stars != 4 {
		t.Errorf("unexpected repo: %+v", repo)
	}
}

func TestGitHubService_RefreshRepoInfoWithUserToken_DecryptFailureFallsBack(t *testing.T) {
	db := newServices1DB(t)
	owner := models.User{Username: "owner", Email: "owner@x.com"}
	svc1MustCreateUser(t, db, &owner)
	product := models.Product{Name: "p", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)

	badToken := models.GitHubApiToken{UserID: owner.ID, Name: "bad", Token: "not-base64", IsActive: true, TestStatus: "success"}
	if err := db.Create(&badToken).Error; err != nil {
		t.Fatalf("create bad token: %v", err)
	}

	ts := fakeGitHubServer(t, `{"stargazers_count":5}`, http.StatusOK)
	defer ts.Close()

	svc := newTestGitHubService(ts.URL)
	repo, err := svc.RefreshRepoInfoWithUserToken("https://github.com/o/r", product.ID)
	if err != nil {
		t.Fatalf("RefreshRepoInfoWithUserToken decrypt fallback: %v", err)
	}
	if repo == nil || repo.Stars != 5 {
		t.Errorf("unexpected repo: %+v", repo)
	}
}

func TestGitHubService_RefreshRepoInfoWithUserToken_ValidToken(t *testing.T) {
	db := newServices1DB(t)
	owner := models.User{Username: "owner", Email: "owner@x.com"}
	svc1MustCreateUser(t, db, &owner)
	product := models.Product{Name: "p", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)

	ts := fakeGitHubServer(t, `{"stargazers_count":6}`, http.StatusOK)
	defer ts.Close()
	withFakeGitHubBaseURL(t, ts.URL)

	tokenSvc := NewGitHubApiTokenService()
	enc, err := tokenSvc.encrypt("ghp_plain")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	ghToken := models.GitHubApiToken{UserID: owner.ID, Name: "t", Token: enc, IsActive: true, TestStatus: "success"}
	if err := db.Create(&ghToken).Error; err != nil {
		t.Fatalf("create token: %v", err)
	}

	svc := NewGitHubService("")
	repo, err := svc.RefreshRepoInfoWithUserToken("https://github.com/o/r", product.ID)
	if err != nil {
		t.Fatalf("RefreshRepoInfoWithUserToken: %v", err)
	}
	if repo == nil || repo.Stars != 6 {
		t.Errorf("unexpected repo: %+v", repo)
	}
	var usage models.GitHubApiTokenUsageLog
	if err := db.Where("token_id = ? AND action = ?", ghToken.ID, "refresh_repo").First(&usage).Error; err != nil {
		t.Fatalf("expected usage log: %v", err)
	}
	if usage.UserID != owner.ID || !usage.Success {
		t.Errorf("unexpected usage log: %+v", usage)
	}
}

func TestParseRepoURLVariantsUsedByService(t *testing.T) {
	// 覆盖服务依赖的多种 URL 形式
	repos := []string{
		"https://github.com/owner/repo",
		"https://github.com/owner/repo.git",
		"git@github.com:owner/repo.git",
		"owner/repo",
	}
	for _, raw := range repos {
		owner, name, err := githublib.ParseRepoURL(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		if owner != "owner" || name != "repo" {
			t.Errorf("parse %q => %q/%q", raw, owner, name)
		}
	}

	if _, _, err := githublib.ParseRepoURL("bad"); err == nil {
		t.Error("expected parse error for invalid URL")
	}
}

func TestGitHubService_FetchRepoInfoWithUserToken_APIError(t *testing.T) {
	db := newServices1DB(t)
	owner := models.User{Username: "owner", Email: "owner@x.com"}
	svc1MustCreateUser(t, db, &owner)
	product := models.Product{Name: "p", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)

	ts := fakeGitHubServer(t, `{"message":"Not Found"}`, http.StatusNotFound)
	defer ts.Close()
	withFakeGitHubBaseURL(t, ts.URL)

	tokenSvc := NewGitHubApiTokenService()
	enc, err := tokenSvc.encrypt("ghp_plain")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	ghToken := models.GitHubApiToken{UserID: owner.ID, Name: "t", Token: enc, IsActive: true, TestStatus: "success"}
	if err := db.Create(&ghToken).Error; err != nil {
		t.Fatalf("create token: %v", err)
	}

	svc := NewGitHubService("")
	repo, err := svc.FetchRepoInfoWithUserToken("https://github.com/o/r", product.ID)
	if err == nil || repo != nil {
		t.Fatalf("expected fetch error, got repo=%+v err=%v", repo, err)
	}
	var usage models.GitHubApiTokenUsageLog
	if err := db.Where("token_id = ? AND action = ?", ghToken.ID, "fetch_repo").First(&usage).Error; err != nil {
		t.Fatalf("expected usage log: %v", err)
	}
	if usage.Success || usage.ErrorMsg == "" {
		t.Errorf("expected failed usage log, got %+v", usage)
	}
}

func TestGitHubService_RefreshRepoInfoWithUserToken_FetchError(t *testing.T) {
	db := newServices1DB(t)
	owner := models.User{Username: "owner", Email: "owner@x.com"}
	svc1MustCreateUser(t, db, &owner)
	product := models.Product{Name: "p", OwnerID: owner.ID}
	svc1MustCreateProduct(t, db, &product)

	ts := fakeGitHubServer(t, `{"message":"Not Found"}`, http.StatusNotFound)
	defer ts.Close()
	withFakeGitHubBaseURL(t, ts.URL)

	tokenSvc := NewGitHubApiTokenService()
	enc, err := tokenSvc.encrypt("ghp_plain")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	ghToken := models.GitHubApiToken{UserID: owner.ID, Name: "t", Token: enc, IsActive: true, TestStatus: "success"}
	if err := db.Create(&ghToken).Error; err != nil {
		t.Fatalf("create token: %v", err)
	}

	svc := NewGitHubService("")
	repo, err := svc.RefreshRepoInfoWithUserToken("https://github.com/o/r", product.ID)
	if err == nil || repo != nil {
		t.Fatalf("expected refresh error, got repo=%+v err=%v", repo, err)
	}
	var usage models.GitHubApiTokenUsageLog
	if err := db.Where("token_id = ? AND action = ?", ghToken.ID, "refresh_repo").First(&usage).Error; err != nil {
		t.Fatalf("expected usage log: %v", err)
	}
	if usage.Success || usage.ErrorMsg == "" {
		t.Errorf("expected failed usage log, got %+v", usage)
	}
}
