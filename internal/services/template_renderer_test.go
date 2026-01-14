package services

import (
	"strings"
	"testing"

	"github.com/leanovate/gopter"
	"github.com/leanovate/gopter/gen"
	"github.com/leanovate/gopter/prop"
)

// Feature: notification-enhancement, Property 10: Template Variable Replacement
// *For any* template containing variables ${product_name}, ${metric_name}, ${old_value},
// ${new_value}, ${change_value}, ${change_percent}, ${unit}, ${timestamp},
// the rendered output SHALL contain the actual values with no unreplaced variables.
// **Validates: Requirements 5.2**
func TestTemplateVariableReplacement(t *testing.T) {
	parameters := gopter.DefaultTestParameters()
	parameters.MinSuccessfulTests = 100

	properties := gopter.NewProperties(parameters)
	renderer := NewTemplateRenderer()

	properties.Property("all supported variables are replaced", prop.ForAll(
		func(productName, metricName, unit string, oldValue, newValue float64) bool {
			// 创建包含所有变量的模板
			template := "${product_name} ${metric_name} ${old_value} ${new_value} ${change_value} ${change_percent} ${unit} ${timestamp}"

			vars := renderer.CreateVariables(productName, metricName, oldValue, newValue, unit)
			result, err := renderer.RenderTemplate(template, vars)

			if err != nil {
				return false
			}

			// 验证结果中不包含未替换的变量
			if strings.Contains(result, "${") {
				return false
			}

			// 验证产品名称被正确替换
			if !strings.Contains(result, productName) {
				return false
			}

			// 验证指标名称被正确替换
			if !strings.Contains(result, metricName) {
				return false
			}

			return true
		},
		gen.AlphaString().WithLabel("productName"),
		gen.AlphaString().WithLabel("metricName"),
		gen.AlphaString().WithLabel("unit"),
		gen.Float64Range(-1000000, 1000000).WithLabel("oldValue"),
		gen.Float64Range(-1000000, 1000000).WithLabel("newValue"),
	))

	properties.Property("empty template returns empty string", prop.ForAll(
		func(productName string, oldValue, newValue float64) bool {
			vars := renderer.CreateVariables(productName, "metric", oldValue, newValue, "")
			result, err := renderer.RenderTemplate("", vars)
			return err == nil && result == ""
		},
		gen.AlphaString(),
		gen.Float64Range(-1000, 1000),
		gen.Float64Range(-1000, 1000),
	))

	properties.Property("unknown variables are preserved", prop.ForAll(
		func(productName string) bool {
			template := "${product_name} ${unknown_var}"
			vars := renderer.CreateVariables(productName, "metric", 0, 100, "")
			result, err := renderer.RenderTemplate(template, vars)

			if err != nil {
				return false
			}

			// 已知变量被替换
			if !strings.Contains(result, productName) {
				return false
			}

			// 未知变量保持原样
			if !strings.Contains(result, "${unknown_var}") {
				return false
			}

			return true
		},
		gen.AlphaString().SuchThat(func(s string) bool { return len(s) > 0 }),
	))

	properties.TestingRun(t)
}

// Feature: notification-enhancement, Property 11: Template Validation
// *For any* template with invalid syntax (unclosed braces, unknown variables),
// the validation SHALL return an error and the configuration SHALL NOT be saved.
// **Validates: Requirements 5.4**
func TestTemplateValidation(t *testing.T) {
	parameters := gopter.DefaultTestParameters()
	parameters.MinSuccessfulTests = 100

	properties := gopter.NewProperties(parameters)
	renderer := NewTemplateRenderer()

	properties.Property("valid templates pass validation", prop.ForAll(
		func(prefix, suffix string) bool {
			// 构建有效模板
			template := prefix + "${product_name}" + suffix
			err := renderer.ValidateTemplate(template)
			return err == nil
		},
		gen.AlphaString(),
		gen.AlphaString(),
	))

	properties.Property("empty template is valid", prop.ForAll(
		func(_ int) bool {
			err := renderer.ValidateTemplate("")
			return err == nil
		},
		gen.Int(),
	))

	properties.Property("templates with all supported variables are valid", prop.ForAll(
		func(_ int) bool {
			template := "${product_name} ${metric_name} ${old_value} ${new_value} ${change_value} ${change_percent} ${unit} ${timestamp}"
			err := renderer.ValidateTemplate(template)
			return err == nil
		},
		gen.Int(),
	))

	properties.TestingRun(t)
}

// 单元测试：验证特定边界情况
func TestTemplateRenderer_EdgeCases(t *testing.T) {
	renderer := NewTemplateRenderer()

	// 测试未闭合的大括号
	t.Run("unclosed braces should fail validation", func(t *testing.T) {
		err := renderer.ValidateTemplate("${product_name")
		if err == nil {
			t.Error("expected error for unclosed braces")
		}
	})

	// 测试未知变量
	t.Run("unknown variables should fail validation", func(t *testing.T) {
		err := renderer.ValidateTemplate("${unknown_variable}")
		if err == nil {
			t.Error("expected error for unknown variable")
		}
	})

	// 测试默认模板
	t.Run("default templates should be valid", func(t *testing.T) {
		titleErr := renderer.ValidateTemplate(renderer.GetDefaultTitleTemplate())
		contentErr := renderer.ValidateTemplate(renderer.GetDefaultContentTemplate())

		if titleErr != nil {
			t.Errorf("default title template is invalid: %v", titleErr)
		}
		if contentErr != nil {
			t.Errorf("default content template is invalid: %v", contentErr)
		}
	})

	// 测试变化百分比计算
	t.Run("change percent calculation", func(t *testing.T) {
		vars := renderer.CreateVariables("Product", "Metric", 100, 150, "")
		if vars.ChangePercent != 50 {
			t.Errorf("expected change percent 50, got %f", vars.ChangePercent)
		}

		// 从0开始的变化
		vars2 := renderer.CreateVariables("Product", "Metric", 0, 100, "")
		if vars2.ChangePercent != 100 {
			t.Errorf("expected change percent 100 for zero base, got %f", vars2.ChangePercent)
		}
	})
}
