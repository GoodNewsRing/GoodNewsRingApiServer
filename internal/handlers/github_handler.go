package handlers

import (
	"net/http"
	"strconv"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

// GitHubHandler GitHub相关的API处理器
type GitHubHandler struct {
	githubService *services.GitHubService
	eventService  *services.EventService
}

// NewGitHubHandler 创建新的GitHub处理器
func NewGitHubHandler() *GitHubHandler {
	return &GitHubHandler{
		githubService: services.NewGitHubService(""), // 默认不使用token
		eventService:  services.GlobalEventService,
	}
}

// FetchRepoInfo 抓取仓库信息
func (h *GitHubHandler) FetchRepoInfo(c *gin.Context) {
	var req struct {
		RepoURL string `json:"repo_url" binding:"required"`
		Token   string `json:"token"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 如果提供了token，创建新的服务实例
	githubService := h.githubService
	if req.Token != "" {
		githubService = services.NewGitHubService(req.Token)
	}

	// 抓取仓库信息
	repo, err := githubService.FetchRepoInfo(req.RepoURL)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"repo": repo})
}

// RefreshRepoInfo 强制刷新仓库信息
func (h *GitHubHandler) RefreshRepoInfo(c *gin.Context) {
	var req struct {
		RepoURL string `json:"repo_url" binding:"required"`
		Token   string `json:"token"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 如果提供了token，创建新的服务实例
	githubService := h.githubService
	if req.Token != "" {
		githubService = services.NewGitHubService(req.Token)
	}

	// 强制刷新仓库信息
	repo, err := githubService.RefreshRepoInfo(req.RepoURL)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"repo": repo})
}

// GetRepoHistory 获取仓库历史记录
func (h *GitHubHandler) GetRepoHistory(c *gin.Context) {
	repoIDStr := c.Param("repo_id")
	repoID, err := strconv.ParseUint(repoIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid repo ID"})
		return
	}

	daysStr := c.DefaultQuery("days", "30")
	days, err := strconv.Atoi(daysStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid days parameter"})
		return
	}

	history, err := h.githubService.GetRepoHistory(uint(repoID), days)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"history": history})
}

// BatchFetchRepos 批量抓取仓库信息
func (h *GitHubHandler) BatchFetchRepos(c *gin.Context) {
	var req struct {
		RepoURLs []string `json:"repo_urls" binding:"required"`
		Token    string   `json:"token"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 如果提供了token，创建新的服务实例
	githubService := h.githubService
	if req.Token != "" {
		githubService = services.NewGitHubService(req.Token)
	}

	// 批量抓取仓库信息
	repos, errors := githubService.BatchFetchRepos(req.RepoURLs)

	response := gin.H{
		"repos": repos,
	}

	if len(errors) > 0 {
		errorMessages := make([]string, len(errors))
		for i, err := range errors {
			errorMessages[i] = err.Error()
		}
		response["errors"] = errorMessages
	}

	c.JSON(http.StatusOK, response)
}

// GetRepoByFullName 根据完整名称获取仓库信息
func (h *GitHubHandler) GetRepoByFullName(c *gin.Context) {
	fullName := c.Param("full_name")
	if fullName == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Full name is required"})
		return
	}

	repo, err := h.githubService.GetRepoByFullName(fullName)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Repository not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"repo": repo})
}

// TriggerRepoUpdate 触发仓库更新事件（用于测试）
func (h *GitHubHandler) TriggerRepoUpdate(c *gin.Context) {
	var req struct {
		RepoURL string `json:"repo_url" binding:"required"`
		Token   string `json:"token"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 如果提供了token，创建新的服务实例
	githubService := h.githubService
	if req.Token != "" {
		githubService = services.NewGitHubService(req.Token)
	}

	// 获取当前仓库信息
	currentRepo, err := githubService.RefreshRepoInfo(req.RepoURL)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 获取历史记录来比较变化
	_, previous, err := githubService.GetRepoChanges(currentRepo.ID)
	if err != nil {
		// 如果没有历史记录，只发布当前状态
		h.eventService.PublishGitHubRepoUpdate(currentRepo, nil)
	} else {
		// 将历史记录转换为仓库模型进行比较
		if previous != nil {
			prevRepo := &models.GitHubRepo{
				ID:       currentRepo.ID,
				Stars:    previous.Stars,
				Forks:    previous.Forks,
				Watchers: previous.Watchers,
				Issues:   previous.Issues,
				PullReqs: previous.PullReqs,
			}
			h.eventService.PublishGitHubRepoUpdate(currentRepo, prevRepo)
		} else {
			h.eventService.PublishGitHubRepoUpdate(currentRepo, nil)
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "Repository update event triggered",
		"repo":    currentRepo,
	})
}
