package services

import (
	"fmt"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// HealthCheckService 做「配置体检」：把「配了但不会响」的隐性问题变成一份清单。
//
// 为什么先做规则而不是直接让 AI 判断：体检的每一条都要能被用户理解与验证
// （「你的提醒静默期是 0，GitHub 每 5 分钟同步一次，会变成每 5 分钟响一次」）。
// 规则可测试、可解释、零成本；AI 只能在措辞上做增强，不能替代规则。
//
// 所有规则都是只读，不修改任何配置，只给出问题 + 修复入口。
type HealthCheckService struct {
	product *ProductService
	metric  *MetricService
	alert   *MetricAlertService
	records *NotificationRecordService
}

func NewHealthCheckService() *HealthCheckService {
	return &HealthCheckService{
		product: NewProductService(),
		metric:  NewMetricService(),
		alert:   NewMetricAlertService(),
		records: NewNotificationRecordService(),
	}
}

// HealthIssue 是一条体检发现的问题。
type HealthIssue struct {
	// Code 是稳定的机器码，前端据此做图标与排序；Reason 是给人看的一句话。
	Code        string `json:"code"`
	Level       string `json:"level"` // warn / info
	Message     string `json:"message"`
	ProductID   uint   `json:"product_id,omitempty"`
	ProductName string `json:"product_name,omitempty"`
	MetricID    uint   `json:"metric_id,omitempty"`
	MetricName  string `json:"metric_name,omitempty"`
	// AlertID / AlertName 只在提醒级问题（zero_cooldown）上填：
	// 用户要知道「是哪一条提醒」才改得动，建议与进阶清单都要说清提醒名。
	AlertID   uint   `json:"alert_id,omitempty"`
	AlertName string `json:"alert_name,omitempty"`
	// FixPath 是前端可直接跳转的修复入口（相对路径）。
	FixPath string `json:"fix_path,omitempty"`
}

// 体检规则码
const (
	HealthNoAlerts          = "no_alerts"           // 指标没有任何提醒
	HealthNoNotifications   = "no_notifications"    // 产品没有任何通知渠道
	HealthUntestedChannel   = "untested_channel"    // 渠道从未测试过
	HealthBrokenChannel     = "broken_channel"      // 渠道最近发送失败
	HealthZeroCooldown      = "zero_cooldown"       // 提醒无静默期（高频同步下会刷屏）
	HealthStaleMetric       = "stale_metric"        // 指标 7 天没有数据
	HealthRepoWithoutMetric = "repo_without_metric" // 绑了仓库但没有 GitHub 指标
)

// HealthReport 是一次体检的结果。
type HealthReport struct {
	Issues       []HealthIssue `json:"issues"`
	ProductCount int           `json:"product_count"`
	Score        int           `json:"score"` // 100 减去问题扣分，最低 0
	CheckedAt    time.Time     `json:"checked_at"`
}

// CheckProduct 对单个产品做体检。userID 用于通知可用性判定（与列表页同源）。
func (s *HealthCheckService) CheckProduct(productID, userID uint) (*HealthReport, error) {
	product, err := s.product.GetProductByID(productID)
	if err != nil {
		return nil, fmt.Errorf("产品不存在")
	}
	report := &HealthReport{Issues: make([]HealthIssue, 0), ProductCount: 1, CheckedAt: time.Now()}

	metrics, err := s.metric.GetProductMetrics(productID)
	if err != nil {
		return nil, err
	}

	alertCountByMetric := map[uint]int{}
	for _, m := range metrics {
		alerts, err := s.alert.GetAlertsByMetricID(m.ID)
		if err != nil {
			continue
		}
		enabled := 0
		for _, a := range alerts {
			if a.Enabled {
				enabled++
			}
			// 静默期为 0 的增长提醒在「每 5 分钟同步一次」的 GitHub 指标上
			// 会变成持续噪音——用户以为配好了，实际上很快就关掉了它。
			if a.Enabled && a.CooldownMinutes == 0 && m.Type != "custom" {
				report.Issues = append(report.Issues, HealthIssue{
					Code: HealthZeroCooldown, Level: "warn",
					Message:   fmt.Sprintf("「%s」的提醒「%s」没有静默期，高频同步下会反复响", m.Name, a.Name),
					ProductID: product.ID, ProductName: product.Name,
					MetricID: m.ID, MetricName: m.Name,
					AlertID: a.ID, AlertName: a.Name,
					FixPath: fmt.Sprintf("/products/%d/metrics/%d/alerts/%d/edit", product.ID, m.ID, a.ID),
				})
			}
		}
		alertCountByMetric[m.ID] = enabled

		// 指标长期无数据：配了也等于没接。
		var latest models.MetricReport
		if err := database.DB.Where("metric_id = ?", m.ID).
			Order("created_at DESC, id DESC").First(&latest).Error; err != nil {
			report.Issues = append(report.Issues, HealthIssue{
				Code: HealthStaleMetric, Level: "info",
				Message:   fmt.Sprintf("「%s」从来没有上报过数据", m.Name),
				ProductID: product.ID, ProductName: product.Name,
				MetricID: m.ID, MetricName: m.Name,
				FixPath: fmt.Sprintf("/products/%d/metrics/%d", product.ID, m.ID),
			})
		} else if time.Since(latest.CreatedAt) > 7*24*time.Hour {
			report.Issues = append(report.Issues, HealthIssue{
				Code: HealthStaleMetric, Level: "info",
				Message:   fmt.Sprintf("「%s」最近 7 天没有新数据，可能是拉取或上报断了", m.Name),
				ProductID: product.ID, ProductName: product.Name,
				MetricID: m.ID, MetricName: m.Name,
				FixPath: fmt.Sprintf("/products/%d/metrics/%d", product.ID, m.ID),
			})
		}
		if m.Enabled && alertCountByMetric[m.ID] == 0 {
			report.Issues = append(report.Issues, HealthIssue{
				Code: HealthNoAlerts, Level: "warn",
				Message:   fmt.Sprintf("「%s」没有任何启用的提醒，增长时大屏不会响", m.Name),
				ProductID: product.ID, ProductName: product.Name,
				MetricID: m.ID, MetricName: m.Name,
				FixPath: fmt.Sprintf("/products/%d/metrics/%d/alerts/create", product.ID, m.ID),
			})
		}
	}

	// 绑了仓库却没有 GitHub 指标：用户以为接上了，其实什么都没同步。
	if product.GithubRepo != "" {
		hasGitHubMetric := false
		for _, m := range metrics {
			if len(m.Type) > 7 && m.Type[:7] == "github_" {
				hasGitHubMetric = true
				break
			}
		}
		if !hasGitHubMetric {
			report.Issues = append(report.Issues, HealthIssue{
				Code: HealthRepoWithoutMetric, Level: "warn",
				Message:   "产品绑定了 GitHub 仓库，但没有 GitHub 指标，什么都不会同步",
				ProductID: product.ID, ProductName: product.Name,
				FixPath: fmt.Sprintf("/products/%d/scenarios", product.ID),
			})
		}
	}

	// 通知渠道：一条都没配 → 只在本平台响；配了但从未测过 / 最近失败 → 可能收不到。
	notifications, err := s.productNotificationsOf(productID)
	if err != nil {
		return report, nil
	}
	if len(notifications) == 0 {
		report.Issues = append(report.Issues, HealthIssue{
			Code: HealthNoNotifications, Level: "info",
			Message:   "产品没有配置任何通知渠道，提醒只会在大屏与浏览器内响",
			ProductID: product.ID, ProductName: product.Name,
			FixPath: fmt.Sprintf("/products/%d/notifications", product.ID),
		})
	} else {
		// 用渠道名称而不是数据库自增 ID 做文案：用户在界面上看的是「运营群 WebHook」，
		// 报一个 #46 只会让人去找编号，找不到对应项。同名渠道再附类型区分。
		nameOf := make(map[uint]string, len(notifications))
		for _, n := range notifications {
			label := n.Name
			if label == "" {
				label = string(n.Type)
			}
			nameOf[n.ID] = label
		}
		ids := make([]uint, 0, len(notifications))
		for _, n := range notifications {
			ids = append(ids, n.ID)
		}
		for id, stat := range s.records.GetAvailabilityForConfigs(ids) {
			if stat == nil {
				continue
			}
			name := nameOf[id]
			if name == "" {
				name = "通知渠道"
			}
			switch stat.Availability {
			case models.AvailabilityBroken, models.AvailabilityDegraded:
				report.Issues = append(report.Issues, HealthIssue{
					Code: HealthBrokenChannel, Level: "warn",
					Message:   fmt.Sprintf("「%s」最近发送失败：%s", name, truncateRunes(stat.LastError, 120)),
					ProductID: product.ID, ProductName: product.Name,
					FixPath: fmt.Sprintf("/products/%d/notifications", product.ID),
				})
			case models.AvailabilityUnknown:
				report.Issues = append(report.Issues, HealthIssue{
					Code: HealthUntestedChannel, Level: "info",
					Message:   fmt.Sprintf("「%s」从未测试过，不确定是否真的能收到", name),
					ProductID: product.ID, ProductName: product.Name,
					FixPath: fmt.Sprintf("/products/%d/notifications", product.ID),
				})
			}
		}
	}

	// 评分：warn 扣 8，info 扣 3，最低 0。分数只是排序手段，不追求精确。
	score := 100
	for _, i := range report.Issues {
		if i.Level == "warn" {
			score -= 8
		} else {
			score -= 3
		}
	}
	if score < 0 {
		score = 0
	}
	report.Score = score
	return report, nil
}

// productNotificationsOf 读取产品的全部通知配置（只读，不做归属校验：
// 调用方已经用 product.GetProductByID 确认了产品存在，且体检是只读操作）。
func (s *HealthCheckService) productNotificationsOf(productID uint) ([]models.ProductNotification, error) {
	var list []models.ProductNotification
	err := database.DB.Where("product_id = ?", productID).Find(&list).Error
	return list, err
}

// CheckUser 对用户所有产品做体检，按问题严重程度排序。
func (s *HealthCheckService) CheckUser(userID uint) (*HealthReport, error) {
	products, err := s.product.GetUserProducts(userID)
	if err != nil {
		return nil, err
	}
	out := &HealthReport{Issues: make([]HealthIssue, 0), CheckedAt: time.Now()}
	for _, p := range products {
		r, err := s.CheckProduct(p.ID, userID)
		if err != nil {
			continue
		}
		out.Issues = append(out.Issues, r.Issues...)
	}
	out.ProductCount = len(products)
	score := 100
	for _, i := range out.Issues {
		if i.Level == "warn" {
			score -= 6
		} else {
			score -= 2
		}
	}
	if score < 0 {
		score = 0
	}
	out.Score = score
	return out, nil
}
