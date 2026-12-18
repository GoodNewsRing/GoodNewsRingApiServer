package services

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// aiSettingSingletonID 平台级大模型配置固定存一行。
const aiSettingSingletonID = 1

// AISettingService 管理平台级 OpenAI 兼容大模型配置，并对内提供对话调用。
type AISettingService struct {
	client *http.Client
}

func NewAISettingService() *AISettingService {
	return &AISettingService{
		client: &http.Client{Timeout: 60 * time.Second},
	}
}

// GetSetting 读取平台级配置；不存在时返回一个未启用的空配置（不落库）。
func (s *AISettingService) GetSetting() (*models.AISetting, error) {
	var setting models.AISetting
	err := database.DB.Where("id = ?", aiSettingSingletonID).First(&setting).Error
	if err != nil {
		// 任何查询失败都按「未配置」处理：AI 是增强能力，不能因缺表阻塞主流程。
		return &models.AISetting{ID: aiSettingSingletonID}, nil
	}
	return &setting, nil
}

// AISettingUpdate 管理员提交的配置。APIKey 为空表示「保持原值」，
// 避免每次改模型都要求重新粘贴密钥。
type AISettingUpdate struct {
	Enabled           bool    `json:"enabled"`
	BaseURL           string  `json:"base_url"`
	Model             string  `json:"model"`
	APIKey            string  `json:"api_key"`
	Temperature       float64 `json:"temperature"`
	MaxTokens         int     `json:"max_tokens"`
	SystemExtraPrompt string  `json:"system_extra_prompt"`
	ClearAPIKey       bool    `json:"clear_api_key"`
}

// ValidateUpdate 校验配置字段，返回规范化后的值。
func ValidateAISettingUpdate(req *AISettingUpdate) error {
	req.BaseURL = strings.TrimSpace(req.BaseURL)
	req.Model = strings.TrimSpace(req.Model)
	if req.Enabled {
		if req.BaseURL == "" {
			return fmt.Errorf("启用 AI 前必须填写 Base URL")
		}
		if !strings.HasPrefix(req.BaseURL, "https://") && !strings.HasPrefix(req.BaseURL, "http://") {
			return fmt.Errorf("Base URL 必须以 http:// 或 https:// 开头")
		}
		if req.Model == "" {
			return fmt.Errorf("启用 AI 前必须填写模型名称")
		}
		// 允许本地部署，但禁止把密钥发往明文？http 常见于内网 vLLM/Ollama；
		// 只做提示不做强制，部署方自行承担。
	}
	if req.Temperature < 0 || req.Temperature > 2 {
		return fmt.Errorf("temperature 必须在 0~2 之间")
	}
	if req.MaxTokens <= 0 {
		req.MaxTokens = 800
	}
	if req.MaxTokens > 4096 {
		req.MaxTokens = 4096
	}
	return nil
}

// UpdateSetting 保存管理员提交的配置。密钥只存密文。
func (s *AISettingService) UpdateSetting(req AISettingUpdate, userID uint) (*models.AISetting, error) {
	if err := ValidateAISettingUpdate(&req); err != nil {
		return nil, err
	}

	setting, err := s.GetSetting()
	if err != nil {
		return nil, err
	}

	setting.Enabled = req.Enabled
	setting.BaseURL = strings.TrimRight(req.BaseURL, "/")
	setting.Model = req.Model
	setting.Temperature = req.Temperature
	setting.MaxTokens = req.MaxTokens
	setting.SystemExtraPrompt = req.SystemExtraPrompt
	setting.UpdatedBy = userID

	if req.ClearAPIKey {
		setting.APIKey = ""
	} else if strings.TrimSpace(req.APIKey) != "" {
		encrypted, err := EncryptSecret(strings.TrimSpace(req.APIKey))
		if err != nil {
			return nil, fmt.Errorf("加密 API Key 失败: %v", err)
		}
		setting.APIKey = encrypted
	}

	if req.Enabled && setting.APIKey == "" {
		return nil, fmt.Errorf("启用 AI 前必须填写 API Key")
	}

	if err := database.DB.Save(setting).Error; err != nil {
		return nil, fmt.Errorf("保存 AI 配置失败: %v", err)
	}
	return setting, nil
}

// PublicInfo 返回给普通用户的最小信息：只有启用状态与模型名。
// Base URL / 提示词 / 密钥属于平台机密，不对外。
func (s *AISettingService) PublicInfo() (enabled bool, model string) {
	setting, err := s.GetSetting()
	if err != nil || !setting.Enabled || setting.Model == "" {
		return false, ""
	}
	return true, setting.Model
}

// AIEnabled 表示平台是否配置了可用的 AI 助手。
func (s *AISettingService) AIEnabled() bool {
	enabled, _ := s.PublicInfo()
	return enabled
}

// chatMessage 是 OpenAI Chat Completions 的消息结构。
type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatCompletionRequest struct {
	Model          string          `json:"model"`
	Messages       []chatMessage   `json:"messages"`
	Temperature    float64         `json:"temperature"`
	MaxTokens      int             `json:"max_tokens"`
	Stream         bool            `json:"stream"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
}

// responseFormat 要求服务端输出严格 JSON。OpenAI 兼容服务支持程度不一，
// 不支持时服务端会返回 400，chatWithMeta 会去掉它再试一次。
type responseFormat struct {
	Type string `json:"type"`
}

// chatCompletionResponse 只取需要的最小字段。
type chatCompletionResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
	// Usage 是服务端回报的真实 token 用量（OpenAI 兼容）；部分服务不返回。
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

// TestConnection 用一条极短的请求验证配置（含未启用的配置）。不写库、不回显密钥。
func (s *AISettingService) TestConnection() (string, error) {
	setting, err := s.GetSetting()
	if err != nil {
		return "", err
	}
	if setting.BaseURL == "" || setting.Model == "" {
		return "", fmt.Errorf("请先填写 Base URL 与模型名称")
	}
	if setting.APIKey == "" {
		return "", fmt.Errorf("请先填写 API Key")
	}
	return s.chatWithMeta(ChatMeta{Kind: models.AIUsageTest}, []chatMessage{{Role: "user", Content: "请只回复：ok"}})
}

// Chat 调用平台配置的模型，返回 assistant 的文本回复。
// 密钥在内存中解密后仅用于本次请求，不写日志、不回显。
//
// 旧签名保留给摘要/记忆提炼等内部调用；需要归因（用户、会话、用途）时用 ChatWithMeta。
func (s *AISettingService) Chat(messages []chatMessage) (string, error) {
	return s.ChatWithMeta(ChatMeta{Kind: models.AIUsagePlan}, messages)
}

// ChatWithMeta 带归因的模型调用：重试、结构化输出与用量落库都由它统一处理。
func (s *AISettingService) ChatWithMeta(meta ChatMeta, messages []chatMessage) (string, error) {
	return s.chatWithMeta(meta, messages)
}

// chatWith 保留旧入口（测试与探活使用）：一次调用、不重试、不落用量。
func (s *AISettingService) chatWith(setting *models.AISetting, messages []chatMessage) (string, error) {
	text, _, _, err := s.callOnce(setting, messages, false)
	return text, err
}
