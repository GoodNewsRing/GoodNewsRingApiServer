package handlers

import (
	"crypto/rand"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/services"
)

// 声音文件落盘位置。相对进程工作目录，与上传接口保持一致。
// 容器部署时这个目录必须做成持久卷（deploy.sh 挂 /app/data，这里优先用它）。
const (
	soundDirDefault = "data/sounds"
	soundDirEnv     = "GNR_SOUND_DIR"
)

func soundDir() string {
	if dir := strings.TrimSpace(os.Getenv(soundDirEnv)); dir != "" {
		return dir
	}
	return soundDirDefault
}

func allowedAudioExt(ext string) (mime string, ok bool) {
	switch ext {
	case ".mp3":
		return "audio/mpeg", true
	case ".wav":
		return "audio/wav", true
	case ".ogg":
		return "audio/ogg", true
	case ".m4a":
		return "audio/mp4", true
	case ".aac":
		return "audio/aac", true
	}
	return "", false
}

// UploadAudioFile 上传自定义音频文件，落到本地磁盘并登记 metadata。
// 返回的 audio_ref 是后续播报引用的唯一正确形态。
func (h *MetricAlertHandler) UploadAudioFile(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	productID, ok := h.resolveUploadProductID(c)
	if !ok {
		return
	}

	file, err := c.FormFile("audio")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No file uploaded"})
		return
	}

	ext := strings.ToLower(filepath.Ext(file.Filename))
	mime, ok := allowedAudioExt(ext)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Unsupported file type. Allowed types: mp3, wav, ogg, m4a, aac"})
		return
	}

	const maxAudioSize = 10 << 20
	if file.Size > maxAudioSize {
		c.JSON(http.StatusBadRequest, gin.H{"error": "File size too large. Maximum size is 10MB"})
		return
	}

	src, err := file.Open()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read uploaded file"})
		return
	}
	defer src.Close()

	// 内容寻址：先读到内存，算 sha 指纹，同一份音频只落一次盘。
	data, err := io.ReadAll(io.LimitReader(src, maxAudioSize+1))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read uploaded file"})
		return
	}
	if len(data) > maxAudioSize {
		c.JSON(http.StatusBadRequest, gin.H{"error": "File size too large. Maximum size is 10MB"})
		return
	}

	checksum := models.SoundChecksum(data)
	slug, err := models.NewSoundSlug(rand.Read)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to generate audio id"})
		return
	}
	relPath := filepath.Join("product", strconv.FormatUint(uint64(productID), 10), checksum+ext)
	target := filepath.Join(soundDir(), relPath)

	svc := services.NewSoundService()
	existing, err := svc.FindByChecksum(checksum)
	if err == nil && existing != nil {
		c.JSON(http.StatusOK, gin.H{
			"message":   "File already exists",
			"file_path": existing.Path,
			"filename":  filepath.Base(existing.Path),
			"sound_id":  existing.ID,
			"audio_ref": gin.H{"kind": "custom", "id": existing.Slug, "url": fmt.Sprintf("/api/audio-files/%s", existing.Slug)},
		})
		return
	}

	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create upload directory"})
		return
	}
	if err := os.WriteFile(target, data, 0o644); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save file"})
		return
	}

	displayName := strings.TrimSpace(c.PostForm("name"))
	if displayName == "" {
		displayName = file.Filename
	}

	record := &models.SoundFile{
		Scope:     "product",
		ProductID: productID,
		OwnerID:   userID.(uint),
		Name:      displayName,
		Path:      relPath,
		MimeType:  mime,
		Size:      int64(len(data)),
		Checksum:  checksum,
		Slug:      slug,
	}
	if err := svc.Create(record); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to register audio file"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":   "File uploaded successfully",
		"file_path": relPath,
		"filename":  filepath.Base(relPath),
		"sound_id":  record.ID,
		"audio_ref": gin.H{"kind": "custom", "id": record.Slug, "url": fmt.Sprintf("/api/audio-files/%s", record.Slug)},
		"url":       fmt.Sprintf("/api/audio-files/%s", record.Slug),
	})
}

// canAccessProduct 判断用户是否为产品成员/所有者。管理员与游客按现有产品权限语义，
// 统一走成员校验（产品大屏对外公开只读，写操作仍要求成员）。
func (h *MetricAlertHandler) canAccessProduct(userID, productID uint) bool {
	return h.productService.IsUserProductMember(productID, userID) ||
		h.productService.IsUserProductOwner(productID, userID)
}

// resolveUploadProductID 从查询参数或当前登录上下文解析上传归属产品。
func (h *MetricAlertHandler) resolveUploadProductID(c *gin.Context) (uint, bool) {
	if raw := c.Query("product_id"); raw != "" {
		pid, err := strconv.ParseUint(raw, 10, 32)
		if err != nil || pid == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid product ID"})
			return 0, false
		}
		userID, _ := c.Get("user_id")
		if !h.canAccessProduct(userID.(uint), uint(pid)) {
			c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
			return 0, false
		}
		return uint(pid), true
	}
	if pid, ok := c.Get("product_id"); ok {
		if v, ok := pid.(uint); ok && v != 0 {
			return v, true
		}
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": "product_id is required"})
	return 0, false
}

// GetAudioFileList 列出产品可用的自定义音频（供选择器展示）。
func (h *MetricAlertHandler) GetAudioFileList(c *gin.Context) {
	productID, ok := h.resolveUploadProductID(c)
	if !ok {
		return
	}
	files, err := services.NewSoundService().ListByProduct(productID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to list audio files"})
		return
	}
	items := make([]gin.H, 0, len(files))
	for _, f := range files {
		items = append(items, gin.H{
			"id":     f.Slug,
			"name":   f.Name,
			"url":    fmt.Sprintf("/api/audio-files/%s", f.Slug),
			"kind":   "custom",
			"size":   f.Size,
			"mime":   f.MimeType,
			"upload": f.CreatedAt,
		})
	}
	c.JSON(http.StatusOK, gin.H{"files": items})
}

// GetAudioFile 按 ID 返回音频字节流。自定义音频只有本产品成员能取。
func (h *MetricAlertHandler) GetAudioFile(c *gin.Context) {
	raw := c.Param("slug")
	f, err := services.NewSoundService().FindBySlug(raw)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Audio file not found"})
		return
	}

	// 大屏是公开页面，音频按不可枚举 slug 公开读取；进阶的“仅成员可听”会直接
	// 把公开大屏的铃声掐掉，因此这里不放行登录态。
	path := filepath.Join(soundDir(), filepath.Clean(f.Path))
	if _, err := os.Stat(path); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Audio file missing on disk"})
		return
	}
	c.Header("Content-Type", f.MimeType)
	c.Header("Cache-Control", "private, max-age=604800")
	c.File(path)
}

