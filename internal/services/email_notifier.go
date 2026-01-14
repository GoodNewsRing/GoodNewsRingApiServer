package services

import (
	"encoding/json"
	"fmt"
	"net/smtp"
	"os"
	"strings"
	"time"
)

// EmailNotifier 邮件通知发送器
type EmailNotifier struct {
	smtpHost     string
	smtpPort     string
	smtpUser     string
	smtpPassword string
	fromAddress  string
}

// EmailConfig 邮件配置
type EmailConfig struct {
	Recipients      []string `json:"recipients"`
	SubjectTemplate string   `json:"subject_template"`
	BodyTemplate    string   `json:"body_template"`
}

// NewEmailNotifier 创建邮件通知发送器
func NewEmailNotifier() *EmailNotifier {
	return &EmailNotifier{
		smtpHost:     getEnvOrDefault("SMTP_HOST", "smtp.gmail.com"),
		smtpPort:     getEnvOrDefault("SMTP_PORT", "587"),
		smtpUser:     os.Getenv("SMTP_USER"),
		smtpPassword: os.Getenv("SMTP_PASSWORD"),
		fromAddress:  getEnvOrDefault("SMTP_FROM", os.Getenv("SMTP_USER")),
	}
}

func getEnvOrDefault(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

// Send 发送邮件通知
func (n *EmailNotifier) Send(config EmailConfig, data NotificationData) error {
	if n.smtpUser == "" || n.smtpPassword == "" {
		return fmt.Errorf("SMTP 配置不完整，请设置 SMTP_USER 和 SMTP_PASSWORD 环境变量")
	}

	if len(config.Recipients) == 0 {
		return fmt.Errorf("收件人列表为空")
	}

	// 替换模板变量
	subject := replaceTemplateVariables(config.SubjectTemplate, data)
	body := replaceTemplateVariables(config.BodyTemplate, data)

	// 构建邮件内容
	message := buildEmailMessage(n.fromAddress, config.Recipients, subject, body)

	// 设置 SMTP 认证
	auth := smtp.PlainAuth("", n.smtpUser, n.smtpPassword, n.smtpHost)

	// 发送邮件
	addr := fmt.Sprintf("%s:%s", n.smtpHost, n.smtpPort)
	err := smtp.SendMail(addr, auth, n.fromAddress, config.Recipients, []byte(message))
	if err != nil {
		return fmt.Errorf("发送邮件失败: %w", err)
	}

	return nil
}

// SendTest 发送测试邮件
func (n *EmailNotifier) SendTest(config EmailConfig) error {
	testData := NotificationData{
		MetricName:    "测试指标",
		ProductName:   "测试产品",
		OldValue:      "100",
		NewValue:      "150",
		Change:        "+50",
		ChangePercent: "50%",
		Timestamp:     time.Now().Format("2006-01-02 15:04:05"),
	}
	return n.Send(config, testData)
}

// buildEmailMessage 构建邮件消息
func buildEmailMessage(from string, to []string, subject, body string) string {
	var builder strings.Builder

	builder.WriteString(fmt.Sprintf("From: %s\r\n", from))
	builder.WriteString(fmt.Sprintf("To: %s\r\n", strings.Join(to, ", ")))
	builder.WriteString(fmt.Sprintf("Subject: %s\r\n", subject))
	builder.WriteString("MIME-Version: 1.0\r\n")
	builder.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	builder.WriteString("\r\n")
	builder.WriteString(body)

	return builder.String()
}

// ParseEmailConfig 解析邮件配置
func ParseEmailConfig(configJSON string) (*EmailConfig, error) {
	var config EmailConfig
	if err := json.Unmarshal([]byte(configJSON), &config); err != nil {
		return nil, fmt.Errorf("解析邮件配置失败: %w", err)
	}
	return &config, nil
}
