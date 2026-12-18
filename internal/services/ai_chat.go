package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net/http"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// ChatMeta 描述一次模型调用的用途与归属，决定重试策略与用量落库。
//
// 为什么把它做成参数而不是全局状态：同一个 AISettingService 会被 Plan、摘要、
// 记忆提炼、管理台连接测试共用，只有调用方知道这一次「是谁、为什么、要不要 JSON」。
type ChatMeta struct {
	Kind           models.AIUsageKind
	UserID         uint
	ConversationID uint
	// JSONMode 要求模型输出严格 JSON（服务端支持时用 response_format）。
	JSONMode bool
	// MaxAttempts 覆盖默认重试次数；0 表示使用默认值。
	MaxAttempts int
	// NoUsageLog 为 true 时不落用量（仅用于单元测试或极短探活）。
	NoUsageLog bool
}

// retryBackoffBase 是重试的基础间隔。丢成变量是为了测试能设成 0，避免用例变慢。
var retryBackoffBase = 400 * time.Millisecond

// aiRetryable 判断一次失败是否值得重试：限流与 5xx 是瞬时故障，鉴权/参数错误重试没有意义。
func aiRetryable(status int, err error) bool {
	if status == http.StatusTooManyRequests || status >= 500 {
		return true
	}
	if status == 0 && err != nil {
		// 网络层错误（连接被拒、超时、DNS）：值得再试一次。
		return true
	}
	return false
}

// chatWithMeta 是 ChatWithMeta 的实现体：调用、重试、用量落库都在这里。
func (s *AISettingService) chatWithMeta(meta ChatMeta, messages []chatMessage) (string, error) {
	if meta.Kind == "" {
		meta.Kind = models.AIUsagePlan
	}
	setting, err := s.GetSetting()
	if err != nil {
		return "", err
	}
	if !setting.Enabled {
		return "", fmt.Errorf("AI 助手未启用")
	}
	if setting.APIKey == "" {
		return "", fmt.Errorf("AI 助手未配置 API Key")
	}

	maxAttempts := meta.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 3
	}
	start := time.Now()
	var lastErr error
	jsonMode := meta.JSONMode
	for attempt := 1; attempt <= maxAttempts; attempt++ {
			text, status, usage, err := s.callOnce(setting, messages, jsonMode)
		if err == nil {
			s.logUsage(meta, setting.Model, attempt, start, text, usage, nil)
			return text, nil
		}
		lastErr = err

		// 部分兼容服务不支持 response_format：第一次 400 时去掉它再试一次，
		// 而不是把这个「可选能力」变成硬依赖。
		if jsonMode && status == http.StatusBadRequest {
			jsonMode = false
			continue
		}

		if attempt == maxAttempts || !aiRetryable(status, err) {
			break
		}
		// 指数退避 + 100ms 内抖动，避免同一时刻的重试一起打回去。
		backoff := retryBackoffBase * time.Duration(1<<(attempt-1))
		if backoff > 0 {
			time.Sleep(backoff + time.Duration(rand.Int63n(int64(100*time.Millisecond))))
		}
	}
	s.logUsage(meta, setting.Model, maxAttempts, start, "", nil, lastErr)
	return "", lastErr
}

// callOnce 发起一次请求；返回文本、HTTP 状态码与错误。
//
// 返回状态码而不是把错误包装成字符串，是为了让重试逻辑区分「限流/5xx（可重试）」
// 与「鉴权/参数错误（重试无用）」。
func (s *AISettingService) callOnce(setting *models.AISetting, messages []chatMessage, jsonMode bool) (string, int, *chatUsage, error) {
	plainKey, err := DecryptSecret(setting.APIKey)
	if err != nil {
		return "", 0, nil, fmt.Errorf("解密 API Key 失败（JWT_SECRET 可能已变更）")
	}

	body := chatCompletionRequest{
		Model:       setting.Model,
		Messages:    messages,
		Temperature: setting.Temperature,
		MaxTokens:   setting.MaxTokens,
	}
	if jsonMode {
		body.ResponseFormat = &responseFormat{Type: "json_object"}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return "", 0, nil, err
	}

	endpoint := strings.TrimRight(setting.BaseURL, "/") + "/chat/completions"
	req, err := http.NewRequest(http.MethodPost, endpoint, bytesReader(payload))
	if err != nil {
		return "", 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+plainKey)

	resp, err := s.client.Do(req)
	if err != nil {
		return "", 0, nil, fmt.Errorf("请求大模型服务失败: %v", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", resp.StatusCode, nil, err
	}

	var parsed chatCompletionResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", resp.StatusCode, nil, fmt.Errorf("大模型服务返回格式异常（HTTP %d）", resp.StatusCode)
	}
	if parsed.Error != nil {
		return "", resp.StatusCode, nil, fmt.Errorf("大模型服务错误: %s", parsed.Error.Message)
	}
	if resp.StatusCode != http.StatusOK {
		// 把响应体摘要带上：常见是「模型不存在」「余额不足」，管理员看到就知道改哪里。
		hint := strings.TrimSpace(string(raw))
		if len(hint) > 200 {
			hint = hint[:200] + "…"
		}
		return "", resp.StatusCode, nil, fmt.Errorf("大模型服务返回 HTTP %d: %s", resp.StatusCode, hint)
	}
	if len(parsed.Choices) == 0 {
		return "", resp.StatusCode, nil, fmt.Errorf("大模型服务没有返回内容")
	}
	var usage *chatUsage
	if parsed.Usage != nil {
		usage = &chatUsage{
			PromptTokens:     parsed.Usage.PromptTokens,
			CompletionTokens: parsed.Usage.CompletionTokens,
			TotalTokens:      parsed.Usage.TotalTokens,
		}
	}
	return parsed.Choices[0].Message.Content, resp.StatusCode, usage, nil
}

// logUsage 把一次调用落库。失败只打日志，不影响业务：
// 用量统计是观测能力，不能因为它让一次成功的对话返回错误。
func (s *AISettingService) logUsage(meta ChatMeta, model string, attempts int, start time.Time, text string, usage *chatUsage, callErr error) {
	if meta.NoUsageLog {
		return
	}
	row := models.AIUsageLog{
		Kind:           meta.Kind,
		UserID:         meta.UserID,
		ConversationID: meta.ConversationID,
		Model:          model,
		Attempts:       attempts,
		LatencyMs:      time.Since(start).Milliseconds(),
		OK:             callErr == nil,
	}
	if callErr != nil {
		msg := callErr.Error()
		if len([]rune(msg)) > 300 {
			msg = string([]rune(msg)[:300]) + "…"
		}
		row.ErrorMessage = msg
	}
	// 优先用服务端回报的真实 usage；部分兼容服务不返回，则退回字符估算。
	// 估算口径在 UI 里标注「估算」，不当作计费依据。
	if usage != nil {
		row.PromptTokens = usage.PromptTokens
		row.CompletionTokens = usage.CompletionTokens
		row.TotalTokens = usage.TotalTokens
	} else if text != "" {
		row.CompletionTokens = estimateTokens(text)
		row.TotalTokens = row.CompletionTokens
	}
	if database.DB != nil {
		if err := database.DB.Create(&row).Error; err != nil {
			log.Printf("[AI] 用量落库失败: %v", err)
		}
	}
}

// estimateTokens 粗略估算 token 数：中文等非 ASCII 字符约 1 字 1 token，
// 英文/数字/符号约 4 字符 1 token。
// 只用于「今日大概花了多少」的观测量级，不作为计费依据。
func estimateTokens(text string) int {
	if text == "" {
		return 0
	}
	ascii, nonASCII := 0, 0
	for _, r := range text {
		if r < 128 {
			ascii++
		} else {
			nonASCII++
		}
	}
	return nonASCII + (ascii+3)/4
}

// 保留原 import 兼容：payload 直接转 Reader，不额外依赖 bytes 包的别名。
var bytesReader = func(b []byte) io.Reader { return strings.NewReader(string(b)) }

// chatUsage 是一次调用回报的真实 token 用量。
type chatUsage struct {
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
}

// errAIDisabled 便于调用方用 errors.Is 判断「AI 未启用」而不是比字符串。
var errAIDisabled = errors.New("AI 助手未启用")

// AIQuotaAvailable 表示当前平台是否配置好了可用的模型（供 handler 在调用前快速失败）。
func (s *AISettingService) AIQuotaAvailable() bool {
	if config.AppConfig == nil {
		return false
	}
	return s.AIEnabled()
}
