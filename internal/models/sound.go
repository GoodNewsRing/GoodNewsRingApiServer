package models

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
)

// SoundStore 内置音效标记。这 110 条音效没有现成音频文件，由前端用 Web Audio
// 现场合成（见 GoodNewsRingWebPage/src/utils/soundSynth.ts）。代码按 ID 稳定下发，
// 前端按 ID 播放；没有播放器时会退化成语音播报。
const BuiltinSoundPrefix = "builtin:"

// SoundFile 音频文件元数据。文件本体落在本地磁盘（SoundDir），数据库只留路径与
// 归属，避免把 Blob 塞进 MySQL。
type SoundFile struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	Scope     string         `json:"scope" gorm:"type:varchar(20);not null;index"` // builtin / product
	OwnerID   uint           `json:"owner_id" gorm:"index"`                        // 仅 product 自注册音效有值
	ProductID uint           `json:"product_id" gorm:"index"`                      // 所属产品；内置音效为 0
	Name      string         `json:"name" gorm:"type:varchar(255);not null"`
	Path      string         `json:"path" gorm:"type:varchar(500);not null"` // 相对 SoundDir 的路径
	MimeType  string         `json:"mime_type" gorm:"type:varchar(100)"`
	Size      int64          `json:"size"`
	Checksum  string         `json:"checksum" gorm:"type:varchar(64);index"` // content-addressed，相同内容只存一份
	Slug      string         `json:"slug" gorm:"type:varchar(64);unique"`    // 不可枚举的公开读取标识
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`
}

// TableName 指定表名
func (SoundFile) TableName() string {
	return "sound_files"
}

// AudioRef 是提醒配置与大屏事件里指向一个声音的引用。
//   - builtin:内置音效 ID
//   - custom:用户上传的文件 ID
//   - legacy:历史数据里的文件路径（尽量在读取时补成 custom）
type AudioRef struct {
	Kind string `json:"kind"` // builtin / custom / legacy
	ID   string `json:"id,omitempty"`
	URL  string `json:"url,omitempty"`
}

// IsEmpty 未配置任何声音
func (r AudioRef) IsEmpty() bool {
	switch r.Kind {
	case "builtin":
		return r.ID == ""
	case "custom":
		return r.ID == ""
	case "legacy":
		return r.URL == ""
	default:
		return true
	}
}

// LegacyAudioKind 旧数据里 AudioFile 字段的写法
const LegacyAudioKind = "legacy"

// NormalizeBuiltinAudioFile 把 /audios/xxx.mp3 折成内置音效 ID。其它写法原样返回。
func NormalizeBuiltinAudioFile(file string) string {
	const prefix = "/audios/"
	if strings.HasPrefix(file, prefix) {
		return BuiltinSoundPrefix + strings.TrimSuffix(strings.TrimPrefix(file, prefix), ".mp3")
	}
	return file
}

// NormalizeBuiltinSoundID 补全可能不完整的 ID。
func NormalizeBuiltinSoundID(id string) string {
	if strings.HasPrefix(id, BuiltinSoundPrefix) {
		return id
	}
	return BuiltinSoundPrefix + id
}

// NewSoundSlug 生成公开读取标识。32 字节随机数转 hex，保证不可枚举。
func NewSoundSlug(read func([]byte) (int, error)) (string, error) {
	buf := make([]byte, 32)
	if _, err := read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// SoundChecksum 计算内容指纹，用于去重落盘。
func SoundChecksum(data []byte) string {
	sum := md5.Sum(data)
	return hex.EncodeToString(sum[:])
}

// SortBuiltinAudios 让内置音效列表按 ID 稳定输出，避免每次请求顺序漂移。
func SortBuiltinAudios(audios []BuiltinAudio) []BuiltinAudio {
	sort.Slice(audios, func(i, j int) bool { return audios[i].ID < audios[j].ID })
	return audios
}

// NewBuiltinAudio 用内置音效路径构造 BuiltinAudio 条目。
func NewBuiltinAudio(id, name string) BuiltinAudio {
	return BuiltinAudio{
		ID:   id,
		Name: name,
		File: fmt.Sprintf("%s%s", BuiltinSoundPrefix, id),
	}
}
