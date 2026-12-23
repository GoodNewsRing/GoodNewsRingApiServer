package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// DashboardWidgetService 管理用户首页看板的自定义卡片。
//
// 所有读写都带 user_id：看板是用户级配置，团队成员各配各的。
// 任何按 id 的操作都同时校验 user_id，避免拿到别人的卡片 id 就能改。
type DashboardWidgetService struct{}

func NewDashboardWidgetService() *DashboardWidgetService {
	return &DashboardWidgetService{}
}

// widgetAllowedTypes 是允许存库的图表类型，必须与前端 WIDGET_TYPES 对齐。
var widgetAllowedTypes = map[string]bool{
	string(models.WidgetTypeLine):       true,
	string(models.WidgetTypeBar):        true,
	string(models.WidgetTypeGauge):      true,
	string(models.WidgetTypePie):        true,
	string(models.WidgetTypeStat):       true,
	string(models.WidgetTypeArea):       true,
	string(models.WidgetTypeHeatmap):    true,
	string(models.WidgetTypeEventsFeed): true,
}

const (
	DashboardWidgetTitleMaxRunes = 80
	// MaxDashboardWidgets 限制单个用户的卡片数量：无上限的话前端一次要渲染几十张
	// 图表，再加上每张都要拉指标历史，首屏会直接卡死。
	MaxDashboardWidgets = 30
)

// DashboardWidgetInput 是创建/更新卡片的入参。
type DashboardWidgetInput struct {
	Type      string `json:"type"`
	Title     string `json:"title"`
	MetricIDs []uint `json:"metric_ids"`
	Span      int    `json:"span"`
	Order     int    `json:"order"`
	Height    int    `json:"height"`
	TimeRange int    `json:"time_range"`
	Color     string `json:"color"`

	// 阈值让卡片带上业务语义：例如「退款率 > 5% 标红」。
	// 只有 stat / gauge 这类单值图表会用到。
	ThresholdValue     float64 `json:"threshold_value"`
	ThresholdDirection string  `json:"threshold_direction"` // above / below
	ThresholdColor     string  `json:"threshold_color"`
}

// DashboardWidgetTypeMeta 是一种图表类型的能力说明，供 AI / 外部工具发现可用图表。
type DashboardWidgetTypeMeta struct {
	Type         string `json:"type"`
	Label        string `json:"label"`
	Metrics      string `json:"metrics"` // single / multi / none
	NeedsHistory bool   `json:"needs_history"`
}

// WidgetTypeCatalog 是全部可选图表类型，顺序与前端 WIDGET_TYPE_META 一致。
// AI 接入时先读它，就知道能用哪些图表、各自要几个指标。
var WidgetTypeCatalog = []DashboardWidgetTypeMeta{
	{Type: "stat", Label: "数值卡", Metrics: "single", NeedsHistory: true},
	{Type: "line", Label: "折线图", Metrics: "single", NeedsHistory: true},
	{Type: "area", Label: "面积图", Metrics: "single", NeedsHistory: true},
	{Type: "gauge", Label: "仪表盘", Metrics: "single", NeedsHistory: true},
	{Type: "bar", Label: "柱状图", Metrics: "multi", NeedsHistory: true},
	{Type: "pie", Label: "环形图", Metrics: "multi", NeedsHistory: true},
	{Type: "heatmap", Label: "热力图", Metrics: "multi", NeedsHistory: true},
	{Type: "events", Label: "事件流", Metrics: "none", NeedsHistory: false},
}

// WidgetValidationIssue 是一条校验问题。Level=error 时的卡片不能创建。
type WidgetValidationIssue struct {
	Index   int    `json:"index"`
	Field   string `json:"field"`
	Level   string `json:"level"` // error / warn
	Message string `json:"message"`
}

// ValidateWidgets 校验一批卡片配置，不落库。
//
// 给 AI / 外部工具用：先 POST /validate 拿到问题清单，改完再 POST 创建，
// 比一条一条试错快得多（批量创建时一条失败会中断整批）。
func (s *DashboardWidgetService) ValidateWidgets(userID uint, inputs []DashboardWidgetInput) []WidgetValidationIssue {
	issues := make([]WidgetValidationIssue, 0)

	metricAllowed := map[uint]bool{}
	// 只允许该用户能访问的指标：别人产品下的指标不该出现在他的看板上
	var allowedIDs []uint
	database.DB.Model(&models.Metric{}).
		Select("metrics.id").
		Joins("JOIN products ON products.id = metrics.product_id").
		Joins("LEFT JOIN product_members ON products.id = product_members.product_id AND product_members.deleted_at IS NULL").
		Where("metrics.deleted_at IS NULL").
		Where("products.deleted_at IS NULL").
		Where("product_members.user_id = ? OR products.owner_id = ?", userID, userID).
		Group("metrics.id").
		Pluck("id", &allowedIDs)
	for _, id := range allowedIDs {
		metricAllowed[id] = true
	}

	for i, in := range inputs {
		typ := strings.TrimSpace(in.Type)
		if !widgetAllowedTypes[typ] {
			issues = append(issues, WidgetValidationIssue{Index: i, Field: "type", Level: "error",
				Message: "不支持的图表类型: " + typ})
			continue
		}
		meta := widgetTypeMetaOf(typ)
		switch meta.Metrics {
		case "none":
			if len(in.MetricIDs) > 0 {
				issues = append(issues, WidgetValidationIssue{Index: i, Field: "metric_ids", Level: "warn",
					Message: "events 类型不使用指标，这些 metric_ids 会被忽略"})
			}
		case "single":
			if len(in.MetricIDs) == 0 {
				issues = append(issues, WidgetValidationIssue{Index: i, Field: "metric_ids", Level: "error",
					Message: "该图表类型需要恰好一个指标"})
			} else if len(in.MetricIDs) > 1 {
				issues = append(issues, WidgetValidationIssue{Index: i, Field: "metric_ids", Level: "warn",
					Message: "该图表类型只用第一个指标，其余会被忽略"})
			}
		case "multi":
			if len(in.MetricIDs) == 0 {
				issues = append(issues, WidgetValidationIssue{Index: i, Field: "metric_ids", Level: "error",
					Message: "该图表类型需要至少一个指标"})
			}
		}
		for _, mid := range in.MetricIDs {
			if !metricAllowed[mid] {
				issues = append(issues, WidgetValidationIssue{Index: i, Field: "metric_ids", Level: "error",
					Message: fmt.Sprintf("指标 %d 不存在或当前用户无权访问", mid)})
			}
		}
		if in.Span != 0 && (in.Span < 1 || in.Span > 12) {
			issues = append(issues, WidgetValidationIssue{Index: i, Field: "span", Level: "warn",
				Message: "宽度超出 1-12，会被归一到 6"})
		}
		if in.Color != "" && NormalizeWidgetColor(in.Color) == "" {
			issues = append(issues, WidgetValidationIssue{Index: i, Field: "color", Level: "warn",
				Message: "颜色不是 #RGB/#RRGGBB，会被忽略"})
		}

		// 阈值：只有 stat / gauge 两个单值图表支持，别的类型设了也不生效。
		if in.ThresholdValue != 0 || in.ThresholdDirection != "" || in.ThresholdColor != "" {
			if typ != "stat" && typ != "gauge" {
				issues = append(issues, WidgetValidationIssue{Index: i, Field: "threshold", Level: "warn",
					Message: "阈值只在 stat / gauge 上生效，该类型设了也不会用"})
			} else {
				if in.ThresholdDirection != "above" && in.ThresholdDirection != "below" {
					issues = append(issues, WidgetValidationIssue{Index: i, Field: "threshold_direction", Level: "error",
						Message: "threshold_direction 必须是 above 或 below"})
				}
				if in.ThresholdColor == "" || NormalizeWidgetColor(in.ThresholdColor) == "" {
					issues = append(issues, WidgetValidationIssue{Index: i, Field: "threshold_color", Level: "warn",
						Message: "未给合法 threshold_color，触发阈值时用默认警示色"})
				}
			}
		}
	}
	return issues
}

func widgetTypeMetaOf(typ string) DashboardWidgetTypeMeta {
	for _, m := range WidgetTypeCatalog {
		if m.Type == typ {
			return m
		}
	}
	return DashboardWidgetTypeMeta{}
}

// GetUserWidgets 返回用户的所有看板卡片。
func (s *DashboardWidgetService) GetUserWidgets(userID uint) ([]models.DashboardWidget, error) {
	var widgets []models.DashboardWidget
	err := database.DB.Where("user_id = ?", userID).
		Order("`order` ASC, id ASC").
		Find(&widgets).Error
	if widgets == nil {
		widgets = []models.DashboardWidget{}
	}
	return widgets, err
}

// normalizeDashboardWidgetInput 校验并归一化入参。
// 返回的正规化值保证：类型在白名单内、指标是 JSON 数组、尺寸不越界。
func normalizeDashboardWidgetInput(in DashboardWidgetInput) (models.DashboardWidget, error) {
	typ := strings.TrimSpace(in.Type)
	if !widgetAllowedTypes[typ] {
		return models.DashboardWidget{}, errors.New("不支持的图表类型")
	}

	title := strings.TrimSpace(in.Title)
	if utf8.RuneCountInString(title) > DashboardWidgetTitleMaxRunes {
		title = string([]rune(title)[:DashboardWidgetTitleMaxRunes])
	}

	// events 卡片不使用指标；其余类型至少要有一个指标。
	metricIDs := in.MetricIDs
	if typ == string(models.WidgetTypeEventsFeed) {
		metricIDs = nil
	} else if len(metricIDs) == 0 {
		return models.DashboardWidget{}, errors.New("请至少选择一个指标")
	}

	idsJSON, err := json.Marshal(metricIDs)
	if err != nil {
		return models.DashboardWidget{}, errors.New("指标列表格式错误")
	}

	span := in.Span
	if span < 1 || span > 12 {
		span = 6
	}
	// 数值卡很窄，强制小跨度；饼图/柱图需要更宽。
	height := in.Height
	if height < 140 {
		height = 140
	}
	if height > 600 {
		height = 600
	}
	timeRange := in.TimeRange
	if timeRange < 1 {
		timeRange = 30
	}
	if timeRange > 365 {
		timeRange = 365
	}

	// 阈值方向只有 above / below，其他值一律清空（等于没设阈值）。
	direction := strings.TrimSpace(in.ThresholdDirection)
	if direction != "above" && direction != "below" {
		direction = ""
	}

	return models.DashboardWidget{
		Type:               models.DashboardWidgetType(typ),
		Title:              title,
		MetricIDs:          string(idsJSON),
		Span:               span,
		Height:             height,
		TimeRange:          timeRange,
		Color:              NormalizeWidgetColor(in.Color),
		ThresholdValue:     in.ThresholdValue,
		ThresholdDirection: direction,
		ThresholdColor:     NormalizeWidgetColor(in.ThresholdColor),
	}, nil
}

// NormalizeWidgetColor 只接受 #RGB/#RRGGBB 十六进制色值，其余回落空值（用默认色）。
func NormalizeWidgetColor(color string) string {
	color = strings.TrimSpace(color)
	if !pinHexColor.MatchString(color) {
		return ""
	}
	return strings.ToLower(color)
}

// CreateWidget 创建一张看板卡片。
func (s *DashboardWidgetService) CreateWidget(userID uint, in DashboardWidgetInput) (*models.DashboardWidget, error) {
	widget, err := normalizeDashboardWidgetInput(in)
	if err != nil {
		return nil, err
	}

	var count int64
	database.DB.Model(&models.DashboardWidget{}).Where("user_id = ?", userID).Count(&count)
	if count >= MaxDashboardWidgets {
		return nil, errors.New("看板卡片数量已达上限")
	}

	widget.UserID = userID
	if err := database.DB.Create(&widget).Error; err != nil {
		return nil, err
	}
	return &widget, nil
}

// UpdateWidget 更新一张卡片。WHERE 带 user_id，改不到别人的卡片。
func (s *DashboardWidgetService) UpdateWidget(userID, widgetID uint, in DashboardWidgetInput) (*models.DashboardWidget, error) {
	var widget models.DashboardWidget
	if err := database.DB.Where("id = ? AND user_id = ?", widgetID, userID).First(&widget).Error; err != nil {
		return nil, errors.New("看板卡片不存在")
	}
	normalized, err := normalizeDashboardWidgetInput(in)
	if err != nil {
		return nil, err
	}
	updates := map[string]interface{}{
		"type":                normalized.Type,
		"title":               normalized.Title,
		"metric_ids":          normalized.MetricIDs,
		"span":                normalized.Span,
		"order":               in.Order,
		"height":              normalized.Height,
		"time_range":          normalized.TimeRange,
		"color":               normalized.Color,
		"threshold_value":     normalized.ThresholdValue,
		"threshold_direction": normalized.ThresholdDirection,
		"threshold_color":     normalized.ThresholdColor,
	}
	if err := database.DB.Model(&widget).Updates(updates).Error; err != nil {
		return nil, err
	}
	if err := database.DB.First(&widget, widgetID).Error; err != nil {
		return nil, err
	}
	return &widget, nil
}

// DeleteWidget 删除一张卡片，只删属于该用户的。
func (s *DashboardWidgetService) DeleteWidget(userID, widgetID uint) error {
	var widget models.DashboardWidget
	if err := database.DB.Where("id = ? AND user_id = ?", widgetID, userID).First(&widget).Error; err != nil {
		return errors.New("看板卡片不存在")
	}
	return database.DB.Delete(&widget).Error
}

// ReorderWidgets 批量更新卡片顺序。只影响传入的、属于该用户的卡片。
func (s *DashboardWidgetService) ReorderWidgets(userID uint, orders []struct {
	ID    uint `json:"id"`
	Order int  `json:"order"`
}) error {
	tx := database.DB.Begin()
	for _, o := range orders {
		if err := tx.Model(&models.DashboardWidget{}).
			Where("id = ? AND user_id = ?", o.ID, userID).
			Update("order", o.Order).Error; err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit().Error
}
