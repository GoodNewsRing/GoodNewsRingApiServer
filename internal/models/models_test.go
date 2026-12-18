package models

import (
	"testing"
	"time"

	"gorm.io/gorm"
)

// TestGetAllModels 校验模型列表非空且元素均为指针
func TestGetAllModels(t *testing.T) {
	list := GetAllModels()
	if len(list) == 0 {
		t.Fatalf("模型列表不应为空")
	}
	for i, m := range list {
		if m == nil {
			t.Errorf("第 %d 个模型为 nil", i)
		}
	}
}

// TestApiTokenTableName 校验表名
func TestApiTokenTableName(t *testing.T) {
	if got := (ApiToken{}).TableName(); got != "api_tokens" {
		t.Errorf("ApiToken 表名错误: %s", got)
	}
	if got := (ApiTokenUsageLog{}).TableName(); got != "api_token_usage_logs" {
		t.Errorf("ApiTokenUsageLog 表名错误: %s", got)
	}
}

// TestApiTokenIsExpired 校验过期的各种边界
func TestApiTokenIsExpired(t *testing.T) {
	past := time.Now().Add(-time.Hour)
	future := time.Now().Add(time.Hour)

	cases := []struct {
		name     string
		expires  *time.Time
		expected bool
	}{
		{"无过期时间", nil, false},
		{"已过期", &past, true},
		{"未过期", &future, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token := &ApiToken{ExpiresAt: tc.expires}
			if got := token.IsExpired(); got != tc.expected {
				t.Errorf("IsExpired() = %v, 期望 %v", got, tc.expected)
			}
		})
	}
}

// TestApiTokenCanAccess 覆盖各 token 类型与资源类型组合
func TestApiTokenCanAccess(t *testing.T) {
	productID := uint(1)
	iotProductID := uint(2)
	metricID := uint(10)
	past := time.Now().Add(-time.Hour)

	cases := []struct {
		name         string
		token        ApiToken
		resourceType string
		resourceID   uint
		expected     bool
	}{
		{"未激活", ApiToken{Type: ApiTokenTypeUser, IsActive: false}, "product", 1, false},
		{"已过期", ApiToken{Type: ApiTokenTypeUser, IsActive: true, ExpiresAt: &past}, "product", 1, false},

		{"用户级任意产品", ApiToken{Type: ApiTokenTypeUser, IsActive: true}, "product", 1, true},
		{"用户级任意指标", ApiToken{Type: ApiTokenTypeUser, IsActive: true}, "metric", 2, true},

		{"产品级匹配产品", ApiToken{Type: ApiTokenTypeProduct, IsActive: true, ProductID: &productID}, "product", 1, true},
		{"产品级不匹配产品", ApiToken{Type: ApiTokenTypeProduct, IsActive: true, ProductID: &productID}, "product", 2, false},
		{"产品级无产品ID", ApiToken{Type: ApiTokenTypeProduct, IsActive: true}, "product", 1, false},
		{"产品级访问指标", ApiToken{Type: ApiTokenTypeProduct, IsActive: true, ProductID: &productID}, "metric", 1, true},
		{"产品级访问指标无产品ID", ApiToken{Type: ApiTokenTypeProduct, IsActive: true}, "metric", 1, false},
		{"产品级访问其它资源", ApiToken{Type: ApiTokenTypeProduct, IsActive: true, ProductID: &productID}, "report", 1, false},

		{"指标级匹配指标", ApiToken{Type: ApiTokenTypeMetric, IsActive: true, MetricID: &metricID}, "metric", 10, true},
		{"指标级不匹配指标", ApiToken{Type: ApiTokenTypeMetric, IsActive: true, MetricID: &metricID}, "metric", 11, false},
		{"指标级无指标ID", ApiToken{Type: ApiTokenTypeMetric, IsActive: true}, "metric", 10, false},
		{"指标级访问其它资源", ApiToken{Type: ApiTokenTypeMetric, IsActive: true, MetricID: &metricID}, "product", 10, false},

		{"未知类型", ApiToken{Type: "unknown", IsActive: true}, "product", 1, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token := tc.token
			if got := token.CanAccess(tc.resourceType, tc.resourceID); got != tc.expected {
				t.Errorf("CanAccess(%q,%d) = %v, 期望 %v", tc.resourceType, tc.resourceID, got, tc.expected)
			}
		})
	}
	_ = iotProductID
}

// TestGitHubApiTokenTableName 校验表名
func TestGitHubApiTokenTableName(t *testing.T) {
	if got := (GitHubApiToken{}).TableName(); got != "github_api_tokens" {
		t.Errorf("GitHubApiToken 表名错误: %s", got)
	}
	if got := (GitHubApiTokenUsageLog{}).TableName(); got != "github_api_token_usage_logs" {
		t.Errorf("GitHubApiTokenUsageLog 表名错误: %s", got)
	}
}

// TestGitHubApiTokenMethods 覆盖有效性、限速与状态更新
func TestGitHubApiTokenMethods(t *testing.T) {
	token := &GitHubApiToken{IsActive: true, TestStatus: "success"}
	if !token.IsValid() {
		t.Errorf("启用且测试成功的 token 应有效")
	}
	token.TestStatus = "failed"
	if token.IsValid() {
		t.Errorf("测试失败的 token 不应有效")
	}
	token.IsActive = false
	token.TestStatus = "success"
	if token.IsValid() {
		t.Errorf("未启用的 token 不应有效")
	}

	// 限速：未设置限制
	token = &GitHubApiToken{}
	if token.IsRateLimited() {
		t.Errorf("RateLimit=0 不应视为被限速")
	}

	// 未到重置时间且已用满
	future := time.Now().Add(time.Hour)
	token = &GitHubApiToken{RateLimit: 10, RateUsed: 10, RateReset: &future}
	if !token.IsRateLimited() {
		t.Errorf("已用满且未重置应视为被限速")
	}

	// 重置时间已过
	past := time.Now().Add(-time.Hour)
	token.RateReset = &past
	if token.IsRateLimited() {
		t.Errorf("重置时间已过不应视为被限速")
	}

	// 未用满
	token = &GitHubApiToken{RateLimit: 10, RateUsed: 5}
	if token.IsRateLimited() {
		t.Errorf("未用满不应视为被限速")
	}

	// 更新限速信息
	reset := time.Now()
	token.UpdateRateLimit(100, 20, &reset)
	if token.RateLimit != 100 || token.RateUsed != 20 || token.RateReset == nil {
		t.Errorf("UpdateRateLimit 未正确赋值")
	}

	// 更新测试结果
	token.UpdateTestResult("success", "ok")
	if token.TestStatus != "success" || token.TestMessage != "ok" || token.LastTestAt == nil {
		t.Errorf("UpdateTestResult 未正确赋值")
	}

	// 标记使用
	token.MarkUsed()
	if token.LastUsedAt == nil {
		t.Errorf("MarkUsed 应设置 LastUsedAt")
	}
}

// TestGitHubRepoTableName 校验相关表名
func TestGitHubRepoTableName(t *testing.T) {
	tables := map[string]string{
		"GitHubRepo":        (GitHubRepo{}).TableName(),
		"GitHubRepoHistory": (GitHubRepoHistory{}).TableName(),
		"ScreenEvent":       (ScreenEvent{}).TableName(),
	}
	if tables["GitHubRepo"] != "github_repos" {
		t.Errorf("GitHubRepo 表名错误: %s", tables["GitHubRepo"])
	}
	if tables["GitHubRepoHistory"] != "github_repo_histories" {
		t.Errorf("GitHubRepoHistory 表名错误: %s", tables["GitHubRepoHistory"])
	}
	if tables["ScreenEvent"] != "screen_events" {
		t.Errorf("ScreenEvent 表名错误: %s", tables["ScreenEvent"])
	}
}

// TestGitHubRepoIsRecentlyFetched 校验抓取间隔判断
func TestGitHubRepoIsRecentlyFetched(t *testing.T) {
	repo := &GitHubRepo{}
	if repo.IsRecentlyFetched(time.Hour) {
		t.Errorf("零值 LastFetchAt 不应视为最近抓取")
	}

	recent := time.Now().Add(-time.Minute)
	repo.LastFetchAt = recent
	if !repo.IsRecentlyFetched(time.Hour) {
		t.Errorf("一分钟前应视为最近抓取")
	}
	if repo.IsRecentlyFetched(time.Second) {
		t.Errorf("超过一秒不应视为最近抓取")
	}
}

// TestGitHubRepoGetFullName 校验完整名称回退逻辑
func TestGitHubRepoGetFullName(t *testing.T) {
	repo := &GitHubRepo{FullName: "owner/repo"}
	if got := repo.GetFullName(); got != "owner/repo" {
		t.Errorf("应返回 FullName，得到 %s", got)
	}

	repo = &GitHubRepo{Owner: "owner", Name: "repo"}
	if got := repo.GetFullName(); got != "owner/repo" {
		t.Errorf("应拼接 Owner/Name，得到 %s", got)
	}
}

// TestGitHubRepoShouldSkipFetch 覆盖 404 跳过策略
func TestGitHubRepoShouldSkipFetch(t *testing.T) {
	repo := &GitHubRepo{}
	if repo.ShouldSkipFetch() {
		t.Errorf("非 404 不应跳过")
	}

	now := time.Now()
	repo = &GitHubRepo{IsNotFound: true, NotFoundCount: 3, LastCheckAt: &now}
	if !repo.ShouldSkipFetch() {
		t.Errorf("404 三次且一小时内应跳过")
	}

	old := time.Now().Add(-2 * time.Hour)
	repo.LastCheckAt = &old
	if repo.ShouldSkipFetch() {
		t.Errorf("超过一小时不应跳过")
	}

	repo = &GitHubRepo{IsNotFound: true, NotFoundCount: 3}
	if repo.ShouldSkipFetch() {
		t.Errorf("LastCheckAt 为 nil 不应跳过")
	}

	repo = &GitHubRepo{IsNotFound: true, NotFoundCount: 2, LastCheckAt: &now}
	if repo.ShouldSkipFetch() {
		t.Errorf("未达三次不应跳过")
	}
}

// TestGitHubRepoMarkAsNotFoundAndFound 校验状态标记
func TestGitHubRepoMarkAsNotFoundAndFound(t *testing.T) {
	repo := &GitHubRepo{}
	for i := 0; i < 3; i++ {
		repo.MarkAsNotFound()
	}
	if !repo.IsNotFound || repo.NotFoundCount != 3 || repo.NotFoundAt == nil || repo.LastCheckAt == nil {
		t.Errorf("MarkAsNotFound 未正确更新字段")
	}
	if repo.LastFetchAt.IsZero() {
		t.Errorf("MarkAsNotFound 应设置 LastFetchAt 避免零值")
	}
	if !repo.ShouldSkipFetch() {
		t.Errorf("连续三次 404 后应跳过抓取")
	}

	repo.MarkAsFound()
	if repo.IsNotFound || repo.NotFoundCount != 0 || repo.NotFoundAt != nil || repo.LastCheckAt == nil {
		t.Errorf("MarkAsFound 未正确重置字段")
	}
}

// TestMessageMethods 覆盖消息状态判断
func TestMessageMethods(t *testing.T) {
	msg := &Message{}
	if msg.IsExpired() {
		t.Errorf("无过期时间不应过期")
	}

	past := time.Now().Add(-time.Minute)
	future := time.Now().Add(time.Minute)
	msg.ExpiresAt = &past
	if !msg.IsExpired() {
		t.Errorf("过去时间应过期")
	}
	msg.ExpiresAt = &future
	if msg.IsExpired() {
		t.Errorf("未来时间不应过期")
	}

	msg.MarkAsRead()
	if msg.Status != MessageStatusRead {
		t.Errorf("MarkAsRead 应设置为已读")
	}

	msg.Type = MessageTypeProductInvitation
	if !msg.IsProductInvitation() {
		t.Errorf("产品邀请类型应识别为邀请")
	}
	msg.Type = MessageTypeSystem
	if msg.IsProductInvitation() {
		t.Errorf("系统消息不应识别为邀请")
	}
}

// TestNotificationRecordMethods 覆盖通知记录状态判断
func TestNotificationRecordMethods(t *testing.T) {
	if got := (NotificationRecord{}).TableName(); got != "notification_records" {
		t.Errorf("NotificationRecord 表名错误: %s", got)
	}

	cases := []struct {
		name       string
		record     NotificationRecord
		maxRetries int
		expected   bool
	}{
		{"重试中未达上限", NotificationRecord{Status: NotificationStatusRetrying, RetryCount: 1}, 3, true},
		{"重试中已达上限", NotificationRecord{Status: NotificationStatusRetrying, RetryCount: 3}, 3, false},
		{"非重试中", NotificationRecord{Status: NotificationStatusPending, RetryCount: 0}, 3, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			record := tc.record
			if got := record.IsRetryable(tc.maxRetries); got != tc.expected {
				t.Errorf("IsRetryable = %v, 期望 %v", got, tc.expected)
			}
		})
	}

	record := NotificationRecord{Status: NotificationStatusFailed}
	if !record.IsPermanentlyFailed() {
		t.Errorf("failed 状态应判定为永久失败")
	}
	record.Status = NotificationStatusSuccess
	if record.IsPermanentlyFailed() {
		t.Errorf("success 状态不应判定为永久失败")
	}
}

// TestNotificationStats 覆盖成功率与健康状态
func TestNotificationStats(t *testing.T) {
	stats := &NotificationStats{}
	stats.CalculateSuccessRate()
	if stats.SuccessRate != 0 {
		t.Errorf("无发送记录成功率应为 0，得到 %v", stats.SuccessRate)
	}
	stats.DetermineHealth()
	if !stats.IsHealthy {
		t.Errorf("无发送记录应视为健康")
	}

	stats = &NotificationStats{TotalSent: 10, SuccessCount: 8}
	stats.CalculateSuccessRate()
	if stats.SuccessRate != 80 {
		t.Errorf("成功率应为 80，得到 %v", stats.SuccessRate)
	}
	stats.DetermineHealth()
	if !stats.IsHealthy {
		t.Errorf("成功率 80%% 应视为健康")
	}

	stats.SuccessCount = 7
	stats.CalculateSuccessRate()
	stats.DetermineHealth()
	if stats.IsHealthy {
		t.Errorf("成功率 70%% 不应视为健康")
	}
}

// TestPinnedProductTableName 校验表名
func TestPinnedProductTableName(t *testing.T) {
	if got := (PinnedProduct{}).TableName(); got != "pinned_products" {
		t.Errorf("PinnedProduct 表名错误: %s", got)
	}
}

// TestProductDashboardUserSettingsTableName 校验表名
func TestProductDashboardUserSettingsTableName(t *testing.T) {
	if got := (ProductDashboardUserSettings{}).TableName(); got != "product_dashboard_user_settings" {
		t.Errorf("ProductDashboardUserSettings 表名错误: %s", got)
	}
}

// TestProductInvitationBeforeCreate 校验创建前 UUID 生成
func TestProductInvitationBeforeCreate(t *testing.T) {
	inv := &ProductInvitation{}
	if err := inv.BeforeCreate(nil); err != nil {
		t.Fatalf("BeforeCreate 返回错误: %v", err)
	}
	if inv.UUID == "" {
		t.Errorf("空 UUID 应在 BeforeCreate 中生成")
	}

	inv = &ProductInvitation{UUID: "fixed-uuid"}
	if err := inv.BeforeCreate(nil); err != nil {
		t.Fatalf("BeforeCreate 返回错误: %v", err)
	}
	if inv.UUID != "fixed-uuid" {
		t.Errorf("已有 UUID 不应被覆盖，得到 %s", inv.UUID)
	}
}

// TestProductInvitationStatusFlow 覆盖邀请状态机
func TestProductInvitationStatusFlow(t *testing.T) {
	future := time.Now().Add(time.Hour)
	past := time.Now().Add(-time.Hour)

	inv := &ProductInvitation{Status: InvitationStatusPending, ExpiresAt: future}
	if inv.IsExpired() {
		t.Errorf("未来过期时间不应过期")
	}
	if !inv.CanAccept() || !inv.CanReject() {
		t.Errorf("待处理且未过期可接受/拒绝")
	}
	if err := inv.Accept(7); err != nil {
		t.Errorf("Accept 返回错误: %v", err)
	}
	if inv.Status != InvitationStatusAccepted || inv.InviteeID == nil || *inv.InviteeID != 7 || inv.AcceptedAt == nil {
		t.Errorf("Accept 后状态字段不正确")
	}
	if inv.CanAccept() {
		t.Errorf("已接受邀请不应可再接受")
	}
	if err := inv.Accept(7); err != gorm.ErrInvalidData {
		t.Errorf("重复接受应返回 ErrInvalidData，得到 %v", err)
	}

	inv = &ProductInvitation{Status: InvitationStatusPending, ExpiresAt: future}
	if err := inv.Reject(); err != nil {
		t.Errorf("Reject 返回错误: %v", err)
	}
	if inv.Status != InvitationStatusRejected || inv.RejectedAt == nil {
		t.Errorf("Reject 后状态字段不正确")
	}
	if inv.CanReject() {
		t.Errorf("已拒绝邀请不应可再拒绝")
	}
	if err := inv.Reject(); err != gorm.ErrInvalidData {
		t.Errorf("重复拒绝应返回 ErrInvalidData，得到 %v", err)
	}

	inv = &ProductInvitation{Status: InvitationStatusPending, ExpiresAt: future}
	if err := inv.Cancel(); err != nil {
		t.Errorf("Cancel 返回错误: %v", err)
	}
	if inv.Status != InvitationStatusCanceled {
		t.Errorf("Cancel 后状态应为 canceled")
	}
	if err := inv.Cancel(); err != gorm.ErrInvalidData {
		t.Errorf("非待处理取消应返回 ErrInvalidData，得到 %v", err)
	}

	// 过期邀请不可接受
	inv = &ProductInvitation{Status: InvitationStatusPending, ExpiresAt: past}
	if !inv.IsExpired() {
		t.Errorf("过去时间应过期")
	}
	if inv.CanAccept() || inv.CanReject() {
		t.Errorf("过期邀请不应可接受/拒绝")
	}
	if err := inv.Accept(1); err != gorm.ErrInvalidData {
		t.Errorf("过期邀请接受应返回 ErrInvalidData，得到 %v", err)
	}

	// UpdateExpiredStatus
	inv = &ProductInvitation{Status: InvitationStatusPending, ExpiresAt: past}
	if !inv.UpdateExpiredStatus() {
		t.Errorf("待处理且过期应更新为 expired")
	}
	if inv.Status != InvitationStatusExpired {
		t.Errorf("状态应为 expired，得到 %s", inv.Status)
	}
	if inv.UpdateExpiredStatus() {
		t.Errorf("非待处理不应再次更新")
	}

	inv = &ProductInvitation{Status: InvitationStatusPending, ExpiresAt: future}
	if inv.UpdateExpiredStatus() {
		t.Errorf("未过期不应更新状态")
	}

	inv = &ProductInvitation{Status: InvitationStatusAccepted, ExpiresAt: past}
	if inv.UpdateExpiredStatus() {
		t.Errorf("已接受邀请不应更新为过期")
	}
}

// TestProductNotificationTableName 校验表名
func TestProductNotificationTableName(t *testing.T) {
	if got := (ProductNotification{}).TableName(); got != "product_notifications" {
		t.Errorf("ProductNotification 表名错误: %s", got)
	}
}

// TestScheduledTaskMethods 覆盖任务状态、执行记录与成功率
func TestScheduledTaskMethods(t *testing.T) {
	if got := (ScheduledTask{}).TableName(); got != "scheduled_tasks" {
		t.Errorf("ScheduledTask 表名错误: %s", got)
	}
	if got := (ScheduledTaskLog{}).TableName(); got != "scheduled_task_logs" {
		t.Errorf("ScheduledTaskLog 表名错误: %s", got)
	}

	task := &ScheduledTask{Status: TaskStatusActive}
	if !task.IsActive() {
		t.Errorf("active 状态应判定为活跃")
	}
	if !task.IsScheduled() {
		t.Errorf("active 状态应被调度")
	}
	task.Status = TaskStatusInactive
	if task.IsActive() {
		t.Errorf("inactive 状态不应判定为活跃")
	}
	if task.IsScheduled() {
		t.Errorf("inactive 状态不应被调度")
	}
	// error 是「上一轮失败」的展示状态：不该被当成停用，否则一次失败就永久停摆。
	task.Status = TaskStatusError
	if task.IsActive() {
		t.Errorf("error 状态不应判定为活跃")
	}
	if !task.IsScheduled() {
		t.Errorf("error 状态仍应被调度")
	}

	task = &ScheduledTask{}
	task.UpdateStatus(TaskStatusInactive, "")
	if task.Status != TaskStatusInactive || task.ErrorCount != 0 {
		t.Errorf("无错误信息不应增加错误次数")
	}
	task.UpdateStatus(TaskStatusError, "boom")
	if task.Status != TaskStatusError || task.LastError != "boom" || task.ErrorCount != 1 {
		t.Errorf("带错误信息应更新状态与错误次数")
	}

	task = &ScheduledTask{}
	task.RecordExecution(true, time.Second, "out", "")
	if task.RunCount != 1 || task.SuccessCount != 1 || task.Status != TaskStatusActive || task.LastError != "" || task.LastRunAt == nil {
		t.Errorf("成功执行记录不正确")
	}
	task.RecordExecution(false, time.Second, "", "failed")
	if task.RunCount != 2 || task.ErrorCount != 1 || task.Status != TaskStatusError || task.LastError != "failed" {
		t.Errorf("失败执行记录不正确")
	}

	if task.GetSuccessRate() != 50 {
		t.Errorf("成功率应为 50，得到 %v", task.GetSuccessRate())
	}

	empty := &ScheduledTask{}
	if empty.GetSuccessRate() != 0 {
		t.Errorf("未执行成功率应为 0，得到 %v", empty.GetSuccessRate())
	}
}

// TestMetricAlertValidation 覆盖提醒类型与音频类型校验
func TestMetricAlertValidation(t *testing.T) {
	cases := []struct {
		alertType string
		expected  bool
	}{
		{"speech", true},
		{"audio", true},
		{"email", false},
		{"", false},
	}
	for _, tc := range cases {
		alert := &MetricAlert{AlertType: tc.alertType}
		if got := alert.ValidateAlertType(); got != tc.expected {
			t.Errorf("ValidateAlertType(%q) = %v, 期望 %v", tc.alertType, got, tc.expected)
		}
	}

	audioCases := []struct {
		audioType string
		expected  bool
	}{
		{"builtin", true},
		{"custom", true},
		{"remote", false},
		{"", false},
	}
	for _, tc := range audioCases {
		alert := &MetricAlert{AudioType: tc.audioType}
		if got := alert.ValidateAudioType(); got != tc.expected {
			t.Errorf("ValidateAudioType(%q) = %v, 期望 %v", tc.audioType, got, tc.expected)
		}
	}
}

// TestBuiltinAssets 校验内置音频、语音与模板数据
func TestBuiltinAssets(t *testing.T) {
	audios := GetBuiltinAudios()
	if len(audios) == 0 {
		t.Fatalf("内置音频列表不应为空")
	}
	for _, audio := range audios {
		if audio.ID == "" || audio.Name == "" || audio.File == "" {
			t.Errorf("内置音频字段不完整: %+v", audio)
		}
	}

	voices := GetBuiltinVoiceTypes()
	if len(voices) == 0 {
		t.Fatalf("内置语音列表不应为空")
	}
	defaultCount := 0
	for _, voice := range voices {
		if voice.ID == "" {
			t.Errorf("语音 ID 不应为空: %+v", voice)
		}
		if voice.IsDefault {
			defaultCount++
		}
	}
	if defaultCount != 1 {
		t.Errorf("应有且仅有一个默认语音，得到 %d", defaultCount)
	}

	templates := GetDefaultSpeechTemplates()
	if len(templates) == 0 {
		t.Fatalf("默认模板不应为空")
	}
	for _, tmpl := range templates {
		if tmpl == "" {
			t.Errorf("模板内容不应为空")
		}
	}
}
