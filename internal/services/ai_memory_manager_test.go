package services

import (
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 摘要字段与记忆提炼的关键行为：解析模型输出、过滤疑似凭据。

func TestParseMemoryCandidates(t *testing.T) {
	raw := "```json\n{\"memories\":[{\"kind\":\"preference\",\"content\":\"喜欢活泼语气\"}]}\n```"
	got, err := parseMemoryCandidates(raw)
	if err != nil {
		t.Fatalf("parse fenced: %v", err)
	}
	if len(got) != 1 || got[0].Content != "喜欢活泼语气" {
		t.Fatalf("unexpected: %+v", got)
	}
	// 前后带噪声
	if _, err := parseMemoryCandidates("好的：{\"memories\":[]} 完"); err != nil {
		t.Fatalf("parse noisy: %v", err)
	}
	if _, err := parseMemoryCandidates("不是 JSON"); err == nil {
		t.Fatal("non-JSON should error")
	}
}

func TestLooksLikeSecret(t *testing.T) {
	for _, s := range []string{"api key 是 xxx", "我的 token 放在这", "Server酱 SCT123", "密码口令"} {
		if !looksLikeSecret(s) {
			t.Fatalf("%q should be treated as secret", s)
		}
	}
	for _, s := range []string{"用户偏好中文播报", "主仓库是 GoodNewsRing"} {
		if looksLikeSecret(s) {
			t.Fatalf("%q should not be treated as secret", s)
		}
	}
}

func TestHistorySplitSeparatesOlder(t *testing.T) {
	svc := NewAIConversationService()
	msgs := make([]models.AIMessage, 0, 20)
	for i := 0; i < 20; i++ {
		role := models.AIRoleUser
		if i%2 == 1 {
			role = models.AIRoleAssistant
		}
		msgs = append(msgs, models.AIMessage{ID: uint(i + 1), Role: role, Content: "m"})
	}
	conv := &models.AIConversation{Messages: msgs}
	older, recent := svc.HistorySplit(conv, 12)
	if len(recent) != 12 {
		t.Fatalf("recent = %d", len(recent))
	}
	if len(older) != 8 {
		t.Fatalf("older = %d", len(older))
	}
}
