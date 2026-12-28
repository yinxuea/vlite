// Package viewer 的缩放平滑过渡：对齐 Rust viewer.rs 的 ZoomAnim / zoom_frame_origin。
// 纯算术，不碰 MyGo；由视图的 Draw 回调按帧采样，无需定时器或 goroutine。
package domain

import (
	"math"
	"time"
)

// ZoomAnim 是一次缩放过渡：从当前呈现的倍率/原点按 ease-out-cubic 追到目标视图。
type ZoomAnim struct {
	FromScale, ToScale       float64
	AnchorX, AnchorY         float64
	OriginFromX, OriginFromY float64
	Started                  time.Time // 由 Start 记录，与窗口帧时钟同源
	running                  bool
	Duration                 time.Duration
	Reframe                  bool // 切档结束后夹回视口，比例缩放保留用户拖开的位置
	From, Target             ViewState
}

// Start 在发起缩放时记录起点时间（与 MyGo Painter.Now / ui.Now 同源）。
func (a *ZoomAnim) Start(now time.Time) {
	a.Started, a.running = now, true
}

// Active 报告动画是否仍在推进。
func (a *ZoomAnim) Active() bool { return a != nil && a.running }

// Cancel 取消进行中的过渡（换图、拖动、重置时调用）。
func (a *ZoomAnim) Cancel() {
	if a != nil {
		a.running = false
	}
}

// Sample 按 now 采样当前帧的显示视图；返回是否仍在过渡中。
// reduceMotion 为真时直接落到终态（尊重系统「减少动态效果」）。
func (a *ZoomAnim) Sample(now time.Time, reduceMotion bool) (ViewState, bool) {
	d := a.Duration
	if d <= 0 {
		d = 150 * time.Millisecond
	}
	t := float64(now.Sub(a.Started)) / float64(d)
	if t >= 1 || reduceMotion {
		v := a.Target
		if a.Reframe {
			v.Clamp()
		}
		a.Cancel()
		return v, false
	}
	if t < 0 {
		t = 0
	}
	eased := 1 - math.Pow(1-t, 3)
	scale := a.FromScale + (a.ToScale-a.FromScale)*eased
	v := a.From
	v.Zoom = scale
	v.OffsetX, v.OffsetY = anchoredOrigin(a.AnchorX, a.AnchorY, a.OriginFromX, a.OriginFromY, a.FromScale, scale)
	return v, true
}
