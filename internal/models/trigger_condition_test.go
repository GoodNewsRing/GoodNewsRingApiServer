package models

import (
	"encoding/json"
	"testing"
)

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

// 里程碑是「跨过任意档位」的边沿触发，不是「保持在档位之上」的持续触发。
func TestTriggerConditionMilestone(t *testing.T) {
	cases := []struct {
		name   string
		json   string
		old, n float64
		want   bool
	}{
		{"cross 100 from 99", `{"type":"milestone"}`, 99, 100, true},
		{"stay within a hundred does not refire", `{"type":"milestone"}`, 100, 150, false},
		{"cross 200 from 150", `{"type":"milestone"}`, 150, 210, true},
		{"no jump does not fire", `{"type":"milestone"}`, 101, 150, false},
		{"cross 2000 from 1999", `{"type":"milestone"}`, 1999, 2000, true},
		{"jump over multiple reports only highest", `{"type":"milestone"}`, 950, 2100, true},
		{"custom step 10000 crosses once", `{"type":"milestone","milestone":10000}`, 9999, 12000, true},
		{"custom step stays within", `{"type":"milestone","milestone":10000}`, 10500, 15000, false},
		{"decrease never fires", `{"type":"milestone"}`, 200, 100, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var c TriggerCondition
			if err := json.Unmarshal([]byte(tc.json), &c); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			got, _ := c.Evaluate(tc.old, tc.n)
			if got != tc.want {
				t.Fatalf("milestone(%s) old=%v new=%v => %v, want %v", tc.json, tc.old, tc.n, got, tc.want)
			}
		})
	}
}

func TestMilestoneValue(t *testing.T) {
	if v, ok := MilestoneValue(99, 100, 0); !ok || v != 100 {
		t.Fatalf("want 100, got %v %v", v, ok)
	}
	if v, ok := MilestoneValue(950, 2100, 100); !ok || v != 2100 {
		t.Fatalf("jump should report highest crossed value 2100, got %v %v", v, ok)
	}
	if _, ok := MilestoneValue(101, 150, 100); ok {
		t.Fatal("no new milestone crossed")
	}
	if v, ok := MilestoneValue(9999, 12000, 10000); !ok || v != 10000 {
		t.Fatalf("custom step want 10000, got %v %v", v, ok)
	}
}

func TestTargetCondition(t *testing.T) {
	c := TriggerCondition{Type: TriggerConditionTypeTarget, Threshold: 2000}
	if got, _ := c.Evaluate(1500, 2100); !got {
		t.Fatal("crossing target should fire")
	}
	if got, _ := c.Evaluate(2100, 3000); got {
		t.Fatal("staying above target should not refire")
	}
	if got, _ := c.Evaluate(1500, 1900); got {
		t.Fatal("below target should not fire")
	}
}

func TestFormatMilestoneNumber(t *testing.T) {
	for v, want := range map[float64]string{1000: "1,000", 2000: "2,000", 100000: "100,000", 100: "100"} {
		if got := FormatMilestoneNumber(v); got != want {
			t.Errorf("FormatMilestoneNumber(%v) = %q, want %q", v, got, want)
		}
	}
}
