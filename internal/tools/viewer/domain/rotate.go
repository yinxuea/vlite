// Package viewer 的显示层旋转：顺时针 90° 步进（四档循环），只影响显示，不写回文件。
// 对应 Rust viewer/rotate.rs + orient.rs。
package domain

import (
	"image"
	"unsafe"
)

// Turn 是顺时针旋转档位（0..3）。
type Turn int

const (
	TurnNone Turn = iota
	TurnCw90
	TurnCw180
	TurnCw270
)

// Next 下一次点击落在哪一档。
func (t Turn) Next() Turn { return (t + 1) % 4 }

// IsRotated 是否需要旋转。
func (t Turn) IsRotated() bool { return t != TurnNone }

// SwapsAxes 90°/270° 旋转会交换宽高。
func (t Turn) SwapsAxes() bool { return t == TurnCw90 || t == TurnCw270 }

// SwapAxes 返回按 EXIF 方向是否需要交换宽高。
func SwapAxes(orientation int) bool { return orientation >= 5 && orientation <= 8 }

// RotateStore 返回按 turn 旋转后的新存储（不修改原 store）。
func RotateStore(src *RGBAStore, turn Turn) *RGBAStore {
	if src == nil {
		return nil
	}
	if turn == TurnNone {
		return src
	}
	if src.w > 0 && src.h > 0 && len(src.bgra) >= src.w*src.h*4 {
		bgra, w, h := rotateBGRA(src.bgra, src.w, src.h, turn)
		return &RGBAStore{bgra: bgra, w: w, h: h, path: src.path}
	}
	if src.img == nil {
		return src
	}
	img := rotateRGBA(src.img, turn)
	return &RGBAStore{img: img, path: src.path}
}

// OrientStore 按 EXIF orientation(1..8) 校正存储；未知值原样返回。
func OrientStore(src *RGBAStore, orientation int) *RGBAStore {
	if src == nil || orientation <= 1 || orientation > 8 {
		return src
	}
	if src.w > 0 && src.h > 0 && len(src.bgra) >= src.w*src.h*4 {
		bgra, w, h := orientBGRA(src.bgra, src.w, src.h, orientation)
		return &RGBAStore{bgra: bgra, w: w, h: h, path: src.path}
	}
	if src.img == nil {
		return src
	}
	img := orientRGBA(src.img, orientation)
	return &RGBAStore{img: img, path: src.path}
}

// RGBAImage 把存储转成 image.RGBA（供 ui.NewBitmap 使用）。
// 转换结果缓存在 store 内，同一张图重复调用零成本；返回的 Pix 由 MyGo 直接
// 复用（stride == 4*w、Rect 原点为 0），不会再被 draw 一遍。
func (s *RGBAStore) RGBAImage() *image.RGBA {
	if s == nil {
		return nil
	}
	if s.w > 0 && s.h > 0 && len(s.bgra) >= s.w*s.h*4 {
		if s.rgba != nil {
			return s.rgba
		}
		s.rgba = s.rGBAImageConvert()
		return s.rgba
	}
	return s.img
}

// rGBAImageConvert 做真正的 BGRA→RGBA 转换：按 uint32 批量交换 R/B 两字节，
// 循环次数比逐字节少 4 倍。Windows（amd64/arm64）均为小端，uint32 视图下源
// 字节 [B,G,R,A] 表示 0xAARRGGBB，交换 R/B 得 0xAABBGGRR，写回内存即 [R,G,B,A]。
func (s *RGBAStore) rGBAImageConvert() *image.RGBA {
	rgba := image.NewRGBA(image.Rect(0, 0, s.w, s.h))
	n := s.w * s.h
	src := unsafe.Slice((*uint32)(unsafe.Pointer(&s.bgra[0])), n)
	dst := unsafe.Slice((*uint32)(unsafe.Pointer(&rgba.Pix[0])), n)
	for i := 0; i < n; i++ {
		v := src[i]
		dst[i] = (v & 0xff00ff00) | ((v & 0xff) << 16) | ((v >> 16) & 0xff)
	}
	return rgba
}

// Bounds 返回像素尺寸。
func (s *RGBAStore) Bounds() (int, int) {
	if s == nil {
		return 0, 0
	}
	if s.w > 0 && s.h > 0 {
		return s.w, s.h
	}
	if s.img != nil {
		b := s.img.Bounds()
		return b.Dx(), b.Dy()
	}
	return 0, 0
}

func rotateBGRA(src []byte, w, h int, turn Turn) ([]byte, int, int) {
	nw, nh := w, h
	if turn.SwapsAxes() {
		nw, nh = h, w
	}
	out := make([]byte, nw*nh*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy int
			switch turn {
			case TurnCw90:
				dx, dy = h-1-y, x
			case TurnCw180:
				dx, dy = w-1-x, h-1-y
			case TurnCw270:
				dx, dy = y, w-1-x
			default:
				dx, dy = x, y
			}
			si := (y*w + x) * 4
			di := (dy*nw + dx) * 4
			copy(out[di:di+4], src[si:si+4])
		}
	}
	return out, nw, nh
}

func rotateRGBA(src *image.RGBA, turn Turn) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	nw, nh := w, h
	if turn.SwapsAxes() {
		nw, nh = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy int
			switch turn {
			case TurnCw90:
				dx, dy = h-1-y, x
			case TurnCw180:
				dx, dy = w-1-x, h-1-y
			case TurnCw270:
				dx, dy = y, w-1-x
			default:
				dx, dy = x, y
			}
			si := src.PixOffset(b.Min.X+x, b.Min.Y+y)
			di := out.PixOffset(dx, dy)
			copy(out.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	return out
}

// orientBGRA 按 EXIF 1..8 变换 BGRA。
func orientBGRA(src []byte, w, h, orientation int) ([]byte, int, int) {
	switch orientation {
	case 2: // 水平镜像
		return flipBGRA(src, w, h, true, false), w, h
	case 3: // 旋转 180
		b, nw, nh := rotateBGRA(src, w, h, TurnCw180)
		return b, nw, nh
	case 4: // 垂直镜像
		return flipBGRA(src, w, h, false, true), w, h
	case 5: // 转置（顺时针 90 再水平翻）
		b, nw, nh := rotateBGRA(src, w, h, TurnCw90)
		return flipBGRA(b, nw, nh, true, false), nw, nh
	case 6: // 顺时针 90
		return rotateBGRA(src, w, h, TurnCw90)
	case 7: // 反转置（逆时针 90 再水平翻）
		b, nw, nh := rotateBGRA(src, w, h, TurnCw270)
		return flipBGRA(b, nw, nh, true, false), nw, nh
	case 8: // 逆时针 90
		return rotateBGRA(src, w, h, TurnCw270)
	}
	return src, w, h
}

func orientRGBA(src *image.RGBA, orientation int) *image.RGBA {
	switch orientation {
	case 2:
		return flipRGBA(src, true, false)
	case 3:
		return rotateRGBA(src, TurnCw180)
	case 4:
		return flipRGBA(src, false, true)
	case 5:
		return flipRGBA(rotateRGBA(src, TurnCw90), true, false)
	case 6:
		return rotateRGBA(src, TurnCw90)
	case 7:
		return flipRGBA(rotateRGBA(src, TurnCw270), true, false)
	case 8:
		return rotateRGBA(src, TurnCw270)
	}
	return src
}

func flipBGRA(src []byte, w, h int, horiz, vert bool) []byte {
	out := make([]byte, len(src))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx, dy := x, y
			if horiz {
				dx = w - 1 - x
			}
			if vert {
				dy = h - 1 - y
			}
			si := (y*w + x) * 4
			di := (dy*w + dx) * 4
			copy(out[di:di+4], src[si:si+4])
		}
	}
	return out
}

func flipRGBA(src *image.RGBA, horiz, vert bool) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx, dy := x, y
			if horiz {
				dx = w - 1 - x
			}
			if vert {
				dy = h - 1 - y
			}
			si := src.PixOffset(b.Min.X+x, b.Min.Y+y)
			di := out.PixOffset(dx, dy)
			copy(out.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	return out
}
