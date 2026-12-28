// Package viewer 的右下角导航图几何：内容尺寸、是否显示、外框、视口框、
// 命中测试与点击后的原点。对应 Rust viewer/minimap.rs（纯几何部分）。
package domain

import "math"

const (
	MinimapMaxEdge = 132.0
	MinimapMargin  = 12.0
	MinimapBorder  = 1.0
	MinimapThumb   = 192 // 导航图缩略图目标边长（源像素）
	// MinimapViewportMin 视口框的最小可见边长（逻辑像素），避免高倍放大时缩成 1~2px。
	MinimapViewportMin = 6.0
)

// MinimapFrameSize 导航图内容区尺寸：等比缩到 MaxEdge 内，不放大。
func MinimapFrameSize(imgW, imgH float64) (float64, float64) {
	if imgW < 1 {
		imgW = 1
	}
	if imgH < 1 {
		imgH = 1
	}
	scale := math.Min(MinimapMaxEdge/math.Max(imgW, imgH), 1)
	return math.Max(1, math.Round(imgW*scale)), math.Max(1, math.Round(imgH*scale))
}

// MinimapNeeded 图溢出视口且视口放得下导航图时才显示。
func MinimapNeeded(v ViewState) bool {
	iw, ih := v.DisplaySize()
	if iw <= 0 || ih <= 0 {
		return false
	}
	if !(iw > v.ViewW+0.5 || ih > v.ViewH+0.5) {
		return false
	}
	fw, fh := MinimapFrameSize(v.ImgW, v.ImgH)
	return v.ViewW > fw+2*MinimapBorder+2*MinimapMargin &&
		v.ViewH > fh+2*MinimapBorder+2*MinimapMargin
}

// MinimapRect 外框（含描边）在画布里的位置与尺寸 (x,y,w,h)，贴右下角。
func MinimapRect(v ViewState) (x, y, w, h float64) {
	fw, fh := MinimapFrameSize(v.ImgW, v.ImgH)
	w = fw + 2*MinimapBorder
	h = fh + 2*MinimapBorder
	return v.ViewW - MinimapMargin - w, v.ViewH - MinimapMargin - h, w, h
}

// MinimapViewportRect 视口在导航图上的矩形 (x,y,w,h)，相对内容区左上角。
func MinimapViewportRect(v ViewState, frameW, frameH float64) (x, y, w, h float64) {
	iw, ih := v.DisplaySize()
	if iw <= 0 || ih <= 0 || frameW <= 0 || frameH <= 0 {
		return 0, 0, 0, 0
	}
	fx, fy := frameW/iw, frameH/ih
	x = clampF(-v.OffsetX*fx, 0, frameW)
	y = clampF(-v.OffsetY*fy, 0, frameH)
	w = math.Min(math.Max(clampF(v.ViewW*fx, 0, frameW-x), MinimapViewportMin), frameW-x)
	h = math.Min(math.Max(clampF(v.ViewH*fy, 0, frameH-y), MinimapViewportMin), frameH-y)
	return x, y, w, h
}

// MinimapHit 画布坐标落在导航图上时返回相对内容区坐标（真表示这次按下交给导航图）。
func MinimapHit(v ViewState, px, py float64) (float64, float64, bool) {
	if !MinimapNeeded(v) {
		return 0, 0, false
	}
	x, y, w, h := MinimapRect(v)
	if px < x || px > x+w || py < y || py > y+h {
		return 0, 0, false
	}
	fw, fh := MinimapFrameSize(v.ImgW, v.ImgH)
	return clampF(px-x-MinimapBorder, 0, fw), clampF(py-y-MinimapBorder, 0, fh), true
}

// MinimapOriginForPoint 点导航图某点后，图片左上角应该在哪（把该点移到视口中心）。
func MinimapOriginForPoint(v ViewState, fx, fy float64) (float64, float64) {
	iw, ih := v.DisplaySize()
	fw, fh := MinimapFrameSize(v.ImgW, v.ImgH)
	if iw <= 0 || ih <= 0 || fw <= 0 || fh <= 0 {
		return v.OffsetX, v.OffsetY
	}
	tx, ty := (fx/fw)*iw, (fy/fh)*ih
	ox := v.ViewW/2 - tx
	oy := v.ViewH/2 - ty
	ox = clampAxis(ox, iw, v.ViewW)
	oy = clampAxis(oy, ih, v.ViewH)
	return ox, oy
}
