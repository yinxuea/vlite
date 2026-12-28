// Package viewer 的视图状态：缩放档位、实际倍率与平移偏移。
// 对应 Rust viewer/state.rs：全是纯算术，不碰 UI，可无窗口单测。
//
// 坐标约定：
//   - 画布坐标：原点在画布左上角，单位逻辑像素。
//   - 源像素：图片真实像素（已按 EXIF 方向校正）。
//   - Zoom(scale) = 逻辑像素 / 源像素；Factor 是相对 1:1 的手动倍率。
package domain

import "math"

// ZoomMode 是缩放档位（对应 Rust Zoom）。
type ZoomMode string

const (
	// ZoomFitWindow 适应窗口：整图可见，小图不放大超过 1:1。
	ZoomFitWindow ZoomMode = "fit-window"
	// ZoomFitWidth 适应宽度：宽度铺满画布，高度可溢出。
	ZoomFitWidth ZoomMode = "fit-width"
	// ZoomScale 手动倍率：Factor 是相对 1:1 的倍数。
	ZoomScale ZoomMode = "scale"
)

// 手动倍率下限 1% / 上限 6400%（对应 Rust FACTOR_MIN / FACTOR_MAX）。
const (
	FactorMin = 0.01
	FactorMax = 64.0
)

// ViewState 是查看器的可测试状态。
type ViewState struct {
	ImgW, ImgH   float64 // 源像素尺寸（已按 EXIF 方向校正）
	ViewW, ViewH float64 // 画布尺寸（逻辑像素）

	Mode   ZoomMode
	Zoom   float64 // 当前生效倍率（逻辑像素 / 源像素）
	Factor float64 // 手动等效倍率（相对 1:1）；适应档位由几何折算

	OffsetX, OffsetY float64 // 图片左上角在画布中的位置

	ScaleFactor float64 // 物理像素 / 逻辑像素；0 视作 1

	settledW, settledH float64 // 上次 settle 的源尺寸，用于只在新图时重新摆位
}

// FitZoom 返回适应窗口的倍率（逻辑像素 / 源像素），小图不放大超过 1:1。
// 视口或图片任一边为 0 时返回 0，避免除零。
func FitZoom(imgW, imgH, viewW, viewH float64) float64 {
	if imgW <= 0 || imgH <= 0 || viewW <= 0 || viewH <= 0 {
		return 0
	}
	return math.Min(math.Min(viewW/imgW, viewH/imgH), 1)
}

// FitWidthZoom 返回适应宽度的倍率。
func FitWidthZoom(imgW, viewW float64) float64 {
	if imgW <= 0 || viewW <= 0 {
		return 0
	}
	return viewW / imgW
}

// ActualScale 返回 1:1（源像素 = 物理像素）对应的逻辑倍率。
func ActualScale(scaleFactor float64) float64 {
	if scaleFactor <= 0 {
		return 1
	}
	return 1 / scaleFactor
}

// CenterOffset 返回以给定倍率把图片居中时的偏移量。
func CenterOffset(imgW, imgH, viewW, viewH, zoom float64) (float64, float64) {
	return (viewW - imgW*zoom) / 2, (viewH - imgH*zoom) / 2
}

// NewViewState 建一个初始视图状态（适应窗口）。
func NewViewState(imgW, imgH, viewW, viewH float64) ViewState {
	v := ViewState{ImgW: imgW, ImgH: imgH, ViewW: viewW, ViewH: viewH, ScaleFactor: 1}
	v.Resolve()
	v.Center()
	return v
}

// Reset 换图后回到初始状态：适应窗口、居中，并清掉几何快照。
func (v *ViewState) Reset() {
	v.Mode = ZoomFitWindow
	v.Factor = 1
	v.Zoom = 1
	v.OffsetX, v.OffsetY = 0, 0
	v.settledW, v.settledH = 0, 0
}

// Resolve 按当前档位与画布几何重算实际倍率。
func (v *ViewState) Resolve() {
	sf := v.ScaleFactor
	if sf <= 0 {
		sf = 1
	}
	switch v.Mode {
	case ZoomFitWindow:
		v.Zoom = FitZoom(v.ImgW, v.ImgH, v.ViewW, v.ViewH)
		v.Factor = v.Zoom * sf
	case ZoomFitWidth:
		v.Zoom = FitWidthZoom(v.ImgW, v.ViewW)
		v.Factor = v.Zoom * sf
	case ZoomScale:
		if v.Factor <= 0 {
			v.Factor = 1
		}
		v.Factor = clampF(v.Factor, FactorMin, FactorMax)
		v.Zoom = ActualScale(sf) * v.Factor
	default:
		v.Mode = ZoomFitWindow
		v.Resolve()
	}
}

// Fit 把状态设为适应窗口并居中。
func (v *ViewState) Fit() {
	v.Mode = ZoomFitWindow
	v.Resolve()
	v.Center()
}

// Center 按当前倍率居中（自动路径夹取）。
func (v *ViewState) Center() {
	v.OffsetX, v.OffsetY = CenterOffset(v.ImgW, v.ImgH, v.ViewW, v.ViewH, v.Zoom)
	v.settledW, v.settledH = v.ImgW, v.ImgH
}

// Clamp 把平移偏移夹回合法范围（自动路径：小图居中，大图不露白边）。
func (v *ViewState) Clamp() {
	v.OffsetX = clampAxis(v.OffsetX, v.ImgW*v.Zoom, v.ViewW)
	v.OffsetY = clampAxis(v.OffsetY, v.ImgH*v.Zoom, v.ViewH)
}

func clampAxis(offset, image, viewport float64) float64 {
	if image <= viewport {
		return (viewport - image) / 2
	}
	return clampF(offset, viewport-image, 0)
}

// ClampOffset 保留旧签名：忽略 margin，按自动路径夹取。
func (v *ViewState) ClampOffset(margin float64) { v.Clamp() }

// Settle 只在换了图（源尺寸变化）时重新摆位；拖动/缩放不把用户位置按回去。
func (v *ViewState) Settle() {
	if v.ImgW <= 0 || v.ImgH <= 0 {
		return
	}
	if v.settledW == v.ImgW && v.settledH == v.ImgH {
		return
	}
	v.settledW, v.settledH = v.ImgW, v.ImgH
	v.Clamp()
}

// Resize 画布尺寸变化：手动档保住画面中心对应的源像素，适应档交给 Clamp。
func (v *ViewState) Resize(viewW, viewH float64) {
	oldW, oldH := v.ViewW, v.ViewH
	v.ViewW, v.ViewH = viewW, viewH
	changed := math.Abs(oldW-viewW) >= 0.5 || math.Abs(oldH-viewH) >= 0.5
	if !changed || oldW <= 0 || oldH <= 0 || v.Zoom <= 0 {
		v.Resolve()
		return
	}
	if v.Mode == ZoomScale {
		cx := (oldW/2 - v.OffsetX) / v.Zoom
		cy := (oldH/2 - v.OffsetY) / v.Zoom
		v.Resolve()
		v.OffsetX = viewW/2 - cx*v.Zoom
		v.OffsetY = viewH/2 - cy*v.Zoom
	} else {
		v.Resolve()
	}
	v.Clamp()
}

// SetZoomMode 切换到指定档位：保持画面中心不动并夹回视口。
func (v *ViewState) SetZoomMode(mode ZoomMode) {
	cx, cy := v.ViewW/2, v.ViewH/2
	old := v.Zoom
	v.Mode = mode
	v.Resolve()
	v.OffsetX, v.OffsetY = anchoredOrigin(cx, cy, v.OffsetX, v.OffsetY, old, v.Zoom)
	v.Clamp()
}

// ActualSize 设为 1:1。
func (v *ViewState) ActualSize() {
	v.Mode = ZoomScale
	v.Factor = 1
	v.Resolve()
	v.Center()
}

// ToggleFit 适应窗口 ↔ 1:1（双击画布与 F 键共用）。
func (v *ViewState) ToggleFit() {
	if v.Mode == ZoomFitWindow {
		v.ActualSize()
		return
	}
	v.Fit()
}

// ZoomAt 以画布上某点 (px,py) 为锚点缩放；factor>1 放大，<1 缩小。
// 缩放是画布式操作，不做夹取（锚点换算后保持用户位置）。
func (v *ViewState) ZoomAt(factor, px, py float64) {
	if v.Zoom <= 0 {
		return
	}
	old := v.Zoom
	base := v.Factor
	if base <= 0 {
		base = old
	}
	v.Mode = ZoomScale
	v.Factor = clampF(base*factor, FactorMin, FactorMax)
	v.Resolve()
	v.OffsetX, v.OffsetY = anchoredOrigin(px, py, v.OffsetX, v.OffsetY, old, v.Zoom)
}

// ZoomByFactor 以画面中心为锚点按倍率缩放。
func (v *ViewState) ZoomByFactor(factor float64) {
	v.ZoomAt(factor, v.ViewW/2, v.ViewH/2)
}

// anchoredOrigin 计算缩放后左上角位置：保持光标下的源像素不动。
func anchoredOrigin(px, py, ox, oy, oldScale, newScale float64) (float64, float64) {
	if oldScale <= 0 {
		return ox, oy
	}
	ratio := newScale / oldScale
	return px - (px-ox)*ratio, py - (py-oy)*ratio
}

// Pan 平移偏移量（画布式，不夹取）。
func (v *ViewState) Pan(dx, dy float64) {
	v.OffsetX += dx
	v.OffsetY += dy
}

// PanTo 把图片左上角挪到指定位置（拖动路径，不夹取）。
func (v *ViewState) PanTo(x, y float64) {
	v.OffsetX, v.OffsetY = x, y
}

// CanvasToSource 把画布坐标换算成图片源坐标。
func (v *ViewState) CanvasToSource(px, py float64) (float64, float64) {
	if v.Zoom <= 0 {
		return 0, 0
	}
	return (px - v.OffsetX) / v.Zoom, (py - v.OffsetY) / v.Zoom
}

// DisplaySize 返回图片当前显示尺寸（逻辑像素）。
func (v *ViewState) DisplaySize() (float64, float64) {
	return v.ImgW * v.Zoom, v.ImgH * v.Zoom
}

// ZoomPercent 返回展示用百分比（相对 1:1）。
func (v *ViewState) ZoomPercent() float64 {
	return v.Factor * 100
}

// ZoomLabel 返回 "400%" 这样的文本。
func (v *ViewState) ZoomLabel() string {
	return itoa(int(math.Round(v.ZoomPercent()))) + "%"
}

func clampF(x, lo, hi float64) float64 {
	if x < lo {
		return lo
	}
	if x > hi {
		return hi
	}
	return x
}
