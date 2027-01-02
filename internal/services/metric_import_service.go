package services

import (
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// MaxMetricImportRows 单次导入的行数上限。
// 导入是为了「把已有曲线接进来」的一次性迁徙，不是日常写入通道；
// 设个上限既是防误操作（粘错整张表），也让整批能在请求超时内跑完。
const MaxMetricImportRows = 5000

// 导入的两种「整单拒绝」错误：空批次与超上限都该回 400，而不是 500。
// 用哨兵错误让 handler 不必按文案判断。
var (
	ErrMetricImportEmpty    = errors.New("没有要导入的数据")
	ErrMetricImportTooLarge = errors.New("导入批次过大")
)

// 导入行的时间格式：兼容自家导出的 CSV（`2006-01-02 15:04:05`）、
// Excel 复制出来的 `2006/1/2 15:04` 以及接口常见的 RFC3339。
var metricImportTimeLayouts = []string{
	time.RFC3339,
	"2006-01-02 15:04:05",
	"2006-01-02 15:04",
	"2006-01-02",
	"2006/1/2 15:04:05",
	"2006/1/2 15:04",
	"2006/1/2",
}

// MetricImportRow 是一条待导入的历史上报。Value 用指针是为了区分
// 「没给值」与「值是 0」——指标从 0 起步时这两者差别很大。
// Time 与自家导出 CSV 的表头同名，作为 ReportedAt 的别名。
type MetricImportRow struct {
	Value      *float64 `json:"value"`
	ReportedAt string   `json:"reported_at"`
	Time       string   `json:"time,omitempty"`
	Message    string   `json:"message"`
}

// ReportedTime 返回这条记录该用的时间串（reported_at 优先，time 兜底）。
func (r MetricImportRow) ReportedTime() string {
	if strings.TrimSpace(r.ReportedAt) != "" {
		return r.ReportedAt
	}
	return r.Time
}

// MetricImportInvalid 是某一行没被接受的原因。Index 是它在提交数组里的下标（从 0 开始），
// 前端据此把提示标到具体那一行。
type MetricImportInvalid struct {
	Index   int    `json:"index"`
	Value   string `json:"value"`
	Time    string `json:"time"`
	Reason  string `json:"reason"`
	Message string `json:"message,omitempty"`
}

// MetricImportResult 是导入的分桶结果：
//   - Inserted：真正落库的行数；
//   - Skipped：与库内已有记录（或本批更早的行）完全相同、按幂等规则跳过的行数；
//   - Dispatched：落库后还走了实时分发（建事件 + 广播 + 扇出通知）的行数，
//     只有时间晚于库内最新报告的那几条才会是真实增长的「尾巴」；
//   - Invalid：逐行原因，不整单失败。
type MetricImportResult struct {
	Total      int                   `json:"total"`
	Inserted   int                   `json:"inserted"`
	Skipped    int                   `json:"skipped"`
	Dispatched int                   `json:"dispatched"`
	Invalid    []MetricImportInvalid `json:"invalid"`
}

// MetricImportService 把一批历史数据接进某条指标的曲线。
//
// 复用 MetricService.ReportMetric 的同一把指标锁与同一套分发入口（不写第二套变化量算法），
// 但历史行走「静默落库」：只落库并计算 change，不建 screen_event、不广播、不扇出通知。
// 否则用户一次导入半年历史，会被刷成半年的锣声与告警，那些「变化」其实早就发生过。
type MetricImportService struct {
	metricService *MetricService
}

func NewMetricImportService() *MetricImportService {
	return &MetricImportService{metricService: NewMetricService()}
}

// ImportReports 按 reported_at 升序落库，并返回分桶结果。
// 校验失败的行单独报错；其它行照常处理，不因一行坏数据整单失败。
func (s *MetricImportService) ImportReports(metric *models.Metric, productID, userID uint, rows []MetricImportRow) (*MetricImportResult, error) {
	if metric == nil {
		return nil, errors.New("metric is required")
	}
	if len(rows) == 0 {
		return nil, ErrMetricImportEmpty
	}
	if len(rows) > MaxMetricImportRows {
		return nil, fmt.Errorf("%w：单次最多 %d 条，本次 %d 条", ErrMetricImportTooLarge, MaxMetricImportRows, len(rows))
	}

	result := &MetricImportResult{Total: len(rows), Invalid: []MetricImportInvalid{}}

	now := time.Now()

	type candidate struct {
		index   int
		value   float64
		ts      time.Time
		message string
	}
	candidates := make([]candidate, 0, len(rows))
	for i, row := range rows {
		rawTime := row.ReportedTime()
		if row.Value == nil {
			result.Invalid = append(result.Invalid, MetricImportInvalid{
				Index: i, Time: rawTime, Reason: "缺少值", Message: row.Message,
			})
			continue
		}
		ts, err := parseMetricImportTime(rawTime)
		if err != nil {
			result.Invalid = append(result.Invalid, MetricImportInvalid{
				Index: i, Value: formatImportNumber(*row.Value), Time: rawTime,
				Reason: "时间格式无法识别", Message: row.Message,
			})
			continue
		}
		// 时间只到秒：MySQL 的 DATETIME 也是秒级，按秒归一秒后
		// 「导出 CSV 再原样导入」才能稳定命中幂等，而不是因为毫秒舍入插重。
		ts = ts.Truncate(time.Second)
		// 未来时间单独拦：允许的话，用户（或脚本）可以伪造「明天涨到 1 万」，
		// 那几条既会走真实分发，也会污染此后每一条的基准。
		if ts.After(now.Add(time.Minute)) {
			result.Invalid = append(result.Invalid, MetricImportInvalid{
				Index: i, Value: formatImportNumber(*row.Value), Time: rawTime,
				Reason: "时间在未来", Message: row.Message,
			})
			continue
		}
		// 不拦「早于指标创建时间」的行：迁移场景恰恰是把工具建成之前的历史补进来，
		// 早的点位落在曲线起点、变化量按 0 起算即可，拦掉反而让用户的数据进不来。
		candidates = append(candidates, candidate{
			index: i, value: *row.Value, ts: ts, message: row.Message,
		})
	}

	// 按时间升序处理，批量内部相同时间的行保持提交顺序（sort.SliceStable）。
	sort.SliceStable(candidates, func(a, b int) bool {
		return candidates[a].ts.Before(candidates[b].ts)
	})

	m := metricReportKeyMutex(metric.ID)
	m.Lock()
	defer m.Unlock()

	// 库内最新报告：用于判断「谁是真实增长的尾巴」。
	var newest models.MetricReport
	hasNewest := false
	if err := database.DB.Where("metric_id = ?", metric.ID).
		Order("created_at DESC, id DESC").First(&newest).Error; err == nil {
		hasNewest = true
	}

	// 本批已写入的去重键：同一时间同一值在批内重复也只收一条。
	type dupKey struct {
		ts    int64
		value float64
	}
	seen := make(map[dupKey]bool, len(candidates))

	for _, c := range candidates {
		ts := c.ts
		key := dupKey{ts: ts.Unix(), value: c.value}
		if seen[key] {
			result.Skipped++
			continue
		}
		// 幂等：库里已有「同一时间、同一个值」的报告，就是这批数据来过一次。
		// 用区间而不是等值比较，避开驱动层的时间精度差异。
		var dup models.MetricReport
		if err := database.DB.Where("metric_id = ? AND created_at >= ? AND created_at < ? AND value = ?",
			metric.ID, ts, ts.Add(time.Second), c.value).First(&dup).Error; err == nil {
			result.Skipped++
			seen[key] = true
			continue
		}

		// 前驱：库里 created_at 严格早于本行的那条（含本批前面已插入的行）。
		// 用 created_at + id 双键排序，同一秒内也能定序。
		var prev models.MetricReport
		hasPrev := false
		if err := database.DB.Where("metric_id = ? AND created_at < ?", metric.ID, ts).
			Order("created_at DESC, id DESC").First(&prev).Error; err == nil {
			hasPrev = true
		}

		report := models.MetricReport{
			MetricID:  metric.ID,
			ProductID: productID,
			UserID:    userID,
			Value:     c.value,
			Message:   c.message,
			CreatedAt: ts,
		}
		// 没有更早的报告时变化量按 0 起算：与「这条指标的第一条上报」语义一致。
		if hasPrev {
			report.Change = c.value - prev.Value
		}
		if err := database.DB.Create(&report).Error; err != nil {
			return nil, err
		}
		result.Inserted++
		seen[key] = true

		// 错序补录：本行后面可能已经躺着更晚的既有报告，那条的变化量是按
		// 「没有本行」时的前驱算的。不回填它，曲线上就会出现一段假的台阶。
		// 只改差分、不重分发——那条变化早就发生过，不该再响一次。
		var successor models.MetricReport
		if err := database.DB.Where("metric_id = ? AND created_at > ?", metric.ID, ts).
			Order("created_at ASC, id ASC").First(&successor).Error; err == nil {
			corrected := successor.Value - c.value
			if corrected != successor.Change {
				if err := database.DB.Model(&models.MetricReport{}).
					Where("id = ?", successor.ID).
					UpdateColumn("change", corrected).Error; err != nil {
					log.Printf("修正相邻报告变化量失败 (报告ID: %d): %v", successor.ID, err)
				}
			}
		}

		// 只有「时间晚于库内最新报告」的那几行才是真实的新增长，走真实分发；
		// 其余全部静默落库。
		//
		// 库里一条报告都没有时整批静默：此时「最新值」不存在，导入的一批历史
		// 若按「谁最晚」当尾巴，就等于空产品一导入就把半年数据刷成一声锣——
		// 恰恰是要避免的场景。实时增长有 /report 单条通道，不缺这一个入口。
		if hasNewest && ts.After(newest.CreatedAt) {
			s.metricService.dispatchReport(metric, &report)
			result.Dispatched++
			newest = models.MetricReport{CreatedAt: ts, Value: c.value}
		}
	}

	return result, nil
}

// parseMetricImportTime 依次尝试几种常见格式，统一按本地时区理解。
func parseMetricImportTime(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, errors.New("empty time")
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}
	for _, layout := range metricImportTimeLayouts {
		if layout == time.RFC3339 {
			continue
		}
		if t, err := time.ParseInLocation(layout, raw, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unsupported time format: %s", raw)
}

// formatImportNumber 把值渲染成字符串，只用于回显错误行。
func formatImportNumber(v float64) string {
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d", int64(v))
	}
	return fmt.Sprintf("%v", v)
}
