package services

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// AIMemoryManager 负责「让 Agent 自己长记忆」的两件事：
//
//  1. 折叠摘要：会话超过一轮数后，把早期消息压成 Summary（此前字段存在但从未生成）。
//  2. 自动提炼：从对话里抽取稳定的偏好与事实，写成 AIMemory，下次规划自动注入。
//
// 之所以自己写而不是接 Cognee / A-Mem / Hindsight：它们是 Python 且各需一套
// 图/向量存储（Neo4j、Qdrant、Chroma、Docker 服务）。本项目是 Go + MySQL，
// 记忆量在数十条量级，全量注入比向量检索更准且零额外运维。提炼这一步本身就是
// 一次 Chat 调用，和现有 AISettingService 共用同一个模型配置即可。
type AIMemoryManager struct {
	setting *AISettingService
	conv    *AIConversationService
}

func NewAIMemoryManager() *AIMemoryManager {
	return &AIMemoryManager{
		setting: NewAISettingService(),
		conv:    NewAIConversationService(),
	}
}

// summaryThreshold 是触发摘要生成的轮数阈值：消息超过它才折叠早期的部分。
const summaryThreshold = 16

// memoryExtractMinMessages 是自动提炼的最小消息数，避免单轮寒暄就写记忆。
const memoryExtractMinMessages = 4

// refreshConversation 在每次 Plan 之后调用：必要时折叠摘要、提炼记忆。
//
// 全部失败都只记录不影响主流程——记忆是增强能力，不能拖垮一次正常回复。
func (m *AIMemoryManager) refreshConversation(user models.User, conv *models.AIConversation) {
	if conv == nil || !m.setting.AIEnabled() {
		return
	}
	if err := m.maybeSummarize(user, conv); err != nil {
		// 摘要失败不阻断记忆提炼
	}
	if err := m.maybeExtractMemories(user, conv); err != nil {
		_ = err
	}
}

// memoryRefreshMinInterval 同一会话两次后台刷新的最小间隔。
// 用户连发消息时，不必每一条都跑一遍摘要+提炼：那段对话没有实质变化。
var memoryRefreshMinInterval = 60 * time.Second

var (
	memoryRefreshMu       sync.Mutex
	memoryRefreshLastRun  = map[uint]time.Time{}
	memoryRefreshInFlight = map[uint]bool{}
)

// refreshMemoryAsync 把记忆刷新放到后台执行。
//
// 三个约束：
//  1. 不阻塞本次 Plan：摘要与提炼各自是一次 60s 超时的 Chat 调用；
//  2. 同一会话串行：并发提炼会把同一批消息写两遍，去重靠精确文本匹配并不可靠；
//  3. 最小间隔：连发消息时大部分刷新是没有新信息的纯浪费。
//
// conv 必须在调用前深拷贝（这里只读字段与消息内容），调用方传的是刚查出来的对象，
// 不会被后续写库影响。
func refreshMemoryAsync(user models.User, conv *models.AIConversation) {
	if conv == nil {
		return
	}

	memoryRefreshMu.Lock()
	if memoryRefreshInFlight[conv.ID] {
		memoryRefreshMu.Unlock()
		return
	}
	if last, ok := memoryRefreshLastRun[conv.ID]; ok && time.Since(last) < memoryRefreshMinInterval {
		memoryRefreshMu.Unlock()
		return
	}
	memoryRefreshInFlight[conv.ID] = true
	memoryRefreshLastRun[conv.ID] = time.Now()
	memoryRefreshMu.Unlock()

	done := func() {
		memoryRefreshMu.Lock()
		memoryRefreshInFlight[conv.ID] = false
		memoryRefreshMu.Unlock()
	}

	go func() {
		defer done()
		defer func() {
			// 记忆提炼里的 panic 不能带崩整个进程：那是一条后台增强链路。
			if r := recover(); r != nil {
				log.Printf("[AI] 记忆刷新 panic: %v", r)
			}
		}()
		NewAIMemoryManager().refreshConversation(user, conv)
	}()
}

// maybeSummarize 在消息足够多时，把最近 keep 轮之外的内容压成摘要。
func (m *AIMemoryManager) maybeSummarize(user models.User, conv *models.AIConversation) error {
	if len(conv.Messages) <= summaryThreshold {
		return nil
	}
	older, _ := m.conv.HistorySplit(conv, 12)
	if len(older) == 0 {
		return nil
	}
	var lines strings.Builder
	for _, msg := range older {
		label := "用户"
		if msg.Role == models.AIRoleAssistant {
			label = "助手"
		}
		lines.WriteString(label + "：" + truncateRunes(strings.TrimSpace(msg.Content), 200) + "\n")
	}
	prior := strings.TrimSpace(conv.Summary)
	prompt := "把下面这段对话压缩成不超过 200 字的中文摘要，保留：用户的目标、已确认的配置决定、" +
		"尚未解决的事项。只输出摘要正文，不要任何前缀。\n\n"
	if prior != "" {
		prompt += "已有摘要（请合并进去，不要丢失其中的关键信息）：\n" + prior + "\n\n"
	}
	prompt += "新增对话：\n" + lines.String()

	reply, err := m.setting.ChatWithMeta(ChatMeta{
		Kind:           models.AIUsageSummary,
		UserID:         user.ID,
		ConversationID: conv.ID,
		// 摘要不需要重试太多：失败就等下一轮再折，不要为后台增强拖长队列。
		MaxAttempts: 2,
	}, []chatMessage{
		{Role: "system", Content: "你是一个严谨的对话摘要器，只输出摘要正文。"},
		{Role: "user", Content: prompt},
	})
	if err != nil {
		return err
	}
	summary := truncateRunes(strings.TrimSpace(reply), 400)
	if summary == "" {
		return nil
	}
	return m.conv.UpdateSummary(user.TenantID, user.ID, conv.ID, summary)
}

// memoryCandidate 是模型提炼出的一条记忆候选。
type memoryCandidate struct {
	Kind    string `json:"kind"`
	Content string `json:"content"`
}

// maybeExtractMemories 让模型从最近对话里抽出长期成立的偏好与事实。
//
// 约束：只抽「跨会话仍然成立」的内容（偏好、身份、命名习惯、固定仓库等），
// 不抽一次性的具体操作（「刚才建了个提醒」）。凭据类内容一律不抽。
func (m *AIMemoryManager) maybeExtractMemories(user models.User, conv *models.AIConversation) error {
	if len(conv.Messages) < memoryExtractMinMessages {
		return nil
	}
	// 只喂最近若干条，避免重复抽取。
	_, recent := m.conv.HistorySplit(conv, 10)
	if len(recent) == 0 {
		return nil
	}
	var lines strings.Builder
	for _, msg := range recent {
		label := "用户"
		if msg.Role == "assistant" {
			label = "助手"
		}
		lines.WriteString(label + "：" + truncateRunes(strings.TrimSpace(msg.Content), 200) + "\n")
	}

	// 已有的记忆也给它，避免重复生成。
	existing := m.conv.MemoriesFor(user.TenantID, user.ID, conv.ProductID, 20)
	var have strings.Builder
	for _, mem := range existing {
		have.WriteString("- " + mem.Content + "\n")
	}

	system := `你是记忆提炼器。从对话中提取「跨会话仍然成立的用户偏好或事实」。
输出严格 JSON：{"memories":[{"kind":"preference|fact","content":"..."}]}
规则：
- 只提取长期有效的偏好或事实（例如称呼习惯、语言/语气偏好、固定使用的仓库或产品名）。
- 不要提取一次性操作、临时状态、自增 ID、任何密钥或口令。
- 已在「已有记忆」里的不要重复。
- 没有可提取的就输出 {"memories":[]}。只输出 JSON。`
	userMsg := "已有记忆：\n" + have.String() + "\n对话：\n" + lines.String()

	reply, err := m.setting.ChatWithMeta(ChatMeta{
		Kind:           models.AIUsageMemory,
		UserID:         user.ID,
		ConversationID: conv.ID,
		JSONMode:       true,
		MaxAttempts:    2,
	}, []chatMessage{
		{Role: "system", Content: system},
		{Role: "user", Content: userMsg},
	})
	if err != nil {
		return err
	}
	cands, err := parseMemoryCandidates(reply)
	if err != nil || len(cands) == 0 {
		return nil
	}
	for _, c := range cands {
		kind := models.AIMemoryKind(strings.TrimSpace(c.Kind))
		if kind != models.AIMemoryPreference && kind != models.AIMemoryFact {
			kind = models.AIMemoryFact
		}
		content := strings.TrimSpace(c.Content)
		if content == "" || len([]rune(content)) > 200 {
			continue
		}
		// 防御：明显像凭据的内容不落库（避免把密钥写进记忆再注入上下文）。
		if looksLikeSecret(content) {
			continue
		}
		_ = m.conv.SaveMemory(&models.AIMemory{
			TenantID: user.TenantID, UserID: user.ID, ProductID: conv.ProductID,
			Kind: kind, Content: content, SourceConversationID: conv.ID,
		})
	}
	return nil
}

// parseMemoryCandidates 从模型输出里取出 JSON（兼容代码块包裹与前后噪声）。
func parseMemoryCandidates(raw string) ([]memoryCandidate, error) {
	t := strings.TrimSpace(raw)
	t = strings.TrimPrefix(t, "```json")
	t = strings.TrimPrefix(t, "```")
	t = strings.TrimSuffix(t, "```")
	t = strings.TrimSpace(t)
	var out struct {
		Memories []memoryCandidate `json:"memories"`
	}
	if err := json.Unmarshal([]byte(t), &out); err != nil {
		match := jsonObjectPattern.FindString(t)
		if match == "" {
			return nil, fmt.Errorf("记忆输出不是 JSON")
		}
		if err := json.Unmarshal([]byte(match), &out); err != nil {
			return nil, err
		}
	}
	return out.Memories, nil
}

// looksLikeSecret 粗略判断一段文本是否像凭据，避免密钥被抽成记忆。
func looksLikeSecret(s string) bool {
	l := strings.ToLower(s)
	for _, kw := range []string{"sk-", "ghp_", "sct", "sctp", "token", "password", "口令", "密钥", "api key", "secret"} {
		if strings.Contains(l, kw) {
			return true
		}
	}
	return false
}
