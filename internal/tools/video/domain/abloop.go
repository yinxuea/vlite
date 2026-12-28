// Package domain 的 AB 循环区间：纯时间逻辑，不 import MyGo。
package domain

// ABLoop 记录 A 点（起点）与 B 点（终点），单位为秒；负值表示未设定。
type ABLoop struct {
	A float64
	B float64
}

// NewABLoop 返回未设定的 AB 循环。
func NewABLoop() ABLoop { return ABLoop{A: -1, B: -1} }

// SetA 在当前位置设定 A 点，同时清除旧的 B 点。
func (l *ABLoop) SetA(at float64) {
	l.A = max(at, 0)
	l.B = -1
}

// SetB 设定 B 点；必须在 A 点之后且不超过时长，否则返回 false 且不改动区间。
func (l *ABLoop) SetB(at, duration float64) bool {
	if l.A < 0 || at <= l.A {
		return false
	}
	if duration > 0 {
		at = ClampSeek(at, duration)
		if at <= l.A {
			return false
		}
	}
	l.B = at
	return true
}

// Clear 清除 A/B 两点。
func (l *ABLoop) Clear() { l.A, l.B = -1, -1 }

// Active 报告 AB 循环是否已完整设定。
func (l ABLoop) Active() bool { return l.A >= 0 && l.B > l.A }

// RewindTarget 判断当前位置是否越过 B 点，返回应跳回的 A 点。
// 用 50ms 容差避免 100ms 心跳刚好落在 B 点边缘反复回跳。
func (l ABLoop) RewindTarget(pos float64) (float64, bool) {
	if !l.Active() || pos < l.B-0.05 {
		return 0, false
	}
	return l.A, true
}

// FrameStep 按 fps 计算下一帧的时间，未播放或未知帧率时退回 1/30 秒。
func FrameStep(pos, fps, duration float64) float64 {
	return FrameStepAt(pos, fps, duration, 1)
}

// FrameStepAt 按 dir（+1 前进 / -1 后退）逐帧移动，未知帧率退回 30fps，
// 后退夹到 0、前进夹到 duration。
func FrameStepAt(pos, fps, duration float64, dir int) float64 {
	if fps < 1 {
		fps = 30
	}
	if dir < 0 {
		at := pos - 1/fps
		if at < 0 {
			return 0
		}
		return at
	}
	return ClampSeek(pos+1/fps, duration)
}
