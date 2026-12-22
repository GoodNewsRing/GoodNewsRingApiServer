package services

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
)

// TemplateVariables 模板变量
type TemplateVariables struct {
	ProductName   string  `json:"product_name"`
	MetricName    string  `json:"metric_name"`
	OldValue      float64 `json:"old_value"`
	NewValue      float64 `json:"new_value"`
	ChangeValue   float64 `json:"change_value"`
	ChangePercent float64 `json:"change_percent"`
	Unit          string  `json:"unit"`
	Timestamp     string  `json:"timestamp"`
	// DashboardURL 是产品大屏的公开地址。通知里只有数值，用户收到微信后还得
	// 自己找入口；带上大屏链接，点一下就能看到「现在涨到多少、正在响什么」。
	// ProductURL 是产品详情页（需要登录），给需要在工单/日报里写「产品页」的场景。
	DashboardURL string `json:"dashboard_url"`
	ProductURL   string `json:"product_url"`
}

// TemplateRenderer 模板渲染器
type TemplateRenderer struct{}

// NewTemplateRenderer 创建模板渲染器
func NewTemplateRenderer() *TemplateRenderer {
	return &TemplateRenderer{}
}

// 支持的模板变量列表
var supportedVariables = []string{
	"product_name",
	"metric_name",
	"old_value",
	"new_value",
	"change_value",
	"change_percent",
	"unit",
	"timestamp",
	"dashboard_url",
	"product_url",
}

// RenderTemplate 渲染模板，替换变量
func (r *TemplateRenderer) RenderTemplate(template string, vars TemplateVariables) (string, error) {
	if template == "" {
		return "", nil
	}

	// 构建变量映射
	varMap := map[string]string{
		"product_name":   vars.ProductName,
		"metric_name":    vars.MetricName,
		"old_value":      formatFloat(vars.OldValue),
		"new_value":      formatFloat(vars.NewValue),
		"change_value":   formatFloat(vars.ChangeValue),
		"change_percent": formatFloat(vars.ChangePercent),
		"unit":           vars.Unit,
		"timestamp":      vars.Timestamp,
		"dashboard_url":  vars.DashboardURL,
		"product_url":    vars.ProductURL,
	}

	// 使用正则表达式替换变量 ${variable_name}
	re := regexp.MustCompile(`\$\{(\w+)\}`)
	result := re.ReplaceAllStringFunc(template, func(match string) string {
		// 提取变量名
		varName := strings.TrimPrefix(strings.TrimSuffix(match, "}"), "${")
		if value, exists := varMap[varName]; exists {
			return value
		}
		// 未知变量保持原样
		return match
	})

	return result, nil
}

// ValidateTemplate 验证模板语法
func (r *TemplateRenderer) ValidateTemplate(template string) error {
	if template == "" {
		return nil // 空模板是有效的
	}

	// 检查未闭合的大括号
	openCount := strings.Count(template, "${")
	closeCount := strings.Count(template, "}")

	// 简单检查：${ 和 } 的数量应该匹配
	if openCount != closeCount {
		return fmt.Errorf("模板语法错误：大括号未正确闭合")
	}

	// 检查是否有未知变量
	re := regexp.MustCompile(`\$\{(\w+)\}`)
	matches := re.FindAllStringSubmatch(template, -1)

	for _, match := range matches {
		if len(match) > 1 {
			varName := match[1]
			if !isValidVariable(varName) {
				return fmt.Errorf("模板包含未知变量: ${%s}，支持的变量: %s", varName, strings.Join(supportedVariables, ", "))
			}
		}
	}

	// 检查格式错误的变量引用（如 ${ 后面没有正确的变量名）
	malformedRe := regexp.MustCompile(`\$\{[^}]*[^a-zA-Z0-9_}][^}]*\}`)
	if malformedRe.MatchString(template) {
		return fmt.Errorf("模板语法错误：变量名格式不正确")
	}

	return nil
}

// GetDefaultTitleTemplate 获取默认标题模板
func (r *TemplateRenderer) GetDefaultTitleTemplate() string {
	return "🔔 ${product_name} - 指标变更通知"
}

// GetDefaultContentTemplate 获取默认内容模板
//
// 末尾带上大屏链接：通知的本职是「把人带到现场」。只报数值，用户还得
// 自己打开系统找入口；带一个免登录的大屏地址，点一下就是当前实时状态。
// 模板渲染时若 platformBaseURL 为空，${dashboard_url} 会被替换成空串，
// 这一行不会变成「链接：」这种残句——见 renderNotificationContent 的写法。
func (r *TemplateRenderer) GetDefaultContentTemplate() string {
	return `**产品**: ${product_name}
**指标**: ${metric_name}
**变更**: ${old_value}${unit} → ${new_value}${unit}
**变化量**: ${change_value}${unit} (${change_percent}%)
**时间**: ${timestamp}
**大屏**: ${dashboard_url}`
}

// CreateVariables 创建模板变量
func (r *TemplateRenderer) CreateVariables(productName, metricName string, oldValue, newValue float64, unit string) TemplateVariables {
	changeValue := newValue - oldValue
	var changePercent float64
	if oldValue != 0 {
		changePercent = (changeValue / oldValue) * 100
	} else if changeValue > 0 {
		changePercent = 100
	}

	return TemplateVariables{
		ProductName:   productName,
		MetricName:    metricName,
		OldValue:      oldValue,
		NewValue:      newValue,
		ChangeValue:   changeValue,
		ChangePercent: changePercent,
		Unit:          unit,
		Timestamp:     time.Now().Format("2006-01-02 15:04:05"),
	}
}

// DashboardURLForProduct 返回产品大屏的公开地址；未配置前端地址时返回空串。
// 大屏是公开路由（/products/:id/dashboard），放进通知里是安全的。
func DashboardURLForProduct(productID uint) string {
	if productID == 0 {
		return ""
	}
	base := frontendBaseURL()
	if base == "" {
		return ""
	}
	return fmt.Sprintf("%s/products/%d/dashboard", base, productID)
}

// ProductURLForProduct 返回产品详情页地址（需要登录）。
func ProductURLForProduct(productID uint) string {
	if productID == 0 {
		return ""
	}
	base := frontendBaseURL()
	if base == "" {
		return ""
	}
	return fmt.Sprintf("%s/products/%d", base, productID)
}

// frontendBaseURL 取前端基址：优先 FRONTEND_URL（与 SSO 回跳同一套配置），
// 其次 PUBLIC_BASE_URL 的主机（前端与 API 常是同域部署，例如
// gnr.myaigchub.cn 与 gnr-api.myaigchub.cn 共享域）。都没有时返回空串，
// 调用方据此不拼链接，而不是拼出 http://localhost 之类在群里点不开的地址。
func frontendBaseURL() string {
	if u := strings.TrimRight(strings.TrimSpace(os.Getenv("FRONTEND_URL")), "/"); u != "" {
		return u
	}
	if config.AppConfig != nil {
		if u := strings.TrimRight(strings.TrimSpace(config.AppConfig.FrontendURL), "/"); u != "" {
			return u
		}
	}
	return ""
}

// isValidVariable 检查变量名是否有效
func isValidVariable(varName string) bool {
	for _, v := range supportedVariables {
		if v == varName {
			return true
		}
	}
	return false
}

// formatFloat 格式化浮点数
func formatFloat(value float64) string {
	// 如果是整数，不显示小数点
	if value == float64(int64(value)) {
		return fmt.Sprintf("%.0f", value)
	}
	return fmt.Sprintf("%.2f", value)
}
