package auth

import (
	"testing"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/golang-jwt/jwt/v5"
)

// setupConfig 初始化测试所需的全局配置
func setupConfig(secret string, expireHours int) {
	config.AppConfig = &config.Config{
		JWTSecret:      secret,
		JWTExpireHours: expireHours,
	}
}

// TestGenerateAndParseToken 校验生成与解析的往返一致性
func TestGenerateAndParseToken(t *testing.T) {
	setupConfig("test-secret", 1)

	tokenString, err := GenerateToken(42, "alice")
	if err != nil {
		t.Fatalf("GenerateToken 返回错误: %v", err)
	}
	if tokenString == "" {
		t.Fatalf("生成的 token 不应为空")
	}

	claims, err := ParseToken(tokenString)
	if err != nil {
		t.Fatalf("ParseToken 返回错误: %v", err)
	}
	if claims.UserID != 42 || claims.Username != "alice" {
		t.Errorf("claims 不匹配: %+v", claims)
	}
	if claims.ExpiresAt == nil || claims.ExpiresAt.Time.Before(time.Now()) {
		t.Errorf("过期时间应晚于当前时间")
	}
}

// TestGenerateTokenWithZeroExpire 校验 0 过期小时时立即过期
func TestGenerateTokenWithZeroExpire(t *testing.T) {
	setupConfig("test-secret", 0)

	tokenString, err := GenerateToken(1, "bob")
	if err != nil {
		t.Fatalf("GenerateToken 返回错误: %v", err)
	}

	// 立即解析可能仍有效（毫秒级），但过期时间应不晚于当前
	claims, err := ParseToken(tokenString)
	if err == nil && claims.ExpiresAt != nil && claims.ExpiresAt.Time.After(time.Now().Add(time.Second)) {
		t.Errorf("0 小时过期不应生成远期 token")
	}
}

// TestParseTokenInvalid 校验各类非法 token
func TestParseTokenInvalid(t *testing.T) {
	setupConfig("test-secret", 1)

	cases := []struct {
		name  string
		token string
	}{
		{"空字符串", ""},
		{"随机字符串", "not-a-token"},
		{"非法分段", "a.b.c"},
		{"签名错误", "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJ1c2VyX2lkIjoxfQ.invalid-signature"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseToken(tc.token); err == nil {
				t.Errorf("非法 token 应返回错误")
			}
		})
	}
}

// TestParseTokenWrongSecret 校验密钥不匹配时解析失败
func TestParseTokenWrongSecret(t *testing.T) {
	setupConfig("secret-a", 1)
	tokenString, err := GenerateToken(7, "carol")
	if err != nil {
		t.Fatalf("GenerateToken 返回错误: %v", err)
	}

	setupConfig("secret-b", 1)
	if _, err := ParseToken(tokenString); err == nil {
		t.Errorf("密钥不匹配时应解析失败")
	}
}

// TestParseTokenExpired 校验过期 token 被拒绝
func TestParseTokenExpired(t *testing.T) {
	setupConfig("test-secret", 1)

	claims := Claims{
		UserID:   1,
		Username: "dave",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(-2 * time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now().Add(-3 * time.Hour)),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tokenString, err := token.SignedString([]byte("test-secret"))
	if err != nil {
		t.Fatalf("签名 token 失败: %v", err)
	}

	if _, err := ParseToken(tokenString); err == nil {
		t.Errorf("过期 token 应解析失败")
	}
}

// TestParseTokenInvalidSigningMethod 校验非 HS256 算法被拒
func TestParseTokenInvalidSigningMethod(t *testing.T) {
	setupConfig("test-secret", 1)

	claims := Claims{
		UserID:   1,
		Username: "eve",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}
	// 使用 none 算法
	token := jwt.NewWithClaims(jwt.SigningMethodNone, claims)
	tokenString, err := token.SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatalf("签名 token 失败: %v", err)
	}

	if _, err := ParseToken(tokenString); err == nil {
		t.Errorf("none 算法 token 应解析失败")
	}
}

// TestParseTokenForRefresh 校验刷新场景的过期窗口
func TestParseTokenForRefresh(t *testing.T) {
	setupConfig("test-secret", 1)

	// 正常 token
	tokenString, err := GenerateToken(9, "frank")
	if err != nil {
		t.Fatalf("GenerateToken 返回错误: %v", err)
	}
	claims, err := ParseTokenForRefresh(tokenString)
	if err != nil {
		t.Fatalf("ParseTokenForRefresh 返回错误: %v", err)
	}
	if claims.UserID != 9 {
		t.Errorf("UserID 应为 9，得到 %d", claims.UserID)
	}

	// 过期但在 24 小时窗口内
	inWindow := time.Now().Add(-2 * time.Hour)
	buildToken := func(expires *time.Time) string {
		c := Claims{UserID: 10, Username: "grace"}
		if expires != nil {
			c.ExpiresAt = jwt.NewNumericDate(*expires)
		}
		tk := jwt.NewWithClaims(jwt.SigningMethodHS256, c)
		s, e := tk.SignedString([]byte("test-secret"))
		if e != nil {
			t.Fatalf("签名 token 失败: %v", e)
		}
		return s
	}

	claims, err = ParseTokenForRefresh(buildToken(&inWindow))
	if err != nil {
		t.Fatalf("过期 2 小时的 token 应可刷新: %v", err)
	}
	if claims.UserID != 10 {
		t.Errorf("UserID 应为 10，得到 %d", claims.UserID)
	}

	// 过期超过 24 小时窗口
	outOfWindow := time.Now().Add(-30 * time.Hour)
	if _, err := ParseTokenForRefresh(buildToken(&outOfWindow)); err == nil {
		t.Errorf("过期超过 24 小时应拒绝刷新")
	}

	// 无过期时间
	if _, err := ParseTokenForRefresh(buildToken(nil)); err != nil {
		t.Errorf("无过期时间应可解析: %v", err)
	}

	// 非法 token
	if _, err := ParseTokenForRefresh("invalid-token"); err == nil {
		t.Errorf("非法 token 应返回错误")
	}
}
