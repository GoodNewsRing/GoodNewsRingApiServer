package utils

import (
	"bytes"
	"mime/multipart"
	"net/textproto"
	"strings"
	"testing"
)

// buildFileHeader 构造指定文件名与内容的内存 multipart 文件头
func buildFileHeader(t *testing.T, filename string, content []byte, contentType string) *multipart.FileHeader {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)

	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", `form-data; name="file"; filename="`+filename+`"`)
	if contentType != "" {
		header.Set("Content-Type", contentType)
	}
	part, err := writer.CreatePart(header)
	if err != nil {
		t.Fatalf("创建 multipart 部分失败: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("写入内容失败: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("关闭 writer 失败: %v", err)
	}

	reader := multipart.NewReader(&buf, writer.Boundary())
	form, err := reader.ReadForm(10 << 20)
	if err != nil {
		t.Fatalf("解析 multipart 失败: %v", err)
	}
	files := form.File["file"]
	if len(files) != 1 {
		t.Fatalf("期望 1 个文件，得到 %d", len(files))
	}
	return files[0]
}

// 常见图片文件头
var (
	jpegMagic = append([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 0x4A, 0x46, 0x49, 0x46}, bytes.Repeat([]byte{0}, 502)...)
	pngMagic  = append([]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, bytes.Repeat([]byte{0}, 504)...)
	webpMagic = append([]byte("RIFF\x00\x00\x00\x00WEBPVP8 "), bytes.Repeat([]byte{0}, 492)...)
	textMagic = []byte("this is plain text content, not an image at all")
)

// TestValidateImageFileValid 校验合法图片文件
func TestValidateImageFileValid(t *testing.T) {
	cases := []struct {
		name     string
		filename string
		content  []byte
		expected string
	}{
		{"JPEG 大写扩展名", "photo.JPG", jpegMagic, "image/jpeg"},
		{"PNG", "image.png", pngMagic, "image/png"},
		{"WebP", "image.webp", webpMagic, "image/webp"},
		{"JPEG 扩展名为 jpeg", "image.jpeg", jpegMagic, "image/jpeg"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			header := buildFileHeader(t, tc.filename, tc.content, "")
			result := ValidateImageFile(header)
			if !result.Valid {
				t.Errorf("合法图片应通过验证，得到错误: %s", result.Error)
			}
			if result.MimeType != tc.expected {
				t.Errorf("MIME 类型 = %s, 期望 %s", result.MimeType, tc.expected)
			}
		})
	}
}

// TestValidateImageFileTooLarge 校验超出大小限制
func TestValidateImageFileTooLarge(t *testing.T) {
	header := buildFileHeader(t, "big.png", pngMagic, "")
	header.Size = MaxImageSize + 1
	result := ValidateImageFile(header)
	if result.Valid {
		t.Errorf("超出大小限制的图片应被拒绝")
	}
	if !strings.Contains(result.Error, "5MB") {
		t.Errorf("错误信息应包含大小限制，得到 %s", result.Error)
	}
}

// TestValidateImageFileInvalidExtension 校验非法扩展名
func TestValidateImageFileInvalidExtension(t *testing.T) {
	cases := []string{"image.gif", "image.bmp", "image.svg", "noext", "image.txt"}
	for _, filename := range cases {
		t.Run(filename, func(t *testing.T) {
			header := buildFileHeader(t, filename, pngMagic, "")
			// 部分文件名没有扩展名，给一个较小内容确保大小通过
			result := ValidateImageFile(header)
			if result.Valid {
				t.Errorf("扩展名 %s 应被拒绝", filename)
			}
			if !strings.Contains(result.Error, "仅支持") {
				t.Errorf("错误信息应提示支持的格式，得到 %s", result.Error)
			}
		})
	}
}

// TestValidateImageFileInvalidMime 校验扩展名合法但实际内容不是图片
func TestValidateImageFileInvalidMime(t *testing.T) {
	header := buildFileHeader(t, "fake.png", textMagic, "image/png")
	result := ValidateImageFile(header)
	if result.Valid {
		t.Errorf("文本内容伪装成 png 应被拒绝")
	}
	if result.MimeType == "" {
		t.Errorf("应返回检测到的 MIME 类型")
	}
	if !strings.Contains(result.Error, "不支持的图片格式") {
		t.Errorf("错误信息应提示格式不支持，得到 %s", result.Error)
	}
}

// TestValidateImageFileOpenError 校验无法打开文件的分支
func TestValidateImageFileOpenError(t *testing.T) {
	// 构造一个已关闭的 multipart 表单，其文件头无法再打开
	header := buildFileHeader(t, "image.png", pngMagic, "")
	// 通过修改内部临时文件路径模拟打开失败不可行，改为直接构造零值文件头
	broken := &multipart.FileHeader{Filename: "image.png", Size: 100}
	// multipart.FileHeader 零值 Open 会因缺少临时文件而失败
	result := ValidateImageFile(broken)
	if result.Valid {
		t.Errorf("无法打开的文件应被拒绝")
	}
	if result.Error != "无法读取文件" {
		t.Errorf("错误信息应为无法读取文件，得到 %s", result.Error)
	}
	_ = header
}

// TestValidateImageFileEmpty 校验空文件内容
func TestValidateImageFileEmpty(t *testing.T) {
	header := buildFileHeader(t, "empty.png", []byte{}, "")
	result := ValidateImageFile(header)
	// 空文件不会命中大小和扩展名分支，读取头部会得到 EOF
	if result.Valid {
		t.Errorf("空文件应被拒绝")
	}
	if result.Error != "无法读取文件内容" {
		t.Errorf("错误信息应为无法读取文件内容，得到 %s", result.Error)
	}
}

// TestValidateImageURLBranches 覆盖 URL 校验的剩余分支
func TestValidateImageURLBranches(t *testing.T) {
	// 超长 URL
	longURL := "https://example.com/" + strings.Repeat("a", 2048)
	if err := ValidateImageURL(longURL); err == nil || !strings.Contains(err.Error(), "过长") {
		t.Errorf("超长 URL 应返回过长错误，得到 %v", err)
	}

	// 非 HTTP 协议由协议检查先拦截（大小写敏感，这是预期行为）
	for _, u := range []string{
		"JavaScript:alert(1)",
		"DATA:image/png;base64,abc",
		"VBScript:msgbox(1)",
	} {
		if err := ValidateImageURL(u); err == nil || !strings.Contains(err.Error(), "http://") {
			t.Errorf("URL %q 应返回协议错误，得到 %v", u, err)
		}
	}

	// 嵌套在 HTTP URL 中的危险协议会被内容检查拦截（内部转小写）
	for _, u := range []string{
		"https://example.com/path?x=javascript:alert(1)",
		"https://example.com/data:image/png",
		"https://example.com/VBSCRIPT:msgbox(1)",
	} {
		if err := ValidateImageURL(u); err == nil || !strings.Contains(err.Error(), "不安全") {
			t.Errorf("URL %q 应返回不安全错误，得到 %v", u, err)
		}
	}

	// 合法 HTTPS
	if err := ValidateImageURL("https://cdn.example.com/img.png"); err != nil {
		t.Errorf("合法 URL 不应报错，得到 %v", err)
	}
}

// TestImageValidatorConstants 校验常量与允许集合
func TestImageValidatorConstants(t *testing.T) {
	if MaxImageSize != 5*1024*1024 {
		t.Errorf("MaxImageSize 应为 5MB，得到 %d", MaxImageSize)
	}
	for _, format := range []string{"image/jpeg", "image/png", "image/webp"} {
		if !AllowedImageFormats[format] {
			t.Errorf("应为允许的格式: %s", format)
		}
	}
	for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp"} {
		if !AllowedImageExtensions[ext] {
			t.Errorf("应为允许的扩展名: %s", ext)
		}
	}
}
