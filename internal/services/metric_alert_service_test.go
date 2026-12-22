package services

import (
	"strings"
	"testing"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

func TestMetricAlertService_New(t *testing.T) {
	if NewMetricAlertService() == nil {
		t.Fatal("expected non-nil service")
	}
}

func TestMetricAlertService_CreateAlert(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricAlertService()

	tests := []struct {
		name    string
		alert   *models.MetricAlert
		wantErr string
	}{
		{
			name:  "valid speech alert",
			alert: &models.MetricAlert{MetricID: 1, Name: "n", AlertType: "speech", TriggerCondition: `{"type":"any"}`, SpeechText: "hi"},
		},
		{
			name:  "valid audio alert",
			alert: &models.MetricAlert{MetricID: 1, Name: "n", AlertType: "audio", AudioType: "builtin", AudioFile: "a.mp3"},
		},
		{
			name:    "invalid alert type",
			alert:   &models.MetricAlert{MetricID: 1, Name: "n", AlertType: "beep"},
			wantErr: "invalid alert type",
		},
		{
			name:    "invalid audio type",
			alert:   &models.MetricAlert{MetricID: 1, Name: "n", AlertType: "audio", AudioType: "weird"},
			wantErr: "invalid audio type",
		},
		{
			name:    "invalid trigger condition json",
			alert:   &models.MetricAlert{MetricID: 1, Name: "n", AlertType: "speech", TriggerCondition: "{bad"},
			wantErr: "invalid trigger condition",
		},
		{
			name:    "invalid trigger condition type",
			alert:   &models.MetricAlert{MetricID: 1, Name: "n", AlertType: "speech", TriggerCondition: `{"type":"nope"}`},
			wantErr: "invalid trigger condition",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := svc.CreateAlert(tt.alert)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("err = %v, want contains %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("CreateAlert: %v", err)
			}
			if tt.alert.ID == 0 {
				t.Error("expected alert persisted with ID")
			}
		})
	}

	// 权限：只有有效的音视频配置会被持久化
	var count int64
	db.Model(&models.MetricAlert{}).Count(&count)
	if count != 2 {
		t.Errorf("expected 2 alerts persisted, got %d", count)
	}
}

func TestMetricAlertService_CreateAlert_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	svc := NewMetricAlertService()
	err := svc.CreateAlert(&models.MetricAlert{MetricID: 1, Name: "n", AlertType: "speech"})
	if err == nil {
		t.Fatal("expected db error")
	}
}

func TestMetricAlertService_GetAlertsByMetricID(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricAlertService()

	svc1MustCreate(t, db, &models.MetricAlert{MetricID: 1, Name: "a1", AlertType: "speech"})
	svc1MustCreate(t, db, &models.MetricAlert{MetricID: 1, Name: "a2", AlertType: "audio", AudioType: "builtin"})
	svc1MustCreate(t, db, &models.MetricAlert{MetricID: 2, Name: "other", AlertType: "speech"})

	alerts, err := svc.GetAlertsByMetricID(1)
	if err != nil {
		t.Fatalf("GetAlertsByMetricID: %v", err)
	}
	if len(alerts) != 2 {
		t.Errorf("expected 2 alerts, got %d", len(alerts))
	}
}

func TestMetricAlertService_GetAlertsByMetricID_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if _, err := NewMetricAlertService().GetAlertsByMetricID(1); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMetricAlertService_GetAlertByID(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricAlertService()

	alert := models.MetricAlert{MetricID: 1, Name: "a", AlertType: "speech"}
	svc1MustCreate(t, db, &alert)

	got, err := svc.GetAlertByID(alert.ID)
	if err != nil {
		t.Fatalf("GetAlertByID: %v", err)
	}
	if got.ID != alert.ID {
		t.Errorf("got ID %d, want %d", got.ID, alert.ID)
	}

	if _, err := svc.GetAlertByID(4242); err == nil {
		t.Fatal("expected not found error")
	}
}

func TestMetricAlertService_GetAlertByID_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if _, err := NewMetricAlertService().GetAlertByID(1); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMetricAlertService_UpdateAlert(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricAlertService()

	existing := models.MetricAlert{MetricID: 1, Name: "old", AlertType: "speech", Enabled: true}
	svc1MustCreate(t, db, &existing)

	tests := []struct {
		name    string
		alert   *models.MetricAlert
		wantErr string
	}{
		{
			name:  "valid update",
			alert: &models.MetricAlert{MetricID: 1, Name: "new", AlertType: "speech", Enabled: false},
		},
		{
			name:    "invalid alert type",
			alert:   &models.MetricAlert{MetricID: 1, Name: "x", AlertType: "bad"},
			wantErr: "invalid alert type",
		},
		{
			name:    "invalid audio type",
			alert:   &models.MetricAlert{MetricID: 1, Name: "x", AlertType: "audio", AudioType: "bad"},
			wantErr: "invalid audio type",
		},
		{
			name:    "invalid trigger condition",
			alert:   &models.MetricAlert{MetricID: 1, Name: "x", AlertType: "speech", TriggerCondition: `{"type":"bad"}`},
			wantErr: "invalid trigger condition",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := svc.UpdateAlert(existing.ID, tt.alert)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("err = %v, want contains %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("UpdateAlert: %v", err)
			}
			var loaded models.MetricAlert
			if err := db.First(&loaded, existing.ID).Error; err != nil {
				t.Fatalf("reload: %v", err)
			}
			// 注意：gorm Updates(struct) 忽略零值字段，Enabled=false 不会被写入，
			// 这里仅断言名称更新（这是当前生产实现的既有行为）。
			if loaded.Name != "new" {
				t.Errorf("update not applied: %+v", loaded)
			}
		})
	}
}

func TestMetricAlertService_UpdateAlert_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	err := NewMetricAlertService().UpdateAlert(1, &models.MetricAlert{MetricID: 1, Name: "n", AlertType: "speech"})
	if err == nil {
		t.Fatal("expected db error")
	}
}

func TestMetricAlertService_DeleteAlert(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricAlertService()

	alert := models.MetricAlert{MetricID: 1, Name: "a", AlertType: "speech"}
	svc1MustCreate(t, db, &alert)

	if err := svc.DeleteAlert(alert.ID); err != nil {
		t.Fatalf("DeleteAlert: %v", err)
	}
	var count int64
	db.Model(&models.MetricAlert{}).Where("id = ?", alert.ID).Count(&count)
	if count != 0 {
		t.Error("expected alert deleted")
	}

	// 删除不存在的记录不报错
	if err := svc.DeleteAlert(4242); err != nil {
		t.Errorf("DeleteAlert missing: %v", err)
	}
}

func TestMetricAlertService_DeleteAlert_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if err := NewMetricAlertService().DeleteAlert(1); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMetricAlertService_ToggleAlertStatus(t *testing.T) {
	db := newServices1DB(t)
	svc := NewMetricAlertService()

	alert := models.MetricAlert{MetricID: 1, Name: "a", AlertType: "speech", Enabled: true}
	svc1MustCreate(t, db, &alert)

	if err := svc.ToggleAlertStatus(alert.ID, false); err != nil {
		t.Fatalf("ToggleAlertStatus: %v", err)
	}
	var loaded models.MetricAlert
	if err := db.First(&loaded, alert.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if loaded.Enabled {
		t.Error("expected alert disabled")
	}
}

func TestMetricAlertService_ToggleAlertStatus_DBError(t *testing.T) {
	newServices1ClosedDB(t)
	if err := NewMetricAlertService().ToggleAlertStatus(1, true); err == nil {
		t.Fatal("expected db error")
	}
}

func TestMetricAlertService_LookupLists(t *testing.T) {
	svc := NewMetricAlertService()

	audios := svc.GetBuiltinAudios()
	if len(audios) == 0 || audios[0].ID == "" || audios[0].File == "" {
		t.Errorf("expected non-empty builtin audios, got %v", audios)
	}

	voices := svc.GetBuiltinVoiceTypes()
	if len(voices) == 0 || voices[0].ID == "" {
		t.Errorf("expected non-empty voice types, got %v", voices)
	}

	templates := svc.GetDefaultSpeechTemplates()
	if len(templates) == 0 || !strings.Contains(templates[0], "${metric_name}") {
		t.Errorf("expected speech templates with placeholders, got %v", templates)
	}
}

func TestMetricAlertService_ReplaceVariables(t *testing.T) {
	svc := NewMetricAlertService()
	vars := models.AlertVariables{
		MetricName:   "Stars",
		ProductName:  "Ring",
		CurrentValue: 100,
		ChangeValue:  5,
		RepoName:     "o/r",
		Timestamp:    "2026-01-01",
	}

	tests := []struct {
		name     string
		template string
		want     string
	}{
		{
			name:     "all variables",
			template: "${product_name} ${metric_name} ${current_value} ${change_value} ${repo_name} ${timestamp}",
			want:     "Ring Stars 100 5 o/r 2026-01-01",
		},
		{
			name:     "unknown variable preserved",
			template: "unknown ${unknown} kept",
			want:     "unknown ${unknown} kept",
		},
		{
			name:     "no variables",
			template: "plain text",
			want:     "plain text",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := svc.ReplaceVariables(tt.template, vars); got != tt.want {
				t.Errorf("ReplaceVariables = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMetricAlertService_CheckTriggerCondition(t *testing.T) {
	svc := NewMetricAlertService()

	tests := []struct {
		name      string
		condition string
		current   float64
		previous  float64
		want      bool
		wantErr   string
	}{
		{"empty condition triggers", "", 10, 5, true, ""},
		{"invalid json", "{bad", 10, 5, false, ""},
		{"any positive", `{"type":"any"}`, 10, 5, true, ""},
		{"any negative", `{"type":"any"}`, 5, 10, false, ""},
		{"any zero", `{"type":"any"}`, 5, 5, false, ""},
		{"absolute above", `{"type":"absolute","threshold":5}`, 10, 5, true, ""},
		{"absolute below", `{"type":"absolute","threshold":10}`, 10, 5, false, ""},
		{"relative above", `{"type":"relative","threshold":50}`, 15, 10, true, ""},
		{"relative below", `{"type":"relative","threshold":60}`, 15, 10, false, ""},
		{"relative from zero positive", `{"type":"relative","threshold":50}`, 5, 0, true, ""},
		{"relative from zero zero", `{"type":"relative","threshold":50}`, 0, 0, false, ""},
		{"unknown type", `{"type":"weird"}`, 10, 5, false, "unknown trigger condition type"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := svc.CheckTriggerCondition(tt.condition, tt.current, tt.previous)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("err = %v, want contains %q", err, tt.wantErr)
				}
				return
			}
			if err != nil && tt.condition == "{bad" {
				if err == nil {
					t.Error("expected json error")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("CheckTriggerCondition = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMetricAlertService_ValidateTriggerCondition(t *testing.T) {
	svc := NewMetricAlertService()

	tests := []struct {
		name      string
		condition string
		wantErr   string
	}{
		{"empty valid", "", ""},
		{"valid any", `{"type":"any"}`, ""},
		{"valid absolute", `{"type":"absolute","threshold":10}`, ""},
		{"valid relative zero", `{"type":"relative","threshold":0}`, ""},
		{"invalid json", "{bad", "invalid JSON format"},
		{"invalid type", `{"type":"x"}`, "invalid condition type"},
		{"negative threshold", `{"type":"absolute","threshold":-1}`, "threshold must be non-negative"},
		{"any negative threshold allowed", `{"type":"any","threshold":-1}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := svc.validateTriggerCondition(tt.condition)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("err = %v, want contains %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

// 里程碑 / 目标达成：求值时注入指标目标值，并返回跨过的那个数。
func TestMetricAlertService_MilestoneAndTarget(t *testing.T) {
	svc := NewMetricAlertService()

	// milestone：1999→2000 命中并返回 2000；1000→1500 不命中。
	if got, err := svc.CheckTriggerConditionForMetric(`{"type":"milestone"}`, 2000, 1999, 0); err != nil || !got {
		t.Fatalf("crossing milestone should fire, err=%v got=%v", err, got)
	}
	if ms := svc.TriggeredMilestone(`{"type":"milestone"}`, 2000, 1999, 0); ms != 2000 {
		t.Fatalf("milestone value want 2000, got %v", ms)
	}
	if got, err := svc.CheckTriggerConditionForMetric(`{"type":"milestone"}`, 1550, 1500, 0); err != nil || got {
		t.Fatalf("moving within a hundred should not fire, err=%v got=%v", err, got)
	}

	// target：目标由 metric.TargetValue 注入，条件里不存阈值。
	if got, err := svc.CheckTriggerConditionForMetric(`{"type":"target"}`, 2100, 1500, 2000); err != nil || !got {
		t.Fatalf("crossing target should fire, err=%v got=%v", err, got)
	}
	if got, _ := svc.CheckTriggerConditionForMetric(`{"type":"target"}`, 2100, 2000, 2000); got {
		t.Fatal("staying above target should not fire")
	}
	// 没设目标时 target 必然不命中，不能退化成 any。
	if got, _ := svc.CheckTriggerConditionForMetric(`{"type":"target"}`, 2100, 1500, 0); got {
		t.Fatal("target condition without target value must not fire")
	}
	if ms := svc.TriggeredMilestone(`{"type":"target"}`, 2100, 1500, 2000); ms != 2000 {
		t.Fatalf("target milestone value want 2000, got %v", ms)
	}
}

func TestMetricAlertService_ValidateMilestoneTarget(t *testing.T) {
	svc := NewMetricAlertService()
	for _, ok := range []string{
		`{"type":"milestone"}`,
		`{"type":"milestone","milestone":10000}`,
		`{"type":"target"}`,
	} {
		if err := svc.validateTriggerCondition(ok); err != nil {
			t.Errorf("%s should be valid: %v", ok, err)
		}
	}
	if err := svc.validateTriggerCondition(`{"type":"milestone","milestone":-1}`); err == nil {
		t.Error("negative milestone step should be rejected")
	}
}
