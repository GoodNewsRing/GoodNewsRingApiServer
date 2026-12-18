package services

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// TodoForAIService Todo For AI集成服务
type TodoForAIService struct {
	baseURL string
	client  *http.Client
}

// NewTodoForAIService 创建新的Todo For AI服务
func NewTodoForAIService() *TodoForAIService {
	return &TodoForAIService{
		baseURL: "https://todo4ai.org/api", // Todo For AI的API地址
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// SyncProjects 同步项目列表
func (s *TodoForAIService) SyncProjects(userID uint) error {
	log.Printf("开始同步Todo For AI项目列表，用户ID: %d", userID)

	// 创建同步日志
	syncLog := &models.TodoForAISyncLog{
		UserID:   userID,
		SyncType: "projects",
		Status:   "in_progress",
		Message:  "开始同步项目列表",
	}
	database.DB.Create(syncLog)

	// 获取用户的GitHub API Token
	tokenService := NewGitHubApiTokenService()
	tokens, err := tokenService.GetActiveTokensForUser(userID)
	if err != nil || len(tokens) == 0 {
		syncLog.Status = "failed"
		syncLog.Message = "未找到有效的GitHub API Token"
		database.DB.Save(syncLog)
		return fmt.Errorf("未找到有效的GitHub API Token")
	}

	// 使用第一个有效的token
	token := tokens[0]

	// Token 在数据库中是加密存储的，调用外部 API 前必须解密，
	// 否则会把密文当作 Bearer Token 发出去。
	plainToken, err := tokenService.GetDecryptedToken(token.ID)
	if err != nil {
		syncLog.Status = "failed"
		syncLog.Message = fmt.Sprintf("解密GitHub API Token失败: %v", err)
		database.DB.Save(syncLog)
		return fmt.Errorf("解密GitHub API Token失败: %v", err)
	}

	// 调用Todo For AI API获取项目列表
	projects, err := s.fetchProjects(plainToken)
	if err != nil {
		syncLog.Status = "failed"
		syncLog.Message = fmt.Sprintf("获取项目列表失败: %v", err)
		database.DB.Save(syncLog)
		return err
	}

	// 保存项目到数据库
	syncedCount := 0
	errorCount := 0

	for _, project := range projects {
		todoProject := &models.TodoForAIProject{
			Name:           project.Name,
			Description:    project.Description,
			GithubURL:      project.GithubURL,
			LocalURL:       project.LocalURL,
			ProductionURL:  project.ProductionURL,
			ProjectContext: project.ProjectContext,
			Status:         project.Status,
			Color:          project.Color,
			OwnerID:        userID,
			LastActivityAt: project.LastActivityAt,
		}

		// 检查项目是否已存在
		var existingProject models.TodoForAIProject
		result := database.DB.Where("name = ? AND owner_id = ?", project.Name, userID).First(&existingProject)

		if result.Error != nil {
			// 项目不存在，创建新项目
			if err := database.DB.Create(todoProject).Error; err != nil {
				log.Printf("创建项目失败: %v", err)
				errorCount++
			} else {
				syncedCount++
			}
		} else {
			// 项目已存在，更新项目信息
			existingProject.Description = project.Description
			existingProject.GithubURL = project.GithubURL
			existingProject.LocalURL = project.LocalURL
			existingProject.ProductionURL = project.ProductionURL
			existingProject.ProjectContext = project.ProjectContext
			existingProject.Status = project.Status
			existingProject.Color = project.Color
			existingProject.LastActivityAt = project.LastActivityAt

			if err := database.DB.Save(&existingProject).Error; err != nil {
				log.Printf("更新项目失败: %v", err)
				errorCount++
			} else {
				syncedCount++
			}
		}
	}

	// 更新同步日志
	syncLog.Status = "success"
	syncLog.Message = fmt.Sprintf("同步完成，成功: %d, 失败: %d", syncedCount, errorCount)
	syncLog.SyncedCount = syncedCount
	syncLog.ErrorCount = errorCount
	database.DB.Save(syncLog)

	log.Printf("Todo For AI项目同步完成，成功: %d, 失败: %d", syncedCount, errorCount)
	return nil
}

// fetchProjects 从Todo For AI API获取项目列表
func (s *TodoForAIService) fetchProjects(token string) ([]ProjectResponse, error) {
	url := s.baseURL + "/projects"

	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("API请求失败，状态码: %d, 响应: %s", resp.StatusCode, string(body))
	}

	var response struct {
		Projects []ProjectResponse `json:"projects"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&response); err != nil {
		return nil, err
	}

	return response.Projects, nil
}

// ProjectResponse Todo For AI项目响应结构
type ProjectResponse struct {
	ID             uint       `json:"id"`
	Name           string     `json:"name"`
	Description    string     `json:"description"`
	GithubURL      string     `json:"github_url"`
	LocalURL       string     `json:"local_url"`
	ProductionURL  string     `json:"production_url"`
	ProjectContext string     `json:"project_context"`
	Status         string     `json:"status"`
	Color          string     `json:"color"`
	OwnerID        uint       `json:"owner_id"`
	LastActivityAt *time.Time `json:"last_activity_at"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// GetSyncedProjects 获取已同步的项目列表
func (s *TodoForAIService) GetSyncedProjects(userID uint) ([]models.TodoForAIProject, error) {
	var projects []models.TodoForAIProject
	err := database.DB.Where("owner_id = ?", userID).Find(&projects).Error
	return projects, err
}

// GetSyncLogs 获取同步日志
func (s *TodoForAIService) GetSyncLogs(userID uint, limit int) ([]models.TodoForAISyncLog, error) {
	var logs []models.TodoForAISyncLog
	err := database.DB.Where("user_id = ?", userID).
		Order("created_at DESC").
		Limit(limit).
		Find(&logs).Error
	return logs, err
}

// CreateTask 创建任务
func (s *TodoForAIService) CreateTask(userID uint, projectName string, task *models.TodoForAITask) error {
	// 获取用户的GitHub API Token
	tokenService := NewGitHubApiTokenService()
	tokens, err := tokenService.GetActiveTokensForUser(userID)
	if err != nil || len(tokens) == 0 {
		return fmt.Errorf("未找到有效的GitHub API Token")
	}

	// 使用第一个有效的token
	token := tokens[0]

	// Token 在数据库中是加密存储的，调用外部 API 前必须解密。
	plainToken, err := tokenService.GetDecryptedToken(token.ID)
	if err != nil {
		return fmt.Errorf("解密GitHub API Token失败: %v", err)
	}

	// 调用Todo For AI API创建任务
	return s.createTaskAPI(plainToken, projectName, task)
}

// createTaskAPI 调用Todo For AI API创建任务
func (s *TodoForAIService) createTaskAPI(token, projectName string, task *models.TodoForAITask) error {
	url := s.baseURL + "/tasks"

	payload := map[string]interface{}{
		"project_name":    projectName,
		"title":           task.Title,
		"content":         task.Content,
		"status":          task.Status,
		"priority":        task.Priority,
		"assignee":        task.Assignee,
		"due_date":        task.DueDate,
		"estimated_hours": task.EstimatedHours,
		"tags":            task.Tags,
		"related_files":   task.RelatedFiles,
		"is_ai_task":      task.IsAITask,
		"ai_identifier":   task.AIIdentifier,
	}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequest("POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return err
	}

	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("创建任务失败，状态码: %d, 响应: %s", resp.StatusCode, string(body))
	}

	return nil
}

// SubmitTaskFeedback 提交任务反馈
func (s *TodoForAIService) SubmitTaskFeedback(userID uint, feedback *models.TodoForAITaskFeedback) error {
	// 获取用户的GitHub API Token
	tokenService := NewGitHubApiTokenService()
	tokens, err := tokenService.GetActiveTokensForUser(userID)
	if err != nil || len(tokens) == 0 {
		return fmt.Errorf("未找到有效的GitHub API Token")
	}

	// 使用第一个有效的token
	token := tokens[0]

	// Token 在数据库中是加密存储的，调用外部 API 前必须解密。
	plainToken, err := tokenService.GetDecryptedToken(token.ID)
	if err != nil {
		return fmt.Errorf("解密GitHub API Token失败: %v", err)
	}

	// 调用Todo For AI API提交反馈
	return s.submitFeedbackAPI(plainToken, feedback)
}

// submitFeedbackAPI 调用Todo For AI API提交反馈
func (s *TodoForAIService) submitFeedbackAPI(token string, feedback *models.TodoForAITaskFeedback) error {
	url := s.baseURL + "/feedback"

	payload := map[string]interface{}{
		"task_id":          feedback.TaskID,
		"project_name":     feedback.ProjectName,
		"feedback_content": feedback.FeedbackContent,
		"status":           feedback.Status,
		"ai_identifier":    feedback.AIIdentifier,
	}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequest("POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return err
	}

	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("提交反馈失败，状态码: %d, 响应: %s", resp.StatusCode, string(body))
	}

	return nil
}
