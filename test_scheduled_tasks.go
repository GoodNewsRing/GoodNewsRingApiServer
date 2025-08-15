package main

import (
	"encoding/json"
	"fmt"
	"log"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func main() {
	// 初始化数据库连接
	db, err := gorm.Open(sqlite.Open("goodnewsring.db"), &gorm.Config{})
	if err != nil {
		log.Fatal("Failed to connect to database:", err)
	}
	database.DB = db

	fmt.Println("=== 定时任务系统测试 ===")

	// 1. 测试创建HTTP Pull指标
	fmt.Println("\n1. 创建测试HTTP Pull指标...")
	testMetric := createTestHttpPullMetric()
	if testMetric != nil {
		fmt.Printf("✅ 创建测试指标成功: ID=%d, Name=%s\n", testMetric.ID, testMetric.Name)
	}

	// 2. 初始化默认任务
	fmt.Println("\n2. 初始化默认定时任务...")
	taskService := services.NewScheduledTaskService()
	if err := taskService.InitializeDefaultTasks(); err != nil {
		fmt.Printf("❌ 初始化默认任务失败: %v\n", err)
	} else {
		fmt.Println("✅ 初始化默认任务成功")
	}

	// 3. 查看所有定时任务
	fmt.Println("\n3. 查看所有定时任务...")
	listAllTasks()

	// 4. 测试HTTP Pull服务
	fmt.Println("\n4. 测试HTTP Pull服务...")
	testHttpPullService()

	// 5. 测试任务执行器
	fmt.Println("\n5. 测试任务执行器...")
	testTaskExecutor()

	fmt.Println("\n=== 测试完成 ===")
}

func createTestHttpPullMetric() *models.Metric {
	// 检查是否已存在测试指标
	var existingMetric models.Metric
	if err := database.DB.Where("name = ?", "测试HTTP Pull指标").First(&existingMetric).Error; err == nil {
		fmt.Printf("测试指标已存在: ID=%d\n", existingMetric.ID)
		return &existingMetric
	}

	// 创建测试产品（如果不存在）
	var product models.Product
	if err := database.DB.Where("name = ?", "测试产品").First(&product).Error; err != nil {
		product = models.Product{
			Name:        "测试产品",
			Description: "用于测试的产品",
			OwnerID:     1,
		}
		if err := database.DB.Create(&product).Error; err != nil {
			fmt.Printf("❌ 创建测试产品失败: %v\n", err)
			return nil
		}
	}

	// 创建HTTP Pull指标配置
	config := map[string]interface{}{
		"mode":              "pull",
		"apiUrl":            "https://api.github.com/repos/microsoft/vscode",
		"responseValuePath": "stargazers_count",
		"pullInterval":      "5min",
		"headers":           map[string]string{},
		"authToken":         "",
	}
	configJSON, _ := json.Marshal(config)

	// 创建指标
	metric := &models.Metric{
		Name:        "测试HTTP Pull指标",
		Type:        "http_api",
		Description: "用于测试HTTP Pull功能的指标",
		ProductID:   product.ID,
		Enabled:     true,
		Config:      string(configJSON),
	}

	metricService := services.NewMetricService()
	if err := metricService.CreateMetric(metric); err != nil {
		fmt.Printf("❌ 创建测试指标失败: %v\n", err)
		return nil
	}

	return metric
}

func listAllTasks() {
	var tasks []models.ScheduledTask
	if err := database.DB.Find(&tasks).Error; err != nil {
		fmt.Printf("❌ 查询任务失败: %v\n", err)
		return
	}

	fmt.Printf("共找到 %d 个定时任务:\n", len(tasks))
	for _, task := range tasks {
		fmt.Printf("  - ID: %d, Name: %s, Type: %s, Status: %s, Cron: %s\n",
			task.ID, task.Name, task.Type, task.Status, task.CronExpr)
	}
}

func testHttpPullService() {
	httpPullService := services.NewHttpPullService()

	// 获取HTTP Pull指标
	metrics, err := httpPullService.GetHttpPullMetrics()
	if err != nil {
		fmt.Printf("❌ 获取HTTP Pull指标失败: %v\n", err)
		return
	}

	fmt.Printf("找到 %d 个HTTP Pull指标:\n", len(metrics))
	for _, metric := range metrics {
		fmt.Printf("  - ID: %d, Name: %s\n", metric.ID, metric.Name)

		// 测试拉取数据
		fmt.Printf("    测试拉取数据...")
		if err := httpPullService.PullMetricData(metric.ID); err != nil {
			fmt.Printf("❌ 拉取失败: %v\n", err)
		} else {
			fmt.Printf("✅ 拉取成功\n")
		}
	}
}

func testTaskExecutor() {
	executor := services.NewTaskExecutorService()

	// 查找HTTP Pull任务
	var httpPullTasks []models.ScheduledTask
	if err := database.DB.Where("type = ?", models.TaskTypeHttpPull).Find(&httpPullTasks).Error; err != nil {
		fmt.Printf("❌ 查询HTTP Pull任务失败: %v\n", err)
		return
	}

	fmt.Printf("找到 %d 个HTTP Pull任务:\n", len(httpPullTasks))
	for _, task := range httpPullTasks {
		fmt.Printf("  - 执行任务: %s\n", task.Name)
		if err := executor.ExecuteTask(&task); err != nil {
			fmt.Printf("    ❌ 执行失败: %v\n", err)
		} else {
			fmt.Printf("    ✅ 执行成功\n")
		}
	}
}
