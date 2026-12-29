package models

import "time"

// MetricPullFailure 跟踪「自动拉取 / GitHub 同步」的连续失败计数。
//
// 为什么需要一张表：拉取失败目前只写进 scheduled_task_logs 和 log.Printf，
// 用户在首页、今日建议、消息中心里零感知——大屏上的数字停在几天前，看着一切正常。
// 「连续 3 次失败才告警」需要跨任务执行的持久计数，任务日志按次记录，无法直接数。
//
// MetricID 为 0 表示仓库级失败（source=github_sync）：一个仓库坏掉时，该产品下
// 所有 GitHub 指标同时停更，逐指标各发一条消息只会刷屏，按产品记一条、给一个
// 修复入口（产品编辑页）更符合用户下一步动作。
type MetricPullFailure struct {
	ID                  uint       `json:"id" gorm:"primaryKey"`
	ProductID           uint       `json:"product_id" gorm:"not null;index"`
	MetricID            uint       `json:"metric_id" gorm:"not null;index"` // 0 = 仓库级
	Source              string     `json:"source" gorm:"type:varchar(32);not null;index"`
	Repo                string     `json:"repo,omitempty" gorm:"type:varchar(255)"` // github_sync 时的仓库地址
	ConsecutiveFailures int        `json:"consecutive_failures" gorm:"not null;default:0"`
	LastError           string     `json:"last_error,omitempty" gorm:"type:text"`
	LastFailureAt       *time.Time `json:"last_failure_at,omitempty"`
	LastSuccessAt       *time.Time `json:"last_success_at,omitempty"`
	// AlertedAt 是本轮故障是否已写过告警。恢复成功时清空；冷却窗口去重不依赖它，
	// 它只用来避免「已告警的拉取每失败一次就重走一遍告警流程」。
	AlertedAt *time.Time `json:"alerted_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

// 拉取失败的来源，与站内消息 extra_data 的 source 字段同值，前端据此选图标与文案。
const (
	PullSourceHttpPull   = "http_pull"
	PullSourceGitHubSync = "github_sync"
)
