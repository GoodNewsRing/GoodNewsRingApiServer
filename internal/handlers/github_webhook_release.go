package handlers

import (
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// handleReleaseEvent 处理 release 事件。
//
// release 与 star/fork 那些「快照型」指标不同：GitHub 的 payload 里没有
// 「本仓库历史发布总数」，只有这一次的 tag_name。所以口径是**累计计数**：
//
//	本次 value = 库里已有的 github_release 报告数 + 1
//
// 并用 tag_name 去重——GitHub 会自动重试、用户也会手点 Redeliver，
// 同一条 release 重复投递绝不能把「发布次数」刷上去。
//
// unpublished/edited 等 action 不改发布次数，明确记成 ignored 而不是照样写一条。
func (h *GitHubWebhookHandler) handleReleaseEvent(payload map[string]interface{}, product *models.Product, outcome *webhookOutcome) error {
	if outcome.Action != "published" {
		outcome.Ignored = true
		outcome.Reason = reasonUnsupportedAction
		log.Printf("Release event with unsupported action ignored: action=%s", outcome.Action)
		return nil
	}

	release, ok := payload["release"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("missing release in release event")
	}
	tag, _ := release["tag_name"].(string)
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return fmt.Errorf("missing tag_name in release event")
	}

	var metric models.Metric
	err := database.DB.Where("product_id = ? AND type = ?", product.ID, "github_release").First(&metric).Error
	outcome.MetricType = "github_release"
	if err != nil {
		outcome.Ignored = true
		outcome.Reason = reasonMetricNotConfigured
		log.Printf("GitHub github_release metric not found for product %d", product.ID)
		return nil
	}

	// 去重与计数必须在同一个临界区里：两条并发的 Redeliver 都查到「还没记录」
	// 就会各写一条，同一次发布被数成两次。按指标 ID 分锁，与 ReportMetric 的
	// 分片锁顺序一致（外层 → 内层，无反向路径）。
	mu := releaseDedupeMutex(metric.ID)
	mu.Lock()
	defer mu.Unlock()

	message := fmt.Sprintf("GitHub webhook: 发布 %s", tag)

	// 去重按 message 精确匹配：message 只由固定前缀 + tag 组成，是稳定的去重键。
	var existing int64
	if err := database.DB.Model(&models.MetricReport{}).
		Where("metric_id = ? AND message = ?", metric.ID, message).
		Count(&existing).Error; err != nil {
		return fmt.Errorf("failed to check duplicate release: %v", err)
	}
	if existing > 0 {
		outcome.Ignored = true
		outcome.Reason = reasonDuplicateRelease
		log.Printf("Duplicate release %s for product %d ignored", tag, product.ID)
		return nil
	}

	var total int64
	if err := database.DB.Model(&models.MetricReport{}).
		Where("metric_id = ?", metric.ID).Count(&total).Error; err != nil {
		return fmt.Errorf("failed to count releases: %v", err)
	}
	value := float64(total) + 1
	outcome.Value = value

	report := models.MetricReport{
		MetricID:  metric.ID,
		ProductID: product.ID,
		UserID:    product.OwnerID,
		Value:     value,
		Message:   message,
	}
	if err := h.metricService.ReportMetric(&report); err != nil {
		return fmt.Errorf("failed to create metric report: %v", err)
	}

	outcome.Inserted = true
	outcome.Reason = ""
	outcome.Change = report.Change
	outcome.ReportID = report.ID
	log.Printf("Release event: tag=%s, releases=%d, product_id=%d", tag, int(value), product.ID)
	return nil
}

// releaseDedupeLocks 按指标 ID 保存 release 的去重锁（避免 map 无限增长，用完即弃）。
var releaseDedupeLocks sync.Map // map[uint]*sync.Mutex

func releaseDedupeMutex(metricID uint) *sync.Mutex {
	if v, ok := releaseDedupeLocks.Load(metricID); ok {
		//nolint:errcheck // 这里只会存 *sync.Mutex
		return v.(*sync.Mutex)
	}
	m := &sync.Mutex{}
	actual, _ := releaseDedupeLocks.LoadOrStore(metricID, m)
	return actual.(*sync.Mutex)
}
