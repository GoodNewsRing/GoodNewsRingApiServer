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

	// 安全地提取各种字段。
	// 注意：GitHubClient.GetRepoStats 中 issues / pull_requests 是 int 类型，
	// 而 JSON 解码后的 stars / forks / watchers / size 是 float64 类型，
	// 因此这里必须同时兼容 int 与 float64，否则 issues / PR 恒为 0。
	if stars, ok := statsInt(stats["stars"]); ok {
		repo.Stars = stars
	}
	if forks, ok := statsInt(stats["forks"]); ok {
		repo.Forks = forks
	}
	if watchers, ok := statsInt(stats["watchers"]); ok {
		repo.Watchers = watchers
	}
	if issues, ok := statsInt(stats["issues"]); ok {
		repo.Issues = issues
	}
	if pullReqs, ok := statsInt(stats["pull_requests"]); ok {
		repo.PullReqs = pullReqs
	}
	if size, ok := statsInt(stats["size"]); ok {
		repo.Size = size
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

	// 处理创建时间
	if createdAtStr, ok := stats["created_at"].(string); ok {
		if createdAt, err := time.Parse(time.RFC3339, createdAtStr); err == nil {
			repo.CreatedAt = createdAt
		}
	}

	// 处理更新时间
	if updatedAtStr, ok := stats["updated_at"].(string); ok {
		if updatedAt, err := time.Parse(time.RFC3339, updatedAtStr); err == nil {
			repo.UpdatedAt = updatedAt
		}
	}

	return repo
}

// statsInt 将 GitHub API 返回的数值字段安全转换为 int。
// GitHub API 的 JSON 数字解码为 float64，但 GitHubClient.GetRepoStats 中
// issues / pull_requests 来自搜索结果，是 int 类型。此前只接受 float64
// 会导致这些值被静默丢弃（仓库的 Issues / PullReqs 恒为 0）。
func statsInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case float32:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	case int32:
		return int(n), true
	default:
		return 0, false
	}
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

// FetchRepoInfoWithUserToken 使用产品owner的GitHub API Token抓取仓库信息
// 设计说明：GitHub API支持无认证访问，只是有更严格的速率限制（每小时60次请求 vs 5000次）
// 因此，即使没有配置GitHub Token，我们也应该尝试访问GitHub API，而不是直接放弃
// 这样可以提供更好的用户体验，用户不需要强制配置GitHub Token就能使用基本功能
func (s *GitHubService) FetchRepoInfoWithUserToken(repoURL string, productID uint) (*models.GitHubRepo, error) {
	// 获取产品信息
	var product models.Product
	if err := database.DB.Preload("Owner").First(&product, productID).Error; err != nil {
		return nil, fmt.Errorf("获取产品信息失败: %v", err)
	}

	// 获取产品owner的GitHub API Token
	tokenService := NewGitHubApiTokenService()
	userToken, err := tokenService.GetRandomActiveToken(product.OwnerID)
	if err != nil {
		// 如果没有用户Token，使用无认证方式访问GitHub API
		// GitHub API支持无认证访问，只是速率限制更严格（60次/小时 vs 5000次/小时）
		log.Printf("产品 %d 的owner没有可用的GitHub API Token，使用无认证方式访问GitHub API: %v", productID, err)

		// 创建无Token的GitHub服务来访问公开API
		noTokenService := NewGitHubService("")
		if githubAPIBaseURLForTest != "" {
			noTokenService.client.BaseURL = githubAPIBaseURLForTest
		}
		return noTokenService.FetchRepoInfo(repoURL)
	}

	// 解密Token
	decryptedToken, err := tokenService.GetDecryptedToken(userToken.ID)
	if err != nil {
		// 如果Token解密失败，使用无认证方式访问GitHub API
		log.Printf("解密GitHub API Token失败，使用无认证方式访问GitHub API: %v", err)

		// 创建无Token的GitHub服务来访问公开API
		noTokenService := NewGitHubService("")
		if githubAPIBaseURLForTest != "" {
			noTokenService.client.BaseURL = githubAPIBaseURLForTest
		}
		return noTokenService.FetchRepoInfo(repoURL)
	}

	// 使用用户Token创建新的GitHub服务
	userGitHubService := NewGitHubService(decryptedToken)
	if githubAPIBaseURLForTest != "" {
		userGitHubService.client.BaseURL = githubAPIBaseURLForTest
	}

	// 记录Token使用
	startTime := time.Now()
	repo, err := userGitHubService.FetchRepoInfo(repoURL)
	responseTime := int(time.Since(startTime).Milliseconds())

	// 记录使用日志
	success := err == nil
	errorMsg := ""
	if err != nil {
		errorMsg = err.Error()
	}

	// 更新Token使用信息
	if repo != nil && userGitHubService.client != nil {
		// 这里需要从GitHub客户端获取速率限制信息
		// 暂时使用默认值，后续可以改进
		tokenService.MarkTokenUsed(userToken.ID, 0, 0, nil)
	}

	// 记录使用日志
	tokenService.logTokenUsage(userToken.ID, product.OwnerID, "fetch_repo", repoURL, success, errorMsg, 0, 0, responseTime)

	return repo, err
}

// RefreshRepoInfoWithUserToken 使用产品owner的GitHub API Token强制刷新仓库信息
func (s *GitHubService) RefreshRepoInfoWithUserToken(repoURL string, productID uint) (*models.GitHubRepo, error) {
	// 获取产品信息
	var product models.Product
	if err := database.DB.Preload("Owner").First(&product, productID).Error; err != nil {
		return nil, fmt.Errorf("获取产品信息失败: %v", err)
	}

	// 获取产品owner的GitHub API Token
	tokenService := NewGitHubApiTokenService()
	userToken, err := tokenService.GetRandomActiveToken(product.OwnerID)
	if err != nil {
		// 如果没有用户Token，使用默认的服务
		log.Printf("产品 %d 的owner没有可用的GitHub API Token，使用默认Token: %v", productID, err)
		return s.RefreshRepoInfo(repoURL)
	}

	// 解密Token
	decryptedToken, err := tokenService.GetDecryptedToken(userToken.ID)
	if err != nil {
		log.Printf("解密GitHub API Token失败: %v", err)
		return s.RefreshRepoInfo(repoURL)
	}

	// 使用用户Token创建新的GitHub服务
	userGitHubService := NewGitHubService(decryptedToken)
	if githubAPIBaseURLForTest != "" {
		userGitHubService.client.BaseURL = githubAPIBaseURLForTest
	}

	// 记录Token使用
	startTime := time.Now()
	repo, err := userGitHubService.RefreshRepoInfo(repoURL)
	responseTime := int(time.Since(startTime).Milliseconds())

	// 记录使用日志
	success := err == nil
	errorMsg := ""
	if err != nil {
		errorMsg = err.Error()
	}

	// 更新Token使用信息
	if repo != nil && userGitHubService.client != nil {
		// 这里需要从GitHub客户端获取速率限制信息
		// 暂时使用默认值，后续可以改进
		tokenService.MarkTokenUsed(userToken.ID, 0, 0, nil)
	}

	// 记录使用日志
	tokenService.logTokenUsage(userToken.ID, product.OwnerID, "refresh_repo", repoURL, success, errorMsg, 0, 0, responseTime)

	return repo, err
}
