package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/github"
)

// 集成测试主函数
func main() {
	fmt.Println("开始GitHub仓库信息抓取模块集成测试...")
	
	// 测试GitHub API客户端
	testGitHubClient()
	
	// 测试GitHub服务
	testGitHubService()
	
	// 测试事件服务
	testEventService()
	
	// 测试大屏事件服务
	testScreenEventService()
	
	fmt.Println("集成测试完成!")
}

// 测试GitHub API客户端
func testGitHubClient() {
	fmt.Println("\n=== 测试GitHub API客户端 ===")
	
	// 创建客户端（不使用token进行测试）
	client := github.NewGitHubClient("")
	
	// 测试解析仓库URL
	owner, repo, err := github.ParseRepoURL("https://github.com/gin-gonic/gin")
	if err != nil {
		log.Printf("❌ 解析仓库URL失败: %v", err)
		return
	}
	fmt.Printf("✅ 解析仓库URL成功: %s/%s\n", owner, repo)
	
	// 测试获取仓库信息
	repoInfo, err := client.GetRepoInfo(owner, repo)
	if err != nil {
		log.Printf("❌ 获取仓库信息失败: %v", err)
		return
	}
	fmt.Printf("✅ 获取仓库信息成功: %s\n", repoInfo["full_name"])
	
	// 测试获取仓库统计信息
	stats, err := client.GetRepoStats(owner, repo)
	if err != nil {
		log.Printf("❌ 获取仓库统计信息失败: %v", err)
		return
	}
	fmt.Printf("✅ 获取仓库统计信息成功: Stars=%v, Forks=%v\n", stats["stars"], stats["forks"])
}

// 测试GitHub服务
func testGitHubService() {
	fmt.Println("\n=== 测试GitHub服务 ===")
	
	// 创建服务
	service := services.NewGitHubService("")
	
	// 测试抓取仓库信息
	repo, err := service.FetchRepoInfo("https://github.com/gin-gonic/gin")
	if err != nil {
		log.Printf("❌ 抓取仓库信息失败: %v", err)
		return
	}
	fmt.Printf("✅ 抓取仓库信息成功: %s (ID: %d)\n", repo.FullName, repo.ID)
	
	// 测试批量抓取
	repos, errors := service.BatchFetchRepos([]string{
		"https://github.com/gorilla/mux",
		"https://github.com/labstack/echo",
	})
	
	if len(errors) > 0 {
		for _, err := range errors {
			log.Printf("⚠️ 批量抓取部分失败: %v", err)
		}
	}
	
	fmt.Printf("✅ 批量抓取完成: 成功 %d 个仓库\n", len(repos))
	
	// 测试根据完整名称获取仓库
	existingRepo, err := service.GetRepoByFullName("gin-gonic/gin")
	if err != nil {
		log.Printf("❌ 根据完整名称获取仓库失败: %v", err)
	} else {
		fmt.Printf("✅ 根据完整名称获取仓库成功: %s\n", existingRepo.FullName)
	}
}

// 测试事件服务
func testEventService() {
	fmt.Println("\n=== 测试事件服务 ===")
	
	// 创建事件服务
	eventService := services.NewEventService()
	
	// 测试事件订阅和发布
	eventReceived := false
	
	// 订阅测试事件
	eventService.Subscribe("test_event", func(event services.Event) error {
		fmt.Printf("✅ 收到测试事件: %s\n", event.Data["message"])
		eventReceived = true
		return nil
	})
	
	// 发布测试事件
	testEvent := services.Event{
		Type: "test_event",
		Data: map[string]interface{}{
			"message": "这是一个测试事件",
		},
		Timestamp: time.Now(),
		Source:    "integration_test",
	}
	
	eventService.Publish(testEvent)
	
	// 等待事件处理
	time.Sleep(100 * time.Millisecond)
	
	if eventReceived {
		fmt.Println("✅ 事件服务测试成功")
	} else {
		fmt.Println("❌ 事件服务测试失败")
	}
}

// 测试大屏事件服务
func testScreenEventService() {
	fmt.Println("\n=== 测试大屏事件服务 ===")
	
	// 创建大屏事件服务
	screenService := services.NewScreenEventService()
	
	// 测试创建大屏事件
	err := screenService.CreateScreenEvent(
		1, // productID
		1, // metricID
		"github_star",
		"GitHub Stars",
		100, // oldValue
		150, // newValue
		50,  // change
		"",  // audioFile
	)
	
	if err != nil {
		log.Printf("❌ 创建大屏事件失败: %v", err)
		return
	}
	fmt.Println("✅ 创建大屏事件成功")
	
	// 测试获取未读事件
	events, err := screenService.GetUnreadEvents(1)
	if err != nil {
		log.Printf("❌ 获取未读事件失败: %v", err)
		return
	}
	fmt.Printf("✅ 获取未读事件成功: %d 个事件\n", len(events))
	
	// 测试获取事件统计
	stats, err := screenService.GetEventStats(1, 7)
	if err != nil {
		log.Printf("❌ 获取事件统计失败: %v", err)
		return
	}
	fmt.Printf("✅ 获取事件统计成功: 总事件数=%v, 未读事件数=%v\n", 
		stats["total_events"], stats["unread_events"])
}

// 测试API端点（需要服务器运行）
func testAPIEndpoints() {
	fmt.Println("\n=== 测试API端点 ===")
	
	baseURL := "http://localhost:58306/api"
	
	// 测试GitHub仓库抓取API
	testData := map[string]interface{}{
		"repo_url": "https://github.com/gin-gonic/gin",
	}
	
	jsonData, _ := json.Marshal(testData)
	
	resp, err := http.Post(
		baseURL+"/github/fetch",
		"application/json",
		bytes.NewBuffer(jsonData),
	)
	
	if err != nil {
		log.Printf("❌ API请求失败: %v", err)
		return
	}
	defer resp.Body.Close()
	
	if resp.StatusCode == 200 {
		fmt.Println("✅ GitHub仓库抓取API测试成功")
	} else {
		fmt.Printf("❌ GitHub仓库抓取API测试失败: 状态码 %d\n", resp.StatusCode)
	}
}

// 性能测试
func performanceTest() {
	fmt.Println("\n=== 性能测试 ===")
	
	service := services.NewGitHubService("")
	
	// 测试单个仓库抓取性能
	start := time.Now()
	_, err := service.FetchRepoInfo("https://github.com/gin-gonic/gin")
	duration := time.Since(start)
	
	if err != nil {
		log.Printf("❌ 性能测试失败: %v", err)
		return
	}
	
	fmt.Printf("✅ 单个仓库抓取耗时: %v\n", duration)
	
	if duration < 5*time.Second {
		fmt.Println("✅ 性能测试通过")
	} else {
		fmt.Println("⚠️ 性能测试警告: 抓取时间过长")
	}
}

// 并发测试
func concurrencyTest() {
	fmt.Println("\n=== 并发测试 ===")
	
	service := services.NewGitHubService("")
	
	repos := []string{
		"https://github.com/gin-gonic/gin",
		"https://github.com/gorilla/mux",
		"https://github.com/labstack/echo",
	}
	
	start := time.Now()
	results, errors := service.BatchFetchRepos(repos)
	duration := time.Since(start)
	
	fmt.Printf("✅ 并发抓取完成: 成功 %d 个, 失败 %d 个, 耗时 %v\n", 
		len(results), len(errors), duration)
	
	if len(errors) == 0 {
		fmt.Println("✅ 并发测试通过")
	} else {
		fmt.Println("⚠️ 并发测试部分失败")
		for _, err := range errors {
			log.Printf("  错误: %v", err)
		}
	}
}
