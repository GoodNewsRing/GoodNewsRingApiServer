package services

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/github"
)

type UserService struct{}

func NewUserService() *UserService {
	return &UserService{}
}

func (s *UserService) CreateUserFromGitHub(githubUser *github.GitHubUser) (*models.User, error) {
	// 检查用户是否已存在
	var existingUser models.User
	if err := database.DB.Where("github_id = ?", fmt.Sprintf("%d", githubUser.ID)).First(&existingUser).Error; err == nil {
		// 用户已存在，更新信息
		existingUser.Username = githubUser.Login
		existingUser.Email = githubUser.Email
		existingUser.Avatar = githubUser.AvatarURL
		database.DB.Save(&existingUser)
		return &existingUser, nil
	}

	// 生成API Token
	apiToken, err := generateApiToken()
	if err != nil {
		return nil, err
	}

	// 创建新用户
	user := &models.User{
		Username: githubUser.Login,
		Email:    githubUser.Email,
		Avatar:   githubUser.AvatarURL,
		GithubID: fmt.Sprintf("%d", githubUser.ID),
		ApiToken: apiToken,
	}

	if err := database.DB.Create(user).Error; err != nil {
		return nil, err
	}

	return user, nil
}

func (s *UserService) GetUserByID(userID uint) (*models.User, error) {
	var user models.User
	if err := database.DB.First(&user, userID).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

func (s *UserService) GetUserByApiToken(apiToken string) (*models.User, error) {
	var user models.User
	if err := database.DB.Where("api_token = ?", apiToken).First(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

// RenewApiToken 重新生成API Token（生成全新的Token）
func (s *UserService) RenewApiToken(userID uint) (string, error) {
	apiToken, err := generateApiToken()
	if err != nil {
		return "", err
	}

	if err := database.DB.Model(&models.User{}).Where("id = ?", userID).Update("api_token", apiToken).Error; err != nil {
		return "", err
	}

	return apiToken, nil
}

func generateApiToken() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}
