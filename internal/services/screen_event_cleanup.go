package services

import (
	"log"
	"time"
)

// ScreenEventRetentionDays 大屏事件保留天数。之前只剩实现、没有调度，事件表会
// 无上限增长；这里按天清理，避免表膨胀拖慢大屏查询。
var ScreenEventRetentionDays = 30

// StartScreenEventCleanup 启动大屏事件清理循环，返回停止函数。
func StartScreenEventCleanup(interval time.Duration) (stop func()) {
	if interval <= 0 {
		interval = 24 * time.Hour
	}
	done := make(chan struct{})
	go func() {
		// 启动先不清理，避免每次重启都打一遍删除日志
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				if err := NewScreenEventService().CleanupOldEvents(ScreenEventRetentionDays); err != nil {
					log.Printf("清理旧大屏事件失败: %v", err)
				}
			}
		}
	}()
	return func() { close(done) }
}
