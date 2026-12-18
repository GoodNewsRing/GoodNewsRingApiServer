package github

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
)

type GitHubUser struct {
	ID        int    `json:"id"`
	Login     string `json:"login"`
	Email     string `json:"email"`
	AvatarURL string `json:"avatar_url"`
	Name      string `json:"name"`
}

// 以下地址可在测试中替换，生产环境保持指向 GitHub 官方端点
var (
	githubOAuthTokenURL = "https://github.com/login/oauth/access_token"
	githubAPIBaseURL    = "https://api.github.com"
)

type GitHubTokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	Scope       string `json:"scope"`
}

func GetGitHubUserInfo(code string) (*GitHubUser, error) {
	// 获取访问令牌
	tokenResp, err := getAccessToken(code)
	if err != nil {
		return nil, err
	}

	// 获取用户信息
	user, err := getUserInfo(tokenResp.AccessToken)
	if err != nil {
		return nil, err
	}

	return user, nil
}

func getAccessToken(code string) (*GitHubTokenResponse, error) {
	data := url.Values{}
	data.Set("client_id", config.AppConfig.GithubClientID)
	data.Set("client_secret", config.AppConfig.GithubSecret)
	data.Set("code", code)

	resp, err := http.PostForm(githubOAuthTokenURL, data)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	// 解析响应
	values, err := url.ParseQuery(string(body))
	if err != nil {
		return nil, err
	}

	if values.Get("error") != "" {
		return nil, fmt.Errorf("GitHub OAuth error: %s", values.Get("error_description"))
	}

	return &GitHubTokenResponse{
		AccessToken: values.Get("access_token"),
		TokenType:   values.Get("token_type"),
		Scope:       values.Get("scope"),
	}, nil
}

func getUserInfo(accessToken string) (*GitHubUser, error) {
	req, err := http.NewRequest("GET", githubAPIBaseURL+"/user", nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/vnd.github.v3+json")

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub API error: %s", string(body))
	}

	var user GitHubUser
	if err := json.Unmarshal(body, &user); err != nil {
		return nil, err
	}

	return &user, nil
}

// 获取GitHub仓库统计信息
func GetRepoStats(owner, repo, accessToken string) (map[string]interface{}, error) {
	stats := make(map[string]interface{})

	// 获取仓库基本信息
	repoInfo, err := getRepoInfo(owner, repo, accessToken)
	if err != nil {
		return nil, err
	}
	stats["stars"] = repoInfo["stargazers_count"]
	stats["forks"] = repoInfo["forks_count"]
	// watchers_count 是 Star 的历史别名（现恒等于 stargazers_count），
	// 真实 Watch 人数在 subscribers_count；缺省时退回旧字段。
	if subscribersCount, ok := repoInfo["subscribers_count"]; ok {
		stats["watchers"] = subscribersCount
	} else {
		stats["watchers"] = repoInfo["watchers_count"]
	}

	// 获取issues数量
	issuesCount, err := getIssuesCount(owner, repo, accessToken)
	if err != nil {
		return nil, err
	}
	stats["issues"] = issuesCount

	// 获取PR数量
	prCount, err := getPRCount(owner, repo, accessToken)
	if err != nil {
		return nil, err
	}
	stats["pull_requests"] = prCount

	return stats, nil
}

func getRepoInfo(owner, repo, accessToken string) (map[string]interface{}, error) {
	url := fmt.Sprintf("%s/repos/%s/%s", githubAPIBaseURL, owner, repo)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/vnd.github.v3+json")

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub API error: %s", string(body))
	}

	var repoInfo map[string]interface{}
	if err := json.Unmarshal(body, &repoInfo); err != nil {
		return nil, err
	}

	return repoInfo, nil
}

func getIssuesCount(owner, repo, accessToken string) (int, error) {
	url := fmt.Sprintf("%s/search/issues?q=repo:%s/%s+type:issue+state:open", githubAPIBaseURL, owner, repo)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return 0, err
	}

	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/vnd.github.v3+json")

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, err
	}

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("GitHub API error: %s", string(body))
	}

	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		return 0, err
	}

	if totalCount, ok := result["total_count"].(float64); ok {
		return int(totalCount), nil
	}

	return 0, nil
}

func getPRCount(owner, repo, accessToken string) (int, error) {
	url := fmt.Sprintf("%s/search/issues?q=repo:%s/%s+type:pr+state:open", githubAPIBaseURL, owner, repo)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return 0, err
	}

	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/vnd.github.v3+json")

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, err
	}

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("GitHub API error: %s", string(body))
	}

	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		return 0, err
	}

	if totalCount, ok := result["total_count"].(float64); ok {
		return int(totalCount), nil
	}

	return 0, nil
}

// RateLimitInfo GitHub API限速信息
type RateLimitInfo struct {
	Limit     int       `json:"limit"`     // 限制数量
	Remaining int       `json:"remaining"` // 剩余数量
	Reset     time.Time `json:"reset"`     // 重置时间
	Used      int       `json:"used"`      // 已使用数量
}

// GitHubClient GitHub API客户端，支持智能限速处理
type GitHubClient struct {
	Token      string         // GitHub访问令牌（可选）
	BaseURL    string         // API基础URL
	HTTPClient *http.Client   // HTTP客户端
	RateLimit  *RateLimitInfo // 当前限速信息
}

// NewGitHubClient 创建新的GitHub客户端
func NewGitHubClient(token string) *GitHubClient {
	return &GitHubClient{
		Token:   token,
		BaseURL: "https://api.github.com",
		HTTPClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// makeRequest 发送HTTP请求并处理限速
func (c *GitHubClient) makeRequest(method, url string) (*http.Response, error) {
	// 检查是否需要等待限速重置
	if c.RateLimit != nil && c.RateLimit.Remaining <= 1 {
		waitTime := time.Until(c.RateLimit.Reset)
		if waitTime > 0 {
			log.Printf("GitHub API限速，等待 %v 后重试", waitTime)
			time.Sleep(waitTime + time.Second) // 额外等待1秒确保重置
		}
	}

	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		return nil, err
	}

	// 设置请求头
	req.Header.Set("Accept", "application/vnd.github.v3+json")
	req.Header.Set("User-Agent", "GoodNewsRing/1.0")

	// 如果有token，添加认证头；如果没有token，使用无认证方式访问
	// GitHub API支持无认证访问公开仓库，只是速率限制更严格：
	// - 无认证：60次请求/小时
	// - 有认证：5000次请求/小时
	// 这样设计可以让用户在没有配置GitHub Token时也能使用基本功能
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}

	// 更新限速信息
	c.updateRateLimitInfo(resp)

	// 检查是否被限速
	if resp.StatusCode == 403 {
		rateLimitRemaining := resp.Header.Get("X-RateLimit-Remaining")
		if rateLimitRemaining == "0" {
			resetTime := resp.Header.Get("X-RateLimit-Reset")
			if resetTime != "" {
				if resetTimestamp, err := strconv.ParseInt(resetTime, 10, 64); err == nil {
					waitTime := time.Until(time.Unix(resetTimestamp, 0))
					// 设置最大等待时间为5秒，超过则直接返回错误，避免长时间阻塞
					maxWaitTime := 5 * time.Second
					if waitTime > maxWaitTime {
						log.Printf("GitHub API限速，需要等待 %v，超过最大等待时间 %v，返回错误", waitTime, maxWaitTime)
						resp.Body.Close()
						return nil, fmt.Errorf("GitHub API rate limit exceeded, please try again in %v", waitTime.Round(time.Second))
					}
					log.Printf("GitHub API限速，等待 %v 后重试", waitTime)
					resp.Body.Close()
					time.Sleep(waitTime + time.Second)
					// 递归重试
					return c.makeRequest(method, url)
				}
			}
		}
	}

	return resp, nil
}

// updateRateLimitInfo 更新限速信息
func (c *GitHubClient) updateRateLimitInfo(resp *http.Response) {
	limit := resp.Header.Get("X-RateLimit-Limit")
	remaining := resp.Header.Get("X-RateLimit-Remaining")
	reset := resp.Header.Get("X-RateLimit-Reset")
	used := resp.Header.Get("X-RateLimit-Used")

	if limit != "" && remaining != "" && reset != "" {
		rateLimitInfo := &RateLimitInfo{}

		if l, err := strconv.Atoi(limit); err == nil {
			rateLimitInfo.Limit = l
		}

		if r, err := strconv.Atoi(remaining); err == nil {
			rateLimitInfo.Remaining = r
		}

		if resetTimestamp, err := strconv.ParseInt(reset, 10, 64); err == nil {
			rateLimitInfo.Reset = time.Unix(resetTimestamp, 0)
		}

		if u, err := strconv.Atoi(used); err == nil {
			rateLimitInfo.Used = u
		}

		c.RateLimit = rateLimitInfo
		log.Printf("GitHub API限速状态: %d/%d 剩余, 重置时间: %v",
			rateLimitInfo.Remaining, rateLimitInfo.Limit, rateLimitInfo.Reset)
	}
}

// GetRepoInfo 获取仓库详细信息
func (c *GitHubClient) GetRepoInfo(owner, repo string) (map[string]any, error) {
	url := fmt.Sprintf("%s/repos/%s/%s", c.BaseURL, owner, repo)

	resp, err := c.makeRequest("GET", url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub API error: %s", string(body))
	}

	var repoInfo map[string]any
	if err := json.Unmarshal(body, &repoInfo); err != nil {
		return nil, err
	}

	return repoInfo, nil
}

// GetRepoStats 获取仓库统计信息（使用新的客户端）
func (c *GitHubClient) GetRepoStats(owner, repo string) (map[string]any, error) {
	stats := make(map[string]any)

	// 获取仓库基本信息
	repoInfo, err := c.GetRepoInfo(owner, repo)
	if err != nil {
		return nil, err
	}

	// 提取基本统计信息
	if stargazersCount, ok := repoInfo["stargazers_count"]; ok {
		stats["stars"] = stargazersCount
	}
	if forksCount, ok := repoInfo["forks_count"]; ok {
		stats["forks"] = forksCount
	}
	// Watchers 取 subscribers_count（Watch 人数），不要用 watchers_count：
	// 后者是 GitHub 早期 API 的历史别名，现在恒等于 stargazers_count，
	// 实测 vitejs/vite 两者都是 84530——大屏上会出现两个永远相同的数字。
	// subscribers_count 缺省（极少见）时退回旧字段，避免曲线断档。
	if subscribersCount, ok := repoInfo["subscribers_count"]; ok {
		stats["watchers"] = subscribersCount
	} else if watchersCount, ok := repoInfo["watchers_count"]; ok {
		stats["watchers"] = watchersCount
	}
	if size, ok := repoInfo["size"]; ok {
		stats["size"] = size
	}
	if language, ok := repoInfo["language"]; ok {
		stats["language"] = language
	}
	if description, ok := repoInfo["description"]; ok {
		stats["description"] = description
	}
	if defaultBranch, ok := repoInfo["default_branch"]; ok {
		stats["default_branch"] = defaultBranch
	}
	if private, ok := repoInfo["private"]; ok {
		stats["private"] = private
	}
	if fork, ok := repoInfo["fork"]; ok {
		stats["fork"] = fork
	}
	if archived, ok := repoInfo["archived"]; ok {
		stats["archived"] = archived
	}
	if createdAt, ok := repoInfo["created_at"]; ok {
		stats["created_at"] = createdAt
	}
	if updatedAt, ok := repoInfo["updated_at"]; ok {
		stats["updated_at"] = updatedAt
	}

	// 获取issues数量
	issuesCount, err := c.getIssuesCount(owner, repo)
	if err != nil {
		log.Printf("获取issues数量失败: %v", err)
		stats["issues"] = 0
	} else {
		stats["issues"] = issuesCount
	}

	// 获取PR数量
	prCount, err := c.getPRCount(owner, repo)
	if err != nil {
		log.Printf("获取PR数量失败: %v", err)
		stats["pull_requests"] = 0
	} else {
		stats["pull_requests"] = prCount
	}

	return stats, nil
}

// getIssuesCount 获取开放的issues数量
func (c *GitHubClient) getIssuesCount(owner, repo string) (int, error) {
	url := fmt.Sprintf("%s/search/issues?q=repo:%s/%s+type:issue+state:open", c.BaseURL, owner, repo)

	resp, err := c.makeRequest("GET", url)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, err
	}

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("GitHub API error: %s", string(body))
	}

	var result map[string]any
	if err := json.Unmarshal(body, &result); err != nil {
		return 0, err
	}

	if totalCount, ok := result["total_count"].(float64); ok {
		return int(totalCount), nil
	}

	return 0, nil
}

// getPRCount 获取开放的PR数量
func (c *GitHubClient) getPRCount(owner, repo string) (int, error) {
	url := fmt.Sprintf("%s/search/issues?q=repo:%s/%s+type:pr+state:open", c.BaseURL, owner, repo)

	resp, err := c.makeRequest("GET", url)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, err
	}

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("GitHub API error: %s", string(body))
	}

	var result map[string]any
	if err := json.Unmarshal(body, &result); err != nil {
		return 0, err
	}

	if totalCount, ok := result["total_count"].(float64); ok {
		return int(totalCount), nil
	}

	return 0, nil
}

// ParseRepoURL 解析GitHub仓库URL，提取owner和repo名称
func ParseRepoURL(repoURL string) (owner, repo string, err error) {
	// 支持多种格式：
	// https://github.com/owner/repo
	// https://github.com/owner/repo.git
	// git@github.com:owner/repo.git
	// owner/repo

	repoURL = strings.TrimSpace(repoURL)

	// 移除.git后缀
	if strings.HasSuffix(repoURL, ".git") {
		repoURL = strings.TrimSuffix(repoURL, ".git")
	}

	// 处理SSH格式
	if strings.HasPrefix(repoURL, "git@github.com:") {
		repoURL = strings.TrimPrefix(repoURL, "git@github.com:")
		parts := strings.Split(repoURL, "/")
		if len(parts) == 2 {
			return parts[0], parts[1], nil
		}
	}

	// 处理HTTPS格式
	if strings.HasPrefix(repoURL, "https://github.com/") {
		repoURL = strings.TrimPrefix(repoURL, "https://github.com/")
		parts := strings.Split(repoURL, "/")
		if len(parts) >= 2 {
			return parts[0], parts[1], nil
		}
	}

	// 处理简单格式 owner/repo
	parts := strings.Split(repoURL, "/")
	if len(parts) == 2 {
		return parts[0], parts[1], nil
	}

	return "", "", fmt.Errorf("invalid GitHub repository URL: %s", repoURL)
}
