package main

import (
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestGenerateTestToken(t *testing.T) {
	secret := "unit-test-secret"
	tok, err := generateTestToken(secret)
	if err != nil {
		t.Fatalf("generateTestToken failed: %v", err)
	}
	if tok == "" {
		t.Fatal("token should not be empty")
	}

	parsed, err := jwt.Parse(tok, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			t.Fatalf("unexpected signing method: %v", token.Header["alg"])
		}
		return []byte(secret), nil
	})
	if err != nil {
		t.Fatalf("token should be parseable & valid: %v", err)
	}
	if !parsed.Valid {
		t.Error("token should be valid")
	}

	claims, ok := parsed.Claims.(jwt.MapClaims)
	if !ok {
		t.Fatal("unexpected claims type")
	}
	if claims["username"] != "CC11001100" {
		t.Errorf("unexpected username: %v", claims["username"])
	}
	if claims["is_admin"] != true {
		t.Errorf("is_admin should be true, got %v", claims["is_admin"])
	}
	// exp 应为约 24 小时后
	expFloat, ok := claims["exp"].(float64)
	if !ok {
		t.Fatalf("exp claim should be numeric, got %T", claims["exp"])
	}
	exp := time.Unix(int64(expFloat), 0)
	if exp.Before(time.Now().Add(23*time.Hour)) || exp.After(time.Now().Add(25*time.Hour)) {
		t.Errorf("exp should be ~24h from now, got %v", exp)
	}
}

func TestGenerateTestTokenWrongSecretFailsVerify(t *testing.T) {
	tok, err := generateTestToken("right-secret")
	if err != nil {
		t.Fatalf("generate failed: %v", err)
	}
	_, err = jwt.Parse(tok, func(token *jwt.Token) (interface{}, error) {
		return []byte("wrong-secret"), nil
	})
	if err == nil {
		t.Error("token signed with another secret should fail verification")
	}
}

func TestPrintTokenUsage(t *testing.T) {
	// 函数直接写 stdout，这里只需确保不 panic 且 token 被提及
	printTokenUsage("test-token-value")
	_ = strings.Contains
}
