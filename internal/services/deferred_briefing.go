package services

import (
	"fmt"
	"strconv"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// deferredBriefing 给「攒了一夜」的勿扰补发正文加一句摘要。
//
// 为什么需要：勿扰窗口把同一指标的一夜多次变化折叠成一条，正文仍按最后一次
// 变化渲染（2 点 +10、4 点 +40 早上一句话只写 +40）。用户读不出「这是攒的」，
// 会以为前面几条通知丢了。摘要句补回次数、合计与首次发生时刻。
//
// 只在 status=deferred 时插入；普通重试（发送失败后重发）原样返回——那条消息
// 本来就是即时通知，给它加「夜间推迟」是撒谎。
//
// 计数为 0 的记录（本列上线前落的旧数据）按 1 次算：它确实是被推迟的一次变化，
// 只是当时没记账。宁可少报次数，也不能让它默默补发——用户早上看到一条来路
// 不明的消息，正是这条功能要消除的困惑。
func deferredBriefing(record *models.NotificationRecord, content string, now time.Time) string {
	if record == nil || record.Status != models.NotificationStatusDeferred {
		return content
	}
	count := record.DeferredCount
	if count <= 0 {
		count = 1
	}
	note := DeferredBriefingNote(count, record.DeferredChange, record.CreatedAt, now)
	if content == "" {
		return note
	}
	return note + "\n" + content
}

// DeferredBriefingNote 拼出摘要句本身，与记录读写解耦便于单测。
//
// 首次发生时刻取记录创建时间（不是模板里的 ${timestamp}，那是「现在」）。
// 跨天时带上日期：早上 9 点读到「22:00」会分不清是昨晚还是今天上午。
//
// 两种说法：折叠过（≥2 次）才报次数与合计；只被推迟了一次就只说「推迟」与
// 原发生时刻——「昨夜共 1 次变化」是把正文里的数字再念一遍，纯噪音。
func DeferredBriefingNote(count int, change float64, since, now time.Time) string {
	var note string
	if count >= 2 {
		note = fmt.Sprintf("⏰ 夜间勿扰推迟：昨夜共 %d 次变化，合计 %s", count, signedNumber(change))
	} else {
		note = "⏰ 夜间勿扰推迟"
	}
	if since.IsZero() {
		// 没有创建时间（理论上不会发生：GORM 建行时必填）就别编一个时刻。
		return note
	}
	if since.Year() == now.Year() && since.YearDay() == now.YearDay() {
		return note + "，原发生于 " + since.Format("15:04")
	}
	return note + "，原发生于 " + since.Format("01-02 15:04")
}

// DeferredRecordNote 是「这条记录被夜间勿扰推迟了」落在记录上的说明句。
//
// 两处都要用它：指标的 deferred 占位记录，与日报被推迟的记录。用户点开一条
// 失败记录时，这两处必须看起来是同一回事——「它原本要在窗口结束时补发」。
// 文案只有一份，改了不会两处分叉。
func DeferredRecordNote(resumeAt time.Time) string {
	if resumeAt.IsZero() {
		return "夜间勿扰，推迟到窗口结束后补发"
	}
	return "夜间勿扰，推迟到 " + resumeAt.Format("15:04") + " 补发"
}

// signedNumber 给变化量带上符号并去掉多余的零：+40、-3.5、0。
// 合计为 0 时不写符号——「合计 +0」读起来像涨了但没涨。
func signedNumber(v float64) string {
	s := strconv.FormatFloat(v, 'f', -1, 64)
	if v > 0 {
		return "+" + s
	}
	return s
}
