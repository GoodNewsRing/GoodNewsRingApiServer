package models

import (
	"time"

	"gorm.io/gorm"
)

// TodoForAIProject Todo For AI项目模型
type TodoForAIProject struct {
	ID             uint           `json:"id" gorm:"primaryKey"`
	Name           string         `json:"name" gorm:"type:varchar(255);not null"`
	Description    string         `json:"description" gorm:"type:text"`
	GithubURL      string         `json:"github_url" gorm:"type:varchar(500)"`
	LocalURL       string         `json:"local_url" gorm:"type:varchar(500)"`
	ProductionURL  string         `json:"production_url" gorm:"type:varchar(500)"`
	ProjectContext string         `json:"project_context" gorm:"type:text"`
	Status         string         `json:"status" gorm:"type:varchar(50);default:'active'"`
	Color          string         `json:"color" gorm:"type:varchar(20)"`
	OwnerID        uint           `json:"owner_id" gorm:"not null"`
	LastActivityAt *time.Time     `json:"last_activity_at"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
	DeletedAt      gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	Owner User            `json:"owner" gorm:"foreignKey:OwnerID"`
	Tasks []TodoForAITask `json:"tasks" gorm:"foreignKey:ProjectID"`
}

// TodoForAITask Todo For AI任务模型
type TodoForAITask struct {
	ID             uint           `json:"id" gorm:"primaryKey"`
	ProjectID      uint           `json:"project_id" gorm:"not null"`
	Title          string         `json:"title" gorm:"type:varchar(500);not null"`
	Content        string         `json:"content" gorm:"type:text"`
	Status         string         `json:"status" gorm:"type:varchar(50);default:'todo'"`     // todo, in_progress, review, done, cancelled
	Priority       string         `json:"priority" gorm:"type:varchar(50);default:'medium'"` // low, medium, high, urgent
	Assignee       string         `json:"assignee" gorm:"type:varchar(255)"`
	DueDate        *time.Time     `json:"due_date"`
	EstimatedHours *float64       `json:"estimated_hours"`
	Tags           string         `json:"tags" gorm:"type:text"`          // JSON array stored as string
	RelatedFiles   string         `json:"related_files" gorm:"type:text"` // JSON array stored as string
	IsAITask       bool           `json:"is_ai_task" gorm:"default:true"`
	AIIdentifier   string         `json:"ai_identifier" gorm:"type:varchar(255)"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
	DeletedAt      gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	Project  TodoForAIProject        `json:"project" gorm:"foreignKey:ProjectID"`
	Feedback []TodoForAITaskFeedback `json:"feedback" gorm:"foreignKey:TaskID"`
}

// TodoForAITaskFeedback Todo For AI任务反馈模型
type TodoForAITaskFeedback struct {
	ID              uint           `json:"id" gorm:"primaryKey"`
	TaskID          uint           `json:"task_id" gorm:"not null"`
	ProjectName     string         `json:"project_name" gorm:"type:varchar(255);not null"`
	FeedbackContent string         `json:"feedback_content" gorm:"type:text;not null"`
	Status          string         `json:"status" gorm:"type:varchar(50);not null"` // in_progress, review, done, cancelled
	AIIdentifier    string         `json:"ai_identifier" gorm:"type:varchar(255)"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
	DeletedAt       gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	Task TodoForAITask `json:"task" gorm:"foreignKey:TaskID"`
}

// TodoForAISyncLog Todo For AI同步日志模型
type TodoForAISyncLog struct {
	ID          uint           `json:"id" gorm:"primaryKey"`
	UserID      uint           `json:"user_id" gorm:"not null"`
	SyncType    string         `json:"sync_type" gorm:"type:varchar(50);not null"` // projects, tasks, feedback
	Status      string         `json:"status" gorm:"type:varchar(50);not null"`    // success, failed, in_progress
	Message     string         `json:"message" gorm:"type:text"`
	SyncedCount int            `json:"synced_count" gorm:"default:0"`
	ErrorCount  int            `json:"error_count" gorm:"default:0"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `json:"deleted_at" gorm:"index"`

	// 关联关系
	User User `json:"user" gorm:"foreignKey:UserID"`
}
