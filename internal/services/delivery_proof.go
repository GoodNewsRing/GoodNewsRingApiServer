package services

import (
	"fmt"
	"sort"
	"time"

	"github.com/GoodNewsRing/GoodNewsRingApiServer/internal/models"
)

// 送达证明的三档结论。用户在通知页问的是产品级的问题——
// 「指标涨了那一刻，这个产品到底会不会通过某个渠道通知到我」，
// 而列表里只有渠道级的可用性标签，需要自己数绿数红才知道答案。
const (
	DeliveryProofAllGood      = "all_good"
	DeliveryProofPartial      = "partial"
	DeliveryProofAllBad       = "all_bad"
	DeliveryProofUnconfigured = "unconfigured"
)

// DeliveryProof 是「这个产品现在收不收得到通知」的一句话结论所需的事实。
// 全部从已有渠道配置与可用性统计派生，不新增表、不改变任何判定逻辑。
type DeliveryProof struct {
	Trigger string `json:"trigger"`

	Total   int `json:"total"`
	Enabled int `json:"enabled"`
	// Usable 现在确实能送达的启用渠道数（verified + ok）。
	// 手动测试成功也算：它验证的是渠道本身发得出去。
	Usable int `json:"usable"`
	// Degraded 曾经成功、最近一次失败——还能收到但不可靠。
	Degraded int `json:"degraded"`
	// Failed 只有失败记录，一次都没成功过。
	Failed int `json:"failed"`
	// Unverified 从未测试也从未真实发送。
	Unverified int `json:"unverified"`
	// LocalOnly 浏览器内送达：服务端没有证据，但用户在浏览器里确实会看到。
	LocalOnly int `json:"local_only"`

	// LastDeliveryAt 启用渠道里「真实发送成功」的最晚时间。
	// 只取 LastSuccessAt，不取手动测试：测试证明配置通了，不证明你某刻真的收到过。
	LastDeliveryAt      *time.Time `json:"last_delivery_at"`
	LastDeliveryChannel string     `json:"last_delivery_channel"`
	// FailingNames 需要用户去修的启用渠道名（degraded + failed）。
	FailingNames []string `json:"failing_names"`
	// UnverifiedNames 还没验证过、值得点一次「测试」的启用渠道名。
	UnverifiedNames []string `json:"unverified_names"`
}

// BuildDeliveryProof 按产品聚合送达证明。
//
// 只看启用的渠道：被用户关掉的渠道本来就不会通知，
// 把它算进「会不会收到」只会让结论失真（例如禁用了一条坏渠道后仍显示「部分失败」）。
func BuildDeliveryProof(notifications []models.ProductNotification, availability map[uint]*models.NotificationStats) *DeliveryProof {
	proof := &DeliveryProof{
		Trigger:         DeliveryProofUnconfigured,
		Total:           len(notifications),
		FailingNames:    []string{},
		UnverifiedNames: []string{},
	}

	for i := range notifications {
		n := &notifications[i]
		if !n.Enabled {
			continue
		}
		proof.Enabled++

		level := availabilityLevel(availability[n.ID], n)
		switch level {
		case models.AvailabilityVerified, models.AvailabilityOK:
			proof.Usable++
		case models.AvailabilityDegraded:
			proof.Degraded++
			proof.FailingNames = append(proof.FailingNames, n.Name)
		case models.AvailabilityBroken:
			proof.Failed++
			proof.FailingNames = append(proof.FailingNames, n.Name)
		case models.AvailabilityLocal:
			proof.LocalOnly++
		default:
			proof.Unverified++
			proof.UnverifiedNames = append(proof.UnverifiedNames, n.Name)
		}

		// 最近真实送达：跨全部启用渠道取最大，并记住是谁送到的。
		stats := availability[n.ID]
		if stats != nil && stats.LastSuccessAt != nil {
			if proof.LastDeliveryAt == nil || stats.LastSuccessAt.After(*proof.LastDeliveryAt) {
				at := *stats.LastSuccessAt
				proof.LastDeliveryAt = &at
				proof.LastDeliveryChannel = n.Name
			}
		}
	}

	// 名字按字典序，避免同样的状态每次刷新顺序都变（用户会以为渠道换了）。
	sort.Strings(proof.FailingNames)
	sort.Strings(proof.UnverifiedNames)

	switch {
	case proof.Enabled == 0:
		proof.Trigger = DeliveryProofUnconfigured
	case proof.Usable > 0 && proof.Failed == 0 && proof.Degraded == 0 && proof.Unverified == 0:
		// 至少一个服务端渠道真的送得出去，其余启用的只剩浏览器内送达——
		// 这两种都算「你会收到」，可以放心说全好。
		proof.Trigger = DeliveryProofAllGood
	case proof.Usable == 0 && proof.LocalOnly == 0 && (proof.Failed > 0 || proof.Degraded > 0):
		proof.Trigger = DeliveryProofAllBad
	default:
		// 只剩浏览器内送达也算部分好：弹窗依赖浏览器开着，
		// 不足以承诺「增长那一刻一定叫得醒你」。
		proof.Trigger = DeliveryProofPartial
	}
	return proof
}

// availabilityLevel 取渠道可用性；本地执行型渠道即使没有统计也判 local，
// 与 GetAvailability 的口径保持一致（服务端既没有它的证据，也没立场判它坏）。
func availabilityLevel(stats *models.NotificationStats, n *models.ProductNotification) string {
	if IsLocalExecChannel(n) {
		return models.AvailabilityLocal
	}
	if stats == nil || stats.Availability == "" {
		return models.AvailabilityUnknown
	}
	return stats.Availability
}

// LastDeliveryText 把「最近一次真实送达」渲染成一句可直接展示的中文片段。
// 没有送达记录时明确说没有，而不是留空让用户自己猜。
func (p *DeliveryProof) LastDeliveryText() string {
	if p.LastDeliveryAt == nil {
		return "还没有一次真实送达记录"
	}
	return fmt.Sprintf("%s（%s）", p.LastDeliveryAt.Format("2006-01-02 15:04"), p.LastDeliveryChannel)
}
