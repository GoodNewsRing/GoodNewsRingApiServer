package models

import (
	"strings"
	"testing"
)

func firstActionOf(kind ActionKind, actions []ClientAction) *ClientAction {
	for i := range actions {
		if actions[i].Kind == kind {
			return &actions[i]
		}
	}
	return nil
}

func TestActionFromAlertSound(t *testing.T) {
	cases := []struct {
		name      string
		alert     MetricAlert
		wantKind  AudioKind
		wantMatch string
	}{
		{"builtin path", MetricAlert{AlertType: "audio", AudioType: "builtin", AudioFile: "/audios/bell"}, AudioKindBuiltin, BuiltinSoundPrefix},
		{"builtin id", MetricAlert{AlertType: "audio", AudioType: "builtin", AudioFile: "builtin:gong"}, AudioKindBuiltin, BuiltinSoundPrefix},
		{"custom upload path", MetricAlert{AlertType: "audio", AudioType: "custom", AudioFile: "/uploads/audios/1_2.mp3"}, AudioKindLegacy, "/uploads"},
		{"uploaded slug", MetricAlert{AlertType: "audio", AudioType: "custom", AudioFile: "/api/audio-files/abc123"}, AudioKindCustom, "abc123"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			actions := ActionFromAlert(&tc.alert, AlertActionContext{})
			if len(actions) != 1 || actions[0].Kind != ClientActionSound {
				t.Fatalf("expected one sound action, got %+v", actions)
			}
			if actions[0].Audio.Kind != string(tc.wantKind) {
				t.Fatalf("want audio kind %q got %q", tc.wantKind, actions[0].Audio.Kind)
			}
			if ref := actions[0].Audio.ID + actions[0].Audio.URL; !strings.Contains(ref, tc.wantMatch) {
				t.Fatalf("want reference containing %q, got %q", tc.wantMatch, ref)
			}
		})
	}
}

func TestActionFromAlertNonSoundKinds(t *testing.T) {
	ctx := AlertActionContext{Title: "Stars 增长了 5", Body: "Stars 从 10 增长到 15", SpeechText: "Stars 增长了 5个"}

	speech := ActionFromAlert(&MetricAlert{AlertType: "speech", VoiceType: "zh-CN-XiaoxiaoNeural"}, ctx)
	if len(speech) != 1 || speech[0].Kind != ClientActionSpeech || speech[0].Text != ctx.SpeechText {
		t.Fatalf("unexpected speech action: %+v", speech)
	}
	if speech[0].Voice != "zh-CN-XiaoxiaoNeural" {
		t.Fatalf("voice not carried: %+v", speech[0])
	}

	for _, kind := range []string{"browser_ping", "toast"} {
		actions := ActionFromAlert(&MetricAlert{AlertType: kind}, ctx)
		if len(actions) != 1 || actions[0].Kind != ActionKind(kind) {
			t.Fatalf("%s: unexpected action: %+v", kind, actions)
		}
		if actions[0].Title != ctx.Title || actions[0].Body != ctx.Body {
			t.Fatalf("%s: title/body not mapped: %+v", kind, actions[0])
		}
	}

	visual := ActionFromAlert(&MetricAlert{AlertType: "visual", AudioType: "celebrate"}, ctx)
	if len(visual) != 1 || visual[0].Intensity != VisualIntensityCelebrate {
		t.Fatalf("visual: unexpected action: %+v", visual)
	}
	// 非法强度回落到 notice
	visual = ActionFromAlert(&MetricAlert{AlertType: "visual", AudioType: "nope"}, ctx)
	if visual[0].Intensity != VisualIntensityNotice {
		t.Fatalf("invalid intensity should fall back to notice, got %q", visual[0].Intensity)
	}
}

func TestActionFromAlertUnknownType(t *testing.T) {
	if actions := ActionFromAlert(&MetricAlert{AlertType: "other"}, AlertActionContext{}); len(actions) != 0 {
		t.Fatalf("unknown alert type should yield no actions, got %+v", actions)
	}
	if actions := ActionFromAlert(nil, AlertActionContext{}); len(actions) != 0 {
		t.Fatalf("nil alert should yield no actions")
	}
}

func TestAlertPlanAppendDropsEmpty(t *testing.T) {
	plan := &AlertPlan{}
	plan.Append(
		ClientAction{Kind: ClientActionSound, Audio: AudioRef{Kind: "builtin"}}, // 无 id，空
		ClientAction{Kind: ClientActionSpeech, Text: "   "},                     // 空文本
		ClientAction{Kind: ClientActionSound, Audio: AudioRef{Kind: "builtin", ID: "bell"}},
	)
	if len(plan.Actions) != 1 || plan.Actions[0].Audio.ID != "builtin:bell" {
		t.Fatalf("empty actions should be dropped, got %+v", plan.Actions)
	}
	if !plan.HasActions() {
		t.Fatalf("expected plan to have actions")
	}
}

func TestFallbackAction(t *testing.T) {
	actions := FallbackAction("Stars", 5, "")
	a := firstActionOf(ClientActionSpeech, actions)
	if a == nil || !strings.Contains(a.Text, "Stars") || !strings.Contains(a.Text, "5") {
		t.Fatalf("unexpected fallback: %+v", actions)
	}
	if a := firstActionOf(ClientActionSpeech, FallbackAction("Stars", -2, "")); a == nil || !strings.Contains(a.Text, "下降了") {
		t.Fatalf("decrease should read as 下降")
	}
	if actions := FallbackAction("", 3, ""); len(actions) != 0 {
		t.Fatalf("empty metric name should not speak")
	}
	if actions := FallbackAction("Stars", 0, ""); len(actions) != 0 {
		t.Fatalf("zero change should not speak")
	}
}

func TestBuiltinAudiosAreSynthesizableIDs(t *testing.T) {
	audios := GetBuiltinAudios()
	if len(audios) < 100 {
		t.Fatalf("expected full builtin catalog, got %d", len(audios))
	}
	for _, a := range audios {
		if !strings.HasPrefix(a.File, BuiltinSoundPrefix) {
			t.Fatalf("builtin audio %q should use %q prefix, got %q", a.ID, BuiltinSoundPrefix, a.File)
		}
	}
}

// FallbackAction 是「什么都没配」时的兜底播报，方向文案必须与变化方向一致：
// 下降时不能拼出「下降了 -10」。
func TestFallbackActionDirection(t *testing.T) {
	up := FallbackAction("Stars", 10, "voice")
	if len(up) != 1 || up[0].Kind != ClientActionSpeech {
		t.Fatalf("expected speech action, got %+v", up)
	}
	if !containsAll(up[0].Text, "Stars", "增长了", "10") {
		t.Fatalf("unexpected up text: %q", up[0].Text)
	}

	down := FallbackAction("Stars", -10, "voice")
	if len(down) != 1 {
		t.Fatalf("expected speech action, got %+v", down)
	}
	if !containsAll(down[0].Text, "下降了", "10") {
		t.Fatalf("unexpected down text: %q", down[0].Text)
	}
	if containsAll(down[0].Text, "-10") {
		t.Fatalf("down text must not contain a negative amount: %q", down[0].Text)
	}

	if actions := FallbackAction("", 5, "voice"); len(actions) != 0 {
		t.Fatalf("empty metric name should produce no action, got %+v", actions)
	}
	if actions := FallbackAction("Stars", 0, "voice"); len(actions) != 0 {
		t.Fatalf("zero change should produce no action, got %+v", actions)
	}
}

func containsAll(s string, parts ...string) bool {
	for _, part := range parts {
		if !strings.Contains(s, part) {
			return false
		}
	}
	return true
}
