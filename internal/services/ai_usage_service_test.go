package services

import (
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// TestAIUsageSummaryCountsFailuresAndRetries 用量汇总必须区分「失败」与「重试过但成功」，
// 并且只统计窗口内的记录。
func TestAIUsageSummaryCountsFailuresAndRetries(t *testing.T) {
	db := newServices1DB(t)

	now := time.Now()
	rows := []models.AIUsageLog{
		{Kind: models.AIUsagePlan, Model: "m1", Attempts: 1, TotalTokens: 100, OK: true, LatencyMs: 200, CreatedAt: now},
		{Kind: models.AIUsagePlan, Model: "m1", Attempts: 3, TotalTokens: 120, OK: true, LatencyMs: 900, CreatedAt: now},
		{Kind: models.AIUsagePlan, Model: "m1", Attempts: 3, OK: false, ErrorMessage: "HTTP 503", CreatedAt: now},
		{Kind: models.AIUsageMemory, Model: "m1", Attempts: 1, TotalTokens: 50, OK: true, CreatedAt: now},
		// 窗口外：不应计入 7 天汇总。
		{Kind: models.AIUsagePlan, Model: "old", Attempts: 1, TotalTokens: 999, OK: true,
			CreatedAt: now.AddDate(0, 0, -30)},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatalf("create usage: %v", err)
		}
	}

	got, err := AIUsageSummary(7)
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if got.Total != 4 {
		t.Fatalf("total = %d, want 4 (window only)", got.Total)
	}
	if got.Failed != 1 {
		t.Fatalf("failed = %d, want 1", got.Failed)
	}
	if got.Retries != 2 {
		t.Fatalf("retries = %d, want 2", got.Retries)
	}
	if got.Tokens != 270 {
		t.Fatalf("tokens = %d, want 270", got.Tokens)
	}
	if len(got.ByKind) != 2 {
		t.Fatalf("by_kind groups = %d, want 2", len(got.ByKind))
	}
}
