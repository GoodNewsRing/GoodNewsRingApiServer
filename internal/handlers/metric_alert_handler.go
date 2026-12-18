package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
)

type MetricAlertHandler struct {
	alertService   *services.MetricAlertService
	metricService  *services.MetricService
	productService *services.ProductService
}

func NewMetricAlertHandler() *MetricAlertHandler {
	return &MetricAlertHandler{
		alertService:   services.NewMetricAlertService(),
		metricService:  services.NewMetricService(),
		productService: services.NewProductService(),
	}
}

// CreateAlert 创建提醒配置
func (h *MetricAlertHandler) CreateAlert(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	metricID, err := strconv.ParseUint(c.Param("metric_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid metric ID"})
		return
	}

	// 获取指标信息并检查权限
	metric, err := h.metricService.GetMetricByID(uint(metricID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Metric not found"})
		return
	}

	// 获取当前用户信息
	userInterface, exists := c.Get("user")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	user, ok := userInterface.(models.User)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "用户信息格式错误"})
		return
	}

	// 检查用户是否有权限操作该指标（管理员可以操作所有指标）
	if !user.IsAdmin &&
		!h.productService.IsUserProductMember(metric.ProductID, userID.(uint)) &&
		!h.productService.IsUserProductOwner(metric.ProductID, userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var alert models.MetricAlert
	if err := c.ShouldBindJSON(&alert); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 设置指标ID
	alert.MetricID = uint(metricID)

	if err := h.alertService.CreateAlert(&alert); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create alert: " + err.Error()})
		return
	}

	c.JSON(http.StatusCreated, gin.H{"alert": alert})
}

// GetMetricAlerts 获取指标的提醒配置列表
func (h *MetricAlertHandler) GetMetricAlerts(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	metricID, err := strconv.ParseUint(c.Param("metric_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid metric ID"})
		return
	}

	// 获取指标信息并检查权限
	metric, err := h.metricService.GetMetricByID(uint(metricID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Metric not found"})
		return
	}

	// 获取当前用户信息
	userInterface, exists := c.Get("user")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	user, ok := userInterface.(models.User)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "用户信息格式错误"})
		return
	}

	// 检查用户是否有权限访问该指标（管理员可以访问所有指标）
	if !user.IsAdmin &&
		!h.productService.IsUserProductMember(metric.ProductID, userID.(uint)) &&
		!h.productService.IsUserProductOwner(metric.ProductID, userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	alerts, err := h.alertService.GetAlertsByMetricID(uint(metricID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get alerts"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"alerts": alerts})
}

// GetAlert 获取单个提醒配置详情
func (h *MetricAlertHandler) GetAlert(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	alertID, err := strconv.ParseUint(c.Param("alert_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid alert ID"})
		return
	}

	alert, err := h.alertService.GetAlertByID(uint(alertID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Alert not found"})
		return
	}

	// 获取当前用户信息
	userInterface, exists := c.Get("user")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	user, ok := userInterface.(models.User)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "用户信息格式错误"})
		return
	}

	// 检查用户是否有权限访问该提醒配置（管理员可以访问所有提醒配置）
	if !user.IsAdmin &&
		!h.productService.IsUserProductMember(alert.Metric.ProductID, userID.(uint)) &&
		!h.productService.IsUserProductOwner(alert.Metric.ProductID, userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"alert": alert})
}

// UpdateAlert 更新提醒配置
func (h *MetricAlertHandler) UpdateAlert(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	alertID, err := strconv.ParseUint(c.Param("alert_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid alert ID"})
		return
	}

	// 获取现有提醒配置并检查权限
	existingAlert, err := h.alertService.GetAlertByID(uint(alertID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Alert not found"})
		return
	}

	// 获取当前用户信息
	userInterface, exists := c.Get("user")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	user, ok := userInterface.(models.User)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "用户信息格式错误"})
		return
	}

	// 检查用户是否有权限更新该提醒配置（管理员可以更新所有提醒配置）
	if !user.IsAdmin &&
		!h.productService.IsUserProductMember(existingAlert.Metric.ProductID, userID.(uint)) &&
		!h.productService.IsUserProductOwner(existingAlert.Metric.ProductID, userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var alert models.MetricAlert
	if err := c.ShouldBindJSON(&alert); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 不允许修改MetricID
	alert.MetricID = existingAlert.MetricID

	if err := h.alertService.UpdateAlert(uint(alertID), &alert); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update alert: " + err.Error()})
		return
	}

	// 获取更新后的提醒配置
	updatedAlert, err := h.alertService.GetAlertByID(uint(alertID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get updated alert"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"alert": updatedAlert})
}

// DeleteAlert 删除提醒配置
func (h *MetricAlertHandler) DeleteAlert(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	alertID, err := strconv.ParseUint(c.Param("alert_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid alert ID"})
		return
	}

	// 获取提醒配置并检查权限
	alert, err := h.alertService.GetAlertByID(uint(alertID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Alert not found"})
		return
	}

	// 获取当前用户信息
	userInterface, exists := c.Get("user")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	user, ok := userInterface.(models.User)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "用户信息格式错误"})
		return
	}

	// 检查用户是否有权限删除该提醒配置（管理员可以删除所有提醒配置）
	if !user.IsAdmin &&
		!h.productService.IsUserProductMember(alert.Metric.ProductID, userID.(uint)) &&
		!h.productService.IsUserProductOwner(alert.Metric.ProductID, userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	if err := h.alertService.DeleteAlert(uint(alertID)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete alert"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Alert deleted successfully"})
}

// ToggleAlertStatus 切换提醒配置状态
func (h *MetricAlertHandler) ToggleAlertStatus(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	alertID, err := strconv.ParseUint(c.Param("alert_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid alert ID"})
		return
	}

	// 获取提醒配置并检查权限
	alert, err := h.alertService.GetAlertByID(uint(alertID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Alert not found"})
		return
	}

	// 获取当前用户信息
	userInterface, exists := c.Get("user")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	user, ok := userInterface.(models.User)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "用户信息格式错误"})
		return
	}

	// 检查用户是否有权限修改该提醒配置（管理员可以修改所有提醒配置）
	if !user.IsAdmin &&
		!h.productService.IsUserProductMember(alert.Metric.ProductID, userID.(uint)) &&
		!h.productService.IsUserProductOwner(alert.Metric.ProductID, userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var req struct {
		Enabled bool `json:"enabled"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if err := h.alertService.ToggleAlertStatus(uint(alertID), req.Enabled); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to toggle alert status"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Alert status updated successfully"})
}

// GetBuiltinAudios 获取内置音频列表
func (h *MetricAlertHandler) GetBuiltinAudios(c *gin.Context) {
	audios := h.alertService.GetBuiltinAudios()
	c.JSON(http.StatusOK, gin.H{"audios": audios})
}

// GetBuiltinVoiceTypes 获取内置语音类型列表
func (h *MetricAlertHandler) GetBuiltinVoiceTypes(c *gin.Context) {
	voiceTypes := h.alertService.GetBuiltinVoiceTypes()
	c.JSON(http.StatusOK, gin.H{"voice_types": voiceTypes})
}

// GetDefaultSpeechTemplates 获取默认语音模板
func (h *MetricAlertHandler) GetDefaultSpeechTemplates(c *gin.Context) {
	templates := h.alertService.GetDefaultSpeechTemplates()
	c.JSON(http.StatusOK, gin.H{"templates": templates})
}

// TestAlert 测试提醒配置
func (h *MetricAlertHandler) TestAlert(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	alertID, err := strconv.ParseUint(c.Param("alert_id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid alert ID"})
		return
	}

	// 获取提醒配置并检查权限
	alert, err := h.alertService.GetAlertByID(uint(alertID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Alert not found"})
		return
	}

	// 获取当前用户信息
	userInterface, exists := c.Get("user")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	user, ok := userInterface.(models.User)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "用户信息格式错误"})
		return
	}

	// 检查用户是否有权限测试该提醒配置（管理员可以测试所有提醒配置）
	if !user.IsAdmin &&
		!h.productService.IsUserProductMember(alert.Metric.ProductID, userID.(uint)) &&
		!h.productService.IsUserProductOwner(alert.Metric.ProductID, userID.(uint)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	// 构造测试变量。方向取自触发条件：下降告警的预览必须是「下降」，
	// 否则用户看到的示例文案和真实触发时相反。
	changeValue := 5.0
	oldValue := 100.0
	if alertIsDecrease(alert) {
		changeValue = -5
		oldValue = 110.0
	}
	currentValue := oldValue + changeValue
	changePercent := 0.0
	if oldValue != 0 {
		changePercent = changeValue / oldValue * 100
	}
	variables := models.AlertVariables{
		MetricName:    alert.Metric.Name,
		ProductName:   "测试产品",
		CurrentValue:  currentValue,
		ChangeValue:   changeValue,
		ChangePercent: changePercent,
		RepoName:      "test/repo",
		Unit:          alert.Metric.Unit,
		Timestamp:     "2025-08-13 15:30:00",
	}

	// 预览与真实触发走同一套动作模型：返回 actions，前端按动作类型执行
	speechText := ""
	if alert.SpeechText != "" {
		speechText = h.alertService.ReplaceVariables(alert.SpeechText, variables)
	}
	verb, dir := "增长", "增长"
	if changeValue < 0 {
		verb, dir = "下降", "下降"
	}
	ctx := models.AlertActionContext{
		SpeechText: speechText,
		Title:      fmt.Sprintf("%s %s了 %s", alert.Metric.Name, verb, models.FormatChange(absFloat(changeValue))),
		Body:       fmt.Sprintf("%s 从 %s %s到 %s", alert.Metric.Name, models.FormatChange(oldValue), dir, models.FormatChange(currentValue)),
	}
	actions := models.ActionFromAlert(alert, ctx)

	c.JSON(http.StatusOK, gin.H{
		"actions": actions,
		// 兼容旧前端：speech 与 audio 仍回显原字段
		"type":       alert.AlertType,
		"text":       speechText,
		"audio_file": alert.AudioFile,
		"audio_type": alert.AudioType,
	})
}

// alertIsDecrease 判断提醒配置是否面向下降。只看触发条件里的 decrease / compare lt：
// 其余（any/absolute/relative/compare gt）都按增长预览。
func alertIsDecrease(alert *models.MetricAlert) bool {
	if alert == nil || alert.TriggerCondition == "" {
		return false
	}
	var cond models.TriggerCondition
	if err := json.Unmarshal([]byte(alert.TriggerCondition), &cond); err != nil {
		return false
	}
	if cond.Type == models.TriggerConditionTypeDecrease {
		return true
	}
	return cond.Type == models.TriggerConditionTypeCompare && cond.Compare == models.TriggerCompareLT
}

// absFloat 取绝对值，用于预览文案里的变化量。
func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
