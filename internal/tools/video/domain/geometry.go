// Package domain 的窗口几何与 OSD/滚轮策略：纯算术，不 import MyGo。
package domain

const (
	// MinWidth / MinHeight 是视频窗口的最小尺寸：比查看器小一号，
	// 要装得下「播放 + 时间 + 进度条 + 倍速 + 连播 + 截图 + 静音 + 音量 + 全屏」一行。
	MinWidth  = 560.0
	MinHeight = 360.0
	// ChromeHeight 是标题栏高度，控件条是浮层不占布局。
	ChromeHeight = 40.0
	// TitleBarHeight 是自绘标题栏高度（Windows 11 Fluent 32px）。
	TitleBarHeight = 32.0
	// FallbackWidth / FallbackHeight 是探测不到视频尺寸时的兜底窗口大小。
	FallbackWidth  = 960.0
	FallbackHeight = 540.0
	// CascadeStep 是多开时每个窗口的错位。
	CascadeStep = 24.0

	seekStep   = 5.0
	volumeStep = 0.05
)

// ClampSize 把窗口尺寸夹进工作区且不低于 MinWidth/MinHeight。
// 工作区比最小尺寸还小时以工作区为准。
func ClampSize(w, h, areaW, areaH float64) (float64, float64) {
	minW, minH := MinWidth, MinHeight
	if areaW < minW {
		minW = areaW
	}
	if areaH < minH {
		minH = areaH
	}
	if w < minW {
		w = minW
	}
	if w > areaW && areaW > minW {
		w = areaW
	}
	if h < minH {
		h = minH
	}
	if h > areaH && areaH > minH {
		h = areaH
	}
	return w, h
}

// InitialSize 计算首次开窗尺寸：有记忆用记忆值，否则按视频比例算（内容区比例）。
// srcW/srcH 为 0 时退回兜底尺寸。
func InitialSize(savedW, savedH, srcW, srcH, areaW, areaH float64) (float64, float64) {
	if savedW > 0 && savedH > 0 {
		return ClampSize(savedW, savedH, areaW, areaH)
	}
	if srcW > 0 && srcH > 0 && areaW > 0 && areaH > ChromeHeight {
		contentH := areaH - ChromeHeight
		scale := areaW / srcW
		if contentH/srcH < scale {
			scale = contentH / srcH
		}
		return ClampSize(srcW*scale, srcH*scale+ChromeHeight, areaW, areaH)
	}
	return ClampSize(FallbackWidth, FallbackHeight, areaW, areaH)
}

// CascadeOffset 按已开窗数量给窗口加错位，避免完全盖住前一个窗口。
func CascadeOffset(step int) float64 {
	if step <= 0 {
		return 0
	}
	return float64(step%8) * CascadeStep
}

// ClampPosition 把窗口左上角夹进工作区（至少露出 minW×minH 的一部分）。
func ClampPosition(x, y, w, h, areaW, areaH float64) (float64, float64) {
	if areaW > w && x > areaW-w {
		x = areaW - w
	}
	if areaH > h && y > areaH-h {
		y = areaH - h
	}
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	return x, y
}

// WheelSteps 把滚轮累积量（行）转成整档步数，未满一行留到下次。
// 触控板一次只给零点几行，直接换算会把音量抖成阶梯。
func WheelSteps(acc *float64, lines float64) float64 {
	*acc += lines
	steps := 0.0
	for *acc >= 1 || *acc <= -1 {
		dir := 1.0
		if *acc < 0 {
			dir = -1
		}
		*acc -= dir
		steps += dir
	}
	return steps
}

// SeekStep 返回一次滚轮/方向键跳转的秒数。
func SeekStep() float64 { return seekStep }

// VolumeStep 返回一次滚轮/方向键调整的音量步长。
func VolumeStep() float64 { return volumeStep }

// ClampVolume 把音量夹回 0–1。
func ClampVolume(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// ClampSeek 把跳转目标夹在 0..duration（duration <= 0 时只保证非负）。
func ClampSeek(at, duration float64) float64 {
	if at < 0 {
		return 0
	}
	if duration > 0 && at > duration {
		return duration
	}
	return at
}

// SeekRatio 把进度条上的横坐标 atX 换算成 [0,1] 的比例；
// width <= 0 时返回 0，避免除零或负数宽度。
func SeekRatio(atX, width float64) float64 {
	if width <= 0 {
		return 0
	}
	r := atX / width
	if r < 0 {
		return 0
	}
	if r > 1 {
		return 1
	}
	return r
}
