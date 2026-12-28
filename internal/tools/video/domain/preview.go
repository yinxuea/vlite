// Package domain 的进度条悬停预览与文件信息格式化：纯逻辑，不 import MyGo。
package domain

import (
	"fmt"
	"time"
)

const (
	// HoverThumbWidth / HoverThumbHeight 是悬停缩略图的显示尺寸（DIP，16:9）。
	HoverThumbWidth  = 240.0
	HoverThumbHeight = 135.0
	// HoverThumbMaxW / HoverThumbMaxH 是缩略图解码尺寸：按 2× 物理密度出图，画面清晰。
	HoverThumbMaxW = 480
	HoverThumbMaxH = 270
	// ScrubMaxW / ScrubMaxH 是拖动实时画面的解码上限（720p，高配机器上接近实时跟手）。
	ScrubMaxW = 1280
	ScrubMaxH = 720
	// KeyframeMaxW / KeyframeMaxH 是后台预缓存关键帧的解码尺寸，用于拖动/悬停瞬间占位。
	KeyframeMaxW = 320
	KeyframeMaxH = 180
	// KeyframeBudget 是关键帧缓存的内存预算（24 MiB）：按紧凑 NV12 1.5 B/px 存，
	// 320×180 每帧约 84 KiB，可缓存约 290 帧，覆盖全片而不无限增长。
	KeyframeBudget = 24 << 20
	// KeyframeLimit 是关键帧数量硬上限。
	KeyframeLimit = 480
)

// HoverBubbleMargin 把悬停浮层半宽换算成轨道宽度占比，供 HoverBubbleLeft 夹边。
func HoverBubbleMargin(trackW float64) float64 {
	if trackW <= 0 {
		return 0.5
	}
	return min(0.5, HoverThumbWidth/2/trackW)
}

// HoverPreview 把进度条悬停比例换算成目标时间与展示文本。
func HoverPreview(ratio, dur float64) (time.Duration, string) {
	at := ClampSeek(ratio*dur, dur)
	return time.Duration(at * float64(time.Second)), Clock(at)
}

// HoverBubbleLeft 把悬停气泡的中心百分比夹进边界，避免气泡被窗口两侧裁掉。
// margin 为气泡半宽占轨道宽度的比例（如 32/600 ≈ 0.053）。
func HoverBubbleLeft(ratio, margin float64) float64 {
	if margin < 0 {
		margin = 0
	}
	if margin > 0.5 {
		margin = 0.5
	}
	if ratio < margin {
		return margin
	}
	if ratio > 1-margin {
		return 1 - margin
	}
	return ratio
}

// FormatBytes 把字节数格式化为 B / KB / MB / GB 文本。
func FormatBytes(n int64) string {
	if n < 0 {
		return "0 B"
	}
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	value := float64(n)
	idx := -1
	units := []string{"B", "KB", "MB", "GB", "TB"}
	for value >= unit && idx+1 < len(units)-1 {
		value /= unit
		idx++
	}
	if idx < 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", value, units[idx+1])
}
