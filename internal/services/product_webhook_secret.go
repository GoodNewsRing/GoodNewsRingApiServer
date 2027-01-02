package services

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// GitHub webhook 的 secret 是一把「谁调的」的钥匙，而不是「这条 URL 属于谁」的
// 钥匙（后者是产品级的 webhook token，会出现在详情页、场景页与截图里）。
// 没有它，任何人只要看到过那条 URL 就能伪造一次 star/fork 变化，把用户的曲线、
// 大屏事件与提醒全部刷起来——而这正是这个产品最依赖的数据可信度。

const (
	// webhookSecretMinLen 是接受的最小长度。GitHub 自己的默认值是随机生成的 32+ 字符，
	// 手填时也至少拦掉「123456」这种；更短的值同一秒内可以被穷举命中。
	webhookSecretMinLen = 8
	webhookSecretMaxLen = 200
)

var (
	// ErrWebhookSecretTooShort 表示手填的 secret 太短，无法承担 HMAC 校验。
	ErrWebhookSecretTooShort = errors.New("webhook secret 至少需要 8 个字符")
	// ErrWebhookSecretTooLong 表示手填的 secret 超出列宽。
	ErrWebhookSecretTooLong = errors.New("webhook secret 不能超过 200 个字符")
)

// GenerateWebhookSecret 生成一个 32 字节随机 secret（64 位十六进制）。
// 用户点「生成密钥」时走这里，拿到后可一键复制到 GitHub 仓库设置里。
func GenerateWebhookSecret() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// VerifyGitHubWebhookSignature 校验 X-Hub-Signature-256。
// 签名 = "sha256=" + hex(HMAC-SHA256(secret, 原始 body))，必须用**原始请求字节**
// 参与计算：经 gin 二次序列化后的 JSON 键序与空白都会变化，结果对不上。
// 比对用 hmac.Equal（常数时间），避免按字节比较泄露前缀信息。
func VerifyGitHubWebhookSignature(secret string, body []byte, signatureHeader string) bool {
	if secret == "" {
		return false
	}
	header := strings.TrimSpace(signatureHeader)
	const prefix = "sha256="
	if !strings.HasPrefix(header, prefix) {
		return false
	}
	got, err := hex.DecodeString(strings.TrimPrefix(header, prefix))
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	want := mac.Sum(nil)
	return hmac.Equal(want, got)
}

// SetProductWebhookSecret 设置产品的 webhook secret。
// secret 为空时表示「帮我生成一个」：生成的值会随返回值交给调用方一次，
// 供用户复制到 GitHub；后续任何读接口都只回 secret_set 布尔，绝不回显明文。
func (s *ProductService) SetProductWebhookSecret(productID uint, secret string) (string, error) {
	effective := strings.TrimSpace(secret)
	if effective == "" {
		generated, err := GenerateWebhookSecret()
		if err != nil {
			return "", err
		}
		effective = generated
	} else {
		if len(effective) < webhookSecretMinLen {
			return "", ErrWebhookSecretTooShort
		}
	}
	if len(effective) > webhookSecretMaxLen {
		return "", ErrWebhookSecretTooLong
	}

	now := time.Now()
	updates := map[string]interface{}{
		"webhook_secret":            effective,
		"webhook_secret_updated_at": now,
	}
	if err := database.DB.Model(&models.Product{}).Where("id = ?", productID).Updates(updates).Error; err != nil {
		return "", fmt.Errorf("保存 webhook secret 失败: %w", err)
	}
	return effective, nil
}

// ClearProductWebhookSecret 清除 secret，产品回到「不校验签名」的老行为。
func (s *ProductService) ClearProductWebhookSecret(productID uint) error {
	updates := map[string]interface{}{
		"webhook_secret":            "",
		"webhook_secret_updated_at": nil,
	}
	if err := database.DB.Model(&models.Product{}).Where("id = ?", productID).Updates(updates).Error; err != nil {
		return fmt.Errorf("清除 webhook secret 失败: %w", err)
	}
	return nil
}

// ProductWebhookSecretState 返回「是否已设置」与「最近设置时间」，不返回明文。
func (s *ProductService) ProductWebhookSecretState(productID uint) (bool, *time.Time, error) {
	var product models.Product
	if err := database.DB.Select("webhook_secret", "webhook_secret_updated_at").
		First(&product, productID).Error; err != nil {
		return false, nil, err
	}
	return strings.TrimSpace(product.WebhookSecret) != "", product.WebhookSecretUpdatedAt, nil
}
