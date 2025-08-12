package github

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
)

type GitHubUser struct {
	ID        int    `json:"id"`
	Login     string `json:"login"`
	Email     string `json:"email"`
	AvatarURL string `json:"avatar_url"`
	Name      string `json:"name"`
}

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

	resp, err := http.PostForm("https://github.com/login/oauth/access_token", data)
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
	req, err := http.NewRequest("GET", "https://api.github.com/user", nil)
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
	stats["watchers"] = repoInfo["watchers_count"]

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
	url := fmt.Sprintf("https://api.github.com/repos/%s/%s", owner, repo)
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
	url := fmt.Sprintf("https://api.github.com/search/issues?q=repo:%s/%s+type:issue+state:open", owner, repo)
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
	url := fmt.Sprintf("https://api.github.com/search/issues?q=repo:%s/%s+type:pr+state:open", owner, repo)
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