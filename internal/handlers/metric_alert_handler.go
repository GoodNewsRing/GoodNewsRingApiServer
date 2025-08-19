package handlers

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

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

	// 构造测试变量
	variables := models.AlertVariables{
		MetricName:   alert.Metric.Name,
		ProductName:  "测试产品",
		CurrentValue: 100,
		ChangeValue:  5,
		RepoName:     "test/repo",
		Timestamp:    "2025-08-13 15:30:00",
	}

	var response gin.H
	if alert.AlertType == "speech" {
		// 替换变量生成测试文本
		testText := h.alertService.ReplaceVariables(alert.SpeechText, variables)
		response = gin.H{
			"type": "speech",
			"text": testText,
		}
	} else if alert.AlertType == "audio" {
		response = gin.H{
			"type":       "audio",
			"audio_file": alert.AudioFile,
			"audio_type": alert.AudioType,
		}
	}

	c.JSON(http.StatusOK, response)
}

// UploadAudioFile 上传自定义音频文件
func (h *MetricAlertHandler) UploadAudioFile(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	// 获取上传的文件
	file, err := c.FormFile("audio")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No file uploaded"})
		return
	}

	// 检查文件类型
	allowedTypes := []string{".mp3", ".wav", ".ogg", ".m4a", ".aac"}
	ext := strings.ToLower(filepath.Ext(file.Filename))
	isAllowed := false
	for _, allowedType := range allowedTypes {
		if ext == allowedType {
			isAllowed = true
			break
		}
	}

	if !isAllowed {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Unsupported file type. Allowed types: mp3, wav, ogg, m4a, aac"})
		return
	}

	// 检查文件大小（限制为10MB）
	if file.Size > 10*1024*1024 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "File size too large. Maximum size is 10MB"})
		return
	}

	// 创建上传目录
	uploadDir := "uploads/audios"
	if err := os.MkdirAll(uploadDir, 0755); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create upload directory"})
		return
	}

	// 生成唯一文件名
	timestamp := time.Now().Unix()
	filename := fmt.Sprintf("%d_%d%s", userID.(uint), timestamp, ext)
	filepath := filepath.Join(uploadDir, filename)

	// 保存文件
	if err := c.SaveUploadedFile(file, filepath); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save file"})
		return
	}

	// 返回文件路径
	c.JSON(http.StatusOK, gin.H{
		"message":   "File uploaded successfully",
		"file_path": "/" + filepath,
		"filename":  filename,
	})
}
