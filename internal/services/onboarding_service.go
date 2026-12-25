package services

// 新手上手检查表：把「从注册到第一次听到锣」拆成 5 个可勾选的步骤。
//
// 为什么需要它：产品已经具备完整能力（建产品 / 加指标 / 配提醒 / 配渠道 / 听锣），
// 但新用户不知道顺序，也不知道自己卡在哪一步。配置体检回答「你已经配的东西哪里会漏响」，
// 检查表回答「还差几步才能听到第一声锣」——前者是修，后者是走。
//
// 设计取舍：
//   - 全部只读、不落库：状态一律由既有数据推导，不额外记「已完成」标记，
//     避免多一份要手动同步、还会跟真实配置对不上的状态。
//   - 复用既有探测口径：产品与指标来自 GetUserProducts（含租户隔离），
//     提醒与通知渠道的判定与体检同源，第⑤步的「锣响过」直接看大屏事件表，
//     不引入新的埋点（试响本身不落库，不能当作证据）。
//   - 每个未完成步骤都给直达路径；前置条件没满足时退回最该做的那一步，
//     而不是把用户带到一个点进去就报错/空白的页面。

import (
	"strconv"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 上手步骤码（稳定机器码，前端据此做本地化与图标）。
const (
	OnboardingProduct  = "product"    // 建一个产品
	OnboardingMetric   = "metric"     // 加一个指标
	OnboardingAlert    = "alert"      // 配一条提醒
	OnboardingChannel  = "channel"    // 配一个通知渠道
	OnboardingFirstRin = "first_ring" // 让锣响一次
)

// onboardingStepOrder 是检查表的固定顺序：前一步没做完，后一步就无从谈起。
var onboardingStepOrder = []string{
	OnboardingProduct,
	OnboardingMetric,
	OnboardingAlert,
	OnboardingChannel,
	OnboardingFirstRin,
}

// OnboardingStep 是检查表的一步。
type OnboardingStep struct {
	Code string `json:"code"`
	Done bool   `json:"done"`
	// Path 是未完成时的直达入口（相对路径）；已完成时为空。
	Path string `json:"path,omitempty"`
}

// OnboardingChecklist 是 GET /api/onboarding/checklist 的响应。
type OnboardingChecklist struct {
	Steps []OnboardingStep `json:"steps"`
	Total int              `json:"total"`
	// DoneCount / AllDone 供前端显示进度与完成态。
	DoneCount int  `json:"done_count"`
	AllDone   bool `json:"all_done"`
	// NextStep / NextPath 是最该做的下一步（第一个未完成步骤），AllDone 时为空。
	NextStep string `json:"next_step,omitempty"`
	NextPath string `json:"next_path,omitempty"`

	// 以下计数只用于展示「你已经有几个产品/指标」，不作为判定依据。
	ProductCount int       `json:"product_count"`
	MetricCount  int       `json:"metric_count"`
	AlertCount   int       `json:"alert_count"`
	ChannelCount int       `json:"channel_count"`
	EventCount   int       `json:"event_count"`
	CheckedAt    time.Time `json:"checked_at"`
}

// OnboardingService 组装新手检查表。
type OnboardingService struct {
	product       *ProductService
	alert         *MetricAlertService
	notifications *ProductNotificationService
}

func NewOnboardingService() *OnboardingService {
	return &OnboardingService{
		product:       NewProductService(),
		alert:         NewMetricAlertService(),
		notifications: NewProductNotificationService(),
	}
}

// BuildChecklist 按当前用户的数据算一遍 5 步状态。
// 无产品的新用户也必须拿到完整 5 步（全未完成）而不是报错或空数组——
// 空态本身就是引导，不能变成页面上的一个错误提示。
func (s *OnboardingService) BuildChecklist(userID uint) *OnboardingChecklist {
	out := &OnboardingChecklist{
		Steps:     make([]OnboardingStep, 0, len(onboardingStepOrder)),
		Total:     len(onboardingStepOrder),
		CheckedAt: time.Now(),
	}

	products, err := s.product.GetUserProducts(userID)
	if err != nil {
		products = nil
	}
	out.ProductCount = len(products)

	// 判定一律跨全部产品：「有任何一个」就算通过——产品多了以后，
	// 用最新的那个产品当唯一依据会让检查表把一个已经做过的步骤重新标成未完成。
	// 但落点仍取最新的产品（GetUserProducts 已按创建时间倒序），
	// 让用户从最近在弄的那个继续往下走。
	var activeProduct *models.Product
	allMetrics := make([]models.Metric, 0)
	var activeMetrics []models.Metric
	if len(products) > 0 {
		activeProduct = &products[0]
		activeMetrics = products[0].Metrics
	}
	for i := range products {
		allMetrics = append(allMetrics, products[i].Metrics...)
	}

	var activeMetric *models.Metric
	for i := range activeMetrics {
		if activeMetrics[i].Enabled {
			activeMetric = &activeMetrics[i]
			break
		}
	}
	if activeMetric == nil {
		for i := range allMetrics {
			if allMetrics[i].Enabled {
				activeMetric = &allMetrics[i]
				break
			}
		}
	}

	// 提醒按「有任何一个启用提醒」判定：用户可能只给最关键的那个指标配了提醒，
	// 要求每个指标都配会让检查表永远勾不上。
	alertCount := 0
	for _, m := range allMetrics {
		alerts, err := s.alert.GetAlertsByMetricID(m.ID)
		if err != nil {
			continue
		}
		for _, a := range alerts {
			if a.Enabled {
				alertCount++
			}
		}
	}
	out.AlertCount = alertCount
	out.MetricCount = len(allMetrics)

	// 通知渠道：与体检同一口径（产品级的配置，任意一个产品配了就算通过）。
	channelCount := 0
	for _, p := range products {
		list, err := s.notifications.GetProductNotifications(p.ID, userID)
		if err != nil {
			continue
		}
		for _, n := range list {
			if n.Enabled {
				channelCount++
			}
		}
	}
	out.ChannelCount = channelCount

	// 锣响过的证据：任一产品有一条大屏事件。事件是真实上报命中的产物，
	// 试响（dry-run）刻意不落库，所以不能拿它充数。
	eventCount := countOnboardingEvents(products)
	out.EventCount = eventCount

	done := map[string]bool{
		OnboardingProduct:  len(products) > 0,
		OnboardingMetric:   len(allMetrics) > 0,
		OnboardingAlert:    alertCount > 0,
		OnboardingChannel:  channelCount > 0,
		OnboardingFirstRin: eventCount > 0,
	}

	paths := onboardingTargets(activeProduct, activeMetric)

	for _, code := range onboardingStepOrder {
		step := OnboardingStep{Code: code, Done: done[code]}
		if !step.Done {
			step.Path = paths[code]
		}
		// 已完成步骤不给路径：前端据此渲染成不可点击的勾选态。
		if step.Done {
			out.DoneCount++
		}
		out.Steps = append(out.Steps, step)
	}

	out.AllDone = out.DoneCount == out.Total
	if !out.AllDone {
		for _, step := range out.Steps {
			if !step.Done {
				out.NextStep = step.Code
				out.NextPath = step.Path
				break
			}
		}
	}
	return out
}

// countOnboardingEvents 数一数当前用户的产品里有多少条真实响过的事件。
func countOnboardingEvents(products []models.Product) int {
	if len(products) == 0 || database.DB == nil {
		return 0
	}
	ids := make([]uint, 0, len(products))
	for _, p := range products {
		ids = append(ids, p.ID)
	}
	var count int64
	if err := database.DB.Model(&models.ScreenEvent{}).
		Where("product_id IN ?", ids).Count(&count).Error; err != nil {
		return 0
	}
	return int(count)
}

// onboardingTargets 计算每一步的直达路径。
//
// 未完成步骤的路径不是「理论上该去哪」，而是「现在点进去能继续做事的地方」：
// 没有指标时，「配提醒」直接指向建指标，而不是一个需要 metric_id 的提醒表单。
func onboardingTargets(product *models.Product, metric *models.Metric) map[string]string {
	paths := map[string]string{}

	productPath := "/products/create"
	metricPath := "/scenarios"
	alertPath := "/scenarios"
	channelPath := "/products/create"
	ringPath := "/products/create"

	if product != nil {
		pid := strconv.FormatUint(uint64(product.ID), 10)
		metricPath = "/products/" + pid + "/metrics/create"
		alertPath = metricPath
		channelPath = "/products/" + pid + "/notifications"
		ringPath = metricPath
	}
	if product != nil && metric != nil {
		pid := strconv.FormatUint(uint64(product.ID), 10)
		mid := strconv.FormatUint(uint64(metric.ID), 10)
		alertPath = "/products/" + pid + "/metrics/" + mid + "/alerts/create"
		ringPath = "/products/" + pid + "/metrics/" + mid
	}

	paths[OnboardingProduct] = productPath
	paths[OnboardingMetric] = metricPath
	paths[OnboardingAlert] = alertPath
	paths[OnboardingChannel] = channelPath
	paths[OnboardingFirstRin] = ringPath

	return paths
}
