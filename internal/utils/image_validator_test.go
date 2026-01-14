package utils

import (
	"math/rand"
	"testing"
	"time"
)

// Feature: dashboard-background-image, Property 3: Image Format Validation
// For any file with a MIME type, the Image_Validator SHALL accept only files
// with types in ['image/jpeg', 'image/png', 'image/webp'] and reject all others.

func TestImageFormatValidation(t *testing.T) {
	rand.Seed(time.Now().UnixNano())

	// 允许的格式
	allowedFormats := []string{"image/jpeg", "image/png", "image/webp"}

	// 不允许的格式
	disallowedFormats := []string{
		"image/gif",
		"image/bmp",
		"image/tiff",
		"image/svg+xml",
		"application/pdf",
		"text/plain",
		"application/octet-stream",
		"video/mp4",
		"audio/mpeg",
	}

	// 运行100次属性测试
	for i := 0; i < 100; i++ {
		// 测试允许的格式
		for _, format := range allowedFormats {
			if !ValidateImageFormat(format) {
				t.Errorf("Format %s should be allowed but was rejected", format)
			}
		}

		// 测试不允许的格式
		for _, format := range disallowedFormats {
			if ValidateImageFormat(format) {
				t.Errorf("Format %s should be rejected but was allowed", format)
			}
		}

		// 随机生成一些格式进行测试
		randomFormat := generateRandomMimeType()
		result := ValidateImageFormat(randomFormat)
		expected := isAllowedFormat(randomFormat)
		if result != expected {
			t.Errorf("Format %s: expected %v, got %v", randomFormat, expected, result)
		}
	}
}

// Feature: dashboard-background-image, Property 4: Image Size Validation
// For any file, the Image_Validator SHALL accept files with size ≤ 5MB
// and reject files with size > 5MB.

func TestImageSizeValidation(t *testing.T) {
	rand.Seed(time.Now().UnixNano())

	// 边界测试用例
	testCases := []struct {
		size  int64
		valid bool
	}{
		{0, true},                      // 空文件
		{1024, true},                   // 1KB
		{1024 * 1024, true},            // 1MB
		{5 * 1024 * 1024, true},        // 5MB (边界)
		{5*1024*1024 + 1, false},       // 5MB + 1 byte
		{6 * 1024 * 1024, false},       // 6MB
		{10 * 1024 * 1024, false},      // 10MB
		{100 * 1024 * 1024, false},     // 100MB
	}

	for _, tc := range testCases {
		result := ValidateImageSize(tc.size)
		if result != tc.valid {
			t.Errorf("Size %d: expected valid=%v, got valid=%v", tc.size, tc.valid, result)
		}
	}

	// 运行100次随机大小测试
	for i := 0; i < 100; i++ {
		// 生成随机大小 (0 - 20MB)
		size := rand.Int63n(20 * 1024 * 1024)
		result := ValidateImageSize(size)
		expected := size <= MaxImageSize

		if result != expected {
			t.Errorf("Size %d: expected valid=%v, got valid=%v", size, expected, result)
		}
	}
}

// Feature: dashboard-background-image, Property 5: URL Format Validation
// For any string input, the Image_Validator SHALL accept only strings that
// match a valid HTTP/HTTPS URL pattern and reject invalid URL formats.

func TestURLFormatValidation(t *testing.T) {
	rand.Seed(time.Now().UnixNano())

	// 有效的URL
	validURLs := []string{
		"",
		"https://example.com/image.jpg",
		"http://example.com/image.png",
		"https://cdn.example.com/path/to/image.webp",
		"https://images.unsplash.com/photo-123456789",
		"http://localhost:8080/uploads/test.jpg",
		"https://192.168.1.1/image.png",
	}

	// 无效的URL
	invalidURLs := []string{
		"ftp://example.com/image.jpg",
		"file:///path/to/image.jpg",
		"javascript:alert(1)",
		"data:image/png;base64,abc123",
		"vbscript:msgbox(1)",
		"not-a-url",
		"example.com/image.jpg",
		"/path/to/image.jpg",
	}

	// 测试有效URL
	for _, url := range validURLs {
		err := ValidateImageURL(url)
		if err != nil {
			t.Errorf("URL %q should be valid but got error: %v", url, err)
		}
	}

	// 测试无效URL
	for _, url := range invalidURLs {
		err := ValidateImageURL(url)
		if err == nil {
			t.Errorf("URL %q should be invalid but was accepted", url)
		}
	}

	// 运行100次随机URL测试
	for i := 0; i < 100; i++ {
		url := generateRandomURL()
		err := ValidateImageURL(url)

		// 验证结果是否符合预期
		if url == "" {
			if err != nil {
				t.Errorf("Empty URL should be valid but got error: %v", err)
			}
		} else if hasValidProtocol(url) && !containsDangerousPattern(url) {
			if err != nil {
				t.Errorf("URL %q should be valid but got error: %v", url, err)
			}
		}
	}
}

// 辅助函数

func generateRandomMimeType() string {
	mimeTypes := []string{
		"image/jpeg",
		"image/png",
		"image/webp",
		"image/gif",
		"image/bmp",
		"application/pdf",
		"text/plain",
		"video/mp4",
	}
	return mimeTypes[rand.Intn(len(mimeTypes))]
}

func isAllowedFormat(mimeType string) bool {
	return mimeType == "image/jpeg" || mimeType == "image/png" || mimeType == "image/webp"
}

func generateRandomURL() string {
	urls := []string{
		"",
		"https://example.com/image.jpg",
		"http://example.com/image.png",
		"ftp://example.com/file.txt",
		"javascript:alert(1)",
		"not-a-url",
		"https://cdn.example.com/bg.webp",
	}
	return urls[rand.Intn(len(urls))]
}

func hasValidProtocol(url string) bool {
	return len(url) >= 7 && (url[:7] == "http://" || (len(url) >= 8 && url[:8] == "https://"))
}

func containsDangerousPattern(url string) bool {
	dangerous := []string{"javascript:", "data:", "vbscript:"}
	for _, pattern := range dangerous {
		if len(url) >= len(pattern) {
			for i := 0; i <= len(url)-len(pattern); i++ {
				if url[i:i+len(pattern)] == pattern {
					return true
				}
			}
		}
	}
	return false
}

// TestImageExtensionMapping 测试MIME类型到扩展名的映射
func TestImageExtensionMapping(t *testing.T) {
	testCases := []struct {
		mimeType string
		expected string
	}{
		{"image/jpeg", ".jpg"},
		{"image/png", ".png"},
		{"image/webp", ".webp"},
		{"unknown/type", ".jpg"}, // 默认返回.jpg
	}

	for _, tc := range testCases {
		result := GetImageExtension(tc.mimeType)
		if result != tc.expected {
			t.Errorf("MimeType %s: expected %s, got %s", tc.mimeType, tc.expected, result)
		}
	}
}
