package services

import (
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// AIUsageSummaryResult 是 /admin/ai/usage 的响应结构。
type AIUsageSummaryResult struct {
	Days       int                `json:"days"`
	Total      int64              `json:"total"`
	Failed     int64              `json:"failed"`
	Tokens     int64              `json:"tokens"` // 估算值（见 estimateTokens）
	Retries    int64              `json:"retries"`
	AvgLatencyMs float64          `json:"avg_latency_ms"`
	ByKind     []AIUsageKindStat  `json:"by_kind"`
	Daily      []AIUsageDailyStat `json:"daily"`
	Models     []AIUsageModelStat `json:"models"`
}

type AIUsageKindStat struct {
	Kind   string `json:"kind"`
	Count  int64  `json:"count"`
	Failed int64  `json:"failed"`
	Tokens int64  `json:"tokens"`
}

type AIUsageDailyStat struct {
	Date   string `json:"date"`
	Count  int64  `json:"count"`
	Failed int64  `json:"failed"`
	Tokens int64  `json:"tokens"`
}

type AIUsageModelStat struct {
	Model string `json:"model"`
	Count int64  `json:"count"`
	Tokens int64 `json:"tokens"`
}

// AIUsageSummary 汇总最近 days 天的模型调用。
//
// 失败与平均延迟口径：失败包括「最终失败」与「重试过但成功」——
// 后者靠 attempts > 1 单独计数，因为「重试了但成功」正是配额/供应商
// 抖动的第一个信号，混进成功率里会被平均数吃掉。
func AIUsageSummary(days int) (*AIUsageSummaryResult, error) {
	if days <= 0 || days > 90 {
		days = 7
	}
	start := time.Now().AddDate(0, 0, -days)
	db := database.DB
	out := &AIUsageSummaryResult{Days: days}

	if err := db.Model(&models.AIUsageLog{}).Where("created_at >= ?", start).Count(&out.Total).Error; err != nil {
		return nil, err
	}
	if err := db.Model(&models.AIUsageLog{}).
		Where("created_at >= ? AND ok = ?", start, false).Count(&out.Failed).Error; err != nil {
		return nil, err
	}
	if err := db.Model(&models.AIUsageLog{}).
		Where("created_at >= ? AND attempts > 1", start).Count(&out.Retries).Error; err != nil {
		return nil, err
	}

	// 聚合查询：三个维度各自一条 SQL，避免把全表读进内存。
	db.Model(&models.AIUsageLog{}).
		Select("kind, COUNT(*) as count, SUM(CASE WHEN ok = 0 THEN 1 ELSE 0 END) as failed, SUM(total_tokens) as tokens").
		Where("created_at >= ?", start).
		Group("kind").Scan(&out.ByKind)

	db.Model(&models.AIUsageLog{}).
		Select("DATE(created_at) as date, COUNT(*) as count, SUM(CASE WHEN ok = 0 THEN 1 ELSE 0 END) as failed, SUM(total_tokens) as tokens").
		Where("created_at >= ?", start).
		Group("DATE(created_at)").Order("date ASC").Scan(&out.Daily)

	db.Model(&models.AIUsageLog{}).
		Select("model, COUNT(*) as count, SUM(total_tokens) as tokens").
		Where("created_at >= ?", start).
		Group("model").Scan(&out.Models)

	var avg struct {
		Latency float64
	}
	db.Model(&models.AIUsageLog{}).
		Select("AVG(latency_ms) as latency").
		Where("created_at >= ? AND ok = 1", start).Scan(&avg)
	out.AvgLatencyMs = avg.Latency

	for _, k := range out.ByKind {
		out.Tokens += k.Tokens
	}
	return out, nil
}
