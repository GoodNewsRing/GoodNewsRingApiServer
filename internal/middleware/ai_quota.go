package middleware

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// AIRateLimiter 是 AI 接口专用的配额闸。
//
// 为什么不复用 security.go 里的全局 limiter：那是按客户端 IP、每分钟 60 次的
// 通用防刷（而且当前根本没挂载）。AI 接口的「成本」是模型 token，不是请求数：
//   - 按 IP 计数会在同一个办公室/家庭网络下把所有人都算成一个人；
//   - 60 次/分钟对配置助手来说过于宽松，一次误触发的重试就能烧掉几毛钱。
//
// 因此这里按「登录用户」计数，并区分两条链路：
//   - plan   ：真正调用大模型的接口，配额最低；
//   - execute：不调模型（只走用户凭证回调 /api），配额放宽即可。
//
// 计数在内存里，单实例生产足够；多实例部署时每个实例独立计数，属于放宽而非收紧，
// 与现有 ReportMetric 的内存锁取舍一致。
type AIRateLimiter struct {
	mu      sync.Mutex
	buckets map[string][]time.Time
	limit   int
	window  time.Duration
}

// AIRateLimit 描述一个配额：window 内最多 limit 次。
type AIRateLimit struct {
	Limit  int
	Window time.Duration
}

// 默认配额。plan 一次最多 3 次模型调用（plan + 异步记忆），10 次/分钟对正常对话
// 足够宽松；execute 不调模型，60 次/分钟。
var (
	DefaultAIPlanRateLimit    = AIRateLimit{Limit: 10, Window: time.Minute}
	DefaultAIExecuteRateLimit = AIRateLimit{Limit: 60, Window: time.Minute}
)

func NewAIRateLimiter(limit AIRateLimit) *AIRateLimiter {
	if limit.Limit <= 0 {
		limit.Limit = 10
	}
	if limit.Window <= 0 {
		limit.Window = time.Minute
	}
	return &AIRateLimiter{
		buckets: make(map[string][]time.Time),
		limit:   limit.Limit,
		window:  limit.Window,
	}
}

// allow 记录一次请求；返回是否放行与需要等待的秒数（用于 Retry-After）。
func (l *AIRateLimiter) allow(key string) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	windowStart := now.Add(-l.window)
	kept := l.buckets[key][:0]
	oldest := time.Time{}
	for _, t := range l.buckets[key] {
		if t.After(windowStart) {
			kept = append(kept, t)
			if oldest.IsZero() || t.Before(oldest) {
				oldest = t
			}
		}
	}
	l.buckets[key] = kept

	if len(kept) >= l.limit {
		wait := int(l.window.Seconds()) - int(now.Sub(oldest).Seconds())
		if wait < 1 {
			wait = 1
		}
		return false, wait
	}
	l.buckets[key] = append(l.buckets[key], now)
	return true, 0
}

// AIQuotaMiddleware 按登录用户限流。必须挂在 AuthMiddleware 之后：
// 没有 user_id 时按 IP 兜底，避免挂载顺序错误时变成「人人放行」。
func AIQuotaMiddleware(limiter *AIRateLimiter) gin.HandlerFunc {
	if limiter == nil {
		limiter = NewAIRateLimiter(DefaultAIPlanRateLimit)
	}
	return func(c *gin.Context) {
		key := "ip:" + c.ClientIP()
		if v, ok := c.Get("user_id"); ok {
			if uid, ok := v.(uint); ok && uid > 0 {
				key = "user:" + strconv.FormatUint(uint64(uid), 10)
			}
		}
		ok, wait := limiter.allow(key)
		if !ok {
			c.Header("Retry-After", strconv.Itoa(wait))
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"error": "AI 助手请求过于频繁，请稍后再试",
			})
			return
		}
		c.Next()
	}
}
