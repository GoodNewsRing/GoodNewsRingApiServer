package services

import (
	"errors"
	"strconv"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// SoundService 管理本地音频文件元数据（sound_files 表）。
// 文件本体在磁盘上，表里只存归属、路径、指纹。
type SoundService struct{}

// NewSoundService 创建音频文件服务
func NewSoundService() *SoundService {
	return &SoundService{}
}

// Create 登记一条音频文件元数据
func (s *SoundService) Create(file *models.SoundFile) error {
	if file == nil {
		return errors.New("empty sound file")
	}
	if file.Path == "" {
		return errors.New("sound file path required")
	}
	return database.DB.Create(file).Error
}

// FindByChecksum 按内容指纹查找已存在的同一份音频（实现去重）
func (s *SoundService) FindByChecksum(checksum string) (*models.SoundFile, error) {
	if checksum == "" {
		return nil, nil
	}
	var file models.SoundFile
	err := database.DB.Where("checksum = ?", checksum).First(&file).Error
	if err != nil {
		return nil, err
	}
	return &file, nil
}

// FindByID 按字符串 ID 查音频文件（同时支持 builtin:xxx 的内置音效）
func (s *SoundService) FindByID(rawID string) (*models.SoundFile, error) {
	if rawID == "" {
		return nil, errors.New("empty sound id")
	}
	// 内置音效是前端合成，没有文件；这里返回 not found，让调用方回落到内置目录
	if len(rawID) >= 8 && rawID[:8] == models.BuiltinSoundPrefix {
		return nil, errors.New("builtin sound has no file")
	}
	id, err := strconv.ParseUint(rawID, 10, 32)
	if err != nil || id == 0 {
		return nil, errors.New("invalid sound id")
	}
	var file models.SoundFile
	if err := database.DB.First(&file, uint(id)).Error; err != nil {
		return nil, err
	}
	return &file, nil
}

// FindBySlug 按公开读取标识查找音频文件
func (s *SoundService) FindBySlug(slug string) (*models.SoundFile, error) {
	if slug == "" {
		return nil, errors.New("empty sound slug")
	}
	var file models.SoundFile
	if err := database.DB.Where("slug = ?", slug).First(&file).Error; err != nil {
		return nil, err
	}
	return &file, nil
}

// ListByProduct 列出某产品可用的自定义音频
func (s *SoundService) ListByProduct(productID uint) ([]models.SoundFile, error) {
	var files []models.SoundFile
	err := database.DB.Where("scope = ? AND product_id = ?", "product", productID).
		Order("created_at DESC").
		Find(&files).Error
	return files, err
}
