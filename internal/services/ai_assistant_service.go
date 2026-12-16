package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// AIAssistantService 把「用户对话 → 平台操作」拆成两个阶段：
//
//  1. Plan：模型只输出「计划」——一段回复 + 一组待执行动作（只读查询会顺手执行，
//     写操作一律不落库），返回给前端展示。
//  2. Execute：用户在界面上确认后，前端把同一组动作原样回传，后端逐条校验权限并执行。
//
// 这样模型永远拿不到「直接改数据」的能力，用户的授权是真正的第二道闸：
// 模型被提示注入也无法在未授权的情况下创建/修改任何配置。
type AIAssistantService struct {
	aiSetting    *AISettingService
	product      *ProductService
	metric       *MetricService
	alert        *MetricAlertService
	github       *GitHubService
	scenario     *ScenarioService
	notification *ProductNotificationService
}

func NewAIAssistantService() *AIAssistantService {
	return &AIAssistantService{
		aiSetting:    NewAISettingService(),
		product:      NewProductService(),
		metric:       NewMetricService(),
		alert:        NewMetricAlertService(),
		github:       NewGitHubService(""),
		scenario:     NewScenarioService(),
		notification: NewProductNotificationService(),
	}
}

// AIAction 是模型提出的一条待执行动作。
type AIAction struct {
	Tool    string          `json:"tool"`
	Args    json.RawMessage `json:"args"`
	Summary string          `json:"summary"` // 给用户看的自然语言说明
}

// AIPlanResult 是规划阶段返回给前端的结果。
type AIPlanResult struct {
	Reply       string     `json:"reply"`
	Actions     []AIAction `json:"actions"`
	ContextUsed []string   `json:"context_used,omitempty"` // 本次读取了哪些平台数据
	Warnings    []string   `json:"warnings,omitempty"`
	// ConversationID / MessageID 便于前端把执行结果挂回具体消息。
	ConversationID uint `json:"conversation_id,omitempty"`
	MessageID      uint `json:"message_id,omitempty"`
	// MemoriesUsed 本次注入了哪些长期记忆（便于解释「它为什么记得」）。
	MemoriesUsed []string `json:"memories_used,omitempty"`
}

// AIExecuteResult 是授权后逐条执行的结果。
type AIExecuteResult struct {
	Applied []AIAppliedAction `json:"applied"`
	Failed  []AIAppliedAction `json:"failed"`
}

type AIAppliedAction struct {
	Tool    string `json:"tool"`
	Summary string `json:"summary"`
	OK      bool   `json:"ok"`
	Detail  string `json:"detail"`
}

// aiToolSpec 描述一个可供模型使用的工具。
// Writable=false 的工具无需授权，可由后端在规划阶段直接执行以补齐上下文。
type aiToolSpec struct {
	Name        string
	Description string
	Writable    bool
	ArgsExample string // 便于模型理解参数结构
}

func aiToolSpecs() []aiToolSpec {
	return []aiToolSpec{
		{
			Name:        "list_products",
			Description: "列出当前用户可访问的产品（只读）",
			ArgsExample: `{}`,
		},
		{
			Name:        "get_product_overview",
			Description: "读取产品的指标、提醒、通知配置概览（只读，密钥已脱敏）",
			ArgsExample: `{"product_id": 12}`,
		},
		{
			Name:        "create_github_metrics",
			Description: "为已有产品接入 GitHub 仓库并补齐缺失的 GitHub 指标（Stars/Forks/Issues/PRs/Watchers）",
			Writable:    true,
			ArgsExample: `{"product_id": 12, "repo_url": "https://github.com/owner/repo", "metrics": ["github_star","github_fork"]}`,
		},
		{
			Name:        "create_custom_metric",
			Description: "为产品创建一个 Push 上报指标（http_api 类型，自动生成 webhook 地址与鉴权 token）",
			Writable:    true,
			ArgsExample: `{"product_id": 12, "name": "今日订单", "unit": "单"}`,
		},
		{
			Name:        "create_alert",
			Description: "为某个指标创建提醒（声音/语音/视觉/浏览器通知/应用内提示）",
			Writable:    true,
			ArgsExample: `{"metric_id": 33, "name": "每涨 10 颗敲锣", "alert_type": "audio", "audio_id": "gong", "condition": {"type":"absolute","threshold":10}, "cooldown_minutes": 30}。音频动作可用 audio_id 填内置音效 ID（gong/success/celebrate/bell/cheer 等），或用 audio_file 填用户上传音效的 /api/audio-files/<slug>`,
		},
		{
			Name:        "update_alert",
			Description: "修改已有提醒的触发条件、静默期或名称",
			Writable:    true,
			ArgsExample: `{"alert_id": 7, "name": "改了阈值", "condition": {"type":"absolute","threshold":5}, "cooldown_minutes": 10, "enabled": true}`,
		},
		{
			Name:        "create_notification",
			Description: "创建外部通知渠道（企业微信群/应用消息/钉钉/飞书/Server酱/Bark/PushPlus/PushDeer/ntfy/Pushover/Gotify/WxPusher/Google Chat/Teams/Mattermost/Rocket.Chat/WebHook/邮件/Telegram/Slack/Discord/浏览器推送）；metric_id 非 0 时只推该指标（例如只推 Star 到微信）",
			Writable:    true,
			ArgsExample: `{"product_id": 12, "name": "星标微信推送", "type": "serverchan", "config": {"send_key": "SCTxxxx"}, "metric_id": 33, "trigger_type": "any_change", "cooldown_minutes": 30}`,
		},
		{
			Name:        "test_notification",
			Description: "对某个已创建的通知配置立即发送一条测试消息，验证渠道真的可达（写操作，会真实发出消息）",
			Writable:    true,
			ArgsExample: `{"notification_id": 12}`,
		},
		{
			Name:        "update_product",
			Description: "更新产品的名称、描述、主页或绑定的 GitHub 仓库",
			Writable:    true,
			ArgsExample: `{"product_id": 12, "github_repo": "https://github.com/owner/repo"}`,
		},
		{
			Name:        "sync_github_metric",
			Description: "立即同步一次某个 GitHub 指标（用于验证接入是否成功）",
			Writable:    true,
			ArgsExample: `{"metric_id": 33}`,
		},
		{
			Name:        "apply_scenario",
			Description: "一键应用预设场景（github_star_celebrate / github_launch_watch / custom_push_celebrate）；product_id 非 0 时应用到已有产品",
			Writable:    true,
			ArgsExample: `{"scenario_key": "github_star_celebrate", "product_name": "我的产品", "github_repo": "https://github.com/owner/repo"} 或 {"scenario_key": "github_star_celebrate", "product_id": 12, "github_repo": "https://github.com/owner/repo"}`,
		},
	}
}

func aiToolByName(name string) (aiToolSpec, bool) {
	for _, t := range aiToolSpecs() {
		if t.Name == name {
			return t, true
		}
	}
	return aiToolSpec{}, false
}

// AIChatMessage 是前端传来的对话历史。
type AIChatMessage struct {
	Role    string `json:"role"` // user / assistant
	Content string `json:"content"`
}

// AIPlanRequest 规划请求。
type AIPlanRequest struct {
	Message   string          `json:"message" binding:"required"`
	ProductID uint            `json:"product_id"`
	MetricID  uint            `json:"metric_id"`
	// ConversationID 非 0 时使用云端保存的会话历史与记忆；0 时按无状态单轮处理。
	ConversationID uint            `json:"conversation_id"`
	History        []AIChatMessage `json:"history"`
}

// buildSystemPrompt 用中文写清工具契约与「先计划后授权」的约束。
func buildSystemPrompt(extra string) string {
	var tools strings.Builder
	for _, t := range aiToolSpecs() {
		tools.WriteString("- ")
		tools.WriteString(t.Name)
		tools.WriteString("：")
		tools.WriteString(t.Description)
		if t.Writable {
			tools.WriteString("（写操作，用户授权后才执行）")
		} else {
			tools.WriteString("（只读）")
		}
		tools.WriteString(" 示例参数：")
		tools.WriteString(t.ArgsExample)
		tools.WriteString("\n")
	}

	prompt := `你是「捷音坊 GoodNewsRing」平台里的配置助手。平台把产品指标的变化变成事件动作：指标涨了会敲锣、语音播报、大屏庆祝、发通知。
你的任务是理解用户想要怎样的接入与提醒，并把它翻译成一组平台操作。

可用工具：
` + tools.String() + `

输出要求（必须严格遵守）：
1. 只能输出一个 JSON 对象，不要输出任何解释性文字、Markdown 代码块标记或多余内容。
2. JSON 结构：{"reply": "给用户的中文说明", "actions": [{"tool": "工具名", "args": {...}, "summary": "这条动作做什么"}]}
3. actions 可以为空（当用户只是提问或信息不足时，在 reply 里追问缺少的信息）。
4. 不能编造产品/指标 ID。缺少必要信息时先提问，不要猜测 ID。
5. 写操作会被用户逐条确认后执行；explain 要简短直白，不要承诺已经完成。
6. 不要创建 API Token、不要邀请成员、不要删除任何数据——这些能力不开放给你。
7. 密钥类字段（例如通知 config 里的 bot_token / webhook url）只能原样使用用户提供的值；用户没有提供时，在 reply 里请用户到界面填写（config 留空，action 里不要编造）。
8. 默认使用中文回复。`

	if strings.TrimSpace(extra) != "" {
		prompt += "\n\n管理员补充的规则：\n" + extra
	}
	return prompt
}

// jsonObjectPattern 从模型输出中提取第一个 JSON 对象，兼容 ```json 代码块与前后噪声。
var jsonObjectPattern = regexp.MustCompile(`(?s)\{.*\}`)

// parseAIPlan 解析模型的输出。
func parseAIPlan(raw string) (*AIPlanResult, error) {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimPrefix(trimmed, "```json")
	trimmed = strings.TrimPrefix(trimmed, "```")
	trimmed = strings.TrimSuffix(trimmed, "```")
	trimmed = strings.TrimSpace(trimmed)

	var result AIPlanResult
	if err := json.Unmarshal([]byte(trimmed), &result); err != nil {
		// 模型偶尔会在 JSON 前后加解释，退回「截取第一个 { 到最后一个 }」再试一次。
		match := jsonObjectPattern.FindString(trimmed)
		if match == "" {
			return nil, fmt.Errorf("模型没有返回可解析的计划")
		}
		if err := json.Unmarshal([]byte(match), &result); err != nil {
			return nil, fmt.Errorf("模型返回的计划格式不正确")
		}
	}
	return &result, nil
}

// Plan 调用模型生成计划。只读工具在此阶段直接执行以补充上下文；
// 写操作只做参数校验与权限预检，不落库。
func (s *AIAssistantService) Plan(user models.User, rawToken string, req AIPlanRequest) (*AIPlanResult, error) {
	return s.planWithClient(user, newAIGateway(rawToken), req)
}

// planWithClient 是 Plan 的实现体，原因同 executeWithClient。
func (s *AIAssistantService) planWithClient(user models.User, gw platformClient, req AIPlanRequest) (*AIPlanResult, error) {
	if !s.aiSetting.AIEnabled() {
		return nil, errors.New("AI 助手未启用")
	}

	setting, err := s.aiSetting.GetSetting()
	if err != nil {
		return nil, err
	}

	// 只读上下文：同样以用户本人凭证调 /api 取数，拿到真实 ID 交给模型。
	// 没有凭证就退化为「无上下文」，模型仍需用户在对话里给出明确 ID。
	contextLines, err := s.collectContext(user, gw, req)
	if err != nil {
		return nil, err
	}

	// 云端会话：有 ConversationID 时用它保存的历史与摘要；同时注入长期记忆。
	// 记忆与历史都带 tenant+user 归属校验，读不到别人的会话。
	convSvc := NewAIConversationService()
	var history []AIChatMessage
	var memoryLines string
	var memoriesUsed []string
	var conv *models.AIConversation
	if req.ConversationID != 0 {
		conv, err = convSvc.Get(user.TenantID, user.ID, req.ConversationID)
		if err != nil {
			return nil, err
		}
		history = convSvc.HistoryForModel(conv, 12)
	} else {
		// 没有会话时仍接受前端直接传的短历史（兼容浮窗初始化）。
		history = req.History
		if len(history) > 12 {
			history = history[len(history)-12:]
		}
	}
	memoryProduct := req.ProductID
	if memoryProduct == 0 && conv != nil {
		memoryProduct = conv.ProductID
	}
	for _, m := range convSvc.MemoriesFor(user.TenantID, user.ID, memoryProduct, 20) {
		memoriesUsed = append(memoriesUsed, m.Content)
	}
	if len(memoriesUsed) > 0 {
		mems := convSvc.MemoriesFor(user.TenantID, user.ID, memoryProduct, 20)
		memoryLines = memoryPromptLines(mems)
	}

	messages := []chatMessage{{Role: "system", Content: buildSystemPrompt(setting.SystemExtraPrompt)}}
	if memoryLines != "" {
		messages = append(messages, chatMessage{
			Role:    "system",
			Content: "关于这位用户长期成立的事实与偏好（用于个性化，不要复述给用户看）：\n" + memoryLines,
		})
	}
	if conv != nil && strings.TrimSpace(conv.Summary) != "" {
		messages = append(messages, chatMessage{
			Role:    "system",
			Content: "更早对话的摘要（供理解上下文，不必复述）：\n" + conv.Summary,
		})
	}
	if len(contextLines) > 0 {
		messages = append(messages, chatMessage{
			Role:    "system",
			Content: "以下是当前用户可访问的数据（只读，供你生成准确计划；不要把这些内容再原样输出给用户）：\n" + strings.Join(contextLines, "\n"),
		})
	}
	for _, m := range history {
		role := m.Role
		if role != "assistant" {
			role = "user"
		}
		messages = append(messages, chatMessage{Role: role, Content: m.Content})
	}
	messages = append(messages, chatMessage{Role: "user", Content: req.Message})

	raw, err := s.aiSetting.Chat(messages)
	if err != nil {
		return nil, err
	}

	plan, err := parseAIPlan(raw)
	if err != nil {
		return &AIPlanResult{Reply: strings.TrimSpace(raw), Warnings: []string{err.Error()}}, nil
	}

	// 校验动作：未知工具、越权产品、参数非法都在这里被剔除并给出原因。
	validated := make([]AIAction, 0, len(plan.Actions))
	for _, action := range plan.Actions {
		if err := s.precheckAction(user, action); err != nil {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("已忽略「%s」：%v", action.Tool, err))
			continue
		}
		validated = append(validated, action)
	}
	plan.Actions = validated
	plan.ContextUsed = contextLines
	plan.MemoriesUsed = memoriesUsed

	// 落库：没有会话就新建一个（绑定当前产品或全局），然后把「用户消息 + 助手回复」
	// 一起写入。这样刷新/换设备都能续上，且服务端可按 user+tenant 隔离。
	//
	// 落库失败不影响本次回复：用户已经看到结果，丢失一条历史不该让整轮失败。
	if req.ConversationID == 0 {
		if conv, err := convSvc.Create(user.TenantID, user.ID, req.ProductID, ""); err == nil {
			plan.ConversationID = conv.ID
		}
	} else {
		plan.ConversationID = req.ConversationID
	}
	if plan.ConversationID != 0 {
		if err := convSvc.AppendUserMessage(user.TenantID, user.ID, plan.ConversationID, req.Message); err == nil {
			if msg, err := convSvc.AppendAssistantMessage(
				user.TenantID, user.ID, plan.ConversationID,
				plan.Reply, plan.Actions, plan.Warnings,
			); err == nil {
				plan.MessageID = msg.ID
			}
		}
		// 落库之后让 Agent「长记忆」：必要时折叠摘要、从对话里提炼长期偏好/事实。
		// 全部失败只影响增强能力，不影响本次已返回的计划。
		if updated, err := convSvc.Get(user.TenantID, user.ID, plan.ConversationID); err == nil {
			NewAIMemoryManager().refreshConversation(user, updated)
		}
	}

	return plan, nil
}

// collectContext 收集只读上下文（产品列表 / 当前产品概览）。
func (s *AIAssistantService) collectContext(user models.User, gw platformClient, req AIPlanRequest) ([]string, error) {
	// 没有凭证时不给上下文：宁可让模型追问，也不越过用户凭证去查库。
	if gw == nil {
		return nil, nil
	}
	products, err := gw.listProducts()
	if err != nil {
		// 读失败不影响生成计划：模型可以追问用户；此处不把「用户能否看到产品」
		// 作为报错暴露给对话。
		return nil, nil
	}

	var lines []string
	lines = append(lines, "当前用户可访问的产品（id | 名称 | 仓库 | 指标数）：")
	for _, p := range products {
		metrics := 0
		if list, ok := p["metrics"].([]interface{}); ok {
			metrics = len(list)
		}
		lines = append(lines, fmt.Sprintf("- %v | %v | %v | %d", p["id"], p["name"], p["github_repo"], metrics))
	}

	// 明确的目标产品：附带指标/提醒/通知概览（GET /api/products/:id，中间件裁决）。
	productID := req.ProductID
	if productID != 0 {
		product, err := gw.getProduct(productID)
		if err != nil {
			return nil, errors.New("无权访问该产品")
		}
		lines = append(lines, s.productOverviewLinesFrom(product)...)
	}

	return lines, nil
}

// productOverviewLinesFrom 生成脱敏后的产品概览（数据来自 API 响应，不查库）。
func (s *AIAssistantService) productOverviewLinesFrom(product map[string]interface{}) []string {
	var lines []string
	lines = append(lines, fmt.Sprintf("目标产品：%v | %v | github_repo=%v",
		product["id"], product["name"], product["github_repo"]))
	if list, ok := product["metrics"].([]interface{}); ok {
		for _, raw := range list {
			m, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			lines = append(lines, fmt.Sprintf("  - 指标 %v | %v | type=%v | enabled=%v",
				m["id"], m["name"], m["type"], m["enabled"]))
		}
	}
	return lines
}

// precheckAction 校验工具名、权限与基本参数。执行阶段会再校验一次（防止伪造请求）。
func (s *AIAssistantService) precheckAction(user models.User, action AIAction) error {
	tool, ok := aiToolByName(action.Tool)
	if !ok {
		return errors.New("不支持的工具")
	}
	if !tool.Writable {
		return errors.New("只读工具不作为待执行动作")
	}
	if !json.Valid(action.Args) {
		return errors.New("参数不是合法 JSON")
	}
	return s.authorizeAction(user, action.Tool, action.Args)
}

// authorizeAction 按工具与参数校验用户权限。
//
// IDOR 防线：每个写工具都必须在这里把「用户可控的 ID」换算成「归属」，并且
// 这一步在 Plan 与 Execute 两个阶段各跑一次。只校验「目标存在」是不够的——
// 那样任何知道自增 ID 的人都能改别人的配置。这里的判定与手工接口保持一致：
//   - 读/建指标、建提醒、建通知：产品成员或所有者
//   - 改产品、改删除级别操作：仅产品所有者（管理员也不在 AI 链上放行）
func (s *AIAssistantService) authorizeAction(user models.User, tool string, args json.RawMessage) error {
	// 写操作一律不接受「管理员」这一层放行：AI 助手代表用户本人改配置，
	// 即使当前是管理员，也不应绕过产品归属做批量写入。
	switch tool {
	case "create_github_metrics", "create_custom_metric", "update_product":
		var in struct {
			ProductID uint `json:"product_id"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return errors.New("参数格式错误")
		}
		if in.ProductID == 0 {
			return errors.New("缺少 product_id")
		}
		if !s.canWriteProduct(user, in.ProductID) {
			return errors.New("无权访问该产品")
		}
		// 绑定/更换仓库与改产品名都属于所有者级操作（手工 PUT /products/:id 同样
		// 只允许所有者），成员身份不足。create_github_metrics 会写 github_repo，
		// 因此与 update_product 同权。
		if (tool == "update_product" || tool == "create_github_metrics") &&
			!s.product.IsUserProductOwner(in.ProductID, user.ID) {
			return errors.New("只有产品所有者可以修改产品")
		}
	case "create_notification":
		var in struct {
			ProductID uint  `json:"product_id"`
			MetricID  *uint `json:"metric_id"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return errors.New("参数格式错误")
		}
		if in.ProductID == 0 {
			return errors.New("缺少 product_id")
		}
		if !s.canWriteProduct(user, in.ProductID) {
			return errors.New("无权访问该产品")
		}
		// metric_id 若填写，必须属于同一个产品。否则「只推 Star」会被绑到
		// 另一个产品（或他人的指标）上：既构成跨产品写，发送端也永远匹配不到。
		if in.MetricID != nil && *in.MetricID != 0 && !metricBelongsToProduct(*in.MetricID, in.ProductID) {
			return errors.New("绑定的指标不属于该产品")
		}
	case "create_alert":
		var in struct {
			MetricID uint `json:"metric_id"`
		}
		if err := json.Unmarshal(args, &in); err != nil || in.MetricID == 0 {
			return errors.New("缺少 metric_id")
		}
		if !s.canWriteMetric(user, in.MetricID) {
			return errors.New("无权访问该指标")
		}
	case "update_alert":
		var in struct {
			AlertID uint `json:"alert_id"`
		}
		if err := json.Unmarshal(args, &in); err != nil || in.AlertID == 0 {
			return errors.New("缺少 alert_id")
		}
		// 用只读方法取提醒，避免 GetAlertByID 的 Preload 把关联对象也带出来再判权限。
		alert, err := s.alert.GetAlertByID(in.AlertID)
		if err != nil {
			return errors.New("提醒不存在")
		}
		if !s.canWriteMetric(user, alert.MetricID) {
			return errors.New("无权访问该提醒")
		}
	case "sync_github_metric":
		var in struct {
			MetricID uint `json:"metric_id"`
		}
		if err := json.Unmarshal(args, &in); err != nil || in.MetricID == 0 {
			return errors.New("缺少 metric_id")
		}
		if !s.canWriteMetric(user, in.MetricID) {
			return errors.New("无权访问该指标")
		}
	case "test_notification":
		var in struct {
			NotificationID uint `json:"notification_id"`
		}
		if err := json.Unmarshal(args, &in); err != nil || in.NotificationID == 0 {
			return errors.New("缺少 notification_id")
		}
		var notification models.ProductNotification
		if err := database.DB.Select("id", "product_id").First(&notification, in.NotificationID).Error; err != nil {
			return errors.New("通知配置不存在")
		}
		if !s.canWriteProduct(user, notification.ProductID) {
			return errors.New("无权访问该通知")
		}
	case "apply_scenario":
		var in struct {
			ProductID   uint   `json:"product_id"`
			ProductName string `json:"product_name"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return errors.New("参数格式错误")
		}
		if in.ProductID != 0 {
			// 场景会写仓库绑定 + 指标 + 提醒 + 通知，与手工「一键接入」同权：
			// 必须产品成员或所有者。管理员不在 AI 链上放行（见函数头注释）。
			if !s.product.IsUserProductOwner(in.ProductID, user.ID) &&
				!s.product.IsUserProductMember(in.ProductID, user.ID) {
				return errors.New("无权访问该产品")
			}
			return nil
		}
		if strings.TrimSpace(in.ProductName) == "" {
			return errors.New("缺少 product_name 或 product_id")
		}
	default:
		return errors.New("不支持的工具")
	}
	return nil
}

// 下面这组 helper 只做**只读**归属查询，供 Plan 阶段预检与错误文案使用。
// 真正的读写都经 ai_gateway 以用户凭证调用 /api——不要在这里新增任何写操作：
// Agent 一旦有了进程内写库能力，「隔离性来自凭证」就不再成立。
//
// canAccessProduct 是「读」权限，与手工 GET /products/:id 同语义：
// 管理员可读全部产品，普通用户必须是同租户下的成员或所有者。
// AI 助手只对交互式登录用户开放，API Token 不进入这条链。
//
// 注意：写操作不要用它——它会给管理员放行，而 AI 写链明确禁止管理员绕过归属
// （见 authorizeAction 头注释）。写操作用 canWriteProduct / canWriteMetric。
func canAccessProduct(user models.User, productID uint) bool {
	if user.IsAdmin {
		return true
	}
	var product models.Product
	if err := database.DB.Select("id", "tenant_id").First(&product, productID).Error; err != nil {
		return false
	}
	if product.TenantID != user.TenantID {
		return false
	}
	var count int64
	database.DB.Model(&models.ProductMember{}).Where("product_id = ? AND user_id = ?", productID, user.ID).Count(&count)
	if count > 0 {
		return true
	}
	var owned int64
	database.DB.Model(&models.Product{}).Where("id = ? AND owner_id = ?", productID, user.ID).Count(&owned)
	return owned > 0
}

// canWriteProduct 是 AI 写链的归属闸：必须是同租户产品下的成员或所有者。
//
// 与 canAccessProduct 的差别是**不给管理员放行**：AI 代表用户本人改配置，
// 即便是管理员也不能凭一个自增 ID 去改别的租户的配置。这条判定复用
// ProductService 的 IsUserProductOwner / IsUserProductMember——两者都先过
// sameTenant，所以跨租户的成员记录、跨租户的产品 ID 一律为 false。
func (s *AIAssistantService) canWriteProduct(user models.User, productID uint) bool {
	if productID == 0 {
		return false
	}
	return s.product.IsUserProductOwner(productID, user.ID) ||
		s.product.IsUserProductMember(productID, user.ID)
}

func (s *AIAssistantService) canWriteMetric(user models.User, metricID uint) bool {
	if metricID == 0 {
		return false
	}
	var metric models.Metric
	if err := database.DB.Select("id", "product_id").First(&metric, metricID).Error; err != nil {
		return false
	}
	return s.canWriteProduct(user, metric.ProductID)
}

// metricBelongsToProduct 校验绑定的指标确实属于同一产品（通知「只推某指标」用）。
// 防止把通知绑到别的产品/他人的指标上——那既是跨产品写，发送端也永远匹配不到。
func metricBelongsToProduct(metricID, productID uint) bool {
	if metricID == 0 || productID == 0 {
		return false
	}
	var metric models.Metric
	if err := database.DB.Select("id", "product_id").First(&metric, metricID).Error; err != nil {
		return false
	}
	return metric.ProductID == productID
}

// Execute 在用户授权后执行动作。每条动作都会重新做一次授权校验，
// 防止前端回传一份被篡改的动作列表。
//
// rawToken 是发起本次对话的用户自己的 JWT：所有写操作都以该凭证回调 /api，
// 由 API 中间件做最终鉴权。rawToken 为空时不允许执行任何写操作——
// 不能用「进程内部的用户对象」绕过凭证校验。
func (s *AIAssistantService) Execute(user models.User, rawToken string, actions []AIAction) *AIExecuteResult {
	return s.executeWithClient(user, newAIGateway(rawToken), actions)
}

// ExecuteInConversation 在指定云端会话里执行动作，并把结果写回该助手消息。
// conversationID/messageID 为 0 时退化为无状态执行（不写历史）。
func (s *AIAssistantService) ExecuteInConversation(
	user models.User, rawToken string, conversationID, messageID uint, actions []AIAction,
) *AIExecuteResult {
	result := s.executeWithClient(user, newAIGateway(rawToken), actions)
	if conversationID != 0 && messageID != 0 {
		// 写回失败不影响执行结果本身，只影响「历史里能否看到执行详情」。
		_ = NewAIConversationService().AttachExecution(user.TenantID, user.ID, conversationID, messageID, result)
	}
	return result
}

// SaveMemoryForUser 由 handler 调用：把一条长期记忆写入当前用户（带归属校验）。
func (s *AIAssistantService) SaveMemoryForUser(user models.User, productID uint, kind models.AIMemoryKind, content string, convID uint) (models.AIMemory, error) {
	mem := models.AIMemory{
		TenantID:             user.TenantID,
		UserID:               user.ID,
		ProductID:            productID,
		Kind:                 kind,
		Content:              content,
		SourceConversationID: convID,
	}
	err := NewAIConversationService().SaveMemory(&mem)
	return mem, err
}

// executeWithClient 是 Execute 的实现体。gw 一定是 platformClient；
// 生产只用 newAIGateway 装配的 HTTP 客户端，测试可注入桩以验证工具映射。
// 无论哪个实现，都会先过 authorizeAction 预检，且 gw 为 nil 时拒绝执行。
func (s *AIAssistantService) executeWithClient(user models.User, gw platformClient, actions []AIAction) *AIExecuteResult {
	result := &AIExecuteResult{}
	if len(actions) > 20 {
		actions = actions[:20]
	}
	for _, action := range actions {
		applied := AIAppliedAction{Tool: action.Tool, Summary: action.Summary}
		detail, err := s.executeOne(user, gw, action)
		if err != nil {
			applied.OK = false
			applied.Detail = err.Error()
			result.Failed = append(result.Failed, applied)
			continue
		}
		applied.OK = true
		applied.Detail = detail
		result.Applied = append(result.Applied, applied)
	}
	return result
}

// executeOne 执行单条动作。
func (s *AIAssistantService) executeOne(user models.User, gw platformClient, action AIAction) (string, error) {
	if !json.Valid(action.Args) {
		return "", errors.New("参数不是合法 JSON")
	}
	// 凭证必须存在：没有用户 JWT 就没有「代表用户本人操作」的资格。
	// 网关为空说明本次对话没有可用的登录凭证，直接拒绝而不是退回直连数据库。
	if gw == nil {
		return "", errors.New("缺少登录凭证，无法执行写操作")
	}
	// 预检：按入参 ID 先做一次归属判断，给出清晰错误；真正的权限仍由 API 中间件裁决。
	if err := s.authorizeAction(user, action.Tool, action.Args); err != nil {
		return "", err
	}
	// 执行阶段：各 exec 只通过网关 gw 以用户本人凭证调 /api，不再直连数据库。
	switch action.Tool {
	case "create_github_metrics":
		return s.execCreateGitHubMetrics(gw, action.Args)
	case "create_custom_metric":
		return s.execCreateCustomMetric(gw, action.Args)
	case "create_alert":
		return s.execCreateAlert(gw, action.Args)
	case "update_alert":
		return s.execUpdateAlert(gw, action.Args)
	case "create_notification":
		return s.execCreateNotification(gw, action.Args)
	case "test_notification":
		return s.execTestNotification(gw, action.Args)
	case "update_product":
		return s.execUpdateProduct(gw, action.Args)
	case "sync_github_metric":
		return s.execSyncGitHubMetric(gw, action.Args)
	case "apply_scenario":
		return s.execApplyScenario(gw, action.Args)
	default:
		return "", errors.New("不支持的工具")
	}
}

func (s *AIAssistantService) execCreateGitHubMetrics(gw platformClient, args json.RawMessage) (string, error) {
	var in struct {
		ProductID uint     `json:"product_id"`
		RepoURL   string   `json:"repo_url"`
		Metrics   []string `json:"metrics"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", errors.New("参数格式错误")
	}
	repo, err := normalizeGitHubRepo(in.RepoURL)
	if err != nil {
		return "", err
	}
	// 绑定仓库 = 更新产品（PUT /api/products/:id，中间件仅放行所有者）。
	product, err := gw.getProduct(in.ProductID)
	if err != nil {
		return "", err
	}
	// 用产品现有字段拼一份完整更新体，避免 PUT 在半更新语义下把其它字段置空。
	var desc, home string
	if v, ok := product["description"].(string); ok {
		desc = v
	}
	if v, ok := product["homepage_url"].(string); ok {
		home = v
	}
	if _, err := gw.updateProduct(in.ProductID, map[string]interface{}{
		"name":         product["name"],
		"description":  desc,
		"github_repo":  repo,
		"homepage_url": home,
	}); err != nil {
		return "", fmt.Errorf("更新产品仓库失败: %v", err)
	}

	// 只补缺失的指标，重复执行（用户点了两次授权）不会产生重复指标。
	wanted := in.Metrics
	if len(wanted) == 0 {
		wanted = []string{"github_star", "github_fork", "github_issue", "github_pr", "github_watch"}
	}
	have := map[string]bool{}
	if existing, ok := product["metrics"].([]interface{}); ok {
		for _, raw := range existing {
			if m, ok := raw.(map[string]interface{}); ok {
				if t, ok := m["type"].(string); ok {
					have[t] = true
				}
			}
		}
	}

	configBytes, _ := json.Marshal(map[string]string{"repositoryUrl": repo})
	created := 0
	for _, mt := range wanted {
		if !strings.HasPrefix(mt, "github_") || have[mt] {
			continue
		}
		if _, err := gw.createMetric(in.ProductID, map[string]interface{}{
			"name":        githubMetricDisplayName(mt),
			"type":        mt,
			"unit":        "个",
			"description": "由 AI 助手接入的 GitHub 指标",
			"enabled":     true,
			"config":      string(configBytes),
		}); err != nil {
			return "", fmt.Errorf("创建指标 %s 失败: %v", mt, err)
		}
		created++
	}
	return fmt.Sprintf("已绑定仓库 %s，新建 %d 个指标", repo, created), nil
}

func githubMetricDisplayName(metricType string) string {
	switch metricType {
	case "github_star":
		return "GitHub Stars"
	case "github_fork":
		return "GitHub Forks"
	case "github_watch":
		return "GitHub Watchers"
	case "github_issue":
		return "GitHub Issues"
	case "github_pr":
		return "GitHub Pull Requests"
	default:
		return metricType
	}
}

func (s *AIAssistantService) execCreateCustomMetric(gw platformClient, args json.RawMessage) (string, error) {
	var in struct {
		ProductID uint   `json:"product_id"`
		Name      string `json:"name"`
		Unit      string `json:"unit"`
	}
	if err := json.Unmarshal(args, &in); err != nil || strings.TrimSpace(in.Name) == "" {
		return "", errors.New("参数格式错误或缺少 name")
	}
	metric, err := gw.createMetric(in.ProductID, map[string]interface{}{
		"name":        strings.TrimSpace(in.Name),
		"type":        "http_api",
		"unit":        strings.TrimSpace(in.Unit),
		"description": "由 AI 助手创建的 Push 上报指标",
		"enabled":     true,
		"config":      `{"mode":"push"}`,
	})
	if err != nil {
		return "", fmt.Errorf("创建指标失败: %v", err)
	}
	// 服务端 processHttpApiMetricConfig 会把 webhookToken / authToken 写回 config。
	var cfg map[string]interface{}
	if raw, ok := metric["config"].(string); ok {
		_ = json.Unmarshal([]byte(raw), &cfg)
	}
	token, _ := cfg["webhookToken"].(string)
	idVal, _ := metric["id"].(float64)
	return fmt.Sprintf("已创建指标 %d（%v）。上报地址：/api/webhooks/metrics/%s（鉴权 token 见指标页）",
		uint(idVal), metric["name"], token), nil
}

func (s *AIAssistantService) execCreateAlert(gw platformClient, args json.RawMessage) (string, error) {
	var in struct {
		MetricID        uint                    `json:"metric_id"`
		Name            string                  `json:"name"`
		AlertType       string                  `json:"alert_type"`
		AudioID         string                  `json:"audio_id"`
		AudioFile       string                  `json:"audio_file"`
		AudioType       string                  `json:"audio_type"`
		SpeechText      string                  `json:"speech_text"`
		VoiceType       string                  `json:"voice_type"`
		Condition       models.TriggerCondition `json:"condition"`
		CooldownMinutes int                     `json:"cooldown_minutes"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", errors.New("参数格式错误")
	}
	if strings.TrimSpace(in.Name) == "" {
		return "", errors.New("缺少提醒名称")
	}
	if in.AlertType == "" {
		in.AlertType = "audio"
	}
	// audio_file 优先：custom 音效是 /api/audio-files/<slug>，不能按内置 ID 归一化，
	// 否则会被折成 builtin:... 而播放不到。
	audioFile := strings.TrimSpace(in.AudioFile)
	if audioFile == "" && in.AudioID != "" {
		// 内置音效 ID 需要 builtin: 前缀，前端按 ID 合成播放；
		// NormalizeBuiltinAudioFile 只处理 /audios/*.mp3，这里用 NormalizeBuiltinSoundID。
		audioFile = models.NormalizeBuiltinSoundID(in.AudioID)
	}
	audioType := in.AudioType
	if audioType == "" {
		if in.AlertType == "visual" {
			audioType = models.VisualIntensityNotice
		} else if in.AlertType == "audio" {
			audioType = string(models.AudioKindBuiltin)
		}
	}
	voiceType := in.VoiceType
	if voiceType == "" {
		voiceType = "zh-CN-XiaoxiaoNeural"
	}
	alert, err := gw.createAlert(in.MetricID, map[string]interface{}{
		"name":              in.Name,
		"alert_type":        in.AlertType,
		"enabled":           true,
		"trigger_condition": string(mustJSON(in.Condition)),
		"speech_text":       in.SpeechText,
		"audio_file":        audioFile,
		"audio_type":        audioType,
		"voice_type":        voiceType,
		"cooldown_minutes":  in.CooldownMinutes,
	})
	if err != nil {
		return "", fmt.Errorf("创建提醒失败: %v", err)
	}
	idVal, _ := alert["id"].(float64)
	return fmt.Sprintf("已创建提醒 %d（%v）", uint(idVal), alert["name"]), nil
}

func (s *AIAssistantService) execUpdateAlert(gw platformClient, args json.RawMessage) (string, error) {
	var in struct {
		AlertID         uint                     `json:"alert_id"`
		Name            *string                  `json:"name"`
		Condition       *models.TriggerCondition `json:"condition"`
		CooldownMinutes *int                     `json:"cooldown_minutes"`
		Enabled         *bool                    `json:"enabled"`
		SpeechText      *string                  `json:"speech_text"`
		VoiceType       *string                  `json:"voice_type"`
		AudioFile       *string                  `json:"audio_file"`
		AudioType       *string                  `json:"audio_type"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", errors.New("参数格式错误")
	}
	// GET /api/alerts/:id 先取回完整字段（含由中间件校验过的归属），缺什么改什么。
	existing, err := gw.getAlert(in.AlertID)
	if err != nil {
		return "", err
	}
	payload := map[string]interface{}{
		"name":              existing["name"],
		"alert_type":        existing["alert_type"],
		"enabled":           existing["enabled"],
		"trigger_condition": existing["trigger_condition"],
		"speech_text":       existing["speech_text"],
		"audio_file":        existing["audio_file"],
		"audio_type":        existing["audio_type"],
		"voice_type":        existing["voice_type"],
		"cooldown_minutes":  existing["cooldown_minutes"],
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		payload["name"] = *in.Name
	}
	if in.Condition != nil {
		payload["trigger_condition"] = string(mustJSON(*in.Condition))
	}
	if in.CooldownMinutes != nil {
		payload["cooldown_minutes"] = *in.CooldownMinutes
	}
	if in.Enabled != nil {
		payload["enabled"] = *in.Enabled
	}
	if in.SpeechText != nil {
		payload["speech_text"] = *in.SpeechText
	}
	if in.VoiceType != nil && strings.TrimSpace(*in.VoiceType) != "" {
		payload["voice_type"] = *in.VoiceType
	}
	if in.AudioFile != nil {
		payload["audio_file"] = *in.AudioFile
	}
	if in.AudioType != nil && strings.TrimSpace(*in.AudioType) != "" {
		payload["audio_type"] = *in.AudioType
	}
	alert, err := gw.updateAlert(in.AlertID, payload)
	if err != nil {
		return "", fmt.Errorf("更新提醒失败: %v", err)
	}
	idVal, _ := alert["id"].(float64)
	return fmt.Sprintf("已更新提醒 %d（%v）", uint(idVal), alert["name"]), nil
}

func (s *AIAssistantService) execCreateNotification(gw platformClient, args json.RawMessage) (string, error) {
	var in struct {
		ProductID        uint            `json:"product_id"`
		Name             string          `json:"name"`
		Type             string          `json:"type"`
		Config           json.RawMessage `json:"config"`
		TriggerType      string          `json:"trigger_type"`
		TriggerThreshold float64         `json:"trigger_threshold"`
		CooldownMinutes  int             `json:"cooldown_minutes"`
		TitleTemplate    string          `json:"title_template"`
		ContentTemplate  string          `json:"content_template"`
		// MetricID 非 0 时只对该指标生效（例如只推 Star）。
		MetricID *uint `json:"metric_id"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", errors.New("参数格式错误")
	}
	if strings.TrimSpace(in.Name) == "" || in.Type == "" {
		return "", errors.New("缺少通知名称或类型")
	}
	if len(in.Config) == 0 || string(in.Config) == "null" || string(in.Config) == "{}" {
		return "", errors.New("通知渠道配置为空：请让用户在通知表单里填写 Webhook / Token / SendKey 等凭据")
	}
	triggerType := in.TriggerType
	if triggerType == "" {
		triggerType = models.TriggerTypeAnyChange
	}
	notification, err := gw.createNotification(in.ProductID, map[string]interface{}{
		"name":              in.Name,
		"type":              in.Type,
		"enabled":           true,
		"config":            in.Config,
		"metric_id":         in.MetricID,
		"trigger_type":      triggerType,
		"trigger_threshold": in.TriggerThreshold,
		"cooldown_minutes":  in.CooldownMinutes,
		"title_template":    in.TitleTemplate,
		"content_template":  in.ContentTemplate,
		"max_retries":       3,
		"retry_interval":    30,
	})
	if err != nil {
		return "", fmt.Errorf("创建通知失败: %v", err)
	}
	idVal, _ := notification["id"].(float64)
	return fmt.Sprintf("已创建通知 %d（%v）", uint(idVal), notification["name"]), nil
}

func (s *AIAssistantService) execTestNotification(gw platformClient, args json.RawMessage) (string, error) {
	var in struct {
		NotificationID uint `json:"notification_id"`
	}
	if err := json.Unmarshal(args, &in); err != nil || in.NotificationID == 0 {
		return "", errors.New("缺少 notification_id")
	}
	// POST /api/notifications/:id/test：中间件校归属；后端对浏览器推送直接返回
	// 「只能本地测试」的错误，无需在这里额外判断。
	out, err := gw.testNotification(in.NotificationID)
	if err != nil {
		return "", fmt.Errorf("测试通知发送失败: %v", err)
	}
	return fmt.Sprintf("已向通知 %d 发送一条测试消息（可用性：%v），请检查接收端",
		in.NotificationID, out["availability"]), nil
}

func (s *AIAssistantService) execUpdateProduct(gw platformClient, args json.RawMessage) (string, error) {
	var in struct {
		ProductID   uint    `json:"product_id"`
		Name        *string `json:"name"`
		Description *string `json:"description"`
		GithubRepo  *string `json:"github_repo"`
		HomepageURL *string `json:"homepage_url"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", errors.New("参数格式错误")
	}
	// PUT /api/products/:id：读取当前产品拼完整更新体（半更新会把未填字段置空），
	// 归属与「仅所有者」都由中间件与 handler 判定。
	product, err := gw.getProduct(in.ProductID)
	if err != nil {
		return "", err
	}
	name, _ := product["name"].(string)
	desc, _ := product["description"].(string)
	repo, _ := product["github_repo"].(string)
	home, _ := product["homepage_url"].(string)
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		name = *in.Name
	}
	if in.Description != nil {
		desc = *in.Description
	}
	if in.GithubRepo != nil {
		normalized, err := normalizeGitHubRepo(*in.GithubRepo)
		if err != nil {
			return "", err
		}
		repo = normalized
	}
	if in.HomepageURL != nil {
		home = *in.HomepageURL
	}
	updated, err := gw.updateProduct(in.ProductID, map[string]interface{}{
		"name": name, "description": desc, "github_repo": repo, "homepage_url": home,
	})
	if err != nil {
		return "", fmt.Errorf("更新产品失败: %v", err)
	}
	return fmt.Sprintf("已更新产品 %d（%v）", in.ProductID, updated["name"]), nil
}

func (s *AIAssistantService) execSyncGitHubMetric(gw platformClient, args json.RawMessage) (string, error) {
	var in struct {
		MetricID uint `json:"metric_id"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", errors.New("参数格式错误")
	}
	// POST /api/metrics/:id/sync-github：中间件校归属，服务端读仓库地址、拉数据、
	// 落报告并分发事件——与用户在网页点「同步 GitHub」完全同一条路径。
	out, err := gw.syncGitHubMetric(in.MetricID)
	if err != nil {
		return "", fmt.Errorf("同步失败: %v", err)
	}
	return fmt.Sprintf("已同步指标 %d：%v", in.MetricID, out["message"]), nil
}

func githubRepoValue(metricType string, repo *models.GitHubRepo) float64 {
	if repo == nil {
		return 0
	}
	switch metricType {
	case "github_star":
		return float64(repo.Stars)
	case "github_fork":
		return float64(repo.Forks)
	case "github_watch":
		return float64(repo.Watchers)
	case "github_issue":
		return float64(repo.Issues)
	case "github_pr":
		return float64(repo.PullReqs)
	default:
		return 0
	}
}

func (s *AIAssistantService) execApplyScenario(gw platformClient, args json.RawMessage) (string, error) {
	var in ScenarioApplyRequest
	if err := json.Unmarshal(args, &in); err != nil {
		return "", errors.New("参数格式错误")
	}
	key, _ := jsonStringField(args, "scenario_key")
	if key == "" {
		return "", errors.New("缺少 scenario_key")
	}
	// POST /api/scenarios/:key/apply：以用户凭证调用，场景服务内部按用户/租户
	// 编排，权限与网页「一键接入」一致。
	result, err := gw.applyScenario(key, map[string]interface{}{
		"product_id":   in.ProductID,
		"product_name": in.ProductName,
		"github_repo":  in.GithubRepo,
		"homepage_url": in.HomepageURL,
		"description":  in.Description,
		"metric_name":  in.MetricName,
		"metric_unit":  in.MetricUnit,
		"notify_type":  in.NotifyType,
		"notify_config": in.NotifyConfig,
		"notify_only_stars": in.NotifyOnlyStars,
		"notify_channel":    in.NotifyChannel,
		"send_key":          in.SendKey,
		"star_step":         in.StarStep,
		"cooldown_minutes":  in.CooldownMinutesInput,
	})
	if err != nil {
		return "", err
	}
	var out strings.Builder
	fmt.Fprintf(&out, "已创建产品 %v（%v），指标 %d 个，提醒 %d 条",
		result["product_id"], result["product_name"],
		lenOfJSONList(result["metric_ids"]), lenOfJSONList(result["alert_ids"]))
	if w, ok := result["warnings"].([]interface{}); ok && len(w) > 0 {
		parts := make([]string, 0, len(w))
		for _, v := range w {
			parts = append(parts, fmt.Sprintf("%v", v))
		}
		out.WriteString("；注意：" + strings.Join(parts, "；"))
	}
	return out.String(), nil
}

// lenOfJSONList 统计 JSON 数组长度（未知类型返回 0）。
func lenOfJSONList(v interface{}) int {
	if list, ok := v.([]interface{}); ok {
		return len(list)
	}
	return 0
}

// mustJSON 序列化为 JSON 字符串；调用方只传结构体，失败时给出空对象。
func mustJSON(v interface{}) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	}
	return b
}

// jsonStringField 读取对象中的一个字符串字段。
func jsonStringField(raw json.RawMessage, field string) (string, bool) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", false
	}
	v, ok := m[field]
	if !ok {
		return "", false
	}
	var s string
	if err := json.Unmarshal(v, &s); err != nil {
		return "", false
	}
	return s, true
}

// AvailableTools 返回工具说明，供前端在对话引导里展示「能做什么」。
func AvailableTools() []map[string]interface{} {
	specs := aiToolSpecs()
	sort.Slice(specs, func(i, j int) bool { return specs[i].Name < specs[j].Name })
	out := make([]map[string]interface{}, 0, len(specs))
	for _, t := range specs {
		out = append(out, map[string]interface{}{
			"name":        t.Name,
			"description": t.Description,
			"writable":    t.Writable,
		})
	}
	return out
}
