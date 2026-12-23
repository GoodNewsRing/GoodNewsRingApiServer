package models

import (
	"time"

	"gorm.io/gorm"
)

// DashboardWidgetType 是看板卡片可选的图表类型。
// 前端按这个值决定渲染哪个图表与需要哪些配置。
type DashboardWidgetType string

const (
	WidgetTypeLine       DashboardWidgetType = "line"    // 折线图：单指标随时间变化
	WidgetTypeBar        DashboardWidgetType = "bar"     // 柱状图：多指标横向对比
	WidgetTypeGauge      DashboardWidgetType = "gauge"   // 仪表盘：当前值相对目标值
	WidgetTypePie        DashboardWidgetType = "pie"     // 环形图：多指标份额对比
	WidgetTypeStat       DashboardWidgetType = "stat"    // 数值卡：只展示当前值与变化
	WidgetTypeArea       DashboardWidgetType = "area"    // 面积图：折线图带填充
	WidgetTypeHeatmap    DashboardWidgetType = "heatmap" // 热力图：指标 × 时间的活跃度
	WidgetTypeEventsFeed DashboardWidgetType = "events"  // 事件流：最近事件列表
)

// DashboardWidget 是用户在首页看板上自定义的一张卡片。
//
// 这是**用户级**配置：同一份看板只属于创建它的 user，团队成员各自配置自己的首页，
// 互不覆盖（与 PinnedProduct 同一约定，唯一性与查询都带 user_id）。
//
// Layout 用一个固定的「列网格」而不是自由像素：卡片宽度以列数表示（见前端
// layoutColumnSpan），行高由前端按内容自适应。这样任何窗口宽度下都不会出
// 现卡片重叠，也不需要解决任意坐标下的碰撞检测。
type DashboardWidget struct {
	ID     uint                `json:"id" gorm:"primaryKey"`
	UserID uint                `json:"user_id" gorm:"not null;index"`
	Type   DashboardWidgetType `json:"type" gorm:"type:varchar(20);not null"`
	Title  string              `json:"title" gorm:"size:80"` // 卡片标题，空则用指标名

	// MetricIDs 是这张卡要展示的指标（JSON 数组）。line/gauge/stat 只用第一个，
	// bar/pie 用全部，events 不用。存 JSON 而不是关联表：一卡多指标是展示配置，
	// 没有独立生命周期，删除卡片就该一起没了。
	MetricIDs string `json:"metric_ids" gorm:"type:text"`

	// 展示参数
	Span      int    `json:"span" gorm:"not null;default:6"`  // 占几列（总 12 列）
	Order     int    `json:"order" gorm:"not null;default:0"` // 排序，小的在前
	Height    int    `json:"height" gorm:"default:220"`       // 最小高度（px）
	TimeRange int    `json:"time_range" gorm:"default:30"`    // 历史天数（line/area/heatmap 用）
	Color     string `json:"color" gorm:"size:16"`            // 主题色，空用默认

	// ThresholdValue 与 ThresholdDirection 让卡片带上业务语义：
	// 例如「退款率 > 5% 时标红」「成功率 < 99% 时标橙」。
	// AI 配置时用它们表达「这个数好还是坏」，而不只是画一条线。
	ThresholdValue     float64 `json:"threshold_value" gorm:"default:0"`             // 0 表示未设阈值
	ThresholdDirection string  `json:"threshold_direction" gorm:"size:8;default:''"` // above / below
	ThresholdColor     string  `json:"threshold_color" gorm:"size:16"`               // 触发时的颜色

	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`
}

// TableName 指定表名
func (DashboardWidget) TableName() string {
	return "dashboard_widgets"
}
