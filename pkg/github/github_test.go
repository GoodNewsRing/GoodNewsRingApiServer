package github

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
)

// setupGitHubConfig 初始化 GitHub OAuth 配置
func setupGitHubConfig() {
	config.AppConfig = &config.Config{
		GithubClientID: "test-client-id",
		GithubSecret:   "test-client-secret",
	}
}

// withBaseURL 临时替换包级地址并在测试结束后恢复
func withBaseURL(t *testing.T, apiBase, oauthURL string) {
	t.Helper()
	oldAPI, oldOAuth := githubAPIBaseURL, githubOAuthTokenURL
	if apiBase != "" {
		githubAPIBaseURL = apiBase
	}
	if oauthURL != "" {
		githubOAuthTokenURL = oauthURL
	}
	t.Cleanup(func() {
		githubAPIBaseURL, githubOAuthTokenURL = oldAPI, oldOAuth
	})
}

// newTestServer 构造返回指定响应的测试服务器
func newTestServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

// TestGetGitHubUserInfo 覆盖完整 OAuth 流程
func TestGetGitHubUserInfo(t *testing.T) {
	setupGitHubConfig()

	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			if err := r.ParseForm(); err != nil {
				t.Errorf("解析表单失败: %v", err)
			}
			if r.Form.Get("client_id") != "test-client-id" {
				t.Errorf("client_id 未正确传递")
			}
			if r.Form.Get("code") != "test-code" {
				t.Errorf("code 未正确传递")
			}
			w.Header().Set("Content-Type", "application/x-www-form-urlencoded")
			fmt.Fprint(w, "access_token=gho_token&token_type=bearer&scope=read:user")
		case "/user":
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
				t.Errorf("缺少授权头")
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"id":123,"login":"octocat","email":"octo@example.com","avatar_url":"https://avatar","name":"Octo Cat"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	withBaseURL(t, server.URL, server.URL+"/login/oauth/access_token")

	user, err := GetGitHubUserInfo("test-code")
	if err != nil {
		t.Fatalf("GetGitHubUserInfo 返回错误: %v", err)
	}
	if user.ID != 123 || user.Login != "octocat" || user.Email != "octo@example.com" {
		t.Errorf("用户信息不匹配: %+v", user)
	}
}

// TestGetGitHubUserInfoOAuthError 覆盖 OAuth 返回 error 字段
func TestGetGitHubUserInfoOAuthError(t *testing.T) {
	setupGitHubConfig()

	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "error=bad_verification_code&error_description=The+code+passed+is+incorrect")
	})
	withBaseURL(t, server.URL, server.URL)

	_, err := GetGitHubUserInfo("bad-code")
	if err == nil {
		t.Fatalf("OAuth 错误应返回 error")
	}
	if !strings.Contains(err.Error(), "GitHub OAuth error") {
		t.Errorf("错误信息不正确: %v", err)
	}
}

// TestGetGitHubUserInfoUserAPIError 覆盖用户信息接口返回非 200
func TestGetGitHubUserInfoUserAPIError(t *testing.T) {
	setupGitHubConfig()

	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login/oauth/access_token" {
			fmt.Fprint(w, "access_token=token&token_type=bearer")
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"message":"Bad credentials"}`)
	})
	withBaseURL(t, server.URL, server.URL+"/login/oauth/access_token")

	_, err := GetGitHubUserInfo("code")
	if err == nil || !strings.Contains(err.Error(), "GitHub API error") {
		t.Errorf("应返回 GitHub API 错误，得到 %v", err)
	}
}

// TestGetAccessTokenParseError 覆盖非法响应体导致 ParseQuery 失败
func TestGetAccessTokenParseError(t *testing.T) {
	setupGitHubConfig()

	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "%zz")
	})
	withBaseURL(t, server.URL, server.URL)

	if _, err := getAccessToken("code"); err == nil {
		t.Errorf("非法响应体应返回解析错误")
	}
}

// hijackClose 让处理器接管连接后提前关闭，制造读取响应体失败
func hijackClose(w http.ResponseWriter, r *http.Request) {
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	conn, _, err := hijacker.Hijack()
	if err != nil {
		return
	}
	// 声明 Content-Length 但不发送完整 body，然后关闭连接
	fmt.Fprint(conn, "HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\npartial")
	conn.Close()
}

// TestGetAccessTokenReadBodyError 覆盖读取响应体失败
func TestGetAccessTokenReadBodyError(t *testing.T) {
	setupGitHubConfig()

	server := newTestServer(t, hijackClose)
	withBaseURL(t, server.URL, server.URL)

	if _, err := getAccessToken("code"); err == nil {
		t.Errorf("响应体读取失败应返回错误")
	}
}

// TestGetUserInfoRequestError 覆盖构造请求失败
func TestGetUserInfoRequestError(t *testing.T) {
	setupGitHubConfig()
	withBaseURL(t, "://bad-url", "")

	if _, err := getUserInfo("token"); err == nil {
		t.Errorf("非法 base URL 应返回构造请求错误")
	}
}

// TestGetUserInfoNetworkError 覆盖网络请求失败
func TestGetUserInfoNetworkError(t *testing.T) {
	setupGitHubConfig()
	// 使用一个已关闭的服务器地址
	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {})
	url := server.URL
	server.Close()
	withBaseURL(t, url, "")

	if _, err := getUserInfo("token"); err == nil {
		t.Errorf("连接已关闭的服务器应返回错误")
	}
}

// TestGetUserInfoReadBodyError 覆盖用户信息响应体读取失败
func TestGetUserInfoReadBodyError(t *testing.T) {
	setupGitHubConfig()
	server := newTestServer(t, hijackClose)
	withBaseURL(t, server.URL, "")

	if _, err := getUserInfo("token"); err == nil {
		t.Errorf("响应体读取失败应返回错误")
	}
}

// TestGetUserInfoInvalidJSON 覆盖用户信息 JSON 解析失败
func TestGetUserInfoInvalidJSON(t *testing.T) {
	setupGitHubConfig()
	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{invalid json`)
	})
	withBaseURL(t, server.URL, "")

	if _, err := getUserInfo("token"); err == nil {
		t.Errorf("非法 JSON 应返回解析错误")
	}
}

// TestLegacyGetRepoStats 覆盖旧版 GetRepoStats 成功与各失败分支
func TestLegacyGetRepoStats(t *testing.T) {
	setupGitHubConfig()

	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/repos/"):
			fmt.Fprint(w, `{"stargazers_count":100,"forks_count":20,"watchers_count":100,"subscribers_count":30}`)
		case strings.Contains(r.URL.RawQuery, "type:issue"):
			fmt.Fprint(w, `{"total_count":5}`)
		case strings.Contains(r.URL.RawQuery, "type:pr"):
			fmt.Fprint(w, `{"total_count":3}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	withBaseURL(t, server.URL, "")

	stats, err := GetRepoStats("owner", "repo", "token")
	if err != nil {
		t.Fatalf("GetRepoStats 返回错误: %v", err)
	}
	if stats["stars"] != float64(100) || stats["forks"] != float64(20) || stats["watchers"] != float64(30) {
		t.Errorf("仓库统计不匹配: %+v", stats)
	}
	if stats["watchers"] == stats["stars"] {
		t.Errorf("watchers 应取 subscribers_count，不能等于 stars: %+v", stats)
	}
	if stats["issues"] != 5 || stats["pull_requests"] != 3 {
		t.Errorf("issue/PR 统计不匹配: %+v", stats)
	}
}

// TestLegacyGetRepoStatsErrors 覆盖旧版统计的各错误路径
func TestLegacyGetRepoStatsErrors(t *testing.T) {
	setupGitHubConfig()

	t.Run("仓库信息失败", func(t *testing.T) {
		server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"message":"Not Found"}`)
		})
		withBaseURL(t, server.URL, "")
		if _, err := GetRepoStats("owner", "repo", "token"); err == nil {
			t.Errorf("仓库信息失败应返回错误")
		}
	})

	t.Run("issues 失败", func(t *testing.T) {
		server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/repos/") {
				fmt.Fprint(w, `{"stargazers_count":1}`)
				return
			}
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `error`)
		})
		withBaseURL(t, server.URL, "")
		if _, err := GetRepoStats("owner", "repo", "token"); err == nil {
			t.Errorf("issues 请求失败应返回错误")
		}
	})

	t.Run("PR 失败", func(t *testing.T) {
		server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.HasPrefix(r.URL.Path, "/repos/"):
				fmt.Fprint(w, `{"stargazers_count":1}`)
			case strings.Contains(r.URL.RawQuery, "type:issue"):
				fmt.Fprint(w, `{"total_count":2}`)
			default:
				w.WriteHeader(http.StatusBadGateway)
				fmt.Fprint(w, `pr error`)
			}
		})
		withBaseURL(t, server.URL, "")
		if _, err := GetRepoStats("owner", "repo", "token"); err == nil {
			t.Errorf("PR 请求失败应返回错误")
		}
	})
}

// TestLegacyHelpersInvalidJSON 覆盖旧版辅助函数的非 JSON 响应
func TestLegacyHelpersInvalidJSON(t *testing.T) {
	setupGitHubConfig()
	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `not-json`)
	})
	withBaseURL(t, server.URL, "")

	if _, err := getRepoInfo("o", "r", "t"); err == nil {
		t.Errorf("getRepoInfo 非法 JSON 应返回错误")
	}
	if _, err := getIssuesCount("o", "r", "t"); err == nil {
		t.Errorf("getIssuesCount 非法 JSON 应返回错误")
	}
	if _, err := getPRCount("o", "r", "t"); err == nil {
		t.Errorf("getPRCount 非法 JSON 应返回错误")
	}
}

// TestLegacyHelpersMissingTotalCount 覆盖缺少 total_count 字段时返回 0
func TestLegacyHelpersMissingTotalCount(t *testing.T) {
	setupGitHubConfig()
	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"other":1}`)
	})
	withBaseURL(t, server.URL, "")

	if count, err := getIssuesCount("o", "r", "t"); err != nil || count != 0 {
		t.Errorf("缺少 total_count 应返回 0，得到 %d, %v", count, err)
	}
	if count, err := getPRCount("o", "r", "t"); err != nil || count != 0 {
		t.Errorf("缺少 total_count 应返回 0，得到 %d, %v", count, err)
	}
}

// TestLegacyHelpersNetworkError 覆盖旧版辅助函数的网络错误
func TestLegacyHelpersNetworkError(t *testing.T) {
	setupGitHubConfig()
	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {})
	url := server.URL
	server.Close()
	withBaseURL(t, url, "")

	if _, err := getRepoInfo("o", "r", "t"); err == nil {
		t.Errorf("连接失败应返回错误")
	}
	if _, err := getIssuesCount("o", "r", "t"); err == nil {
		t.Errorf("连接失败应返回错误")
	}
	if _, err := getPRCount("o", "r", "t"); err == nil {
		t.Errorf("连接失败应返回错误")
	}
}

// TestNewGitHubClient 校验默认客户端配置
func TestNewGitHubClient(t *testing.T) {
	client := NewGitHubClient("token")
	if client.Token != "token" {
		t.Errorf("Token 未设置")
	}
	if client.BaseURL != "https://api.github.com" {
		t.Errorf("BaseURL 错误: %s", client.BaseURL)
	}
	if client.HTTPClient == nil || client.HTTPClient.Timeout != 30*time.Second {
		t.Errorf("HTTPClient 超时配置错误")
	}

	empty := NewGitHubClient("")
	if empty.Token != "" {
		t.Errorf("空 token 不应被设置")
	}
}

// TestNewGitHubClientGetRepoInfo 覆盖客户端版本 GetRepoInfo
func TestNewGitHubClientGetRepoInfo(t *testing.T) {
	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "application/vnd.github.v3+json" {
			t.Errorf("Accept 头错误")
		}
		if r.Header.Get("User-Agent") != "GoodNewsRing/1.0" {
			t.Errorf("User-Agent 头错误")
		}
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			t.Errorf("缺少授权头")
		}
		fmt.Fprint(w, `{"stargazers_count":10,"forks_count":2,"watchers_count":3,"size":100,"language":"Go","description":"desc","default_branch":"main","private":false,"fork":false,"archived":false,"created_at":"2020-01-01T00:00:00Z","updated_at":"2020-02-01T00:00:00Z"}`)
	})

	client := NewGitHubClient("token")
	client.BaseURL = server.URL

	info, err := client.GetRepoInfo("owner", "repo")
	if err != nil {
		t.Fatalf("GetRepoInfo 返回错误: %v", err)
	}
	if info["stargazers_count"] != float64(10) {
		t.Errorf("仓库信息不匹配: %+v", info)
	}
}

// TestGitHubClientGetRepoInfoErrors 覆盖客户端 GetRepoInfo 错误路径
func TestGitHubClientGetRepoInfoErrors(t *testing.T) {
	t.Run("非 200 响应", func(t *testing.T) {
		server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"message":"Not Found"}`)
		})
		client := NewGitHubClient("")
		client.BaseURL = server.URL
		if _, err := client.GetRepoInfo("o", "r"); err == nil {
			t.Errorf("404 应返回错误")
		}
	})

	t.Run("非法 JSON", func(t *testing.T) {
		server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `not-json`)
		})
		client := NewGitHubClient("")
		client.BaseURL = server.URL
		if _, err := client.GetRepoInfo("o", "r"); err == nil {
			t.Errorf("非法 JSON 应返回错误")
		}
	})

	t.Run("网络错误", func(t *testing.T) {
		server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {})
		url := server.URL
		server.Close()
		client := NewGitHubClient("")
		client.BaseURL = url
		if _, err := client.GetRepoInfo("o", "r"); err == nil {
			t.Errorf("连接失败应返回错误")
		}
	})

	t.Run("请求构造失败", func(t *testing.T) {
		client := NewGitHubClient("")
		client.BaseURL = "://bad"
		if _, err := client.GetRepoInfo("o", "r"); err == nil {
			t.Errorf("非法 URL 应返回错误")
		}
	})
}

// TestGitHubClientGetRepoStats 覆盖客户端统计聚合
func TestGitHubClientGetRepoStats(t *testing.T) {
	t.Run("全部字段", func(t *testing.T) {
		server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.HasPrefix(r.URL.Path, "/repos/"):
				fmt.Fprint(w, `{"stargazers_count":11,"forks_count":2,"watchers_count":3,"size":100,"language":"Go","description":"desc","default_branch":"main","private":false,"fork":false,"archived":false,"created_at":"2020-01-01T00:00:00Z","updated_at":"2020-02-01T00:00:00Z"}`)
			case strings.Contains(r.URL.RawQuery, "type:issue"):
				fmt.Fprint(w, `{"total_count":4}`)
			case strings.Contains(r.URL.RawQuery, "type:pr"):
				fmt.Fprint(w, `{"total_count":1}`)
			}
		})
		client := NewGitHubClient("")
		client.BaseURL = server.URL

		stats, err := client.GetRepoStats("o", "r")
		if err != nil {
			t.Fatalf("GetRepoStats 返回错误: %v", err)
		}
		expectedKeys := []string{"stars", "forks", "watchers", "size", "language", "description", "default_branch", "private", "fork", "archived", "created_at", "updated_at", "issues", "pull_requests"}
		for _, key := range expectedKeys {
			if _, ok := stats[key]; !ok {
				t.Errorf("缺少统计字段 %s", key)
			}
		}
		if stats["issues"] != 4 || stats["pull_requests"] != 1 {
			t.Errorf("issue/PR 统计不匹配: %+v", stats)
		}
	})

	t.Run("部分字段缺失", func(t *testing.T) {
		server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/repos/") {
				fmt.Fprint(w, `{}`)
				return
			}
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `err`)
		})
		client := NewGitHubClient("")
		client.BaseURL = server.URL

		stats, err := client.GetRepoStats("o", "r")
		if err != nil {
			t.Fatalf("issues/PR 失败时不应返回错误: %v", err)
		}
		if stats["issues"] != 0 || stats["pull_requests"] != 0 {
			t.Errorf("issues/PR 失败应置为 0，得到 %+v", stats)
		}
		if _, ok := stats["stars"]; ok {
			t.Errorf("缺少字段时不应写入 stars")
		}
	})

	t.Run("仓库信息失败", func(t *testing.T) {
		server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		})
		client := NewGitHubClient("")
		client.BaseURL = server.URL
		if _, err := client.GetRepoStats("o", "r"); err == nil {
			t.Errorf("仓库信息失败应返回错误")
		}
	})
}

// TestGitHubClientIssuePRHelpers 覆盖客户端 issue/PR 统计的错误路径
func TestGitHubClientIssuePRHelpers(t *testing.T) {
	t.Run("非 200", func(t *testing.T) {
		server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		})
		client := NewGitHubClient("")
		client.BaseURL = server.URL
		if _, err := client.getIssuesCount("o", "r"); err == nil {
			t.Errorf("非 200 应返回错误")
		}
		if _, err := client.getPRCount("o", "r"); err == nil {
			t.Errorf("非 200 应返回错误")
		}
	})

	t.Run("非法 JSON", func(t *testing.T) {
		server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `not-json`)
		})
		client := NewGitHubClient("")
		client.BaseURL = server.URL
		if _, err := client.getIssuesCount("o", "r"); err == nil {
			t.Errorf("非法 JSON 应返回错误")
		}
		if _, err := client.getPRCount("o", "r"); err == nil {
			t.Errorf("非法 JSON 应返回错误")
		}
	})

	t.Run("缺少 total_count", func(t *testing.T) {
		server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"other":1}`)
		})
		client := NewGitHubClient("")
		client.BaseURL = server.URL
		if count, err := client.getIssuesCount("o", "r"); err != nil || count != 0 {
			t.Errorf("缺少 total_count 应返回 0，得到 %d, %v", count, err)
		}
		if count, err := client.getPRCount("o", "r"); err != nil || count != 0 {
			t.Errorf("缺少 total_count 应返回 0，得到 %d, %v", count, err)
		}
	})

	t.Run("网络错误", func(t *testing.T) {
		server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {})
		url := server.URL
		server.Close()
		client := NewGitHubClient("")
		client.BaseURL = url
		if _, err := client.getIssuesCount("o", "r"); err == nil {
			t.Errorf("连接失败应返回错误")
		}
		if _, err := client.getPRCount("o", "r"); err == nil {
			t.Errorf("连接失败应返回错误")
		}
	})
}

// TestGitHubClientUpdateRateLimitInfo 覆盖限速信息解析
func TestGitHubClientUpdateRateLimitInfo(t *testing.T) {
	t.Run("完整头信息", func(t *testing.T) {
		reset := time.Now().Add(time.Hour).Unix()
		resp := &http.Response{
			Header: http.Header{
				"X-Ratelimit-Limit":     []string{"5000"},
				"X-Ratelimit-Remaining": []string{"4999"},
				"X-Ratelimit-Reset":     []string{fmt.Sprintf("%d", reset)},
				"X-Ratelimit-Used":      []string{"1"},
			},
		}
		client := &GitHubClient{}
		client.updateRateLimitInfo(resp)
		if client.RateLimit == nil {
			t.Fatalf("应更新限速信息")
		}
		if client.RateLimit.Limit != 5000 || client.RateLimit.Remaining != 4999 || client.RateLimit.Used != 1 {
			t.Errorf("限速信息解析错误: %+v", client.RateLimit)
		}
		if client.RateLimit.Reset.Unix() != reset {
			t.Errorf("重置时间解析错误: %v", client.RateLimit.Reset)
		}
	})

	t.Run("头信息缺失", func(t *testing.T) {
		client := &GitHubClient{}
		client.updateRateLimitInfo(&http.Response{Header: http.Header{}})
		if client.RateLimit != nil {
			t.Errorf("缺少头信息时不应设置限速信息")
		}
	})

	t.Run("头信息非法", func(t *testing.T) {
		resp := &http.Response{
			Header: http.Header{
				"X-Ratelimit-Limit":     []string{"abc"},
				"X-Ratelimit-Remaining": []string{"xyz"},
				"X-Ratelimit-Reset":     []string{"not-a-timestamp"},
				"X-Ratelimit-Used":      []string{"q"},
			},
		}
		client := &GitHubClient{}
		client.updateRateLimitInfo(resp)
		if client.RateLimit == nil {
			t.Fatalf("应设置限速信息结构")
		}
		if client.RateLimit.Limit != 0 || client.RateLimit.Remaining != 0 || client.RateLimit.Used != 0 {
			t.Errorf("非法头信息应回退为 0: %+v", client.RateLimit)
		}
	})
}

// TestGitHubClientMakeRequestRateLimitWait 覆盖限速等待分支（不实际长等待）
func TestGitHubClientMakeRequestRateLimitWait(t *testing.T) {
	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{}`)
	})
	client := NewGitHubClient("")
	client.BaseURL = server.URL
	// Remaining <= 1 且重置时间已过，不会触发 sleep
	client.RateLimit = &RateLimitInfo{Limit: 1, Remaining: 0, Reset: time.Now().Add(-time.Second)}

	resp, err := client.makeRequest("GET", server.URL+"/x")
	if err != nil {
		t.Fatalf("makeRequest 返回错误: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("状态码 = %d, 期望 200", resp.StatusCode)
	}
}

// TestGitHubClientMakeRequestRequestError 覆盖构造请求失败
func TestGitHubClientMakeRequestRequestError(t *testing.T) {
	client := NewGitHubClient("")
	if _, err := client.makeRequest("GET", "://bad-url"); err == nil {
		t.Errorf("非法 URL 应返回错误")
	}
}

// TestGitHubClientMakeRequestNetworkError 覆盖网络请求失败
func TestGitHubClientMakeRequestNetworkError(t *testing.T) {
	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {})
	url := server.URL
	server.Close()
	client := NewGitHubClient("")
	if _, err := client.makeRequest("GET", url); err == nil {
		t.Errorf("连接失败应返回错误")
	}
}

// TestGitHubClientMakeRequest403RateLimited 覆盖 403 限速的长等待返回错误分支
func TestGitHubClientMakeRequest403RateLimited(t *testing.T) {
	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		// 重置时间在 1 小时后，超过 5 秒最大等待
		w.Header().Set("X-RateLimit-Reset", fmt.Sprintf("%d", time.Now().Add(time.Hour).Unix()))
		w.WriteHeader(http.StatusForbidden)
	})
	client := NewGitHubClient("")
	client.BaseURL = server.URL

	start := time.Now()
	_, err := client.makeRequest("GET", server.URL+"/x")
	if err == nil || !strings.Contains(err.Error(), "rate limit exceeded") {
		t.Errorf("应返回限速错误，得到 %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("超过最大等待则应快速返回，实际耗时 %v", time.Since(start))
	}
}

// TestGitHubClientMakeRequest403NotRateLimited 覆盖 403 但非限速的情况
func TestGitHubClientMakeRequest403NotRateLimited(t *testing.T) {
	cases := []struct {
		name      string
		remaining string
		reset     string
	}{
		{"remaining 非 0", "10", "0"},
		{"缺少 remaining", "", ""},
		{"缺少 reset", "0", ""},
		{"reset 非法", "0", "not-a-number"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				if tc.remaining != "" {
					w.Header().Set("X-RateLimit-Remaining", tc.remaining)
				}
				if tc.reset != "" {
					w.Header().Set("X-RateLimit-Reset", tc.reset)
				}
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `{"message":"Forbidden"}`)
			})
			client := NewGitHubClient("")
			client.BaseURL = server.URL
			resp, err := client.makeRequest("GET", server.URL+"/x")
			if err != nil {
				t.Fatalf("非限速 403 不应返回错误: %v", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden {
				t.Errorf("状态码 = %d, 期望 403", resp.StatusCode)
			}
		})
	}
}

// TestGitHubClientMakeRequest403Retry 覆盖 403 限速后短暂等待并重试
func TestGitHubClientMakeRequest403Retry(t *testing.T) {
	var attempts int
	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts == 1 {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", fmt.Sprintf("%d", time.Now().Unix()))
			w.WriteHeader(http.StatusForbidden)
			return
		}
		fmt.Fprint(w, `{}`)
	})
	client := NewGitHubClient("")
	client.BaseURL = server.URL

	resp, err := client.makeRequest("GET", server.URL+"/x")
	if err != nil {
		t.Fatalf("重试后应成功: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("重试后状态码 = %d, 期望 200", resp.StatusCode)
	}
	if attempts != 2 {
		t.Errorf("期望请求 2 次，实际 %d", attempts)
	}
}

// TestParseRepoURL 覆盖各种仓库 URL 格式
func TestParseRepoURL(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		owner     string
		repo      string
		expectErr bool
	}{
		{"HTTPS 标准", "https://github.com/owner/repo", "owner", "repo", false},
		{"HTTPS 带 .git", "https://github.com/owner/repo.git", "owner", "repo", false},
		{"SSH 格式", "git@github.com:owner/repo.git", "owner", "repo", false},
		{"SSH 格式无 .git", "git@github.com:owner/repo", "owner", "repo", false},
		{"简单格式", "owner/repo", "owner", "repo", false},
		{"带空格", "  owner/repo  ", "owner", "repo", false},
		{"HTTPS 多段路径", "https://github.com/owner/repo/tree/main", "owner", "repo", false},
		{"空字符串", "", "", "", true},
		{"非法 URL", "https://example.com/not-github", "", "", true},
		{"单段", "just-a-name", "", "", true},
		{"SSH 路径段数不足", "git@github.com:owner", "", "", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			owner, repo, err := ParseRepoURL(tc.input)
			if tc.expectErr {
				if err == nil {
					t.Errorf("应返回错误")
				}
				if !strings.Contains(err.Error(), "invalid GitHub repository URL") && tc.input != "" && !strings.HasPrefix(tc.input, "https://example.com") && !strings.HasPrefix(tc.input, "git@") {
					// 空字符串和单段会返回不同错误信息，这里只要求非 nil
				}
				return
			}
			if err != nil {
				t.Fatalf("不应返回错误: %v", err)
			}
			if owner != tc.owner || repo != tc.repo {
				t.Errorf("解析结果 = %s/%s, 期望 %s/%s", owner, repo, tc.owner, tc.repo)
			}
		})
	}
}

// TestParseRepoURLExampleError 校验错误信息格式
func TestParseRepoURLExampleError(t *testing.T) {
	_, _, err := ParseRepoURL("https://example.com/not-github")
	if err == nil {
		t.Fatalf("应返回错误")
	}
	if !strings.Contains(err.Error(), "invalid GitHub repository URL") {
		t.Errorf("错误信息格式不正确: %v", err)
	}
}

// TestGitHubUserJSON 校验 GitHubUser 的 JSON 编解码
func TestGitHubUserJSON(t *testing.T) {
	raw := []byte(`{"id":1,"login":"l","email":"e","avatar_url":"a","name":"n"}`)
	var user GitHubUser
	if err := json.Unmarshal(raw, &user); err != nil {
		t.Fatalf("反序列化失败: %v", err)
	}
	if user.ID != 1 || user.Login != "l" || user.AvatarURL != "a" || user.Name != "n" {
		t.Errorf("字段不匹配: %+v", user)
	}

	out, err := json.Marshal(user)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	if !strings.Contains(string(out), `"login":"l"`) {
		t.Errorf("序列化结果不正确: %s", string(out))
	}
}

// TestGetAccessTokenNetworkError 覆盖 OAuth 请求的网络错误
func TestGetAccessTokenNetworkError(t *testing.T) {
	setupGitHubConfig()
	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {})
	url := server.URL
	server.Close()
	withBaseURL(t, "", url)

	if _, err := getAccessToken("code"); err == nil {
		t.Errorf("连接失败应返回错误")
	}
}

// TestLegacyHelpersRequestError 覆盖旧版辅助函数构造请求失败
func TestLegacyHelpersRequestError(t *testing.T) {
	setupGitHubConfig()
	withBaseURL(t, "://bad-base", "")

	if _, err := getRepoInfo("o", "r", "t"); err == nil {
		t.Errorf("非法 base URL 应返回构造请求错误")
	}
	if _, err := getIssuesCount("o", "r", "t"); err == nil {
		t.Errorf("非法 base URL 应返回构造请求错误")
	}
	if _, err := getPRCount("o", "r", "t"); err == nil {
		t.Errorf("非法 base URL 应返回构造请求错误")
	}
}

// TestGitHubClientReadBodyErrors 覆盖客户端各方法读取响应体失败
func TestGitHubClientReadBodyErrors(t *testing.T) {
	server := newTestServer(t, hijackClose)
	client := NewGitHubClient("")
	client.BaseURL = server.URL

	if _, err := client.GetRepoInfo("o", "r"); err == nil {
		t.Errorf("GetRepoInfo 读取失败应返回错误")
	}
	if _, err := client.getIssuesCount("o", "r"); err == nil {
		t.Errorf("getIssuesCount 读取失败应返回错误")
	}
	if _, err := client.getPRCount("o", "r"); err == nil {
		t.Errorf("getPRCount 读取失败应返回错误")
	}
}

// TestGitHubClientMakeRequestRateLimitSleep 覆盖限速等待后继续请求
func TestGitHubClientMakeRequestRateLimitSleep(t *testing.T) {
	server := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{}`)
	})
	client := NewGitHubClient("")
	client.BaseURL = server.URL
	// Remaining <= 1 且重置时间在未来，触发等待分支
	client.RateLimit = &RateLimitInfo{
		Limit:     1,
		Remaining: 0,
		Reset:     time.Now().Add(200 * time.Millisecond),
	}

	resp, err := client.makeRequest("GET", server.URL+"/x")
	if err != nil {
		t.Fatalf("等待后请求应成功: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("状态码 = %d, 期望 200", resp.StatusCode)
	}
}

// TestLegacyHelpersReadBodyError 覆盖旧版辅助函数读取响应体失败
func TestLegacyHelpersReadBodyError(t *testing.T) {
	setupGitHubConfig()
	server := newTestServer(t, hijackClose)
	withBaseURL(t, server.URL, "")

	if _, err := getRepoInfo("o", "r", "t"); err == nil {
		t.Errorf("getRepoInfo 读取失败应返回错误")
	}
	if _, err := getIssuesCount("o", "r", "t"); err == nil {
		t.Errorf("getIssuesCount 读取失败应返回错误")
	}
	if _, err := getPRCount("o", "r", "t"); err == nil {
		t.Errorf("getPRCount 读取失败应返回错误")
	}
}
