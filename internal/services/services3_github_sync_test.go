package services

import (
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

func TestExecuteGitHubSyncTaskSuccessFromCache(t *testing.T) {
	svc, db := setupExecutorForService3(t)

	// 预置一份「刚抓取过」的仓库缓存，FetchRepoInfo 会直接命中缓存、完全不访问网络。
	now := time.Now()
	cached := &models.GitHubRepo{
		Owner:       "octocat",
		Name:        "Hello-World",
		FullName:    "octocat/Hello-World",
		Stars:       120,
		Forks:       30,
		Watchers:    70,
		Issues:      5,
		PullReqs:    6,
		LastFetchAt: now,
	}
	svc3MustCreate(t, db, cached)

	owner := &models.User{Username: "owner3", Email: "owner3@x.com"}
	svc3MustCreateUser(t, db, owner)
	product := &models.Product{Name: "p", OwnerID: owner.ID, GithubRepo: "octocat/Hello-World"}
	svc3MustCreateProduct(t, db, product)

	// 覆盖全部 github_ 指标类型 + 一个未知类型（走 default continue 分支）
	metricTypes := []string{"github_star", "github_fork", "github_watch", "github_issue", "github_pr", "github_unknown"}
	for _, mt := range metricTypes {
		svc3MustCreate(t, db, &models.Metric{ProductID: product.ID, Name: mt, Type: mt, Enabled: true})
	}

	task := svc3CreateTask(t, db, models.TaskTypeGitHubSync, `{"batch_size":5,"timeout":30}`)
	output, err := svc.executeGitHubSyncTask(task)
	if err != nil {
		t.Fatalf("executeGitHubSyncTask: %v", err)
	}
	if !strings.Contains(output, "成功 5 个") || !strings.Contains(output, "失败 0 个") {
		t.Fatalf("unexpected output: %s", output)
	}

	var reports int64
	db.Model(&models.MetricReport{}).Count(&reports)
	if reports != 5 {
		t.Fatalf("reports = %d want 5", reports)
	}
	// 校验各指标映射值
	var starReport models.MetricReport
	db.Joins("JOIN metrics ON metrics.id = metric_reports.metric_id").
		Where("metrics.type = ?", "github_star").First(&starReport)
	if starReport.Value != 120 {
		t.Fatalf("star report value = %v want 120", starReport.Value)
	}
	var issueReport models.MetricReport
	db.Joins("JOIN metrics ON metrics.id = metric_reports.metric_id").
		Where("metrics.type = ?", "github_issue").First(&issueReport)
	if issueReport.Value != 5 {
		t.Fatalf("issue report value = %v want 5", issueReport.Value)
	}

	// 仓库级别日志应为 success
	var detailLogs int64
	db.Model(&models.ScheduledTaskLog{}).Where("task_id = ? AND status = ?", task.ID, "success").Count(&detailLogs)
	if detailLogs != 1 {
		t.Fatalf("detail logs = %d want 1", detailLogs)
	}
}

func TestExecuteGitHubSyncTaskFetchFailure(t *testing.T) {
	svc, db := setupExecutorForService3(t)

	// 预置一个「多次 404 且刚检查过」的仓库记录，FetchRepoInfo 会跳过抓取并返回错误，
	// 从而命中 executeGitHubSyncTask 的同步失败分支，且不依赖网络。
	checkedAt := time.Now()
	svc3MustCreate(t, db, &models.GitHubRepo{
		Owner:         "octocat",
		Name:          "Hello-World",
		FullName:      "octocat/Hello-World",
		IsNotFound:    true,
		NotFoundCount: 3,
		LastCheckAt:   &checkedAt,
	})

	owner := &models.User{Username: "owner4", Email: "owner4@x.com"}
	svc3MustCreateUser(t, db, owner)
	product := &models.Product{Name: "p", OwnerID: owner.ID, GithubRepo: "octocat/Hello-World"}
	svc3MustCreateProduct(t, db, product)
	svc3MustCreate(t, db, &models.Metric{ProductID: product.ID, Name: "stars", Type: "github_star", Enabled: true})

	task := svc3CreateTask(t, db, models.TaskTypeGitHubSync, `{}`)
	output, err := svc.executeGitHubSyncTask(task)
	if err == nil || !strings.Contains(err.Error(), "部分GitHub同步失败") {
		t.Fatalf("expected partial failure, got %v", err)
	}
	if !strings.Contains(output, "同步GitHub仓库") {
		t.Fatalf("unexpected output: %s", output)
	}

	var errorLogs int64
	db.Model(&models.ScheduledTaskLog{}).Where("task_id = ? AND status = ?", task.ID, "error").Count(&errorLogs)
	if errorLogs != 1 {
		t.Fatalf("detail error logs = %d want 1", errorLogs)
	}
}
