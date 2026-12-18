package services

import (
	"log"
	"sync"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/database"
	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
	"github.com/robfig/cron/v3"
)

type TaskSchedulerService struct {
	cron     *cron.Cron
	executor *TaskExecutorService
	mutex    sync.RWMutex
	running  bool
}

// 全局调度器实例
var globalScheduler *TaskSchedulerService
var globalSchedulerMutex sync.RWMutex

// SetGlobalScheduler 设置全局调度器实例
func SetGlobalScheduler(scheduler *TaskSchedulerService) {
	globalSchedulerMutex.Lock()
	defer globalSchedulerMutex.Unlock()
	globalScheduler = scheduler
}

// GetGlobalScheduler 获取全局调度器实例
func GetGlobalScheduler() *TaskSchedulerService {
	globalSchedulerMutex.RLock()
	defer globalSchedulerMutex.RUnlock()
	return globalScheduler
}

func NewTaskSchedulerService() *TaskSchedulerService {
	// 创建支持秒级精度的cron调度器
	c := cron.New(cron.WithSeconds())

	return &TaskSchedulerService{
		cron:     c,
		executor: NewTaskExecutorService(),
		running:  false,
	}
}

// Start 启动定时任务调度器
func (s *TaskSchedulerService) Start() error {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	if s.running {
		return nil // 已经在运行
	}

	log.Println("正在启动定时任务调度器...")

	// 加载所有活跃的定时任务
	if err := s.loadActiveTasks(); err != nil {
		return err
	}

	// 启动cron调度器
	s.cron.Start()
	s.running = true

	log.Println("定时任务调度器启动成功")
	return nil
}

// Stop 停止定时任务调度器
func (s *TaskSchedulerService) Stop() {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	if !s.running {
		return
	}

	log.Println("正在停止定时任务调度器...")
	s.cron.Stop()
	s.running = false
	log.Println("定时任务调度器已停止")
}

// loadActiveTasks 加载所有仍需调度的定时任务。
// 只排除 inactive：error 表示「上一轮失败」，不是停用，服务重启后也必须继续调度。
func (s *TaskSchedulerService) loadActiveTasks() error {
	var tasks []models.ScheduledTask
	if err := database.DB.Where("status != ?", models.TaskStatusInactive).Find(&tasks).Error; err != nil {
		return err
	}

	log.Printf("找到 %d 个活跃的定时任务", len(tasks))

	for _, task := range tasks {
		if err := s.addTaskToCron(task); err != nil {
			log.Printf("添加任务到调度器失败: %s - %v", task.Name, err)
			continue
		}
		log.Printf("已添加任务到调度器: %s (cron: %s)", task.Name, task.CronExpr)
	}

	return nil
}

// addTaskToCron 将任务添加到cron调度器
func (s *TaskSchedulerService) addTaskToCron(task models.ScheduledTask) error {
	// 创建任务执行函数
	taskFunc := func() {
		s.executeTaskSafely(task)
	}

	// 添加到cron调度器
	_, err := s.cron.AddFunc(task.CronExpr, taskFunc)
	if err != nil {
		return err
	}

	// 更新下次执行时间
	parser := cron.NewParser(cron.Second | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	schedule, err := parser.Parse(task.CronExpr)
	if err == nil {
		nextRun := schedule.Next(time.Now())
		task.NextRunAt = &nextRun
		database.DB.Save(&task)
	}

	return nil
}

// executeTaskSafely 安全地执行任务（带错误恢复）
func (s *TaskSchedulerService) executeTaskSafely(task models.ScheduledTask) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("任务执行发生panic: %s - %v", task.Name, r)

			// 更新任务状态为错误
			task.UpdateStatus(models.TaskStatusError, "任务执行发生panic")
			database.DB.Save(&task)
		}
	}()

	// 重新从数据库加载任务信息（确保获取最新状态）
	var currentTask models.ScheduledTask
	if err := database.DB.First(&currentTask, task.ID).Error; err != nil {
		log.Printf("加载任务信息失败: %s - %v", task.Name, err)
		return
	}

	// 只用 inactive 作为停用闸门：error 只表示「上一轮失败」，调度必须继续，
	// 否则一次瞬时失败会让任务永久停摆（见 models.ScheduledTask.IsScheduled）。
	if !currentTask.IsScheduled() {
		log.Printf("跳过已停用的任务: %s", currentTask.Name)
		return
	}

	// 执行任务
	if err := s.executor.ExecuteTask(&currentTask); err != nil {
		log.Printf("任务执行失败: %s - %v", currentTask.Name, err)
	}

	// 更新下次执行时间
	parser := cron.NewParser(cron.Second | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	schedule, err := parser.Parse(currentTask.CronExpr)
	if err == nil {
		nextRun := schedule.Next(time.Now())
		currentTask.NextRunAt = &nextRun
		database.DB.Save(&currentTask)
	} else {
		log.Printf("解析cron表达式失败: %s - %v", currentTask.CronExpr, err)
	}
}

// ReloadTasks 重新加载定时任务（用于任务配置更新后）
func (s *TaskSchedulerService) ReloadTasks() error {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	if !s.running {
		return nil
	}

	log.Println("正在重新加载定时任务...")

	// 停止当前的cron调度器
	s.cron.Stop()

	// 创建新的cron调度器
	s.cron = cron.New(cron.WithSeconds())

	// 重新加载任务
	if err := s.loadActiveTasks(); err != nil {
		return err
	}

	// 重新启动调度器
	s.cron.Start()

	log.Println("定时任务重新加载完成")
	return nil
}

// GetRunningTasks 获取正在运行的任务信息
func (s *TaskSchedulerService) GetRunningTasks() []cron.Entry {
	s.mutex.RLock()
	defer s.mutex.RUnlock()

	if !s.running {
		return nil
	}

	return s.cron.Entries()
}

// IsRunning 检查调度器是否正在运行
func (s *TaskSchedulerService) IsRunning() bool {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	return s.running
}
