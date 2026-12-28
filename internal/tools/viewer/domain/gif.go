// Package viewer 的 GIF 帧合成：把 GIF 子帧按逻辑屏幕叠加成完整 RGBA 帧。
// Go 的 image/gif 逐帧返回的是各自矩形区域的调色板图（可能带偏移、透明、
// disposal 处置方式），直接当整图播放会缩放错乱/闪烁；这里按规范合成。
package domain

import (
	"image"
	"image/draw"
	"image/gif"
)

// GIFScreenSize 返回 GIF 逻辑屏幕尺寸；Config 未声明时退回各帧包围盒的最大右下角。
func GIFScreenSize(g *gif.GIF) (int, int) {
	if g == nil {
		return 0, 0
	}
	w, h := g.Config.Width, g.Config.Height
	for _, fr := range g.Image {
		if fr == nil {
			continue
		}
		b := fr.Bounds()
		if b.Max.X > w {
			w = b.Max.X
		}
		if b.Max.Y > h {
			h = b.Max.Y
		}
	}
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	return w, h
}

// ComposeGIFFrames 按逻辑屏幕合成每帧完整画面（与逻辑屏幕同尺寸的 RGBA 快照）。
// 透明像素不覆盖画布；DisposalBackground 在下帧前清空上一帧区域（透明）；
// DisposalPrevious 在下帧前恢复上一帧绘制前的画布。
func ComposeGIFFrames(g *gif.GIF) []*image.RGBA {
	if g == nil || len(g.Image) == 0 {
		return nil
	}
	w, h := GIFScreenSize(g)
	if w <= 0 || h <= 0 {
		return nil
	}
	canvas := image.NewRGBA(image.Rect(0, 0, w, h))
	frames := make([]*image.RGBA, len(g.Image))
	var restore *image.RGBA
	for i, fr := range g.Image {
		if i > 0 {
			switch disposalAt(g, i-1) {
			case gif.DisposalBackground:
				if prev := g.Image[i-1]; prev != nil {
					r := prev.Bounds().Intersect(canvas.Bounds())
					if !r.Empty() {
						draw.Draw(canvas, r, image.Transparent, image.Point{}, draw.Src)
					}
				}
			case gif.DisposalPrevious:
				if restore != nil {
					draw.Draw(canvas, canvas.Bounds(), restore, image.Point{}, draw.Src)
				}
			}
		}
		restore = nil
		if disposalAt(g, i) == gif.DisposalPrevious {
			restore = copyRGBAImage(canvas)
		}
		if fr != nil {
			r := fr.Bounds().Intersect(canvas.Bounds())
			if !r.Empty() {
				// frame 与 canvas 共用坐标空间，r.Min 即源帧对应像素坐标。
				draw.Draw(canvas, r, fr, r.Min, draw.Over)
			}
		}
		frames[i] = copyRGBAImage(canvas)
	}
	return frames
}

func disposalAt(g *gif.GIF, i int) byte {
	if i < 0 || i >= len(g.Disposal) {
		return 0
	}
	return g.Disposal[i]
}

func copyRGBAImage(src *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	return dst
}
