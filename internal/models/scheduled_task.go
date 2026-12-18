package models

import (
	"time"

	"gorm.io/gorm"
)

// ScheduledTaskStatus 定时任务状态
type ScheduledTaskStatus string

const (
	TaskStatusActive   ScheduledTaskStatus = "active"   // 活跃
	TaskStatusInactive ScheduledTaskStatus = "inactive" // 非活跃
	TaskStatusError    ScheduledTaskStatus = "error"    // 错误
)

// ScheduledTaskType 定时任务类型
type ScheduledTaskType string

const (
	TaskTypeGitHubSync     ScheduledTaskType = "github_sync"      // GitHub数据同步
	TaskTypeHttpPullBatch  ScheduledTaskType = "http_pull_batch"  // HTTP批量拉取数据
	TaskTypeLogCleanup     ScheduledTaskType = "log_cleanup"      // 日志清理
	TaskTypeGuestDataReset ScheduledTaskType = "guest_data_reset" // 游客数据重置
	TaskTypeDailyDigest    ScheduledTaskType = "daily_digest"    // 每日摘要（按产品通知渠道发送）
)

// ScheduledTask 定时任务模型
type ScheduledTask struct {
	ID           uint                `json:"id" gorm:"primaryKey"`
	Name         string              `json:"name" gorm:"type:varchar(255);not null"`            // 任务名称
	Type         ScheduledTaskType   `json:"type" gorm:"type:varchar(50);not null"`             // 任务类型
	Description  string              `json:"description" gorm:"type:text"`                      // 任务描述
	CronExpr     string              `json:"cron_expr" gorm:"type:varchar(100);not null"`       // Cron表达式
	Status       ScheduledTaskStatus `json:"status" gorm:"type:varchar(20);default:'inactive'"` // 任务状态
	Config       string              `json:"config" gorm:"type:text"`                           // 任务配置（JSON格式）
	LastRunAt    *time.Time          `json:"last_run_at,omitempty" gorm:"default:null"`         // 最后执行时间
	NextRunAt    *time.Time          `json:"next_run_at,omitempty" gorm:"default:null"`         // 下次执行时间
	RunCount     int64               `json:"total_executions" gorm:"default:0"`                 // 执行次数
	SuccessCount int64               `json:"success_count" gorm:"default:0"`                    // 成功次数
	ErrorCount   int64               `json:"error_count" gorm:"default:0"`                      // 错误次数
	LastError    string              `json:"last_error,omitempty" gorm:"type:text"`             // 最后错误信息
	CreatedAt    time.Time           `json:"created_at"`
	UpdatedAt    time.Time           `json:"updated_at"`
	DeletedAt    gorm.DeletedAt      `json:"deleted_at" gorm:"index"`

	// 关联关系
	ExecutionLogs []ScheduledTaskLog `json:"execution_logs,omitempty" gorm:"foreignKey:TaskID"`
}

// ScheduledTaskLog 定时任务执行日志
type ScheduledTaskLog struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	TaskID    uint      `json:"task_id" gorm:"not null"`                 // 任务ID
	Status    string    `json:"status" gorm:"type:varchar(20);not null"` // 执行状态：success, error, timeout
	StartTime time.Time `json:"start_time" gorm:"not null"`              // 开始时间
	EndTime   time.Time `json:"end_time" gorm:"not null"`                // 结束时间
	Duration  int64     `json:"duration"`                                // 执行时长（毫秒）
	Output    string    `json:"output,omitempty" gorm:"type:text"`       // 执行输出
	Error     string    `json:"error,omitempty" gorm:"type:text"`        // 错误信息
	CreatedAt time.Time `json:"created_at"`

	// 关联关系
	Task ScheduledTask `json:"task,omitempty" gorm:"foreignKey:TaskID"`
}

// TableName 指定表名
func (ScheduledTask) TableName() string {
	return "scheduled_tasks"
}

// TableName 指定表名
func (ScheduledTaskLog) TableName() string {
	return "scheduled_task_logs"
}

// IsActive 检查任务是否活跃
func (t *ScheduledTask) IsActive() bool {
	return t.Status == TaskStatusActive
}

// IsScheduled 判断任务是否仍应被调度执行。
//
// 与 IsActive 的区别：上一次执行失败会把状态置成 error（用于管理后台的红色标记），
// 但任务本身并没有被停用。若调度器用 IsActive 作闸门，一次瞬时失败（某个拉取指标
// 返回 404、GitHub 接口抖动）就会让整个任务从下一轮起被永久跳过，直到有人手动
// 改回 active——线上「HTTP Pull 批量任务」就这样停摆过。只有 inactive 才是停用。
func (t *ScheduledTask) IsScheduled() bool {
	return t.Status != TaskStatusInactive
}

// UpdateStatus 更新任务状态
func (t *ScheduledTask) UpdateStatus(status ScheduledTaskStatus, errorMsg string) {
	t.Status = status
	if errorMsg != "" {
		t.LastError = errorMsg
		t.ErrorCount++
	}
	t.UpdatedAt = time.Now()
}

// RecordExecution 记录执行结果
func (t *ScheduledTask) RecordExecution(success bool, duration time.Duration, output, errorMsg string) {
	t.RunCount++
	t.LastRunAt = &time.Time{}
	*t.LastRunAt = time.Now()

	if success {
		t.SuccessCount++
		t.Status = TaskStatusActive
		t.LastError = ""
	} else {
		t.ErrorCount++
		t.Status = TaskStatusError
		t.LastError = errorMsg
	}

	t.UpdatedAt = time.Now()
}

// GetSuccessRate 获取成功率
func (t *ScheduledTask) GetSuccessRate() float64 {
	if t.RunCount == 0 {
		return 0
	}
	return float64(t.SuccessCount) / float64(t.RunCount) * 100
}
