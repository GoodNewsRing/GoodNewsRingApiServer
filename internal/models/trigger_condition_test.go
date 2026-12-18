package models

import "testing"

// TestEvaluateTriggerCondition_AllTypes 固定「事件触发器」的判定语义：
// 指标提醒与产品通知都走这一个函数，任何一方的语义变化都必须在这里同步。
func TestEvaluateTriggerCondition_AllTypes(t *testing.T) {
	cases := []struct {
		name   string
		json   string
		old, n float64
		want   bool
	}{
		{"empty condition defaults to positive change", "", 1, 2, true},
		{"empty condition ignores negative change", "", 2, 1, false},
		{"any only on positive", `{"type":"any"}`, 1, 2, true},
		{"any rejects negative", `{"type":"any"}`, 2, 1, false},
		{"absolute at threshold", `{"type":"absolute","threshold":5}`, 0, 5, true},
		{"absolute below threshold", `{"type":"absolute","threshold":5}`, 0, 4, false},
		{"relative at threshold", `{"type":"relative","threshold":50}`, 10, 15, true},
		{"relative below threshold", `{"type":"relative","threshold":50}`, 10, 14, false},
		{"relative from zero counts positive", `{"type":"relative","threshold":50}`, 0, 1, true},
		{"relative from zero ignores zero", `{"type":"relative","threshold":50}`, 0, 0, false},
		{"decrease fires on negative", `{"type":"decrease"}`, 10, 9, true},
		{"decrease ignores increase", `{"type":"decrease"}`, 10, 11, false},
		{"compare lt fires when crossing below", `{"type":"compare","compare":"lt","threshold":100}`, 150, 90, true},
		{"compare lt ignores above threshold", `{"type":"compare","compare":"lt","threshold":100}`, 150, 110, false},
		// 边沿触发：保持在阈值下方不重复响，跨回来才再响
		{"compare lt stays below does not refire", `{"type":"compare","compare":"lt","threshold":100}`, 90, 80, false},
		{"compare lt crossing back from below again refires", `{"type":"compare","compare":"lt","threshold":100}`, 80, 110, false},
		{"compare gt fires when crossing above", `{"type":"compare","compare":"gt","threshold":100}`, 50, 110, true},
		{"compare gt stays above does not refire", `{"type":"compare","compare":"gt","threshold":100}`, 110, 120, false},
		{"compare gt crossing at threshold boundary", `{"type":"compare","compare":"gt","threshold":100}`, 100, 101, true},
		{"compare without direction does not fire", `{"type":"compare","threshold":100}`, 50, 110, false},
		{"unknown type does not fire", `{"type":"weird"}`, 0, 1, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _, err := EvaluateTriggerCondition(tc.json, tc.old, tc.n)
			if err != nil {
				t.Fatalf("EvaluateTriggerCondition(%s) error: %v", tc.json, err)
			}
			if got != tc.want {
				t.Fatalf("triggered = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestEvaluateTriggerCondition_InvalidJSON (invalid JSON 必须报错，调用方据此跳过而非误触发)
func TestEvaluateTriggerCondition_InvalidJSON(t *testing.T) {
	if _, _, err := EvaluateTriggerCondition("{bad", 0, 1); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func TestIsTriggerConditionTypeValid(t *testing.T) {
	for _, typ := range []string{"", TriggerConditionTypeAny, TriggerConditionTypeAbsolute,
		TriggerConditionTypeRelative, TriggerConditionTypeDecrease, TriggerConditionTypeCompare} {
		if !IsTriggerConditionTypeValid(typ) {
			t.Errorf("type %q should be valid", typ)
		}
	}
	if IsTriggerConditionTypeValid("weird") {
		t.Fatal("weird should be invalid")
	}
}
