// Package domain 的拖动上拉 HUD 与整秒吸附纯逻辑：不 import MyGo。
package domain

import (
	"fmt"
	"math"
	"time"
)

const (
	// HudPullThreshold 是拖动进度条时向上拉出 HUD 的垂直距离阈值（DIP，相对轨道顶部）。
	HudPullThreshold = 36.0
	// HudWidth / HudThumbWidth / HudThumbHeight 是秒级 HUD 的尺寸（DIP）。
	HudWidth       = 320.0
	HudThumbWidth  = 304.0
	HudThumbHeight = 171.0
	// HudTickHalfSpan 是秒级刻度尺在当前秒前后各显示的格数。
	HudTickHalfSpan = 5
	// HudStepInterval 是上拉 HUD 逐秒追击的基准节拍：鼠标快速滑动跨多秒时，
	// 每 25ms 只前进/后退 1 秒，视觉上始终按秒滚动，不会一下跳 N 秒。
	HudStepInterval = 25 * time.Millisecond
	// hudStepIntervalMid / hudStepIntervalFast 是中速与远距离滑动的加速节拍。
	hudStepIntervalMid  = 15 * time.Millisecond
	hudStepIntervalFast = 8 * time.Millisecond
)

// SnapSecond 把秒数吸附到最近的整秒（四舍五入，非负）。
func SnapSecond(at float64) float64 {
	if at <= 0 {
		return 0
	}
	return math.Round(at)
}

// HudClock 把秒数格式化成详细的 时:分:秒（如 00:02:35）。
func HudClock(at float64) string {
	sec := int(math.Round(at))
	if sec < 0 {
		sec = 0
	}
	return fmt.Sprintf("%02d:%02d:%02d", sec/3600, (sec%3600)/60, sec%60)
}

// HudTickSeconds 返回当前秒前后 halfSpan 秒的整秒刻度（夹在 [0, floor(dur)]），
// 供 HUD 每秒一格的刻度尺；dur<=0 返回 nil。
func HudTickSeconds(dur float64, center, halfSpan int) []int {
	if dur <= 0 || halfSpan < 0 {
		return nil
	}
	maxSec := int(math.Floor(dur))
	if maxSec < 0 {
		return nil
	}
	lo, hi := center-halfSpan, center+halfSpan
	if lo < 0 {
		lo = 0
	}
	if hi > maxSec {
		hi = maxSec
	}
	if lo > hi {
		return nil
	}
	out := make([]int, 0, hi-lo+1)
	for s := lo; s <= hi; s++ {
		out = append(out, s)
	}
	return out
}

// HudTickLabel 返回秒刻度的短标签 分:秒（如 2:35）。
func HudTickLabel(sec int) string {
	if sec < 0 {
		sec = 0
	}
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}

// HudMargin 把 HUD 半宽换算成轨道宽度占比，供水平夹边。
func HudMargin(trackW float64) float64 {
	if trackW <= 0 {
		return 0.5
	}
	return min(0.5, HudWidth/2/trackW)
}

// SecondStepper 把快速滑动产生的目标秒跳跃转换成逐秒推进的游标。
// 慢滑时目标只差 1 秒立即到位；快滑时按 HudStepInterval 每秒一档逼近目标，
// 松手提交仍以 Target() 的最终目标秒为准，不受追击进度影响。
type SecondStepper struct {
	current int
	target  int
	maxSec  int
	last    time.Time
}

// NewSecondStepper 以当前秒构造游标，maxSec 为允许的最大整秒（通常由时长取整）。
func NewSecondStepper(current, maxSec int) SecondStepper {
	if current < 0 {
		current = 0
	}
	if maxSec < current {
		maxSec = current
	}
	return SecondStepper{current: current, target: current, maxSec: maxSec}
}

// SetTarget 更新目标秒（夹在 [0, maxSec]）；只差 1 秒时立即到位，保证慢滑零延迟。
func (s *SecondStepper) SetTarget(target int) {
	if target < 0 {
		target = 0
	}
	if target > s.maxSec {
		target = s.maxSec
	}
	s.target = target
	if s.target == s.current || absInt(s.target-s.current) == 1 {
		s.current = s.target
		s.last = time.Time{}
	}
}

// Tick 按 interval 节流推进一秒；返回新游标、是否变化、是否已追上目标。
func (s *SecondStepper) Tick(now time.Time, interval time.Duration) (sec int, changed, done bool) {
	if s.current == s.target {
		return s.current, false, true
	}
	if interval <= 0 {
		interval = HudStepInterval
	}
	if !s.last.IsZero() && now.Sub(s.last) < interval {
		return s.current, false, false
	}
	s.last = now
	if s.current < s.target {
		s.current++
	} else {
		s.current--
	}
	return s.current, true, s.current == s.target
}

// HudStepIntervalFor 按滑动跨越的秒数距离选择逐秒追击节拍：
// |distance|<=3 秒用 25ms 精细慢滑，4..10 秒用 15ms 中速加速，
// >10 秒用 8ms 快速追上；distance<=0 或异常值安全回落 25ms。
// 返回值仅作为 SecondStepper.Tick 的节流间隔，每次推进仍是 1 秒，不会瞬间跳 N 秒。
func HudStepIntervalFor(distance int) time.Duration {
	if distance <= 0 {
		return HudStepInterval
	}
	switch {
	case distance <= 3:
		return HudStepInterval
	case distance <= 10:
		return hudStepIntervalMid
	default:
		return hudStepIntervalFast
	}
}

// Current 返回当前追击游标秒；Target 返回最终目标秒（松手提交用）。
func (s SecondStepper) Current() int { return s.current }
func (s SecondStepper) Target() int  { return s.target }

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
