package services

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"strings"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
)

// secretBoxDerivationContext 是密钥派生的固定上下文标签。
// 用 JWT_SECRET 派生独立的加密密钥，避免为平台密钥再引入一份新配置；
// 即使密文库泄露，没有 JWT_SECRET 也无法解密。
const secretBoxDerivationContext = "goodnewsring:secretbox:v1:"

func secretBoxKey() ([]byte, error) {
	if config.AppConfig == nil {
		return nil, fmt.Errorf("config not loaded")
	}
	secret := strings.TrimSpace(config.AppConfig.JWTSecret)
	if secret == "" || secret == "your-secret-key-here" {
		return nil, fmt.Errorf("JWT_SECRET 未配置，无法加密平台密钥")
	}
	sum := sha256.Sum256([]byte(secretBoxDerivationContext + secret))
	return sum[:], nil
}

// EncryptSecret 用 AES-256-GCM 加密平台级敏感配置（例如大模型 API Key）。
// 密文格式与 GitHub Token 服务一致：base64(nonce || ciphertext)。
func EncryptSecret(plaintext string) (string, error) {
	key, err := secretBoxKey()
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ciphertext := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

// DecryptSecret 解密 EncryptSecret 产出的密文。
func DecryptSecret(ciphertext string) (string, error) {
	key, err := secretBoxKey()
	if err != nil {
		return "", err
	}
	data, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonceSize := gcm.NonceSize()
	if len(data) < nonceSize {
		return "", fmt.Errorf("ciphertext too short")
	}
	nonce, payload := data[:nonceSize], data[nonceSize:]
	plaintext, err := gcm.Open(nil, nonce, payload, nil)
	if err != nil {
		return "", err
	}
	return string(plaintext), nil
}
