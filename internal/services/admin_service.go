package services

import (
	"errors"
	"fmt"
	"strings"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/config"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"gorm.io/gorm"
)

type AdminService struct{}

func NewAdminService() *AdminService {
	return &AdminService{}
}

// UserListRequest 用户列表请求参数
type UserListRequest struct {
	Page     int    `json:"page" form:"page"`
	PageSize int    `json:"page_size" form:"page_size"`
	Search   string `json:"search" form:"search"`
	Status   string `json:"status" form:"status"` // all, active, banned
}

// UserListResponse 用户列表响应
type UserListResponse struct {
	Users      []models.User `json:"users"`
	Total      int64         `json:"total"`
	Page       int           `json:"page"`
	PageSize   int           `json:"page_size"`
	TotalPages int           `json:"total_pages"`
}

// GetUserList 获取用户列表
func (s *AdminService) GetUserList(req UserListRequest) (*UserListResponse, error) {
	// 设置默认值
	if req.Page <= 0 {
		req.Page = 1
	}
	if req.PageSize <= 0 {
		req.PageSize = 20
	}
	if req.PageSize > 100 {
		req.PageSize = 100
	}

	query := database.DB.Model(&models.User{})
	// 多租户部署下管理员只看到本租户用户；单租户(0)不过滤以保留历史行为。
	if t := configOrDefaultTenant(); t != 0 {
		query = query.Where("tenant_id = ?", t)
	}

	// 搜索条件
	if req.Search != "" {
		searchTerm := "%" + strings.ToLower(req.Search) + "%"
		query = query.Where("LOWER(username) LIKE ? OR LOWER(email) LIKE ?", searchTerm, searchTerm)
	}

	// 状态过滤
	switch req.Status {
	case "active":
		query = query.Where("is_banned = ?", false)
	case "banned":
		query = query.Where("is_banned = ?", true)
		// "all" 或其他值不添加过滤条件
	}

	// 获取总数
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, fmt.Errorf("获取用户总数失败: %v", err)
	}

	// 分页查询
	var users []models.User
	offset := (req.Page - 1) * req.PageSize
	if err := query.Order("created_at DESC").
		Offset(offset).
		Limit(req.PageSize).
		Find(&users).Error; err != nil {
		return nil, fmt.Errorf("获取用户列表失败: %v", err)
	}

	// 计算总页数
	totalPages := int((total + int64(req.PageSize) - 1) / int64(req.PageSize))

	return &UserListResponse{
		Users:      users,
		Total:      total,
		Page:       req.Page,
		PageSize:   req.PageSize,
		TotalPages: totalPages,
	}, nil
}

// BanUser 封禁用户
func (s *AdminService) BanUser(userID uint, adminID uint) error {
	// 检查用户是否存在（限定本租户）
	var user models.User
	q := database.DB
	if t := configOrDefaultTenant(); t != 0 {
		q = q.Where("tenant_id = ?", t)
	}
	if err := q.First(&user, userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("用户不存在")
		}
		return fmt.Errorf("查询用户失败: %v", err)
	}

	// 不能封禁管理员
	if user.IsAdmin {
		return errors.New("不能封禁管理员用户")
	}

	// 不能封禁自己
	if user.ID == adminID {
		return errors.New("不能封禁自己")
	}

	// 更新封禁状态
	if err := database.DB.Model(&user).Update("is_banned", true).Error; err != nil {
		return fmt.Errorf("封禁用户失败: %v", err)
	}

	return nil
}

// UnbanUser 解封用户
func (s *AdminService) UnbanUser(userID uint) error {
	// 检查用户是否存在（限定本租户）
	var user models.User
	q := database.DB
	if t := configOrDefaultTenant(); t != 0 {
		q = q.Where("tenant_id = ?", t)
	}
	if err := q.First(&user, userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("用户不存在")
		}
		return fmt.Errorf("查询用户失败: %v", err)
	}

	// 更新封禁状态
	if err := database.DB.Model(&user).Update("is_banned", false).Error; err != nil {
		return fmt.Errorf("解封用户失败: %v", err)
	}

	return nil
}

// SetUserAdmin 设置用户管理员权限
func (s *AdminService) SetUserAdmin(userID uint, isAdmin bool) error {
	// 检查用户是否存在（限定本租户）
	var user models.User
	q := database.DB
	if t := configOrDefaultTenant(); t != 0 {
		q = q.Where("tenant_id = ?", t)
	}
	if err := q.First(&user, userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("用户不存在")
		}
		return fmt.Errorf("查询用户失败: %v", err)
	}

	// 更新管理员状态
	if err := database.DB.Model(&user).Update("is_admin", isAdmin).Error; err != nil {
		return fmt.Errorf("设置管理员权限失败: %v", err)
	}

	return nil
}

// SetUserAdminByEmail 通过邮箱设置用户管理员权限
func (s *AdminService) SetUserAdminByEmail(email string, isAdmin bool) error {
	// 查找用户（同邮箱在多个租户都存在时，取本实例默认租户内的那个，避免跨租户误提升）
	var user models.User
	q := database.DB.Where("email = ?", email)
	if cfg := configOrDefaultTenant(); cfg != 0 {
		q = q.Where("tenant_id = ?", cfg)
	}
	if err := q.First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("邮箱为 %s 的用户不存在", email)
		}
		return fmt.Errorf("查询用户失败: %v", err)
	}

	// 更新管理员状态
	if err := database.DB.Model(&user).Update("is_admin", isAdmin).Error; err != nil {
		return fmt.Errorf("设置管理员权限失败: %v", err)
	}

	return nil
}

// configOrDefaultTenant 读取本实例默认租户。
func configOrDefaultTenant() uint {
	if config.AppConfig == nil {
		return 0
	}
	return config.AppConfig.DefaultTenantID
}

// GetUserStats 获取用户统计信息
func (s *AdminService) GetUserStats() (map[string]interface{}, error) {
	var totalUsers int64
	var activeUsers int64
	var bannedUsers int64
	var adminUsers int64

	// 总用户数
	if err := database.DB.Model(&models.User{}).Count(&totalUsers).Error; err != nil {
		return nil, fmt.Errorf("获取总用户数失败: %v", err)
	}

	// 活跃用户数
	if err := database.DB.Model(&models.User{}).Where("is_banned = ?", false).Count(&activeUsers).Error; err != nil {
		return nil, fmt.Errorf("获取活跃用户数失败: %v", err)
	}

	// 封禁用户数
	if err := database.DB.Model(&models.User{}).Where("is_banned = ?", true).Count(&bannedUsers).Error; err != nil {
		return nil, fmt.Errorf("获取封禁用户数失败: %v", err)
	}

	// 管理员用户数
	if err := database.DB.Model(&models.User{}).Where("is_admin = ?", true).Count(&adminUsers).Error; err != nil {
		return nil, fmt.Errorf("获取管理员用户数失败: %v", err)
	}

	return map[string]interface{}{
		"total_users":  totalUsers,
		"active_users": activeUsers,
		"banned_users": bannedUsers,
		"admin_users":  adminUsers,
	}, nil
}
