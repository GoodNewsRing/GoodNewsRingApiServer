package handlers

import (
	"encoding/json"
	"strings"
)

// GitHubRepoCounts is the subset of repository counters a GitHub metric reads.
type GitHubRepoCounts struct {
	Stars    int
	Forks    int
	Watchers int
	Issues   int
	PullReqs int
}

// GitHubMetricValue maps a metric type onto one repository counter.
// The boolean is false for every type that is not a GitHub metric.
func GitHubMetricValue(metricType string, counts GitHubRepoCounts) (float64, bool) {
	switch metricType {
	case "github_star":
		return float64(counts.Stars), true
	case "github_fork":
		return float64(counts.Forks), true
	case "github_watch":
		return float64(counts.Watchers), true
	case "github_issue":
		return float64(counts.Issues), true
	case "github_pr":
		return float64(counts.PullReqs), true
	default:
		return 0, false
	}
}

func isGitHubMetricType(metricType string) bool {
	_, ok := GitHubMetricValue(metricType, GitHubRepoCounts{})
	return ok
}

// githubRepositoryURL 从指标 Config 中解析仓库地址。
//
// 兼容三种历史写法：
//  1. {"repositoryUrl": "https://github.com/owner/repo"}（当前表单写入）
//  2. "https://github.com/owner/repo"（早期自动创建的指标，Config 是裸 URL）
//  3. {"repository_url": ...} / {"repo_url": ...}（历史别名）
//
// 解析不到时返回空串而不是报错，调用方按「未配置」处理。
func githubRepositoryURL(configJSON string) (string, error) {
	configJSON = strings.TrimSpace(configJSON)
	if configJSON == "" {
		return "", nil
	}

	// 裸 URL：直接当作仓库地址。
	if strings.HasPrefix(configJSON, "http://") || strings.HasPrefix(configJSON, "https://") {
		return strings.Trim(strings.TrimSuffix(configJSON, "\""), "\""), nil
	}

	// JSON 字符串写法（`"https://github.com/o/r"`）：先解成字符串再判断。
	if strings.HasPrefix(configJSON, "\"") {
		var asString string
		if err := json.Unmarshal([]byte(configJSON), &asString); err == nil {
			return strings.TrimSpace(asString), nil
		}
	}

	var config map[string]interface{}
	if err := json.Unmarshal([]byte(configJSON), &config); err != nil {
		return "", err
	}
	for _, key := range []string{"repositoryUrl", "repository_url", "repo_url", "repoUrl"} {
		if v, ok := config[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v), nil
		}
	}
	return "", nil
}
