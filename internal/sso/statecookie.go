package sso

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
)

// SealState 给登录状态加 HMAC 签名，防止 cookie 被篡改。
// 未签名时攻击者可以把自己构造的 state/nonce/verifier 写进受害者浏览器，
// 再引导受害者点击带对应 code 的回调链接，从而完成登录 CSRF。
func SealState(payload []byte) (string, error) {
	secret, err := signingKey()
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(encoded))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return encoded + "." + sig, nil
}

// OpenState 校验签名并返回原始 payload。
func OpenState(raw string) ([]byte, error) {
	secret, err := signingKey()
	if err != nil {
		return nil, err
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 2 {
		return nil, errors.New("malformed state cookie")
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(parts[0]))
	expected := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(parts[1])) {
		return nil, errors.New("state cookie signature mismatch")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, err
	}
	return payload, nil
}

// signingKey 复用 JWT 密钥作为 cookie 签名密钥；密钥已由启动期校验保证非默认值。
func signingKey() ([]byte, error) {
	if config.AppConfig == nil || strings.TrimSpace(config.AppConfig.JWTSecret) == "" {
		return nil, errors.New("JWT_SECRET 未配置，无法签名登录状态")
	}
	return []byte(config.AppConfig.JWTSecret), nil
}
