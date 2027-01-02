package handlers

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
	"github.com/gin-gonic/gin"
)

type ProductNotificationHandler struct {
	service             *services.ProductNotificationService
	notificationService *services.NotificationService
	templateRenderer    *services.TemplateRenderer
}

func NewProductNotificationHandler() *ProductNotificationHandler {
	return &ProductNotificationHandler{
		service:             services.NewProductNotificationService(),
		notificationService: services.NewNotificationService(),
		templateRenderer:    services.NewTemplateRenderer(),
	}
}

// GetProductNotifications 获取产品的所有通知配置
func (h *ProductNotificationHandler) GetProductNotifications(c *gin.Context) {
	productIDStr := c.Param("id")
	productID, err := strconv.ParseUint(productIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的产品ID"})
		return
	}

	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	notifications, err := h.service.GetProductNotifications(uint(productID), userID.(uint))
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}

	// 附带每条渠道的可用性摘要：列表页要能一眼看出「这个渠道现在到底能不能用」，
	// 而不是逐条再发一次 /stats 请求。
	ids := make([]uint, 0, len(notifications))
	for _, n := range notifications {
		ids = append(ids, n.ID)
	}
	availability := services.NewNotificationRecordService().GetAvailabilityForConfigs(ids)

	// 产品级的「会不会收到」：页面顶部要一句话回答，而不是让用户自己数绿数红。
	proof := services.BuildDeliveryProof(notifications, availability)

	quiet := services.BuildQuietHoursStatuses(notifications, time.Now())

	// 日报与勿扰互相知道：哪些渠道的日报时刻落在自己的勿扰窗口里、现在有几条
	// deferred 日报在等补发。也是服务端算好的一次性事实，前端只负责摆文案。
	now := time.Now()
	pendingDeferred, pendingErr := services.NewNotificationRecordService().
		CountPendingDeferredDigests(uint(productID), now)
	if pendingErr != nil {
		log.Printf("[NOTIFY] 统计待补发日报失败（产品 %d）: %v", productID, pendingErr)
		pendingDeferred = 0
	}
	digestQuiet := services.BuildDigestQuietSummary(notifications, now, pendingDeferred)

	c.JSON(http.StatusOK, gin.H{
		"notifications":            notifications,
		"availability":             availability,
		"delivery_proof":           proof,
		"quiet_hours":              quiet,
		"quiet_hours_active_count": countQuietHoursActive(notifications, quiet),
		"digest_quiet":             digestQuiet,
	})
}

// GetNotificationByID 根据ID获取通知配置
func (h *ProductNotificationHandler) GetNotificationByID(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的通知配置ID"})
		return
	}

	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	notification, err := h.service.GetNotificationByID(uint(id), userID.(uint))
	if err != nil {
		if err.Error() == "通知配置不存在" {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		} else {
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"notification": notification,
	})
}

type notificationWriteRequest struct {
	Name    string                  `json:"name" binding:"required"`
	Type    models.NotificationType `json:"type" binding:"required"`
	Enabled bool                    `json:"enabled"`
	Config  json.RawMessage         `json:"config" binding:"required"`
	// MetricID 非 0 时只对该指标生效（例如只推 Star 增长）。
	MetricID         *uint   `json:"metric_id"`
	Description      string  `json:"description"`
	TriggerType      string  `json:"trigger_type"`
	TriggerThreshold float64 `json:"trigger_threshold"`
	CooldownMinutes  int     `json:"cooldown_minutes"`
	TitleTemplate    string  `json:"title_template"`
	ContentTemplate  string  `json:"content_template"`
	MaxRetries       int     `json:"max_retries"`
	RetryInterval    int     `json:"retry_interval"`
	// 每日摘要：复用该渠道，每天 DigestTime（HH:MM）推一条昨日汇总。
	DigestEnabled bool   `json:"digest_enabled"`
	DigestTime    string `json:"digest_time"`

	// 夜间勿扰窗口（HH:MM–HH:MM，服务器本地时区，支持跨午夜）。
	// 与静默期是两件事：静默期防刷屏，勿扰窗口防半夜叫醒。
	QuietHoursEnabled bool   `json:"quiet_hours_enabled"`
	QuietHoursStart   string `json:"quiet_hours_start"`
	QuietHoursEnd     string `json:"quiet_hours_end"`

	// FallbackNotificationID 是本条渠道失败后改由谁送达（本渠道的后备渠道）。
	// 不填（null/0）就是老行为：没有兜底链，失败就是失败。
	FallbackNotificationID *uint `json:"fallback_notification_id"`
}

// normalizeQuietHours 校验并归一化勿扰窗口，非法值返回 400 而不是存下一个永不触发的字符串。
// 开了开关却只填了半截窗口也拒绝：那等于没设窗口，用户会以为夜里已经安静了。
func normalizeQuietHours(enabled bool, start, end string) (string, string, error) {
	s, e, err := services.NormalizeQuietHours(start, end)
	if err != nil {
		return "", "", err
	}
	if enabled && (s == "" || e == "") {
		return "", "", fmt.Errorf("开启夜间勿扰需要同时填写开始与结束时间（HH:MM）")
	}
	if s != "" && e != "" && s == e {
		return "", "", fmt.Errorf("勿扰窗口开始与结束时间不能相同")
	}
	return s, e, nil
}

// countQuietHoursActive 现在处在勿扰窗口里的「启用」渠道数，供页面顶部一句话提示。
// 必须带上渠道自身的启用状态：一条被用户关掉的渠道不会再发任何东西，
// 把它算进「N 个渠道勿扰中」只会让人以为打开页面就能收到补发。
func countQuietHoursActive(notifications []models.ProductNotification, quiet map[uint]services.QuietHoursStatus) int {
	n := 0
	for i := range notifications {
		ch := notifications[i]
		if !ch.Enabled {
			continue
		}
		if q, ok := quiet[ch.ID]; ok && q.Enabled && q.InQuietHours {
			n++
		}
	}
	return n
}

// normalizeDigestTime 把摘要时间规范成 HH:MM；非法值直接拒绝，
// 宁可让用户改，也不要存一个永远不会触发的字符串。
func normalizeDigestTime(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	t, err := time.Parse("15:04", v)
	if err != nil {
		return "", fmt.Errorf("摘要时间格式应为 HH:MM")
	}
	return t.Format("15:04"), nil
}

// CreateNotification 创建通知配置
func (h *ProductNotificationHandler) CreateNotification(c *gin.Context) {
	productIDStr := c.Param("id")
	productID, err := strconv.ParseUint(productIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的产品ID"})
		return
	}

	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	var req notificationWriteRequest

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}

	policy, err := services.NormalizeNotificationPolicy(req.TriggerType, req.MaxRetries, req.RetryInterval)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := services.NotificationTemplateFieldError(req.TitleTemplate, req.ContentTemplate, h.templateRenderer.ValidateTemplate); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	digestTime, err := normalizeDigestTime(req.DigestTime)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	quietStart, quietEnd, err := normalizeQuietHours(req.QuietHoursEnabled, req.QuietHoursStart, req.QuietHoursEnd)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	notification := &models.ProductNotification{
		ProductID:        uint(productID),
		Name:             req.Name,
		Type:             req.Type,
		Enabled:          req.Enabled,
		Config:           string(req.Config),
		MetricID:         normalizeNotificationMetricID(req.MetricID),
		Description:      req.Description,
		TriggerType:      policy.TriggerType,
		TriggerThreshold: req.TriggerThreshold,
		CooldownMinutes:  req.CooldownMinutes,
		TitleTemplate:    req.TitleTemplate,
		ContentTemplate:  req.ContentTemplate,
		MaxRetries:       policy.MaxRetries,
		RetryInterval:    policy.RetryInterval,
		DigestEnabled:    req.DigestEnabled,
		DigestTime:       digestTime,

		QuietHoursEnabled: req.QuietHoursEnabled,
		QuietHoursStart:   quietStart,
		QuietHoursEnd:     quietEnd,

		FallbackNotificationID: req.FallbackNotificationID,
	}

	err = h.service.CreateNotification(notification, userID.(uint))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"message":      "通知配置创建成功",
		"notification": notification,
	})
}

// UpdateNotification 更新通知配置
func (h *ProductNotificationHandler) UpdateNotification(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的通知配置ID"})
		return
	}

	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	var req notificationWriteRequest

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}

	policy, err := services.NormalizeNotificationPolicy(req.TriggerType, req.MaxRetries, req.RetryInterval)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := services.NotificationTemplateFieldError(req.TitleTemplate, req.ContentTemplate, h.templateRenderer.ValidateTemplate); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	digestTime, err := normalizeDigestTime(req.DigestTime)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	quietStart, quietEnd, err := normalizeQuietHours(req.QuietHoursEnabled, req.QuietHoursStart, req.QuietHoursEnd)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	updates := &models.ProductNotification{
		Name:             req.Name,
		Type:             req.Type,
		Enabled:          req.Enabled,
		Config:           string(req.Config),
		MetricID:         normalizeNotificationMetricID(req.MetricID),
		Description:      req.Description,
		TriggerType:      policy.TriggerType,
		TriggerThreshold: req.TriggerThreshold,
		CooldownMinutes:  req.CooldownMinutes,
		TitleTemplate:    req.TitleTemplate,
		ContentTemplate:  req.ContentTemplate,
		MaxRetries:       policy.MaxRetries,
		RetryInterval:    policy.RetryInterval,
		DigestEnabled:    req.DigestEnabled,
		DigestTime:       digestTime,

		QuietHoursEnabled: req.QuietHoursEnabled,
		QuietHoursStart:   quietStart,
		QuietHoursEnd:     quietEnd,

		FallbackNotificationID: req.FallbackNotificationID,
	}

	err = h.service.UpdateNotification(uint(id), updates, userID.(uint))
	if err != nil {
		if err.Error() == "通知配置不存在" {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		} else {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "通知配置更新成功",
	})
}

// DeleteNotification 删除通知配置
func (h *ProductNotificationHandler) DeleteNotification(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的通知配置ID"})
		return
	}

	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	err = h.service.DeleteNotification(uint(id), userID.(uint))
	if err != nil {
		if err.Error() == "通知配置不存在" {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		} else {
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "通知配置删除成功",
	})
}

// TestNotification 测试通知配置
func (h *ProductNotificationHandler) TestNotification(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的通知配置ID"})
		return
	}

	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	notification, err := h.service.GetNotificationByID(uint(id), userID.(uint))
	if err != nil {
		if err.Error() == "通知配置不存在" {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		} else {
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		}
		return
	}

	// 本地执行型渠道（浏览器推送）不可能在服务端发送成功——投递动作在用户浏览器里。
	// 以前这里会真的去调 SendNotification，必然失败，于是每点一次「测试」就记一次
	// 失败、把可用性打成 broken，制造一条用户修不好的红叉。这里直接返回中性结果，
	// 并告诉用户该去哪里验证（浏览器里的本地测试按钮）。
	if notification.IsLocalExecOnly() {
		c.JSON(http.StatusOK, gin.H{
			"message":       "这个渠道由浏览器在本地送达，服务端不发送；请在浏览器里点「测试」确认弹窗",
			"type":          notification.Type,
			"availability":  models.AvailabilityLocal,
			"local_exec":    true,
			"test_success":  false,
			"needs_browser": true,
		})
		return
	}

	// 发送测试通知
	err = h.notificationService.SendTestNotification(notification)

	// 测试结果落库：这样「最近一次可用性」能在列表与统计里直接看到，
	// 而不是只有一次性的提示框。记录失败不让测试请求本身报错。
	recordService := services.NewNotificationRecordService()
	if recordErr := recordService.RecordManualTest(uint(id), err); recordErr != nil {
		// 记录失败只影响可用性统计，不应把「测试发送成功」也判成失败。
		_ = recordErr
	}

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error":        "测试通知发送失败: " + err.Error(),
			"availability": string(models.AvailabilityBroken),
			"test_success": false,
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":      "测试通知发送成功",
		"type":         notification.Type,
		"availability": models.AvailabilityVerified,
		"test_success": true,
	})
}

// TestNotificationConfig 测试通知配置（无需保存）
func (h *ProductNotificationHandler) TestNotificationConfig(c *gin.Context) {
	var req struct {
		Type   models.NotificationType `json:"type" binding:"required"`
		Config json.RawMessage         `json:"config" binding:"required"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}

	// 创建一个临时的通知配置对象
	tempNotification := &models.ProductNotification{
		Type:   req.Type,
		Config: string(req.Config),
	}

	// 本地执行型渠道（浏览器推送）由前端在本地弹窗，服务端没有发送动作；
	// 这里若照常调 SendTestNotification 必然失败，会把一个本来正常的渠道
	// 判成「测试失败」。直接回中性结果，由前端提示去浏览器里验证。
	if tempNotification.IsLocalExecOnly() {
		c.JSON(http.StatusOK, gin.H{
			"message":       "这个渠道由浏览器在本地送达，服务端不发送；请在浏览器里点「测试」确认弹窗",
			"type":          req.Type,
			"local_exec":    true,
			"needs_browser": true,
		})
		return
	}

	// 发送测试通知
	err := h.notificationService.SendTestNotification(tempNotification)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "测试通知发送失败: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "测试通知发送成功",
		"type":    req.Type,
	})
}

// normalizeNotificationMetricID 把「全部指标」统一存成 nil，
// 避免 0 和 NULL 两种写法在查询与前端展示里各算一种状态。
func normalizeNotificationMetricID(metricID *uint) *uint {
	if metricID == nil || *metricID == 0 {
		return nil
	}
	return metricID
}

// TestTemplate 测试模板渲染预览
// POST /api/notifications/test-template
func (h *ProductNotificationHandler) TestTemplate(c *gin.Context) {
	var req struct {
		TitleTemplate   string  `json:"title_template"`
		ContentTemplate string  `json:"content_template"`
		ProductName     string  `json:"product_name"`
		MetricName      string  `json:"metric_name"`
		OldValue        float64 `json:"old_value"`
		NewValue        float64 `json:"new_value"`
		Unit            string  `json:"unit"`
		// ProductID 用于预览时带上真实的大屏/产品链接；缺省则用示例链接。
		ProductID uint `json:"product_id"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}

	// 验证模板语法
	if req.TitleTemplate != "" {
		if err := h.templateRenderer.ValidateTemplate(req.TitleTemplate); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "标题模板错误: " + err.Error()})
			return
		}
	}
	if req.ContentTemplate != "" {
		if err := h.templateRenderer.ValidateTemplate(req.ContentTemplate); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "内容模板错误: " + err.Error()})
			return
		}
	}

	// 使用默认值填充空字段
	productName := req.ProductName
	if productName == "" {
		productName = "示例产品"
	}
	metricName := req.MetricName
	if metricName == "" {
		metricName = "GitHub Stars"
	}
	oldValue := req.OldValue
	if oldValue == 0 {
		oldValue = 100
	}
	newValue := req.NewValue
	if newValue == 0 {
		newValue = 150
	}

	// 创建模板变量
	vars := h.templateRenderer.CreateVariables(productName, metricName, oldValue, newValue, req.Unit)
	// 链接变量：有产品 ID 时用真实地址，否则用示例链接，让用户一眼看到
	// ${dashboard_url} 在通知里长什么样。
	if req.ProductID != 0 {
		vars.DashboardURL = services.DashboardURLForProduct(req.ProductID)
		vars.ProductURL = services.ProductURLForProduct(req.ProductID)
	}
	if vars.DashboardURL == "" {
		vars.DashboardURL = "https://your-site.example/products/1/dashboard"
	}
	if vars.ProductURL == "" {
		vars.ProductURL = "https://your-site.example/products/1"
	}

	// 渲染标题
	titleTemplate := req.TitleTemplate
	if titleTemplate == "" {
		titleTemplate = h.templateRenderer.GetDefaultTitleTemplate()
	}
	renderedTitle, err := h.templateRenderer.RenderTemplate(titleTemplate, vars)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "标题渲染失败: " + err.Error()})
		return
	}

	// 渲染内容
	contentTemplate := req.ContentTemplate
	if contentTemplate == "" {
		contentTemplate = h.templateRenderer.GetDefaultContentTemplate()
	}
	renderedContent, err := h.templateRenderer.RenderTemplate(contentTemplate, vars)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "内容渲染失败: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"title":   renderedTitle,
		"content": renderedContent,
		"variables": gin.H{
			"product_name":   vars.ProductName,
			"metric_name":    vars.MetricName,
			"old_value":      vars.OldValue,
			"new_value":      vars.NewValue,
			"change_value":   vars.ChangeValue,
			"change_percent": vars.ChangePercent,
			"unit":           vars.Unit,
			"timestamp":      vars.Timestamp,
			"dashboard_url":  vars.DashboardURL,
			"product_url":    vars.ProductURL,
		},
	})
}

// TestAllNotifications 并发测试某产品下全部可服务端发送的渠道。
// 逐条串行会导致 30+ 渠道总耗时过长（每条外部调用最长 10s），这里并发执行并汇总结果。
// 浏览器推送不在服务端测试（它只能在前端本地弹窗），结果里标记为 skipped。
func (h *ProductNotificationHandler) TestAllNotifications(c *gin.Context) {
	productID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的产品ID"})
		return
	}
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}

	notifications, err := h.service.GetProductNotifications(uint(productID), userID.(uint))
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}

	type result struct {
		ID           uint   `json:"id"`
		Name         string `json:"name"`
		Type         string `json:"type"`
		Success      bool   `json:"success"`
		Skipped      bool   `json:"skipped"`
		Error        string `json:"error,omitempty"`
		Availability string `json:"availability"`
	}

	recordService := services.NewNotificationRecordService()
	results := make([]result, len(notifications))
	var wg sync.WaitGroup
	// 并发上限 8：足够快，又不会一次性打爆第三方接口的速率限制。
	sem := make(chan struct{}, 8)

	for i := range notifications {
		wg.Add(1)
		go func(i int, n models.ProductNotification) {
			defer wg.Done()
			results[i] = result{ID: n.ID, Name: n.Name, Type: string(n.Type)}

			if n.Type == models.NotificationTypeBrowserPush {
				results[i].Skipped = true
				// local 而不是 unknown：这里不需要用户去「验证」一个服务端本就不发的渠道。
				results[i].Availability = models.AvailabilityLocal
				return
			}

			sem <- struct{}{}
			// 复用与单条测试完全相同的发送与判定逻辑，保证结论一致。
			testErr := h.notificationService.SendTestNotification(&n)
			<-sem

			// 记录测试结果（与单条测试共用同一张表）。
			_ = recordService.RecordManualTest(n.ID, testErr)

			if testErr != nil {
				results[i].Error = testErr.Error()
				results[i].Availability = models.AvailabilityBroken
				return
			}
			results[i].Success = true
			results[i].Availability = models.AvailabilityVerified
		}(i, notifications[i])
	}
	wg.Wait()

	okCount, failCount, skipped := 0, 0, 0
	for _, r := range results {
		switch {
		case r.Skipped:
			skipped++
		case r.Success:
			okCount++
		default:
			failCount++
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"results": results,
		"summary": gin.H{
			"total":   len(results),
			"success": okCount,
			"failed":  failCount,
			"skipped": skipped,
		},
	})
}

// PreviewDigest 返回该产品「昨天摘要」的预览，不发送。
//
// 让用户在开启摘要前先看到长什么样：摘要的价值全在内容是否像一句人话，
// 看不到效果就没人愿意打开这个开关。
func (h *ProductNotificationHandler) PreviewDigest(c *gin.Context) {
	productIDStr := c.Param("id")
	productID, err := strconv.ParseUint(productIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的产品ID"})
		return
	}
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未授权"})
		return
	}
	// 复用通知列表的归属校验：读摘要与读通知配置同权。
	if _, err := h.service.GetProductNotifications(uint(productID), userID.(uint)); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}

	res, err := services.NewDigestService().BuildDigest(uint(productID), time.Now())
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"digest": res})
}
