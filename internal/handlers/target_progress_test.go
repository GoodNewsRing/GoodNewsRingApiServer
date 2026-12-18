package handlers

import (
	"testing"
)

// TestCalculateTargetProgress 进度口径只在一处：未设目标返回 0、超过目标封顶 100、
// 负数钳到 0。前端据此渲染进度条，口径漂移会让「完成度」出现两个不同的答案。
func TestCalculateTargetProgress(t *testing.T) {
	cases := []struct {
		current, target, want float64
	}{
		{0, 0, 0},          // 未设目标
		{0, 100, 0},        // 起点
		{50, 100, 50},      // 进行中
		{100, 100, 100},    // 正好达成
		{150, 100, 100},    // 超过目标封顶
		{-10, 100, 0},      // 负值钳到 0
		{0, -5, 0},         // 非法目标
	}
	for _, c := range cases {
		if got := calculateTargetProgress(c.current, c.target); got != c.want {
			t.Errorf("progress(%v/%v) = %v, want %v", c.current, c.target, got, c.want)
		}
	}
}
