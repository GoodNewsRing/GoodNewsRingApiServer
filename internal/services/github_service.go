package services

import (
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/github"
)

// GitHubService GitHub仓库信息抓取服务
type GitHubService struct {
	client *github.GitHubClient
}

// NewGitHubService 创建新的GitHub服务
func NewGitHubService(token string) *GitHubService {
	return &GitHubService{
		client: github.NewGitHubClient(token),
	}
}

// FetchRepoInfo 抓取仓库信息，包含缓存检查
func (s *GitHubService) FetchRepoInfo(repoURL string) (*models.GitHubRepo, error) {
	// 解析仓库URL
	owner, repoName, err := github.ParseRepoURL(repoURL)
	if err != nil {
		return nil, fmt.Errorf("解析仓库URL失败: %v", err)
	}

	fullName := fmt.Sprintf("%s/%s", owner, repoName)

	// 检查缓存，如果1分钟内有抓取过，则直接返回缓存数据
	var existingRepo models.GitHubRepo
	if err := database.DB.Where("full_name = ?", fullName).First(&existingRepo).Error; err == nil {
		// 如果仓库被标记为404且应该跳过抓取，直接返回错误
		if existingRepo.ShouldSkipFetch() {
			log.Printf("跳过404仓库的抓取: %s (404次数: %d)", fullName, existingRepo.NotFoundCount)
			return nil, fmt.Errorf("仓库不存在或无法访问: %s", fullName)
		}

		if existingRepo.IsRecentlyFetched(1 * time.Minute) {
			log.Printf("使用缓存的仓库信息: %s (上次抓取: %v)", fullName, existingRepo.LastFetchAt)
			return &existingRepo, nil
		}
	}

	// 从GitHub API获取最新数据
	log.Printf("从GitHub API获取仓库信息: %s", fullName)
	stats, err := s.client.GetRepoStats(owner, repoName)
	if err != nil {
		// 检查是否是404错误
		if strings.Contains(err.Error(), "404") || strings.Contains(err.Error(), "Not Found") {
			// 标记仓库为404
			if existingRepo.ID != 0 {
				existingRepo.MarkAsNotFound()
				database.DB.Save(&existingRepo)
			} else {
				// 创建新的404记录
				notFoundRepo := models.GitHubRepo{
					Owner:    owner,
					Name:     repoName,
					FullName: fullName,
				}
				notFoundRepo.MarkAsNotFound()
				database.DB.Create(&notFoundRepo)
			}
			log.Printf("仓库不存在，标记为404: %s", fullName)
		}
		return nil, fmt.Errorf("获取GitHub仓库信息失败: %v", err)
	}

	// 转换数据格式
	repo := s.convertStatsToRepo(owner, repoName, fullName, stats)

	// 保存或更新到数据库
	if existingRepo.ID != 0 {
		// 更新现有记录
		repo.ID = existingRepo.ID
		repo.FetchCount = existingRepo.FetchCount + 1
		repo.LastFetchAt = time.Now()

		// 标记仓库为可访问状态（清除404标记）
		repo.MarkAsFound()

		if err := database.DB.Save(&repo).Error; err != nil {
			return nil, fmt.Errorf("更新仓库信息失败: %v", err)
		}
		log.Printf("更新仓库信息成功: %s", fullName)
	} else {
		// 创建新记录
		repo.FetchCount = 1
		repo.LastFetchAt = time.Now()

		// 标记仓库为可访问状态
		repo.MarkAsFound()

		if err := database.DB.Create(&repo).Error; err != nil {
			return nil, fmt.Errorf("保存仓库信息失败: %v", err)
		}
		log.Printf("保存新仓库信息成功: %s", fullName)
	}

	// 保存历史记录
	if err := s.saveRepoHistory(&repo); err != nil {
		log.Printf("保存仓库历史记录失败: %v", err)
	}

	return &repo, nil
}

// convertStatsToRepo 将GitHub API返回的统计信息转换为仓库模型
func (s *GitHubService) convertStatsToRepo(owner, repoName, fullName string, stats map[string]any) models.GitHubRepo {
	repo := models.GitHubRepo{
		Owner:    owner,
		Name:     repoName,
		FullName: fullName,
	}

	// 安全地提取各种字段
	if stars, ok := stats["stars"].(float64); ok {
		repo.Stars = int(stars)
	}
	if forks, ok := stats["forks"].(float64); ok {
		repo.Forks = int(forks)
	}
	if watchers, ok := stats["watchers"].(float64); ok {
		repo.Watchers = int(watchers)
	}
	if issues, ok := stats["issues"].(float64); ok {
		repo.Issues = int(issues)
	}
	if pullReqs, ok := stats["pull_requests"].(float64); ok {
		repo.PullReqs = int(pullReqs)
	}
	if size, ok := stats["size"].(float64); ok {
		repo.Size = int(size)
	}
	if description, ok := stats["description"].(string); ok {
		repo.Description = description
	}
	if language, ok := stats["language"].(string); ok {
		repo.Language = language
	}
	if defaultBranch, ok := stats["default_branch"].(string); ok {
		repo.DefaultBranch = defaultBranch
	}
	if private, ok := stats["private"].(bool); ok {
		repo.IsPrivate = private
	}
	if fork, ok := stats["fork"].(bool); ok {
		repo.IsFork = fork
	}
	if archived, ok := stats["archived"].(bool); ok {
		repo.IsArchived = archived
	}

	return repo
}

// saveRepoHistory 保存仓库历史记录
func (s *GitHubService) saveRepoHistory(repo *models.GitHubRepo) error {
	history := models.GitHubRepoHistory{
		RepoID:   repo.ID,
		Stars:    repo.Stars,
		Forks:    repo.Forks,
		Watchers: repo.Watchers,
		Issues:   repo.Issues,
		PullReqs: repo.PullReqs,
	}

	return database.DB.Create(&history).Error
}

// GetRepoByFullName 根据完整名称获取仓库信息
func (s *GitHubService) GetRepoByFullName(fullName string) (*models.GitHubRepo, error) {
	var repo models.GitHubRepo
	if err := database.DB.Where("full_name = ?", fullName).First(&repo).Error; err != nil {
		return nil, err
	}
	return &repo, nil
}

// GetRepoHistory 获取仓库历史记录
func (s *GitHubService) GetRepoHistory(repoID uint, days int) ([]models.GitHubRepoHistory, error) {
	var history []models.GitHubRepoHistory
	startDate := time.Now().AddDate(0, 0, -days)

	err := database.DB.Where("repo_id = ? AND created_at >= ?", repoID, startDate).
		Order("created_at ASC").
		Find(&history).Error

	return history, err
}

// GetRepoChanges 获取仓库指标变化
func (s *GitHubService) GetRepoChanges(repoID uint) (*models.GitHubRepoHistory, *models.GitHubRepoHistory, error) {
	var history []models.GitHubRepoHistory

	// 获取最近两次记录
	err := database.DB.Where("repo_id = ?", repoID).
		Order("created_at DESC").
		Limit(2).
		Find(&history).Error

	if err != nil {
		return nil, nil, err
	}

	if len(history) < 2 {
		// 如果只有一条记录，返回当前记录和nil
		if len(history) == 1 {
			return &history[0], nil, nil
		}
		return nil, nil, fmt.Errorf("没有足够的历史记录")
	}

	// 返回最新记录和前一条记录
	return &history[0], &history[1], nil
}

// BatchFetchRepos 批量抓取多个仓库信息
func (s *GitHubService) BatchFetchRepos(repoURLs []string) ([]*models.GitHubRepo, []error) {
	var repos []*models.GitHubRepo
	var errors []error

	for _, repoURL := range repoURLs {
		repo, err := s.FetchRepoInfo(repoURL)
		if err != nil {
			errors = append(errors, fmt.Errorf("抓取 %s 失败: %v", repoURL, err))
			continue
		}
		repos = append(repos, repo)

		// 添加延迟以避免过快请求
		time.Sleep(100 * time.Millisecond)
	}

	return repos, errors
}

// RefreshRepoInfo 强制刷新仓库信息（忽略缓存）
func (s *GitHubService) RefreshRepoInfo(repoURL string) (*models.GitHubRepo, error) {
	// 解析仓库URL
	owner, repoName, err := github.ParseRepoURL(repoURL)
	if err != nil {
		return nil, fmt.Errorf("解析仓库URL失败: %v", err)
	}

	fullName := fmt.Sprintf("%s/%s", owner, repoName)

	// 直接从GitHub API获取最新数据
	log.Printf("强制刷新GitHub仓库信息: %s", fullName)
	stats, err := s.client.GetRepoStats(owner, repoName)
	if err != nil {
		return nil, fmt.Errorf("获取GitHub仓库信息失败: %v", err)
	}

	// 转换数据格式
	repo := s.convertStatsToRepo(owner, repoName, fullName, stats)

	// 查找现有记录
	var existingRepo models.GitHubRepo
	if err := database.DB.Where("full_name = ?", fullName).First(&existingRepo).Error; err == nil {
		// 更新现有记录
		repo.ID = existingRepo.ID
		repo.FetchCount = existingRepo.FetchCount + 1
	} else {
		// 创建新记录
		repo.FetchCount = 1
	}

	repo.LastFetchAt = time.Now()

	// 保存到数据库
	if repo.ID != 0 {
		if err := database.DB.Save(&repo).Error; err != nil {
			return nil, fmt.Errorf("更新仓库信息失败: %v", err)
		}
	} else {
		if err := database.DB.Create(&repo).Error; err != nil {
			return nil, fmt.Errorf("保存仓库信息失败: %v", err)
		}
	}

	// 保存历史记录
	if err := s.saveRepoHistory(&repo); err != nil {
		log.Printf("保存仓库历史记录失败: %v", err)
	}

	return &repo, nil
}
