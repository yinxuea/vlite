// Package viewer 的缩略图条纯逻辑：条高/缩略图边长、可视区间、省略块目标、
// 居中留白与当前缩略图横向位置。对应 Rust viewer/strip.rs 的纯函数部分。
package domain

import "math"

const (
	ThumbMin     = 40.0
	ThumbMax     = 112.0
	ThumbGap     = 8.0
	StripPadding = 16.0
	StripWinDef  = 8
	StripWinMin  = 2
	StripWinMax  = 12
	StripHandleH = 8.0
)

// ThumbSize 由条高算缩略图边长（默认 84 → 64），夹在 [40,112]。
func ThumbSize(stripHeight float64) float64 {
	return clampF(stripHeight-20, ThumbMin, ThumbMax)
}

// ClampStripHeight 把用户拖出来的条高夹进合法范围。
func ClampStripHeight(h float64) float64 {
	return clampF(h, StripHeightMin, StripHeightMax)
}

// StripWindow 按视口宽度算“当前图前后各渲染几张”。
func StripWindow(viewportW, thumb float64) int {
	if viewportW <= 0 {
		return StripWinDef
	}
	usable := viewportW - 2*StripPadding
	cells := int(math.Floor(usable / (thumb + ThumbGap)))
	if cells <= 2 {
		return StripWinMin
	}
	n := (cells - 1) / 2
	if n < StripWinMin {
		return StripWinMin
	}
	if n > StripWinMax {
		return StripWinMax
	}
	return n
}

// StripRange 返回当前图附近的缩略图区间 [start, end]（含首尾）。
func StripRange(index, total, window int) (int, int) {
	if total <= 0 {
		return 0, 0
	}
	last := total - 1
	start := index - window
	if start < 0 {
		start = 0
	}
	end := index + window
	if end > last {
		end = last
	}
	return start, end
}

// MoreTarget 计算省略块点击后跳到哪一张：跳过一屏且不越界。
func MoreTarget(index, window int, forward bool, total int) int {
	if total <= 0 {
		return 0
	}
	if forward {
		t := index + window + 1
		if t > total-1 {
			t = total - 1
		}
		return t
	}
	t := index - window
	if t < 0 {
		t = 0
	}
	return t
}

// CenterPads 让当前图落在视口正中所需的左右留白。
func CenterPads(contentW, viewportW, currentX, thumb float64) (padL, padR float64) {
	if viewportW <= 0 {
		return 0, 0
	}
	center := currentX + thumb/2
	half := viewportW / 2
	padL = math.Max(0, half-center-ThumbGap)
	padR = math.Max(0, center+half-contentW-ThumbGap)
	return padL, padR
}

// CurrentThumbX 返回当前缩略图在条子内容里的横向位置（逻辑像素）。
func CurrentThumbX(index, start, thumb int) float64 {
	lead := 0
	if start > 0 {
		lead = 1
	}
	return float64(lead+(index-start)) * (float64(thumb) + ThumbGap)
}
