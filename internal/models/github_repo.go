package models

import (
	"time"

	"gorm.io/gorm"
)

// GitHubRepo GitHub仓库信息表
type GitHubRepo struct {
	ID            uint           `json:"id" gorm:"primaryKey"`
	Owner         string         `json:"owner" gorm:"type:varchar(255);not null"`   // 仓库所有者
	Name          string         `json:"name" gorm:"type:varchar(255);not null"`    // 仓库名称
	FullName      string         `json:"full_name" gorm:"type:varchar(500);unique"` // 完整名称 owner/name
	Description   string         `json:"description" gorm:"type:text"`              // 仓库描述
	Language      string         `json:"language" gorm:"type:varchar(100)"`         // 主要编程语言
	Stars         int            `json:"stars" gorm:"default:0"`                    // Star数量
	Forks         int            `json:"forks" gorm:"default:0"`                    // Fork数量
	Watchers      int            `json:"watchers" gorm:"default:0"`                 // Watch数量
	Issues        int            `json:"issues" gorm:"default:0"`                   // 开放Issue数量
	PullReqs      int            `json:"pull_reqs" gorm:"default:0"`                // 开放PR数量
	Size          int            `json:"size" gorm:"default:0"`                     // 仓库大小(KB)
	DefaultBranch string         `json:"default_branch" gorm:"type:varchar(100)"`   // 默认分支
	IsPrivate     bool           `json:"is_private" gorm:"default:false"`           // 是否私有
	IsFork        bool           `json:"is_fork" gorm:"default:false"`              // 是否为Fork
	IsArchived    bool           `json:"is_archived" gorm:"default:false"`          // 是否已归档
	CreatedAt     time.Time      `json:"created_at"`                                // 创建时间
	UpdatedAt     time.Time      `json:"updated_at"`                                // 更新时间
	DeletedAt     gorm.DeletedAt `json:"deleted_at" gorm:"index"`                   // 软删除
	LastFetchAt   time.Time      `json:"last_fetch_at"`                             // 最后抓取时间
	FetchCount    int            `json:"fetch_count" gorm:"default:0"`              // 抓取次数

	// 404检查相关字段
	IsNotFound    bool       `json:"is_not_found" gorm:"default:false"` // 是否404
	NotFoundAt    *time.Time `json:"not_found_at"`                      // 404发现时间
	NotFoundCount int        `json:"not_found_count" gorm:"default:0"`  // 404次数
	LastCheckAt   *time.Time `json:"last_check_at"`                     // 最后检查时间
}

// TableName 指定表名
func (GitHubRepo) TableName() string {
	return "github_repos"
}

// GitHubRepoHistory GitHub仓库历史数据表，用于记录指标变化
type GitHubRepoHistory struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	RepoID    uint           `json:"repo_id" gorm:"not null"`    // 关联的仓库ID
	Stars     int            `json:"stars" gorm:"default:0"`     // 当时的Star数量
	Forks     int            `json:"forks" gorm:"default:0"`     // 当时的Fork数量
	Watchers  int            `json:"watchers" gorm:"default:0"`  // 当时的Watch数量
	Issues    int            `json:"issues" gorm:"default:0"`    // 当时的开放Issue数量
	PullReqs  int            `json:"pull_reqs" gorm:"default:0"` // 当时的开放PR数量
	CreatedAt time.Time      `json:"created_at"`                 // 记录时间
	UpdatedAt time.Time      `json:"updated_at"`                 // 更新时间
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`    // 软删除

	// 关联关系
	Repo GitHubRepo `json:"repo" gorm:"foreignKey:RepoID"`
}

// TableName 指定表名
func (GitHubRepoHistory) TableName() string {
	return "github_repo_histories"
}

// ScreenEvent 大屏事件表，用于存储需要在大屏上显示的事件
type ScreenEvent struct {
	ID          uint    `json:"id" gorm:"primaryKey"`
	ProductID   uint    `json:"product_id" gorm:"not null"`                      // 关联的产品ID
	MetricID    uint    `json:"metric_id" gorm:"not null"`                       // 关联的指标ID
	EventType   string  `json:"event_type" gorm:"type:varchar(100);not null"`    // 事件类型：github_star, github_fork等
	Title       string  `json:"title" gorm:"type:varchar(500);not null"`         // 事件标题
	Message     string  `json:"message" gorm:"type:text"`                        // 事件消息
	OldValue    float64 `json:"old_value"`                                       // 变化前的值
	NewValue    float64 `json:"new_value"`                                       // 变化后的值
	Change      float64 `json:"change" gorm:"column:change_value"`               // 变化量
	IsRead      bool    `json:"is_read" gorm:"default:false"`                    // 是否已读
	AudioFile   string  `json:"audio_file" gorm:"type:varchar(500)"`             // 音频文件路径（历史字段）
	AudioKind   string  `json:"audio_kind" gorm:"type:varchar(20)"`              // builtin / custom / legacy
	AudioID     string  `json:"audio_id" gorm:"type:varchar(100)"`               // 音效 ID 或上传文件 ID
	AudioPlans  string  `json:"audio_plans" gorm:"type:text"`                    // 完整播报计划（JSON，AlertPlan 列表）
	ActionsJSON string  `json:"actions_json,omitempty" gorm:"type:text"`         // 拍平后的动作列表（JSON，供事件回放按原顺序复现）
	TriggerName string  `json:"trigger_name,omitempty" gorm:"type:varchar(255)"` // 命中的提醒配置名称（溯源用）
	// TriggerDetail 事件级的触发判定结果（JSON，见 models.TriggerOutcome）。
	// TriggerName 只记录「第一条命中的提醒」，同时命中多条 / 被静默期抑制 /
	// 命中但动作全空时，光看 TriggerName 无法解释「这次为什么没响」。
	TriggerDetail string         `json:"trigger_detail,omitempty" gorm:"type:text"`
	CreatedAt     time.Time      `json:"created_at"`              // 创建时间
	UpdatedAt     time.Time      `json:"updated_at"`              // 更新时间
	DeletedAt     gorm.DeletedAt `json:"deleted_at" gorm:"index"` // 软删除

	// 关联关系
	Product Product `json:"product" gorm:"foreignKey:ProductID"`
	Metric  Metric  `json:"metric" gorm:"foreignKey:MetricID"`
}

// TableName 指定表名
func (ScreenEvent) TableName() string {
	return "screen_events"
}

// 触发结果状态（TriggerOutcome.Status）
const (
	// TriggerStatusFired 至少产出了一条可执行动作。
	TriggerStatusFired = "fired"
	// TriggerStatusNotMatched 提醒存在但本次条件不满足。
	TriggerStatusNotMatched = "not_matched"
	// TriggerStatusCooldown 命中条件但处于静默期，被主动抑制。
	TriggerStatusCooldown = "cooldown"
	// TriggerStatusFallback 没配任何启用提醒，用指标名兜底播报。
	TriggerStatusFallback = "fallback"
	// TriggerStatusConfigError 读取提醒配置失败，按「不响」处理。
	TriggerStatusConfigError = "config_error"
	// TriggerStatusQuietHours 命中条件、也不是静默期挡的，而是此刻处于夜间勿扰窗口，
	// 消息被推迟到窗口结束后补发。与 cooldown 区别：cooldown 是「这条不发了」，
	// quiet_hours 是「这条晚点发」——用户第二天确实会收到，只是不在这个钟点。
	TriggerStatusQuietHours = "quiet_hours"
)

// TriggerOutcome 一次指标变化的触发判定结果，落库到 ScreenEvent.TriggerDetail。
//
// 事件表的存在不再等价于「响了」：配了提醒但全部被静默期抑制时，事件仍会
// 建档（供事件列表展示），此时 Status=cooldown 而 actions 为空。区分
// Fired/NotMatched/Cooldown/Fallback 后，用户能从事件详情解释每一次「响没响」。
type TriggerOutcome struct {
	Status      string   `json:"status"`
	Evaluated   int      `json:"evaluated"`             // 启用的提醒条数
	Fired       []string `json:"fired,omitempty"`       // 命中并产出动作的提醒名
	Suppressed  []string `json:"suppressed,omitempty"`  // 命中但处于静默期的提醒名
	NotMatched  []string `json:"not_matched,omitempty"` // 未命中条件的提醒名
	ActionCount int      `json:"action_count"`          // 最终下发的动作条数

	// NotMatchedReasons 记录每条未命中提醒「差在哪」，key 是提醒名。
	// 只有提醒名不够回答「为什么没响」：「阈值 +100，实际 +5」比「未命中 2 条」
	// 有用得多。由求值方用 models.TriggerCondition.EvaluateDetailed 填入
	// 代码 + 原文，前端按代码本地化，原文留给 AI/日志。
	NotMatchedReasons map[string]TriggerReason `json:"not_matched_reasons,omitempty"`
	// SuppressedUntil 各被静默期抑制的提醒「何时恢复」，key 是提醒名。
	// 「30 分钟静默，11:20 才会再报」是用户真正想知道的。
	SuppressedUntil map[string]time.Time `json:"suppressed_until,omitempty"`
	// Milestone 本次跨过的里程碑数值（milestone / target 条件命中时），供解释文案用。
	Milestone float64 `json:"milestone,omitempty"`
	// QuietHoursChannels 因夜间勿扰窗口把消息推迟到窗口结束的渠道名。
	// 与 Fired 并列展示：这条消息没被丢掉，只是约在某个钟点送到。
	QuietHoursChannels []string `json:"quiet_hours_channels,omitempty"`
	// ResumeAt 勿扰窗口结束（补发）时刻。Status=quiet_hours 时必填，
	// 事件详情据此说「将于 08:00 补发」，而不是只说「被抑制」。
	ResumeAt *time.Time `json:"resume_at,omitempty"`
}

// IsRecentlyFetched 检查是否在指定时间内已经抓取过
func (r *GitHubRepo) IsRecentlyFetched(duration time.Duration) bool {
	return time.Since(r.LastFetchAt) < duration
}

// GetFullName 获取完整的仓库名称
func (r *GitHubRepo) GetFullName() string {
	if r.FullName != "" {
		return r.FullName
	}
	return r.Owner + "/" + r.Name
}

// ShouldSkipFetch 检查是否应该跳过抓取（基于404状态）
func (r *GitHubRepo) ShouldSkipFetch() bool {
	if !r.IsNotFound {
		return false
	}

	// 如果404次数超过3次，且最后检查时间在1小时内，则跳过
	if r.NotFoundCount >= 3 && r.LastCheckAt != nil && time.Since(*r.LastCheckAt) < time.Hour {
		return true
	}

	return false
}

// MarkAsNotFound 标记仓库为404状态
func (r *GitHubRepo) MarkAsNotFound() {
	r.IsNotFound = true
	now := time.Now()
	r.NotFoundAt = &now
	r.NotFoundCount++
	r.LastCheckAt = &now
	r.LastFetchAt = now // 设置最后抓取时间，避免零值导致的数据库错误
}

// MarkAsFound 标记仓库为可访问状态
func (r *GitHubRepo) MarkAsFound() {
	r.IsNotFound = false
	r.NotFoundCount = 0
	now := time.Now()
	r.LastCheckAt = &now
	// 清除NotFoundAt字段，设置为nil
	r.NotFoundAt = nil
}
