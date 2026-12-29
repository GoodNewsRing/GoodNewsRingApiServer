package handlers

import (
	"net/http"
	"sort"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

// WorkbenchHandler 聚合桌面所需的跨产品数据。
//
// 为什么单独做一条接口：首页要同时展示「指标趋势 / 今日事件 / 通知健康度」，
// 前端如果按产品逐个请求，产品一多就是 N+1，首屏会明显卡顿。这里一次查询
// 把三类数据拼好返回，前端只发一个请求。
//
// 归属：只用当前登录用户的 user_id 查自己的产品，然后逐产品复用各自的
// service 方法（这些方法内部已按用户/租户过滤），不直接把 ID 交给客户端。
type WorkbenchHandler struct {
	productService      *services.ProductService
	metricService       *services.MetricService
	alertService        *services.MetricAlertService
	screenEventService  *services.ScreenEventService
	notificationService *services.ProductNotificationService
	recordService       *services.NotificationRecordService
	storyService        *services.TodayStoryService
	weekCompareService  *services.WeeklyCompareService
	momentumService     *services.MomentumService
	monthTrendService   *services.MonthTrendService
	adviceService       *services.AdviceService
}

func NewWorkbenchHandler() *WorkbenchHandler {
	return &WorkbenchHandler{
		productService:      services.NewProductService(),
		metricService:       services.NewMetricService(),
		alertService:        services.NewMetricAlertService(),
		screenEventService:  services.NewScreenEventService(),
		notificationService: services.NewProductNotificationService(),
		recordService:       services.NewNotificationRecordService(),
		storyService:        services.NewTodayStoryService(),
		weekCompareService:  services.NewWeeklyCompareService(),
		momentumService:     services.NewMomentumService(),
		monthTrendService:   services.NewMonthTrendService(),
		adviceService:       services.NewAdviceService(),
	}
}

// MetricTrendPoint 是某个指标最近一次与前一天的值，用于在卡片上画迷你趋势。
type MetricTrendPoint struct {
	MetricID     uint      `json:"metric_id"`
	MetricName   string    `json:"metric_name"`
	ProductID    uint      `json:"product_id"`
	ProductName  string    `json:"product_name"`
	Unit         string    `json:"unit"`
	CurrentValue float64   `json:"current_value"`
	Change       float64   `json:"change"`
	HasData      bool      `json:"has_data"`
	LastReportAt time.Time `json:"last_report_at"`
	// Freshness 与 last_report_at 冗余但有用：前端不必自己算阈值，
	// 陈旧判定只有一个后端口径（24 小时），首页和大屏说同一句话。
	Freshness *services.MetricFreshness `json:"freshness"`
	Spark     []float64                 `json:"spark"` // 最近 N 次上报的值，按时间升序
}

// TodayEventSummary 今日事件汇总（按产品）。
type TodayEventSummary struct {
	Total    int `json:"total"`
	Increase int `json:"increase"`
	Decrease int `json:"decrease"`
	Unread   int `json:"unread"`
}

// NotificationHealthSummary 通知渠道健康度汇总。
type NotificationHealthSummary struct {
	Total    int `json:"total"`
	Verified int `json:"verified"`
	OK       int `json:"ok"`
	Degraded int `json:"degraded"`
	Broken   int `json:"broken"`
	Unknown  int `json:"unknown"`
}

// WorkbenchOverview 是 GET /api/workbench/overview 的响应。
type WorkbenchOverview struct {
	Products     []WorkbenchProduct        `json:"products"`
	MetricTrends []MetricTrendPoint        `json:"metric_trends"`
	TodayEvents  TodayEventSummary         `json:"today_events"`
	Notification NotificationHealthSummary `json:"notification_health"`
	// TodayStory 今日战报：把「今天发生了什么」叙述成一句话。
	// 单独成一个字段（而不是塞进 today_events），因为它是给首页最上方那张
	// 卡片用的整句叙述，前端拿到 code 后按本地化表渲染，不需要理解统计口径。
	TodayStory *services.TodayStory `json:"today_story"`
	// WeekCompare 今日数值与上周同日收盘值的对比：战报只说「发生了什么」，
	// 这张卡片回答「这算好还是不好」。没有基准时返回 no_baseline，绝不编出 0%。
	WeekCompare *services.WeekCompare `json:"week_compare"`
	// Momentum 动量预测：周对比只说「比上周同日好多少」，这张卡回答
	// 「这个速度在加速还是失速、照这样多久到目标」。样本不足的指标不编结论。
	Momentum *services.Momentum `json:"momentum"`
	// MonthTrend 月度趋势：前面三张卡都是日/周尺度，这张回答「这个月比上个月怎么样」。
	// 全无基准时 code=no_data，前端据此整卡不渲染（不编 0%）。
	MonthTrend *services.MonthTrend `json:"month_trend"`
	// AdviceToday 是「今天先做这几件事」：把体检 / 检查表 / 动量合成一张待办。
	// 与 GET /api/advice/today 同一个服务调用（同源口径），首页一次拿到，
	// 不必为了这张卡再发第二个请求。
	AdviceToday *services.AdviceToday `json:"advice_today"`
}

// WorkbenchProduct 是桌面卡片用的产品摘要。
type WorkbenchProduct struct {
	ID                uint       `json:"id"`
	Name              string     `json:"name"`
	Description       string     `json:"description"`
	GithubRepo        string     `json:"github_repo"`
	MetricCount       int        `json:"metric_count"`
	AlertCount        int        `json:"alert_count"`
	NotificationCount int        `json:"notification_count"`
	LastReportAt      *time.Time `json:"last_report_at"`
}

// startOfWorkbenchDay 返回本地零点，用于「今日事件」的边界。
// 不放进 services 包的 startOfLocalDay：那个函数在 services 内，跨包不可见。
func startOfWorkbenchDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// sparkLimit 是趋势卡片上迷你曲线的采样点数。
const sparkLimit = 12

// GetOverview 返回当前用户的桌面聚合数据。
func (h *WorkbenchHandler) GetOverview(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}
	uid := userID.(uint)

	products, err := h.productService.GetUserProducts(uid)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load products"})
		return
	}

	// 三个列表都预置成空切片：nil 切片会序列化成 null，
	// 前端按 overview.metric_trends.length 渲染时会直接抛 TypeError 白屏。
	out := WorkbenchOverview{
		Products:     make([]WorkbenchProduct, 0, len(products)),
		MetricTrends: make([]MetricTrendPoint, 0, len(products)),
	}
	todayStart := startOfWorkbenchDay(time.Now())
	// 所有指标共用一个 now：一次请求里不能出现两个「现在」。
	now := time.Now()

	for _, p := range products {
		wp := WorkbenchProduct{
			ID: p.ID, Name: p.Name, Description: p.Description,
			GithubRepo: p.GithubRepo, MetricCount: len(p.Metrics),
		}

		// 指标趋势：每个指标取最近 sparkLimit 次上报。
		// 「有指标但一条上报都没有」不再整卡消失（见下方 append）：首页若只剩空态，
		// 用户根本看不到「这个指标从来没被数据喂过」。
		for _, m := range p.Metrics {
			reports, err := h.metricService.GetMetricHistory(m.ID, 30)
			if err != nil {
				continue
			}
			if len(reports) == 0 {
				// 从未上报：卡片仍在，但标明 never，前端渲染成「接入后还没有数据」。
				f := services.ComputeFreshness(nil, now)
				out.MetricTrends = append(out.MetricTrends, MetricTrendPoint{
					MetricID: m.ID, MetricName: m.Name,
					ProductID: p.ID, ProductName: p.Name, Unit: m.Unit,
					HasData: false, Freshness: &f,
					Spark: []float64{},
				})
				continue
			}
			latest := reports[len(reports)-1]
			spark := reports
			if len(spark) > sparkLimit {
				spark = spark[len(spark)-sparkLimit:]
			}
			points := make([]float64, 0, len(spark))
			for _, r := range spark {
				points = append(points, r.Value)
			}
			f := services.ComputeFreshness(&latest.CreatedAt, now)
			out.MetricTrends = append(out.MetricTrends, MetricTrendPoint{
				MetricID: m.ID, MetricName: m.Name,
				ProductID: p.ID, ProductName: p.Name, Unit: m.Unit,
				CurrentValue: latest.Value, Change: latest.Change,
				HasData: true, LastReportAt: latest.CreatedAt,
				Freshness: &f, Spark: points,
			})
			if wp.LastReportAt == nil || latest.CreatedAt.After(*wp.LastReportAt) {
				t := latest.CreatedAt
				wp.LastReportAt = &t
			}
		}

		// 今日事件：复用事件服务的按产品查询，本地过滤到今天。
		var events []models.ScreenEvent
		events, _ = h.screenEventService.GetRecentEvents(p.ID, 100)
		for _, e := range events {
			if e.CreatedAt.Before(todayStart) {
				continue
			}
			out.TodayEvents.Total++
			switch e.EventType {
			case models.EventTypeMetricIncrease:
				out.TodayEvents.Increase++
			case models.EventTypeMetricDecrease:
				out.TodayEvents.Decrease++
			}
			if !e.IsRead {
				out.TodayEvents.Unread++
			}
		}

		// 提醒与通知数量：用于产品卡片的密度提示。
		for _, m := range p.Metrics {
			if alerts, err := h.alertService.GetAlertsByMetricID(m.ID); err == nil {
				wp.AlertCount += len(alerts)
			}
		}
		if notifications, err := h.notificationService.GetProductNotifications(p.ID, uid); err == nil {
			wp.NotificationCount = len(notifications)
			ids := make([]uint, 0, len(notifications))
			for _, n := range notifications {
				ids = append(ids, n.ID)
			}
			availability := h.recordService.GetAvailabilityForConfigs(ids)
			for _, stat := range availability {
				out.Notification.Total++
				switch stat.Availability {
				case models.AvailabilityVerified:
					out.Notification.Verified++
				case models.AvailabilityOK:
					out.Notification.OK++
				case models.AvailabilityDegraded:
					out.Notification.Degraded++
				case models.AvailabilityBroken:
					out.Notification.Broken++
				default:
					out.Notification.Unknown++
				}
			}
		}

		out.Products = append(out.Products, wp)
	}

	// 趋势按最近上报时间倒序，让刚动过的指标排在最前。
	// 从未上报的排最后（零时间），它们不该挤掉今天刚上报过的指标；
	// 但同档内仍保留：首页要靠它们说出「这几个指标接入后一直是空的」。
	sort.Slice(out.MetricTrends, func(i, j int) bool {
		ai, aj := out.MetricTrends[i], out.MetricTrends[j]
		if ai.HasData != aj.HasData {
			return ai.HasData
		}
		return ai.LastReportAt.After(aj.LastReportAt)
	})
	if len(out.MetricTrends) > 8 {
		out.MetricTrends = out.MetricTrends[:8]
	}

	// 今日战报：只传产品 ID，归属过滤已经在 GetUserProducts 里做过，
	// 战报服务不再接触用户身份，也就没有越权的可能。
	productIDs := make([]uint, 0, len(products))
	for _, p := range products {
		productIDs = append(productIDs, p.ID)
	}
	out.TodayStory = h.storyService.BuildTodayStory(productIDs, time.Now())
	out.WeekCompare = h.weekCompareService.BuildWeekCompare(productIDs, time.Now())
	out.Momentum = h.momentumService.BuildMomentum(productIDs, time.Now())
	out.MonthTrend = h.monthTrendService.BuildMonthTrend(productIDs, time.Now())
	out.AdviceToday = h.adviceService.BuildToday(uid, time.Now())

	c.JSON(http.StatusOK, gin.H{"overview": out})
}
