package services

import "testing"

func TestNormalizeNotificationPolicy(t *testing.T) {
	cases := []struct {
		name      string
		trigger   string
		retries   int
		interval  int
		wantType  string
		wantRetry int
		wantEvery int
		wantErr   string
	}{
		{name: "empty uses defaults", trigger: "", retries: 0, interval: 0, wantType: "any_change", wantRetry: 3, wantEvery: 30},
		{name: "negative counts use defaults", trigger: "absolute", retries: -1, interval: -4, wantType: "absolute", wantRetry: 3, wantEvery: 30},
		{name: "positive values stay", trigger: "relative", retries: 5, interval: 12, wantType: "relative", wantRetry: 5, wantEvery: 12},
		{name: "any_change stays", trigger: "any_change", retries: 1, interval: 1, wantType: "any_change", wantRetry: 1, wantEvery: 1},
		{name: "unknown type", trigger: "delta", retries: 4, interval: 9, wantErr: "无效的触发类型，支持: any_change, absolute, relative"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeNotificationPolicy(tc.trigger, tc.retries, tc.interval)
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr {
					t.Fatalf("error = %v, want %q", err, tc.wantErr)
				}
				if got != (NotificationWritePolicy{}) {
					t.Fatalf("policy = %+v, want zero value", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.TriggerType != tc.wantType || got.MaxRetries != tc.wantRetry || got.RetryInterval != tc.wantEvery {
				t.Fatalf("policy = %+v", got)
			}
		})
	}
}

func TestNotificationTemplateFieldError(t *testing.T) {
	renderer := NewTemplateRenderer()
	validate := renderer.ValidateTemplate

	if err := NotificationTemplateFieldError("", "", validate); err != nil {
		t.Fatalf("empty templates: %v", err)
	}

	if err := NotificationTemplateFieldError("${product_name}", "${metric_name}", validate); err != nil {
		t.Fatalf("known variables: %v", err)
	}

	inner := validate("${not_a_real_var}")
	if inner == nil {
		t.Fatal("expected the shipped validator to reject an unknown variable")
	}

	titleErr := NotificationTemplateFieldError("${not_a_real_var}", "${product_name}", validate)
	if titleErr == nil || titleErr.Error() != "标题模板错误: "+inner.Error() {
		t.Fatalf("title error = %v", titleErr)
	}

	contentErr := NotificationTemplateFieldError("", "${not_a_real_var}", validate)
	if contentErr == nil || contentErr.Error() != "内容模板错误: "+inner.Error() {
		t.Fatalf("content error = %v", contentErr)
	}

	bothErr := NotificationTemplateFieldError("${not_a_real_var}", "${also_unknown}", validate)
	if bothErr == nil || bothErr.Error() != titleErr.Error() {
		t.Fatalf("title should win, got %v", bothErr)
	}
}
