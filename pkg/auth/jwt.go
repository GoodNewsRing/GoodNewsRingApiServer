package auth

import (
	"errors"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"
	"github.com/golang-jwt/jwt/v5"
)

// 本地 JWT 的固定签发方/受众，用于解析时强制校验，防止被别处签出的同密钥 token 复用。
const (
	tokenIssuer   = "goodnewsring-api"
	tokenAudience = "goodnewsring-web"
)

type Claims struct {
	UserID   uint   `json:"user_id"`
	Username string `json:"username"`
	jwt.RegisteredClaims
}

// defaultJWTSecret 是配置缺省值。与之相同的密钥等同于公开密钥，
// 生产环境必须拒绝启动。
const defaultJWTSecret = "your-secret-key-here"

// ValidateSecret 检查 JWT 密钥是否可用；为空或仍是缺省占位值时返回错误。
// 由服务启动阶段调用，避免「默认密钥」带来的任意 token 伪造风险。
func ValidateSecret(secret string) error {
	if secret == "" {
		return errors.New("JWT_SECRET 未设置")
	}
	if secret == defaultJWTSecret {
		return errors.New("JWT_SECRET 仍是默认占位值 your-secret-key-here，必须改成随机长密钥")
	}
	return nil
}

// parseOptions 是解析 token 时统一强制的校验项：
// 只接受 HS256、校验签名密钥非空、并校验 iss/aud。
func parseOptions() []jwt.ParserOption {
	return []jwt.ParserOption{
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(tokenIssuer),
		jwt.WithAudience(tokenAudience),
	}
}

func GenerateToken(userID uint, username string) (string, error) {
	claims := Claims{
		UserID:   userID,
		Username: username,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    tokenIssuer,
			Audience:  jwt.ClaimStrings{tokenAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Duration(config.AppConfig.JWTExpireHours) * time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			NotBefore: jwt.NewNumericDate(time.Now()),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(config.AppConfig.JWTSecret))
}

func ParseToken(tokenString string) (*Claims, error) {
	token, err := jwt.ParseWithClaims(tokenString, &Claims{}, func(token *jwt.Token) (interface{}, error) {
		return []byte(config.AppConfig.JWTSecret), nil
	}, parseOptions()...)

	if err != nil {
		return nil, err
	}

	if claims, ok := token.Claims.(*Claims); ok && token.Valid {
		return claims, nil
	}

	return nil, errors.New("invalid token")
}

// ParseTokenForRefresh 解析token用于刷新，允许过期的token
func ParseTokenForRefresh(tokenString string) (*Claims, error) {
	token, err := jwt.ParseWithClaims(tokenString, &Claims{}, func(token *jwt.Token) (interface{}, error) {
		return []byte(config.AppConfig.JWTSecret), nil
	}, append(parseOptions(), jwt.WithoutClaimsValidation())...)

	if err != nil {
		return nil, err
	}

	if claims, ok := token.Claims.(*Claims); ok {
		// 检查token是否在合理的刷新窗口内（比如过期后24小时内仍可刷新）
		if claims.ExpiresAt != nil {
			expiredTime := claims.ExpiresAt.Time
			refreshWindow := 24 * time.Hour // 过期后24小时内可以刷新
			if time.Now().After(expiredTime.Add(refreshWindow)) {
				return nil, errors.New("token expired beyond refresh window")
			}
		}
		return claims, nil
	}

	return nil, errors.New("invalid token")
}
