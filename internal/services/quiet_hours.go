package services

import (
	"fmt"
	"strings"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 夜间勿扰窗口。
//
// 与「静默期（分钟）」是两个不同的东西：静默期管的是「同一指标不要连续刷屏」，
// 勿扰窗口管的是「这个钟点我根本不想被叫醒」。配 60 分钟静默期也不等于夜间安静——
// 一整夜照样每小时响一次。用户真实说法是「22 点到早上 8 点别烦我」，
// 所以这里按钟点定义窗口，且支持跨午夜（22:00–08:00）。
//
// 放在 services 而不是 models：它是「发不发」的业务决策，与 models 里的
// ProductNotification.InQuietHours（同名方法，读自己的字段）各管一层。

// quietClock 解析 "HH:MM" 为小时与分钟；允许 "8:00" 这种单位数小时写法。
// 解析失败返回 ok=false，调用方据此视作「没有窗口」——写坏的值不能让通知永久静音。
func quietClock(v string) (hour, minute int, ok bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, 0, false
	}
	t, err := time.Parse("15:04", v)
	if err != nil {
		return 0, 0, false
	}
	return t.Hour(), t.Minute(), true
}

// NormalizeQuietHours 规范化勿扰窗口的起止时间。
// 空值合法（等于没开）；非法格式报错，让用户在保存时就看到，
// 而不是存下一个永远不会触发的字符串。
func NormalizeQuietHours(start, end string) (string, string, error) {
	s, err := normalizeQuietClock(start, "开始")
	if err != nil {
		return "", "", err
	}
	e, err := normalizeQuietClock(end, "结束")
	if err != nil {
		return "", "", err
	}
	return s, e, nil
}

func normalizeQuietClock(v, label string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	t, err := time.Parse("15:04", v)
	if err != nil {
		return "", fmt.Errorf("勿扰窗口%s时间格式应为 HH:MM", label)
	}
	return t.Format("15:04"), nil
}

// InQuietHours 判断 at 是否落在 [start, end) 的勿扰窗口内。
//
//	start == end（或任一为空/非法）→ 没有窗口，永远返回 false。
//	start <  end → 当天窗口，例如 12:00–14:00。
//	start >  end → 跨午夜窗口，例如 22:00–08:00（前半段 22:00–24:00 与后半段 00:00–08:00）。
func InQuietHours(at time.Time, start, end string) bool {
	sh, sm, ok := quietClock(start)
	if !ok {
		return false
	}
	eh, em, ok := quietClock(end)
	if !ok {
		return false
	}
	now := at.Hour()*60 + at.Minute()
	s := sh*60 + sm
	e := eh*60 + em
	if s == e {
		return false
	}
	if s < e {
		return now >= s && now < e
	}
	return now >= s || now < e
}

// NextQuietHoursEnd 返回 at 所处勿扰窗口的结束时刻。
// 不在窗口内（或没有窗口）时返回零值，调用方据此知道不需要推迟。
func NextQuietHoursEnd(at time.Time, start, end string) time.Time {
	if !InQuietHours(at, start, end) {
		return time.Time{}
	}
	eh, em, ok := quietClock(end)
	if !ok {
		return time.Time{}
	}
	dayStart := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, at.Location())
	candidate := dayStart.Add(time.Duration(eh)*time.Hour + time.Duration(em)*time.Minute)
	if !candidate.After(at) {
		candidate = candidate.AddDate(0, 0, 1)
	}
	return candidate
}

// quietChannelNow 是该渠道此刻是否处于夜间勿扰窗口。
// 开关未打开时永远返回 false：用户关掉的意思就是立刻恢复响。
func quietChannelNow(n *models.ProductNotification, at time.Time) bool {
	if n == nil || !n.QuietHoursEnabled {
		return false
	}
	return InQuietHours(at, n.QuietHoursStart, n.QuietHoursEnd)
}

// quietResumeAt 是该渠道此刻所处勿扰窗口的结束时刻；不在窗口内返回零值。
func quietResumeAt(n *models.ProductNotification, at time.Time) time.Time {
	if n == nil || !n.QuietHoursEnabled {
		return time.Time{}
	}
	return NextQuietHoursEnd(at, n.QuietHoursStart, n.QuietHoursEnd)
}
