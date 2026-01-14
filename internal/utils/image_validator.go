package utils

import (
	"errors"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
)

const (
	// MaxImageSize 最大图片大小 5MB
	MaxImageSize = 5 * 1024 * 1024
)

// AllowedImageFormats 允许的图片格式
var AllowedImageFormats = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/webp": true,
}

// AllowedImageExtensions 允许的图片扩展名
var AllowedImageExtensions = map[string]bool{
	".jpg":  true,
	".jpeg": true,
	".png":  true,
	".webp": true,
}

// ImageValidationResult 图片验证结果
type ImageValidationResult struct {
	Valid    bool
	Error    string
	MimeType string
}

// ValidateImageFile 验证上传的图片文件
// Feature: dashboard-background-image, Property 3: Image Format Validation
// Feature: dashboard-background-image, Property 4: Image Size Validation
func ValidateImageFile(file *multipart.FileHeader) *ImageValidationResult {
	// 验证文件大小
	if file.Size > MaxImageSize {
		return &ImageValidationResult{
			Valid: false,
			Error: "图片大小不能超过 5MB",
		}
	}

	// 验证文件扩展名
	ext := strings.ToLower(filepath.Ext(file.Filename))
	if !AllowedImageExtensions[ext] {
		return &ImageValidationResult{
			Valid: false,
			Error: "仅支持 JPEG、PNG、WebP 格式的图片",
		}
	}

	// 打开文件读取MIME类型
	f, err := file.Open()
	if err != nil {
		return &ImageValidationResult{
			Valid: false,
			Error: "无法读取文件",
		}
	}
	defer f.Close()

	// 读取文件头部来检测MIME类型
	buffer := make([]byte, 512)
	_, err = f.Read(buffer)
	if err != nil {
		return &ImageValidationResult{
			Valid: false,
			Error: "无法读取文件内容",
		}
	}

	mimeType := http.DetectContentType(buffer)

	// 验证MIME类型
	if !AllowedImageFormats[mimeType] {
		return &ImageValidationResult{
			Valid:    false,
			Error:    "不支持的图片格式，仅支持 JPEG、PNG、WebP",
			MimeType: mimeType,
		}
	}

	return &ImageValidationResult{
		Valid:    true,
		MimeType: mimeType,
	}
}

// ValidateImageFormat 验证图片格式（仅MIME类型）
func ValidateImageFormat(mimeType string) bool {
	return AllowedImageFormats[mimeType]
}

// ValidateImageSize 验证图片大小
func ValidateImageSize(size int64) bool {
	return size <= MaxImageSize
}

// ValidateImageURL 验证图片URL格式
// Feature: dashboard-background-image, Property 5: URL Format Validation
func ValidateImageURL(url string) error {
	if url == "" {
		return nil // 空URL有效
	}

	// 检查URL协议
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return errors.New("图片URL必须以 http:// 或 https:// 开头")
	}

	// 检查URL长度
	if len(url) > 2048 {
		return errors.New("图片URL过长")
	}

	// 检查是否包含危险字符
	dangerousPatterns := []string{"javascript:", "data:", "vbscript:"}
	lowerURL := strings.ToLower(url)
	for _, pattern := range dangerousPatterns {
		if strings.Contains(lowerURL, pattern) {
			return errors.New("图片URL包含不安全的内容")
		}
	}

	return nil
}

// GetImageExtension 根据MIME类型获取文件扩展名
func GetImageExtension(mimeType string) string {
	switch mimeType {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	default:
		return ".jpg"
	}
}
