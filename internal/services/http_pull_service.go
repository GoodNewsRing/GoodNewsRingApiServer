package services

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	neturl "net/url"
	"strconv"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

type HttpPullService struct {
	metricService *MetricService
	// allowPrivateHost 仅测试用：放行 httptest.Server 的本机地址。生产构造返回 false。
	allowPrivateHost bool
}

func NewHttpPullService() *HttpPullService {
	return &HttpPullService{
		metricService: NewMetricService(),
	}
}

// newHttpPullServiceForTest 允许访问本机地址的构造，仅用于单元测试注入 httptest.Server。
func newHttpPullServiceForTest() *HttpPullService {
	return &HttpPullService{
		metricService:    NewMetricService(),
		allowPrivateHost: true,
	}
}

// HttpPullConfig HTTP拉取配置
type HttpPullConfig struct {
	Mode              string            `json:"mode"`              // "pull"
	ApiUrl            string            `json:"apiUrl"`            // API地址
	ResponseValuePath string            `json:"responseValuePath"` // 响应值路径，如 "value" 或 "data.value"
	PullInterval      string            `json:"pullInterval"`      // 拉取间隔，如 "5hour", "30min"
	Headers           map[string]string `json:"headers"`           // 请求头
	AuthToken         string            `json:"authToken"`         // 认证令牌
}

// PullMetricData 拉取指标数据
func (s *HttpPullService) PullMetricData(metricID uint) error {
	// 获取指标信息
	metric, err := s.metricService.GetMetricByID(metricID)
	if err != nil {
		return fmt.Errorf("获取指标信息失败: %v", err)
	}

	// 检查指标是否启用
	if !metric.Enabled {
		return fmt.Errorf("指标已禁用: %d", metricID)
	}

	// 检查指标类型
	if metric.Type != "http_api" {
		return fmt.Errorf("指标类型不是http_api: %s", metric.Type)
	}

	// 解析配置
	var config HttpPullConfig
	if err := json.Unmarshal([]byte(metric.Config), &config); err != nil {
		return fmt.Errorf("解析指标配置失败: %v", err)
	}

	// 检查是否为pull模式
	if config.Mode != "pull" {
		return fmt.Errorf("指标不是pull模式: %s", config.Mode)
	}

	// 拉取数据
	value, err := s.fetchDataFromAPI(config)
	if err != nil {
		// %w 而非 %v：外面要 errors.As 认出 PullTargetError / 超时，决定「一次就告警」。
		return fmt.Errorf("拉取API数据失败: %w", err)
	}

	// 创建指标报告。
	// 上报人记产品 owner，而不是写死的 1：user_id=1 通常是 Guest（建库时先创建的
	// 就是游客账号），而「游客数据重置任务」按 user_id 清理上报时会把真实产品的
	// 历史曲线一起删掉（2026-12-18 线上实际发生过）。记到 owner 名下，归属与租户
	// 语义都正确。
	report := &models.MetricReport{
		MetricID:  metricID,
		ProductID: metric.ProductID,
		UserID:    ReportUserIDForProduct(metric.ProductID),
		Value:     value,
		Message:   "Auto pulled from HTTP API",
	}

	if err := s.metricService.ReportMetric(report); err != nil {
		return fmt.Errorf("保存指标数据失败: %w", err)
	}

	return nil
}

// fetchDataFromAPI 从API获取数据
//
// 拉取地址由指标配置给出，属于用户可控输入。这里在请求前做 SSRF 防护：
// 拒绝非 http/https、解析到回环/私有/链路本地/云元数据地址的目标，并在
// 重定向阶段再次校验，避免通过 302 跳到内网。
func (s *HttpPullService) fetchDataFromAPI(config HttpPullConfig) (float64, error) {
	if !s.allowPrivateHost {
		if err := validatePullURL(config.ApiUrl); err != nil {
			return 0, err
		}
	}

	// 创建HTTP请求
	req, err := http.NewRequest("GET", config.ApiUrl, nil)
	if err != nil {
		return 0, fmt.Errorf("创建HTTP请求失败: %v", err)
	}

	// 设置请求头
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "GoodNewsRing-HttpPull/1.0")
	if config.AuthToken != "" {
		req.Header.Set("Authorization", "Bearer "+config.AuthToken)
	}
	for key, value := range config.Headers {
		req.Header.Set(key, value)
	}

	// 创建带超时的客户端。重定向目标同样要校验，否则 302 到内网可绕过首跳检查。
	client := &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        100,
			MaxIdleConnsPerHost: 10,
			IdleConnTimeout:     90 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("重定向次数过多")
			}
			return validatePullURL(req.URL.String())
		},
	}

	// 发送请求
	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("发送HTTP请求失败: %w", err)
	}
	defer resp.Body.Close()

	// 检查响应状态
	if resp.StatusCode != http.StatusOK {
		// 读取错误响应体以获取更多信息
		body, _ := io.ReadAll(resp.Body)
		// 用 PullTargetError 而不是普通字符串：目标端明确拒绝（4xx/5xx）一次就
		// 值得告警，连续 3 次才报会让用户晚十几分钟知道「接口挂了」。
		return 0, &PullTargetError{
			StatusCode: resp.StatusCode,
			Detail:     truncateRunes(string(body), 200),
		}
	}

	// 读取响应体
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, fmt.Errorf("读取响应体失败: %w", err)
	}

	// 检查响应体是否为空
	if len(body) == 0 {
		return 0, fmt.Errorf("API返回空响应")
	}

	// 解析JSON响应
	var responseData interface{}
	if err := json.Unmarshal(body, &responseData); err != nil {
		return 0, fmt.Errorf("解析JSON响应失败: %v, 响应内容: %s", err, string(body))
	}

	// 根据路径提取值
	value, err := s.extractValueFromResponse(responseData, config.ResponseValuePath)
	if err != nil {
		// 响应 200 但取不到配置里的字段：多半是对端改了响应形状或字段名写错，
		// 不会自愈，按「目标端不满足契约」一次就告警，而不是等连续 3 次。
		return 0, &PullTargetError{Detail: fmt.Sprintf("提取响应值失败（字段 %s）: %v, 响应数据: %v", config.ResponseValuePath, err, responseData)}
	}

	return value, nil
}

// extractValueFromResponse 从响应中提取值
func (s *HttpPullService) extractValueFromResponse(data interface{}, path string) (float64, error) {
	if path == "" {
		return 0, fmt.Errorf("响应值路径为空")
	}

	// 分割路径
	parts := strings.Split(path, ".")
	current := data

	// 逐级访问
	for _, part := range parts {
		switch v := current.(type) {
		case map[string]interface{}:
			if val, exists := v[part]; exists {
				current = val
			} else {
				return 0, fmt.Errorf("路径 %s 不存在", part)
			}
		default:
			return 0, fmt.Errorf("无法访问路径 %s", part)
		}
	}

	// 转换为float64
	switch v := current.(type) {
	case float64:
		return v, nil
	case int:
		return float64(v), nil
	case string:
		if val, err := strconv.ParseFloat(v, 64); err == nil {
			return val, nil
		}
		return 0, fmt.Errorf("无法将字符串 %s 转换为数字", v)
	default:
		return 0, fmt.Errorf("无法将类型 %T 转换为数字", v)
	}
}

// GetHttpPullMetrics 获取所有HTTP Pull类型的指标
func (s *HttpPullService) GetHttpPullMetrics() ([]models.Metric, error) {
	var metrics []models.Metric

	// 查询所有启用的http_api类型指标
	if err := database.DB.Where("type = ? AND enabled = ?", "http_api", true).Find(&metrics).Error; err != nil {
		return nil, fmt.Errorf("查询HTTP Pull指标失败: %v", err)
	}

	// 过滤出pull模式的指标
	var pullMetrics []models.Metric
	for _, metric := range metrics {
		var config HttpPullConfig
		if err := json.Unmarshal([]byte(metric.Config), &config); err != nil {
			continue // 跳过配置错误的指标
		}
		if config.Mode == "pull" {
			pullMetrics = append(pullMetrics, metric)
		}
	}

	return pullMetrics, nil
}

// ParsePullInterval 解析拉取间隔
func (s *HttpPullService) ParsePullInterval(interval string) (time.Duration, error) {
	if interval == "" {
		return 5 * time.Minute, nil // 默认5分钟
	}

	// 解析间隔字符串，如 "5hour", "30min", "10s"
	if strings.HasSuffix(interval, "hour") {
		hours, err := strconv.Atoi(strings.TrimSuffix(interval, "hour"))
		if err != nil {
			return 0, fmt.Errorf("无效的小时格式: %s", interval)
		}
		return time.Duration(hours) * time.Hour, nil
	}

	if strings.HasSuffix(interval, "min") {
		minutes, err := strconv.Atoi(strings.TrimSuffix(interval, "min"))
		if err != nil {
			return 0, fmt.Errorf("无效的分钟格式: %s", interval)
		}
		return time.Duration(minutes) * time.Minute, nil
	}

	if strings.HasSuffix(interval, "s") {
		seconds, err := strconv.Atoi(strings.TrimSuffix(interval, "s"))
		if err != nil {
			return 0, fmt.Errorf("无效的秒格式: %s", interval)
		}
		return time.Duration(seconds) * time.Second, nil
	}

	return 0, fmt.Errorf("无效的间隔格式: %s", interval)
}

// validatePullURL 拒绝指向本机、私有网段、链路本地与云元数据地址的拉取目标。
// 名字解析结果也要检查，避免用域名指向 127.0.0.1 绕过。
func validatePullURL(raw string) error {
	u, err := neturl.Parse(raw)
	if err != nil {
		return fmt.Errorf("无效的拉取地址: %v", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("拉取地址仅支持 http/https")
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("拉取地址缺少主机名")
	}

	ips, err := net.LookupIP(host)
	if err != nil || len(ips) == 0 {
		// 无法解析时退回对字面量的检查；请求本身会因 DNS 失败而中止。
		if ip := net.ParseIP(host); ip != nil {
			ips = []net.IP{ip}
		}
	}
	for _, ip := range ips {
		if isDisallowedIP(ip) {
			return fmt.Errorf("拉取地址不允许访问内网或本机地址: %s", ip)
		}
	}
	return nil
}

var disallowedCIDRs = func() []*net.IPNet {
	list := []string{
		"0.0.0.0/8",      // 本网络
		"10.0.0.0/8",     // 私有
		"100.64.0.0/10",  // CGNAT
		"127.0.0.0/8",    // 回环
		"169.254.0.0/16", // 链路本地（含 169.254.169.254 云元数据）
		"172.16.0.0/12",  // 私有
		"192.168.0.0/16", // 私有
		"::1/128",        // IPv6 回环
		"fc00::/7",       // IPv6 唯一本地
		"fe80::/10",      // IPv6 链路本地
	}
	var nets []*net.IPNet
	for _, c := range list {
		if _, n, err := net.ParseCIDR(c); err == nil {
			nets = append(nets, n)
		}
	}
	return nets
}()

// isDisallowedIP 判断解析到的 IP 是否落在禁止网段。
func isDisallowedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.To4() != nil {
		// IPv4，含 IPv4 映射的 IPv6
		ip = ip.To4()
	} else if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip.IsLoopback() || ip.IsUnspecified() {
		return true
	}
	// 此前 ip.To4() 已把 IPv4（含 ::ffff: 映射）规整为 4 字节地址，
	// 这里只会用 IPv6 CIDR 判断，不会误吞公网 IPv4。
	for _, n := range disallowedCIDRs {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}
