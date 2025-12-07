package services

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/pkg/github"
)

type UserService struct{}

func NewUserService() *UserService {
	return &UserService{}
}

func (s *UserService) CreateUserFromGitHub(githubUser *github.GitHubUser) (*models.User, error) {
	githubIDStr := fmt.Sprintf("%d", githubUser.ID)
	now := time.Now()

	// 处理邮箱为空的情况，生成唯一的占位符邮箱
	email := githubUser.Email
	if email == "" {
		email = fmt.Sprintf("user_%d@github.local", githubUser.ID)
	}

	// 首先通过github_id查找用户
	var existingUser models.User
	if err := database.DB.Where("github_id = ?", githubIDStr).First(&existingUser).Error; err == nil {
		// 用户已存在，更新信息和最后登录时间
		existingUser.Username = githubUser.Login
		existingUser.Email = email
		existingUser.Avatar = githubUser.AvatarURL
		existingUser.LastLoginAt = &now
		database.DB.Save(&existingUser)
		return &existingUser, nil
	}

	// 如果通过github_id找不到，尝试通过邮箱或用户名查找
	// 这是为了处理通过其他方式创建的用户（如管理员命令）
	// 注意：只有当GitHub用户有真实邮箱时才通过邮箱查找，避免匹配到占位符邮箱
	var whereClause string
	var whereArgs []any
	if githubUser.Email != "" {
		whereClause = "email = ? OR username = ?"
		whereArgs = []any{githubUser.Email, githubUser.Login}
	} else {
		whereClause = "username = ?"
		whereArgs = []any{githubUser.Login}
	}

	if err := database.DB.Where(whereClause, whereArgs...).First(&existingUser).Error; err == nil {
		// 找到匹配的用户，更新github_id和其他信息以及最后登录时间
		existingUser.GithubID = githubIDStr
		existingUser.Username = githubUser.Login
		existingUser.Email = email
		existingUser.Avatar = githubUser.AvatarURL
		existingUser.LastLoginAt = &now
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
		Username:    githubUser.Login,
		Email:       email,
		Avatar:      githubUser.AvatarURL,
		GithubID:    fmt.Sprintf("%d", githubUser.ID),
		ApiToken:    apiToken,
		LastLoginAt: &now,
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

func (s *UserService) GetUserByUsername(username string) (*models.User, error) {
	var user models.User
	if err := database.DB.Where("username = ?", username).First(&user).Error; err != nil {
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
	// 添加 goodnewsring- 前缀，便于识别和管理
	return "goodnewsring-" + hex.EncodeToString(bytes), nil
}
