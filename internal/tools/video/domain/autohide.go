// Package domain 的播放器控件自动隐藏与 OSD 策略：纯时间逻辑，不 import MyGo。
package domain

import "time"

const (
	// AutoHideDelay 是播放中无操作后隐藏控件条的等待时间。
	AutoHideDelay = 2500 * time.Millisecond
	// OSDDuration 是底部提示条自动消失的时间。
	OSDDuration = 3000 * time.Millisecond
	// OSDActionDuration 是带「打开截图」按钮的提示条保留时间，留出点击时间。
	OSDActionDuration = 10 * time.Second
	// DoubleClickWindow 是判定双击的间隔。
	DoubleClickWindow = 400 * time.Millisecond
)

// AutoHide 决定控件条是否显示；暂停、悬停、拖动或浮层打开时保持可见。
type AutoHide struct {
	lastActive time.Time
	visible    bool
}

// NewAutoHide 造一个初始可见的自动隐藏状态。
func NewAutoHide(now time.Time) AutoHide {
	return AutoHide{lastActive: now, visible: true}
}

// Bump 记录一次用户活动并唤出控件条。
func (a *AutoHide) Bump(now time.Time) {
	a.lastActive = now
	a.visible = true
}

// Hide 主动隐藏控件条。
func (a *AutoHide) Hide() { a.visible = false }

// Visible 返回当前控件条是否可见。
func (a AutoHide) Visible() bool { return a.visible }

// Tick 按当前时间推进状态；busy 为真（悬停/拖动/浮层）时永不隐藏，
// 暂停或未播放时也不隐藏。返回状态是否发生变化。
func (a *AutoHide) Tick(now time.Time, busy, playing bool) bool {
	if a.visible && !busy && playing && now.Sub(a.lastActive) >= AutoHideDelay {
		a.visible = false
		return true
	}
	return false
}

// ShouldExpireOSD 判断一条在 at 时刻出现的提示是否已到期。
// 可选 duration 覆盖默认 OSDDuration（0 或未传按默认 3 秒；带操作按钮的提示可停留更久）。
func ShouldExpireOSD(at, now time.Time, duration ...time.Duration) bool {
	d := OSDDuration
	if len(duration) > 0 && duration[0] > 0 {
		d = duration[0]
	}
	return now.Sub(at) >= d
}

// IsDoubleClick 判断两次点击是否构成双击。
func IsDoubleClick(prev, now time.Time) bool {
	return !prev.IsZero() && now.Sub(prev) >= 0 && now.Sub(prev) <= DoubleClickWindow
}
