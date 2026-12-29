package models

// GetAllModels 返回所有需要迁移的模型
// 这是唯一需要维护模型列表的地方，避免在多个地方重复定义
//
// 使用说明：
// 1. 添加新模型时，只需要在这个函数中添加即可
// 2. database.go 和 migrate/main.go 都会自动使用这个列表
// 3. 确保模型按照依赖关系排序（被引用的模型应该在前面）
func GetAllModels() []interface{} {
	return []interface{}{
		&Tenant{},
		&User{},
		&Product{},
		&ProductMember{},
		&Message{},
		&ProductInvitation{},
		&Metric{},
		&MetricReport{},
		&MetricAlert{},
		&GitHubRepo{},
		&GitHubRepoHistory{},
		&ScreenEvent{},
		&PinnedProduct{},
		&ApiToken{},
		&ApiTokenUsageLog{},
		&GitHubApiToken{},
		&GitHubApiTokenUsageLog{},
		&ScheduledTask{},
		&ScheduledTaskLog{},
		&ProductNotification{},
		&ProductDashboardUserSettings{},
		&NotificationRecord{},     // 通知发送记录
		&NotificationTestResult{}, // 手动测试结果（可用性判定）
		&SoundFile{},              // 自定义音频文件
		&AISetting{},              // 平台级大模型配置（单例）
		&AIConversation{},         // AI 对话会话（云端持久化）
		&AIMessage{},              // 对话消息
		&AIMemory{},               // 跨会话长期记忆
		&AIUsageLog{},             // 每次模型调用的用量（成本与配额观测）
		&DashboardWidget{},        // 首页看板的自定义卡片（用户级布局与图表选择）
		&MetricPullFailure{},      // 自动拉取/GitHub 同步的连续失败计数（告警与恢复的持久事实）
	}
}
