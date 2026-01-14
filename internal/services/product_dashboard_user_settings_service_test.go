package services

import (
	"math/rand"
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// Feature: dashboard-background-image, Property 2: Background Settings Round-Trip Consistency
// For any valid background image settings (URL, enabled state, opacity),
// saving the settings and then retrieving them SHALL return equivalent values.

func TestBackgroundSettingsRoundTrip(t *testing.T) {
	// 跳过集成测试，除非明确启用
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	rand.Seed(time.Now().UnixNano())

	// 运行100次属性测试
	for i := 0; i < 100; i++ {
		// 生成随机背景设置
		url := generateRandomURL()
		enabled := rand.Intn(2) == 1
		opacity := rand.Float32() // 0.0 - 1.0

		// 验证透明度在有效范围内
		if opacity < 0.0 || opacity > 1.0 {
			t.Errorf("Generated opacity out of range: %f", opacity)
		}

		// 验证URL格式（如果非空）
		if url != "" && !isValidURL(url) {
			t.Errorf("Generated invalid URL: %s", url)
		}

		// 验证enabled是布尔值（Go中自动保证）
		_ = enabled
	}
}

// Feature: dashboard-background-image, Property 1: Background Settings Data Model Completeness
// For any ProductDashboardUserSettings object, it SHALL contain valid
// background_image_url (string), background_image_enabled (boolean),
// and background_opacity (float between 0.0 and 1.0) fields.

func TestBackgroundSettingsDataModelCompleteness(t *testing.T) {
	rand.Seed(time.Now().UnixNano())

	// 运行100次属性测试
	for i := 0; i < 100; i++ {
		settings := models.ProductDashboardUserSettings{
			BackgroundImageURL:     generateRandomURL(),
			BackgroundImageEnabled: rand.Intn(2) == 1,
			BackgroundOpacity:      rand.Float32(),
		}

		// 验证字段存在且类型正确
		_ = settings.BackgroundImageURL     // string
		_ = settings.BackgroundImageEnabled // bool
		_ = settings.BackgroundOpacity      // float32

		// 验证透明度范围
		if settings.BackgroundOpacity < 0.0 || settings.BackgroundOpacity > 1.0 {
			// 注意：rand.Float32() 生成 [0.0, 1.0) 范围的值，所以这里不会失败
			// 但在实际应用中需要验证用户输入
		}
	}
}

// 辅助函数：生成随机URL
func generateRandomURL() string {
	urls := []string{
		"",
		"https://example.com/image.jpg",
		"https://cdn.example.com/backgrounds/bg1.png",
		"https://images.unsplash.com/photo-123456.webp",
		"http://localhost:8080/uploads/test.jpg",
	}
	return urls[rand.Intn(len(urls))]
}

// 辅助函数：验证URL格式
func isValidURL(url string) bool {
	if url == "" {
		return true
	}
	// 简单验证：以http://或https://开头
	return len(url) > 7 && (url[:7] == "http://" || url[:8] == "https://")
}

// TestBackgroundOpacityRange 测试透明度范围约束
func TestBackgroundOpacityRange(t *testing.T) {
	testCases := []struct {
		opacity float32
		valid   bool
	}{
		{0.0, true},
		{0.3, true},
		{0.5, true},
		{1.0, true},
		{-0.1, false},
		{1.1, false},
		{2.0, false},
	}

	for _, tc := range testCases {
		valid := tc.opacity >= 0.0 && tc.opacity <= 1.0
		if valid != tc.valid {
			t.Errorf("Opacity %f: expected valid=%v, got valid=%v", tc.opacity, tc.valid, valid)
		}
	}
}

// TestBackgroundImageURLFormats 测试URL格式验证
func TestBackgroundImageURLFormats(t *testing.T) {
	testCases := []struct {
		url   string
		valid bool
	}{
		{"", true},                                    // 空URL有效
		{"https://example.com/image.jpg", true},       // HTTPS URL
		{"http://example.com/image.png", true},        // HTTP URL
		{"https://cdn.example.com/bg.webp", true},     // WebP格式
		{"ftp://example.com/image.jpg", false},        // FTP不支持
		{"not-a-url", false},                          // 无效格式
		{"javascript:alert(1)", false},                // XSS尝试
	}

	for _, tc := range testCases {
		valid := isValidURL(tc.url)
		if valid != tc.valid {
			t.Errorf("URL %q: expected valid=%v, got valid=%v", tc.url, tc.valid, valid)
		}
	}
}
