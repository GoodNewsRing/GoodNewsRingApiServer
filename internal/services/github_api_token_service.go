package services

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	mathRand "math/rand"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/github"
)

// GitHub API 基础地址。生产环境为空，使用 github.NewGitHubClient 的默认值；
// 测试可临时覆盖（见 github_api_token_service_test.go），避免真实网络请求。
var githubAPIBaseURLForTest string

// GitHubApiTokenService GitHub API Token管理服务
type GitHubApiTokenService struct {
	encryptionKey []byte
}

// NewGitHubApiTokenService 创建新的GitHub API Token服务
func NewGitHubApiTokenService() *GitHubApiTokenService {
	// 使用固定的加密密钥（在生产环境中应该从配置文件读取）
	key := []byte("your-32-byte-encryption-key-here") // 32字节密钥
	return &GitHubApiTokenService{
		encryptionKey: key,
	}
}

// encrypt 加密Token
func (s *GitHubApiTokenService) encrypt(plaintext string) (string, error) {
	block, err := aes.NewCipher(s.encryptionKey)
	if err != nil {
		return "", err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}

	ciphertext := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

// decrypt 解密Token
func (s *GitHubApiTokenService) decrypt(ciphertext string) (string, error) {
	data, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", err
	}

	block, err := aes.NewCipher(s.encryptionKey)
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

	nonce, ciphertextBytes := data[:nonceSize], data[nonceSize:]
	plaintext, err := gcm.Open(nil, nonce, ciphertextBytes, nil)
	if err != nil {
		return "", err
	}

	return string(plaintext), nil
}

// CreateToken 创建新的GitHub API Token
func (s *GitHubApiTokenService) CreateToken(userID uint, name, token string) (*models.GitHubApiToken, error) {
	// 加密Token
	encryptedToken, err := s.encrypt(token)
	if err != nil {
		return nil, fmt.Errorf("加密Token失败: %v", err)
	}

	// 创建Token记录
	githubToken := &models.GitHubApiToken{
		UserID:     userID,
		Name:       name,
		Token:      encryptedToken,
		IsActive:   true,
		TestStatus: "pending",
	}

	if err := database.DB.Create(githubToken).Error; err != nil {
		return nil, fmt.Errorf("创建Token失败: %v", err)
	}

	// 异步测试Token有效性
	go s.testTokenAsync(githubToken.ID)

	return githubToken, nil
}

// GetUserTokens 获取用户的所有GitHub API Token
func (s *GitHubApiTokenService) GetUserTokens(userID uint) ([]models.GitHubApiToken, error) {
	var tokens []models.GitHubApiToken
	err := database.DB.Where("user_id = ?", userID).Order("created_at DESC").Find(&tokens).Error
	if err != nil {
		return nil, fmt.Errorf("获取用户Token失败: %v", err)
	}

	// 不返回加密的Token内容，只返回部分信息用于显示
	for i := range tokens {
		tokens[i].Token = s.maskToken(tokens[i].Token)
	}

	return tokens, nil
}

// maskToken 遮蔽Token内容，只显示前几位和后几位
func (s *GitHubApiTokenService) maskToken(encryptedToken string) string {
	if len(encryptedToken) < 8 {
		return "****"
	}
	return encryptedToken[:4] + "****" + encryptedToken[len(encryptedToken)-4:]
}

// UpdateToken 更新Token信息
func (s *GitHubApiTokenService) UpdateToken(tokenID, userID uint, name string, isActive bool) error {
	result := database.DB.Model(&models.GitHubApiToken{}).
		Where("id = ? AND user_id = ?", tokenID, userID).
		Updates(map[string]interface{}{
			"name":      name,
			"is_active": isActive,
		})

	if result.Error != nil {
		return fmt.Errorf("更新Token失败: %v", result.Error)
	}

	if result.RowsAffected == 0 {
		return fmt.Errorf("Token不存在或无权限")
	}

	return nil
}

// DeleteToken 删除Token
func (s *GitHubApiTokenService) DeleteToken(tokenID, userID uint) error {
	result := database.DB.Where("id = ? AND user_id = ?", tokenID, userID).Delete(&models.GitHubApiToken{})
	if result.Error != nil {
		return fmt.Errorf("删除Token失败: %v", result.Error)
	}

	if result.RowsAffected == 0 {
		return fmt.Errorf("Token不存在或无权限")
	}

	return nil
}

// TestToken 测试Token有效性
func (s *GitHubApiTokenService) TestToken(tokenID, userID uint) (*models.GitHubApiToken, error) {
	var token models.GitHubApiToken
	err := database.DB.Where("id = ? AND user_id = ?", tokenID, userID).First(&token).Error
	if err != nil {
		return nil, fmt.Errorf("Token不存在: %v", err)
	}

	// 解密Token
	decryptedToken, err := s.decrypt(token.Token)
	if err != nil {
		return nil, fmt.Errorf("解密Token失败: %v", err)
	}

	// 测试Token - 尝试获取用户信息
	client := github.NewGitHubClient(decryptedToken)
	if githubAPIBaseURLForTest != "" {
		client.BaseURL = githubAPIBaseURLForTest
	}
	_, err = client.GetRepoInfo("octocat", "Hello-World") // 使用GitHub的示例仓库进行测试
	if err != nil {
		// 测试失败
		token.UpdateTestResult("failed", err.Error())
		database.DB.Save(&token)
		return &token, fmt.Errorf("Token测试失败: %v", err)
	}

	// 测试成功，更新速率限制信息
	if client.RateLimit != nil {
		token.UpdateRateLimit(client.RateLimit.Limit, client.RateLimit.Used, &client.RateLimit.Reset)
	}
	token.UpdateTestResult("success", "Token有效")
	database.DB.Save(&token)

	// 记录使用日志
	rateLimit := 0
	rateUsed := 0
	if client.RateLimit != nil {
		rateLimit = client.RateLimit.Limit
		rateUsed = client.RateLimit.Used
	}
	s.logTokenUsage(token.ID, userID, "test_token", "", true, "", rateLimit, rateUsed, 0)

	return &token, nil
}

// testTokenAsync 异步测试Token
func (s *GitHubApiTokenService) testTokenAsync(tokenID uint) {
	var token models.GitHubApiToken
	if err := database.DB.First(&token, tokenID).Error; err != nil {
		log.Printf("获取Token失败: %v", err)
		return
	}

	_, err := s.TestToken(tokenID, token.UserID)
	if err != nil {
		log.Printf("异步测试Token失败: %v", err)
	}
}

// GetActiveTokensForUser 获取用户的所有有效Token
func (s *GitHubApiTokenService) GetActiveTokensForUser(userID uint) ([]models.GitHubApiToken, error) {
	var tokens []models.GitHubApiToken
	err := database.DB.Where("user_id = ? AND is_active = ? AND test_status = ?", userID, true, "success").
		Find(&tokens).Error
	if err != nil {
		return nil, fmt.Errorf("获取有效Token失败: %v", err)
	}

	return tokens, nil
}

// GetRandomActiveToken 随机获取用户的一个有效Token
func (s *GitHubApiTokenService) GetRandomActiveToken(userID uint) (*models.GitHubApiToken, error) {
	tokens, err := s.GetActiveTokensForUser(userID)
	if err != nil {
		return nil, err
	}

	if len(tokens) == 0 {
		return nil, fmt.Errorf("用户没有有效的GitHub API Token")
	}

	// 过滤掉速率限制的Token
	var availableTokens []models.GitHubApiToken
	for _, token := range tokens {
		if !token.IsRateLimited() {
			availableTokens = append(availableTokens, token)
		}
	}

	if len(availableTokens) == 0 {
		return nil, fmt.Errorf("所有Token都已达到速率限制")
	}

	// 随机选择一个
	randomIndex := mathRand.Intn(len(availableTokens))
	return &availableTokens[randomIndex], nil
}

// GetDecryptedToken 获取解密后的Token（仅供内部使用）
func (s *GitHubApiTokenService) GetDecryptedToken(tokenID uint) (string, error) {
	var token models.GitHubApiToken
	err := database.DB.First(&token, tokenID).Error
	if err != nil {
		return "", fmt.Errorf("Token不存在: %v", err)
	}

	return s.decrypt(token.Token)
}

// logTokenUsage 记录Token使用日志
func (s *GitHubApiTokenService) logTokenUsage(tokenID, userID uint, action, repoURL string, success bool, errorMsg string, rateLimit, rateUsed, responseMs int) {
	usageLog := &models.GitHubApiTokenUsageLog{
		TokenID:    tokenID,
		UserID:     userID,
		Action:     action,
		RepoURL:    repoURL,
		Success:    success,
		ErrorMsg:   errorMsg,
		RateLimit:  rateLimit,
		RateUsed:   rateUsed,
		ResponseMs: responseMs,
	}

	if err := database.DB.Create(usageLog).Error; err != nil {
		log.Printf("记录Token使用日志失败: %v", err)
	}
}

// MarkTokenUsed 标记Token被使用并更新速率限制
func (s *GitHubApiTokenService) MarkTokenUsed(tokenID uint, rateLimit, rateUsed int, rateReset *time.Time) error {
	updates := map[string]interface{}{
		"last_used_at": time.Now(),
		"rate_limit":   rateLimit,
		"rate_used":    rateUsed,
	}

	if rateReset != nil {
		updates["rate_reset"] = *rateReset
	}

	return database.DB.Model(&models.GitHubApiToken{}).Where("id = ?", tokenID).Updates(updates).Error
}
