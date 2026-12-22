package services

import (
	"encoding/json"
	"errors"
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

	return models.DashboardWidget{
		Type:      models.DashboardWidgetType(typ),
		Title:     title,
		MetricIDs: string(idsJSON),
		Span:      span,
		Height:    height,
		TimeRange: timeRange,
		Color:     NormalizeWidgetColor(in.Color),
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
		"type":       normalized.Type,
		"title":      normalized.Title,
		"metric_ids": normalized.MetricIDs,
		"span":       normalized.Span,
		"order":      in.Order,
		"height":     normalized.Height,
		"time_range": normalized.TimeRange,
		"color":      normalized.Color,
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
