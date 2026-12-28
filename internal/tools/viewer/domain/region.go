// Package viewer 的源图区域解码几何：对应 Rust viewer/scaled.rs 的 ROI 计算。
// 纯算术：给定视图状态与源尺寸，算出需要解码的源区域、输出尺寸与密度。
package domain

import "math"

// Region 是显示坐标系（已按 EXIF 方向校正）下的源图像素矩形，左闭右开。
type Region struct {
	X, Y, W, H int
}

// Empty 报告矩形是否为空。
func (r Region) Empty() bool { return r.W <= 0 || r.H <= 0 }

// Contains 报告 r 是否完全包含 o。
func (r Region) Contains(o Region) bool {
	return !r.Empty() && !o.Empty() &&
		o.X >= r.X && o.Y >= r.Y &&
		o.X+o.W <= r.X+r.W && o.Y+o.H <= r.Y+r.H
}

// ContainsPoint 报告像素 (x,y) 是否落在 r 内。
func (r Region) ContainsPoint(x, y int) bool {
	return !r.Empty() && x >= r.X && y >= r.Y && x < r.X+r.W && y < r.Y+r.H
}

// RegionMargin 是可见区域四周的外扩比例：小幅拖动/缩放直接命中缓存块，不再重解。
const RegionMargin = 0.5

// MaxRegionEdge 是区域解码输出纹理的最大边长（物理像素），对齐 Rust MAX_REGION_EDGE。
const MaxRegionEdge = 4096

// RegionCovers 缓存块能否服务当前请求：区域完全覆盖且密度足够（放大升档）。
func RegionCovers(cached Region, cachedDensity float64, want Region, wantDensity float64) bool {
	if cached.Empty() || want.Empty() {
		return false
	}
	return cached.Contains(want) && cachedDensity+1e-6 >= wantDensity
}

// NeededDensity 是当前视图需要的采样密度（输出物理像素/源像素）。
// 上限 1：超过 1:1 只是放大插值，不会多出细节，不必为此重解更大的块。
func NeededDensity(v ViewState) float64 {
	if v.Zoom <= 0 {
		return 0
	}
	sf := v.ScaleFactor
	if sf <= 0 {
		sf = 1
	}
	d := v.Zoom * sf
	if d > 1 {
		d = 1
	}
	return d
}

// NeededRegion 按当前视图算需要解码的源图区域（可见区 + 外扩缓冲）、
// 输出像素尺寸与有效采样密度。
//
// 输出按「区域 × 密度」算并在 MaxRegionEdge 内：屏幕通常远小于上限，
// 于是放大后仍保持 1 物理像素/源像素的清晰度，而内存只跟视口大小走，不随倍率增长。
// 视口本身超过上限时（如 5K/8K 屏），才降低密度把输出压回上限。
func NeededRegion(v ViewState, srcW, srcH int) (Region, int, int, float64) {
	if srcW <= 0 || srcH <= 0 {
		return Region{}, 0, 0, 0
	}
	// 先取可见源矩形（夹回源图内），空视口或异常状态退回整图。
	x0, y0, x1, y1 := visibleSourceRect(v, srcW, srcH)
	if x1 <= x0 || y1 <= y0 {
		d := NeededDensity(v)
		if d <= 0 {
			d = 1
		}
		return Region{X: 0, Y: 0, W: srcW, H: srcH}, srcW, srcH, d
	}
	vw, vh := float64(x1-x0), float64(y1-y0)
	d := NeededDensity(v)
	if d <= 0 {
		d = 1
	}
	maxEdge := float64(MaxRegionEdge)
	// 可见区自身超过最大边长时只能降密度（此时屏幕物理分辨率 > 4096）。
	if vw*d > maxEdge || vh*d > maxEdge {
		if s := math.Min(maxEdge/(vw*d), maxEdge/(vh*d)); s < 1 {
			d *= s
		}
	}
	// 外扩缓冲：默认 RegionMargin × 可见边长，但不超过输出边长预算。
	// 预算不够时优先保证可见区清晰，缩小外扩而不是降低密度。
	marginX := vw * RegionMargin
	if extra := (maxEdge/d - vw) / 2; extra < marginX {
		if extra < 0 {
			extra = 0
		}
		marginX = extra
	}
	marginY := vh * RegionMargin
	if extra := (maxEdge/d - vh) / 2; extra < marginY {
		if extra < 0 {
			extra = 0
		}
		marginY = extra
	}
	rx0 := int(math.Floor(float64(x0) - marginX))
	ry0 := int(math.Floor(float64(y0) - marginY))
	rx1 := int(math.Ceil(float64(x1) + marginX))
	ry1 := int(math.Ceil(float64(y1) + marginY))
	if rx0 < 0 {
		rx0 = 0
	}
	if ry0 < 0 {
		ry0 = 0
	}
	if rx1 > srcW {
		rx1 = srcW
	}
	if ry1 > srcH {
		ry1 = srcH
	}
	region := Region{X: rx0, Y: ry0, W: rx1 - rx0, H: ry1 - ry0}
	if region.Empty() {
		return Region{}, 0, 0, 0
	}
	outW := int(math.Round(float64(region.W) * d))
	outH := int(math.Round(float64(region.H) * d))
	if outW < 1 {
		outW = 1
	}
	if outH < 1 {
		outH = 1
	}
	if outW > MaxRegionEdge || outH > MaxRegionEdge {
		s := math.Min(maxEdge/float64(outW), maxEdge/float64(outH))
		outW = int(math.Max(1, math.Floor(float64(outW)*s)))
		outH = int(math.Max(1, math.Floor(float64(outH)*s)))
	}
	return region, outW, outH, d
}

// visibleSourceRect 返回画布当前可见的源图矩形（夹回源图内）。
func visibleSourceRect(v ViewState, srcW, srcH int) (x0, y0, x1, y1 int) {
	if v.Zoom <= 0 || v.ViewW <= 0 || v.ViewH <= 0 {
		return 0, 0, srcW, srcH
	}
	cx := -v.OffsetX / v.Zoom
	cy := -v.OffsetY / v.Zoom
	vw := v.ViewW / v.Zoom
	vh := v.ViewH / v.Zoom
	x0 = int(math.Floor(cx))
	y0 = int(math.Floor(cy))
	x1 = int(math.Ceil(cx + vw))
	y1 = int(math.Ceil(cy + vh))
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > srcW {
		x1 = srcW
	}
	if y1 > srcH {
		y1 = srcH
	}
	if x1 <= x0 {
		if x0 >= srcW {
			x0 = srcW - 1
		}
		x1 = x0 + 1
	}
	if y1 <= y0 {
		if y0 >= srcH {
			y0 = srcH - 1
		}
		y1 = y0 + 1
	}
	return x0, y0, x1, y1
}
