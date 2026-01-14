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
		&NotificationRecord{}, // 通知发送记录
	}
}
