package services

// 目标达成：把「这个指标到没到目标、什么时候到的、到的时候是多少」变成一处事实。
//
// 为什么需要单独一层：
//  1. 以前只有「还差多少」——一个指标一旦达成，首页、日报、建议、AI 会永远说
//     「还差 X」，用户明明做到了却被系统说没做到，这类结论比没有结论更伤人。
//  2. 达成时刻派生自 MetricReport（第一条 >= 目标的记录），不新增表、不新增迁移，
//     历史数据导入之后也能自然算出来。
//  3. 判定口径只在这里写一份：动量卡、指标详情接口、建议层、日报都调它，
//     避免「首页说已达成了、日报说还差 300」这种同一件事两种说法。

import (
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

// TargetAchievement 是某指标的目标达成事实。
type TargetAchievement struct {
	// Target 是目标值；0 表示该指标没设目标，Reached 恒为 false。
	Target float64 `json:"target"`
	// Reached 最新一条上报是否已经达到目标。
	Reached bool `json:"reached"`
	// ReachedAt / ReachedValue 是首次跨过目标的那条上报（时间与值）。
	// 未达成时为 nil；达成后一直是同一个时刻，重复上报不会改它。
	ReachedAt    *time.Time `json:"reached_at,omitempty"`
	ReachedValue *float64   `json:"reached_value,omitempty"`
}

// TargetAchievementService 读取目标达成事实。
type TargetAchievementService struct {
	db *gorm.DB
}

func NewTargetAchievementService() *TargetAchievementService {
	return NewTargetAchievementServiceWithDB(database.DB)
}

func NewTargetAchievementServiceWithDB(db *gorm.DB) *TargetAchievementService {
	return &TargetAchievementService{db: db}
}

func (s *TargetAchievementService) dbOrGlobal() *gorm.DB {
	if s.db != nil {
		return s.db
	}
	return database.DB
}

// Of 计算某个指标的目标达成事实。
//
// 判定只看两件事：库内最新一条上报是否 >= 目标（达成与否是「现在」的状态），
// 以及第一条 >= 目标的上报发生在什么时候（达成时刻是「第一次」的事实）。
// 查询失败或没有数据时返回 Target=目标值、Reached=false 的空事实，不猜。
func (s *TargetAchievementService) Of(metric *models.Metric) TargetAchievement {
	if metric == nil || metric.TargetValue <= 0 {
		return TargetAchievement{}
	}
	db := s.dbOrGlobal()
	if db == nil {
		return TargetAchievement{Target: metric.TargetValue}
	}
	out := TargetAchievement{Target: metric.TargetValue}

	var latest models.MetricReport
	if err := db.Where("metric_id = ?", metric.ID).
		Order("created_at DESC, id DESC").First(&latest).Error; err != nil {
		return out
	}
	if latest.Value < metric.TargetValue {
		return out
	}

	var first models.MetricReport
	if err := db.Where("metric_id = ? AND value >= ?", metric.ID, metric.TargetValue).
		Order("created_at ASC, id ASC").First(&first).Error; err != nil {
		// 最新值已经达标却查不到「第一条达标」：理论上不可能，只有并发写入时的
		// 时序空档。此时仍判定为已达成（这是最新值给出的确定事实），只是不给时刻。
		out.Reached = true
		return out
	}
	at := first.CreatedAt
	v := first.Value
	out.Reached = true
	out.ReachedAt = &at
	out.ReachedValue = &v
	return out
}

// formatRFC3339Ptr 把时间渲染成接口用的字符串指针（本地时区的 RFC3339）。
// 与动量卡里其它时间字段同一格式，前端不必为它单独写解析。
func formatRFC3339Ptr(t time.Time) *string {
	s := t.In(time.Local).Format(time.RFC3339)
	return &s
}
