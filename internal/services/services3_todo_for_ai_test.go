package services

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

func svc3SetupTodo(t *testing.T) (*TodoForAIService, *gorm.DB) {
	t.Helper()
	db := setupTestDBForService3(t,
		&models.User{},
		&models.GitHubApiToken{},
		&models.GitHubApiTokenUsageLog{},
		&models.TodoForAIProject{},
		&models.TodoForAITask{},
		&models.TodoForAITaskFeedback{},
		&models.TodoForAISyncLog{},
	)
	svc := NewTodoForAIService()
	return svc, db
}

// svc3AddActiveToken 直接写入一个「测试通过」的加密 token（绕过异步 GitHub 探测）。
func svc3AddActiveToken(t *testing.T, db *gorm.DB, userID uint) *models.GitHubApiToken {
	t.Helper()
	enc := NewGitHubApiTokenService()
	encrypted, err := enc.encrypt("ghp_token")
	if err != nil {
		t.Fatalf("encrypt token: %v", err)
	}
	token := &models.GitHubApiToken{
		UserID:     userID,
		Name:       "test",
		Token:      encrypted,
		IsActive:   true,
		TestStatus: "success",
	}
	svc3MustCreate(t, db, token)
	return token
}

func TestTodoConstructor(t *testing.T) {
	svc := NewTodoForAIService()
	if svc.baseURL != "https://todo4ai.org/api" {
		t.Fatalf("unexpected baseURL %q", svc.baseURL)
	}
	if svc.client == nil || svc.client.Timeout != 30*time.Second {
		t.Fatalf("unexpected client: %+v", svc.client)
	}
}

func TestSyncProjectsNoToken(t *testing.T) {
	svc, db := svc3SetupTodo(t)
	// 用户 1 没有任何 token
	err := svc.SyncProjects(1)
	if err == nil || !strings.Contains(err.Error(), "未找到有效的GitHub API Token") {
		t.Fatalf("unexpected error: %v", err)
	}

	var logs []models.TodoForAISyncLog
	db.Find(&logs)
	if len(logs) != 1 {
		t.Fatalf("expected 1 sync log, got %d", len(logs))
	}
	if logs[0].Status != "failed" || logs[0].UserID != 1 {
		t.Fatalf("unexpected sync log: %+v", logs[0])
	}
}

func TestSyncProjectsSuccessAndUpdate(t *testing.T) {
	svc, db := svc3SetupTodo(t)
	svc3AddActiveToken(t, db, 1)

	// 预置同名项目用于走「更新」分支
	svc3MustCreate(t, db, &models.TodoForAIProject{Name: "existing", OwnerID: 1, Description: "old"})

	payload := `{"projects":[
		{"id":1,"name":"existing","description":"new","github_url":"https://github.com/a/b","status":"active","color":"#fff"},
		{"id":2,"name":"fresh","description":"desc","github_url":"https://github.com/c/d","local_url":"http://l","production_url":"http://p","project_context":"ctx","status":"active","color":"#000"}
	]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/projects" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer ghp_token" {
			t.Fatalf("unexpected auth header %q (token should be decrypted before use)", got)
		}
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()
	svc.baseURL = srv.URL

	if err := svc.SyncProjects(1); err != nil {
		t.Fatalf("SyncProjects: %v", err)
	}

	var projects []models.TodoForAIProject
	db.Where("owner_id = ?", 1).Order("name ASC").Find(&projects)
	if len(projects) != 2 {
		t.Fatalf("projects = %d want 2", len(projects))
	}
	if projects[0].Name != "existing" || projects[0].Description != "new" {
		t.Fatalf("existing project not updated: %+v", projects[0])
	}
	if projects[1].Name != "fresh" || projects[1].ProjectContext != "ctx" {
		t.Fatalf("fresh project missing fields: %+v", projects[1])
	}

	var log models.TodoForAISyncLog
	db.Order("id DESC").First(&log)
	if log.Status != "success" || log.SyncedCount != 2 || log.ErrorCount != 0 {
		t.Fatalf("unexpected log: %+v", log)
	}
}

func TestSyncProjectsFetchError(t *testing.T) {
	svc, db := svc3SetupTodo(t)
	svc3AddActiveToken(t, db, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("denied"))
	}))
	defer srv.Close()
	svc.baseURL = srv.URL

	err := svc.SyncProjects(1)
	if err == nil || !strings.Contains(err.Error(), "API请求失败") {
		t.Fatalf("unexpected error: %v", err)
	}

	var log models.TodoForAISyncLog
	db.Order("id DESC").First(&log)
	if log.Status != "failed" || !strings.Contains(log.Message, "获取项目列表失败") {
		t.Fatalf("unexpected log: %+v", log)
	}
}

func TestFetchProjectsErrors(t *testing.T) {
	cases := []struct {
		name    string
		handler http.HandlerFunc
		baseURL string
		wantErr string
	}{
		{"non-200", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("boom"))
		}, "", "API请求失败，状态码: 500"},
		{"invalid json", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("not json"))
		}, "", "invalid character"},
		{"network error", nil, "http://127.0.0.1:1", "connection refused"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := NewTodoForAIService()
			if tc.handler != nil {
				srv := httptest.NewServer(tc.handler)
				defer srv.Close()
				svc.baseURL = srv.URL
			} else {
				svc.baseURL = tc.baseURL
			}
			_, err := svc.fetchProjects("tok")
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.wantErr)) {
				t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestGetSyncedProjectsAndLogs(t *testing.T) {
	svc, db := svc3SetupTodo(t)
	svc3MustCreate(t, db, &models.TodoForAIProject{Name: "p1", OwnerID: 1})
	svc3MustCreate(t, db, &models.TodoForAIProject{Name: "p2", OwnerID: 2})
	for i := 0; i < 3; i++ {
		svc3MustCreate(t, db, &models.TodoForAISyncLog{UserID: 1, SyncType: "projects", Status: "success"})
	}
	svc3MustCreate(t, db, &models.TodoForAISyncLog{UserID: 2, SyncType: "projects", Status: "success"})

	projects, err := svc.GetSyncedProjects(1)
	if err != nil {
		t.Fatalf("GetSyncedProjects: %v", err)
	}
	if len(projects) != 1 || projects[0].Name != "p1" {
		t.Fatalf("unexpected projects: %+v", projects)
	}

	logs, err := svc.GetSyncLogs(1, 2)
	if err != nil {
		t.Fatalf("GetSyncLogs: %v", err)
	}
	if len(logs) != 2 {
		t.Fatalf("logs = %d want 2", len(logs))
	}

	setupClosedDBForService3(t)
	if _, err := NewTodoForAIService().GetSyncedProjects(1); err == nil {
		t.Fatalf("expected error")
	}
	if _, err := NewTodoForAIService().GetSyncLogs(1, 10); err == nil {
		t.Fatalf("expected error")
	}
}

func TestCreateTaskNoToken(t *testing.T) {
	svc, _ := svc3SetupTodo(t)
	err := svc.CreateTask(1, "proj", &models.TodoForAITask{Title: "t"})
	if err == nil || !strings.Contains(err.Error(), "未找到有效的GitHub API Token") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestCreateTaskSuccess(t *testing.T) {
	svc, db := svc3SetupTodo(t)
	svc3AddActiveToken(t, db, 1)

	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/tasks" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		buf := make([]byte, 4096)
		n, _ := r.Body.Read(buf)
		gotBody = string(buf[:n])
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	svc.baseURL = srv.URL

	task := &models.TodoForAITask{Title: "do", Content: "c", Status: "todo", Priority: "high", Tags: "[]", RelatedFiles: "[]"}
	if err := svc.CreateTask(1, "proj", task); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if !strings.Contains(gotBody, `"project_name":"proj"`) || !strings.Contains(gotBody, `"title":"do"`) {
		t.Fatalf("payload missing fields: %s", gotBody)
	}
}

func TestCreateTaskAPIError(t *testing.T) {
	svc := NewTodoForAIService()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("bad"))
	}))
	defer srv.Close()
	svc.baseURL = srv.URL

	err := svc.createTaskAPI("tok", "proj", &models.TodoForAITask{Title: "t"})
	if err == nil || !strings.Contains(err.Error(), "创建任务失败") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestCreateTaskAPINetworkError(t *testing.T) {
	svc := NewTodoForAIService()
	svc.baseURL = "http://127.0.0.1:1"
	err := svc.createTaskAPI("tok", "proj", &models.TodoForAITask{Title: "t"})
	if err == nil {
		t.Fatalf("expected network error")
	}
}

func TestSubmitTaskFeedback(t *testing.T) {
	svc, db := svc3SetupTodo(t)

	// 无 token
	if err := svc.SubmitTaskFeedback(1, &models.TodoForAITaskFeedback{}); err == nil {
		t.Fatalf("expected no-token error")
	}

	svc3AddActiveToken(t, db, 1)

	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 4096)
		n, _ := r.Body.Read(buf)
		gotBody = string(buf[:n])
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	svc.baseURL = srv.URL

	fb := &models.TodoForAITaskFeedback{TaskID: 5, ProjectName: "proj", FeedbackContent: "ok", Status: "done", AIIdentifier: "ai-1"}
	if err := svc.SubmitTaskFeedback(1, fb); err != nil {
		t.Fatalf("SubmitTaskFeedback: %v", err)
	}
	if !strings.Contains(gotBody, `"feedback_content":"ok"`) || !strings.Contains(gotBody, `"ai_identifier":"ai-1"`) {
		t.Fatalf("payload missing fields: %s", gotBody)
	}
}

func TestSubmitFeedbackAPIError(t *testing.T) {
	svc := NewTodoForAIService()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte("nope"))
	}))
	defer srv.Close()
	svc.baseURL = srv.URL

	err := svc.submitFeedbackAPI("tok", &models.TodoForAITaskFeedback{})
	if err == nil || !strings.Contains(err.Error(), "提交反馈失败") {
		t.Fatalf("unexpected error: %v", err)
	}

	svc.baseURL = "http://127.0.0.1:1"
	if err := svc.submitFeedbackAPI("tok", &models.TodoForAITaskFeedback{}); err == nil {
		t.Fatalf("expected network error")
	}
}

func TestSyncProjectsDecryptFailure(t *testing.T) {
	svc, db := svc3SetupTodo(t)
	// 写入一条「测试通过」但密文损坏的 token，触发解密失败分支
	svc3MustCreate(t, db, &models.GitHubApiToken{
		UserID: 1, Name: "broken", Token: "not-base64", IsActive: true, TestStatus: "success",
	})
	err := svc.SyncProjects(1)
	if err == nil || !strings.Contains(err.Error(), "解密GitHub API Token失败") {
		t.Fatalf("unexpected error: %v", err)
	}
	var log models.TodoForAISyncLog
	db.Order("id DESC").First(&log)
	if log.Status != "failed" || !strings.Contains(log.Message, "解密") {
		t.Fatalf("unexpected log: %+v", log)
	}
}

func TestCreateTaskAndFeedbackDecryptFailure(t *testing.T) {
	svc, db := svc3SetupTodo(t)
	svc3MustCreate(t, db, &models.GitHubApiToken{
		UserID: 1, Name: "broken", Token: "not-base64", IsActive: true, TestStatus: "success",
	})
	if err := svc.CreateTask(1, "p", &models.TodoForAITask{Title: "t"}); err == nil ||
		!strings.Contains(err.Error(), "解密GitHub API Token失败") {
		t.Fatalf("CreateTask: unexpected error %v", err)
	}
	if err := svc.SubmitTaskFeedback(1, &models.TodoForAITaskFeedback{}); err == nil ||
		!strings.Contains(err.Error(), "解密GitHub API Token失败") {
		t.Fatalf("SubmitTaskFeedback: unexpected error %v", err)
	}
}
