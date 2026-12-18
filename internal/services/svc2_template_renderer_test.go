package services

import (
	"strings"
	"testing"
)

func TestTemplateRenderer_RenderTemplate_EdgeCases(t *testing.T) {
	r := NewTemplateRenderer()
	vars := r.CreateVariables("产品", "指标", 100, 150, "个")

	cases := []struct {
		name     string
		template string
		want     string
	}{
		{"empty", "", ""},
		{"no variables", "plain text", "plain text"},
		{"known variable", "${product_name}", "产品"},
		{"unknown variable preserved", "${nope}", "${nope}"},
		{"multiple variables", "${product_name}/${metric_name}", "产品/指标"},
		{"integer formatting", "${old_value}${unit} -> ${new_value}${unit}", "100个 -> 150个"},
		{"change value", "${change_value}", "50"},
		{"change percent", "${change_percent}", "50"},
		{"braces without dollar", "{product_name}", "{product_name}"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := r.RenderTemplate(tc.template, vars)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("RenderTemplate(%q) = %q, want %q", tc.template, got, tc.want)
			}
		})
	}

	// 浮点格式化
	floatVars := r.CreateVariables("P", "M", 100.5, 150.25, "")
	out, _ := r.RenderTemplate("${old_value}|${new_value}|${change_value}|${change_percent}", floatVars)
	if !strings.Contains(out, "100.50") || !strings.Contains(out, "150.25") {
		t.Fatalf("unexpected float formatting: %q", out)
	}
}

func TestTemplateRenderer_ValidateTemplate_EdgeCases(t *testing.T) {
	r := NewTemplateRenderer()

	valid := []string{
		"",
		"no variables here",
		"${product_name}",
		"${product_name} ${metric_name} ${old_value} ${new_value} ${change_value} ${change_percent} ${unit} ${timestamp}",
		"prefix ${unit} suffix",
	}
	for _, tmpl := range valid {
		if err := r.ValidateTemplate(tmpl); err != nil {
			t.Fatalf("ValidateTemplate(%q) should be valid, got %v", tmpl, err)
		}
	}

	invalid := []struct {
		name    string
		tmpl    string
		wantSub string
	}{
		{"unclosed brace", "${product_name", "大括号未正确闭合"},
		{"extra close", "${product_name}}", "大括号未正确闭合"},
		{"unknown variable", "${unknown_var}", "模板包含未知变量"},
		{"malformed name", "${product name}", "变量名格式不正确"},
		{"special char in name", "${pro-duct}", "变量名格式不正确"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			err := r.ValidateTemplate(tc.tmpl)
			if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("ValidateTemplate(%q) = %v, want contains %q", tc.tmpl, err, tc.wantSub)
			}
		})
	}
}

func TestTemplateRenderer_FormatFloat(t *testing.T) {
	cases := []struct {
		in   float64
		want string
	}{
		{0, "0"},
		{100, "100"},
		{-50, "-50"},
		{1.5, "1.50"},
		{3.14159, "3.14"},
		{-2.5, "-2.50"},
	}
	for _, tc := range cases {
		if got := formatFloat(tc.in); got != tc.want {
			t.Fatalf("formatFloat(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestTemplateRenderer_CreateVariables_ChangePercent(t *testing.T) {
	r := NewTemplateRenderer()

	vars := r.CreateVariables("P", "M", 200, 100, "unit")
	if vars.ChangeValue != -100 {
		t.Fatalf("change value = %v", vars.ChangeValue)
	}
	if vars.ChangePercent != -50 {
		t.Fatalf("change percent = %v", vars.ChangePercent)
	}
	if vars.Unit != "unit" {
		t.Fatalf("unit = %q", vars.Unit)
	}
	if vars.Timestamp == "" {
		t.Fatal("timestamp should be populated")
	}

	// 零基准负向变化 -> percent 保持 0
	vars = r.CreateVariables("P", "M", 0, -10, "")
	if vars.ChangePercent != 0 {
		t.Fatalf("expected 0 percent when base is zero and change negative, got %v", vars.ChangePercent)
	}
}

func TestTemplateRenderer_IsValidVariable(t *testing.T) {
	for _, v := range supportedVariables {
		if !isValidVariable(v) {
			t.Fatalf("supported variable %q should be valid", v)
		}
	}
	if isValidVariable("unknown") {
		t.Fatal("unknown variable should be invalid")
	}
}

func TestTemplateRenderer_Defaults(t *testing.T) {
	r := NewTemplateRenderer()
	if err := r.ValidateTemplate(r.GetDefaultTitleTemplate()); err != nil {
		t.Fatalf("default title invalid: %v", err)
	}
	if err := r.ValidateTemplate(r.GetDefaultContentTemplate()); err != nil {
		t.Fatalf("default content invalid: %v", err)
	}
}
