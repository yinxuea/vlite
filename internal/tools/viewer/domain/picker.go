// Package viewer 的取色实现。
//
// 取色走 WIC 直解出的 BGRA 缓存：与 Rust 一样从已解码像素按字节读，
// 不再走评估阶段"stdlib 另存一份 RGBA"的重复解码路径。
// HEX/RGB/HSL/CMYK 换算逐行对齐 Rust picker.rs，并由测试夹具冻结。
package domain

import (
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
)

// Picked 是一个取到的源像素，字段与 Rust Picked 一致。
type Picked struct {
	R, G, B uint8
	SX, SY  uint32
}

// Hex 返回 #RRGGBB（大写），对齐 Rust Picked::hex。
func (p Picked) Hex() string { return fmt.Sprintf("#%02X%02X%02X", p.R, p.G, p.B) }

// RGB 返回 rgb(r, g, b)，对齐 Rust Picked::rgb。
func (p Picked) RGB() string { return fmt.Sprintf("rgb(%d, %d, %d)", p.R, p.G, p.B) }

// HSL 返回 hsl(h, s%, l%)，整数度与百分比，对齐 Rust rgb_to_hsl。
func (p Picked) HSL() string {
	h, s, l := rgbToHSL(p.R, p.G, p.B)
	return fmt.Sprintf("hsl(%d, %d%%, %d%%)", h, s, l)
}

// CMYK 返回 cmyk(c%, m%, y%, k%)，对齐 Rust rgb_to_cmyk（黑色不除零）。
func (p Picked) CMYK() string {
	c, m, y, k := rgbToCMYK(p.R, p.G, p.B)
	return fmt.Sprintf("cmyk(%d%%, %d%%, %d%%, %d%%)", c, m, y, k)
}

// RGBAStore 是另存的解码像素，供取色采样。Rust 侧从缓存图块读，这里从这
// 份 RGBA 读；坐标已是 EXIF 校正后的显示坐标（stdlib 解码会应用 EXIF orientation
// 吗？见 sample() 的注释——这是需要真机复核的差异点）。
type RGBAStore struct {
	img  *image.RGBA
	path string
	// bgra 来自 wicdecode：WIC 在解码阶段已按目标分辨率出像素，
	// 取色直接按 BGRA 下标读，不需要再解码一次原图。
	bgra []byte
	w, h int
	// rgba 是 bgra 首次转成 image.RGBA 后的缓存；Bitmap 与导出共用，
	// 避免同一张图被反复全量转换（开窗时曾转两次、翻页再转一次）。
	rgba *image.RGBA
}

// NewBGRAStore 用 WIC 直解的结果建立取色缓存。
func NewBGRAStore(bgra []byte, w, h int) *RGBAStore {
	return &RGBAStore{bgra: bgra, w: w, h: h}
}

// NewRGBAStore 从已有的 image.RGBA 建立取色缓存，供动图帧等 stdlib 解码路径使用。
func NewRGBAStore(img *image.RGBA) *RGBAStore {
	if img == nil {
		return nil
	}
	return &RGBAStore{img: img, path: ""}
}

// LoadRGBA 从文件解码一份 RGBA。失败返回 error，调用方据此禁用取色。
func LoadRGBA(path string) (*RGBAStore, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}
	rgba := image.NewRGBA(img.Bounds())
	for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
		for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
			rgba.Set(x, y, img.At(x, y))
		}
	}
	return &RGBAStore{img: rgba, path: path}, nil
}

// sample 按源显示坐标取一个像素。越界返回 false。
func (s *RGBAStore) Sample(sx, sy int) (Picked, bool) {
	if s == nil {
		return Picked{}, false
	}
	if s.w > 0 && s.h > 0 && len(s.bgra) >= s.w*s.h*4 {
		if sx < 0 || sy < 0 || sx >= s.w || sy >= s.h {
			return Picked{}, false
		}
		i := (sy*s.w + sx) * 4
		return Picked{R: s.bgra[i+2], G: s.bgra[i+1], B: s.bgra[i], SX: uint32(sx), SY: uint32(sy)}, true
	}
	if s.img == nil {
		return Picked{}, false
	}
	if sx < 0 || sy < 0 || sx >= s.img.Bounds().Dx() || sy >= s.img.Bounds().Dy() {
		return Picked{}, false
	}
	c := s.img.At(s.img.Bounds().Min.X+sx, s.img.Bounds().Min.Y+sy)
	rgba := color.RGBAModel.Convert(c).(color.RGBA)
	return Picked{R: rgba.R, G: rgba.G, B: rgba.B, SX: uint32(sx), SY: uint32(sy)}, true
}

// MagnifyPixels 取 (sx,sy) 周围 radius 半径的像素，放大成 cell 倍显示，
// 供取色放大镜用；中心像素画高亮边框。越界处填中性深灰。
// 返回 image.RGBA，UI 层再包成 Bitmap。
func (s *RGBAStore) MagnifyPixels(sx, sy, radius, cell int) *image.RGBA {
	if s == nil || radius < 0 || cell < 1 {
		return nil
	}
	side := 2*radius + 1
	size := side * cell
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	neutral := color.RGBA{60, 60, 60, 255}
	for my := 0; my < side; my++ {
		for mx := 0; mx < side; mx++ {
			px, py := sx+(mx-radius), sy+(my-radius)
			c := neutral
			if p, ok := s.Sample(px, py); ok {
				c = color.RGBA{R: p.R, G: p.G, B: p.B, A: 255}
			}
			for dy := 0; dy < cell; dy++ {
				for dx := 0; dx < cell; dx++ {
					out.SetRGBA(mx*cell+dx, my*cell+dy, c)
				}
			}
		}
	}
	// 中心像素描边（反色描边，保证任何底色上都看得见）。
	cx0, cy0 := radius*cell, radius*cell
	edge := color.RGBA{255, 255, 255, 255}
	base, ok := s.Sample(sx, sy)
	if ok {
		lum := int(base.R)*299/1000 + int(base.G)*587/1000 + int(base.B)*114/1000
		if lum > 140 {
			edge = color.RGBA{0, 0, 0, 255}
		}
	}
	for i := 0; i < cell; i++ {
		out.SetRGBA(cx0+i, cy0, edge)
		out.SetRGBA(cx0+i, cy0+cell-1, edge)
		out.SetRGBA(cx0, cy0+i, edge)
		out.SetRGBA(cx0+cell-1, cy0+i, edge)
	}
	return out
}

// rgbToHSL 是 Rust picker.rs::rgb_to_hsl 的逐行等价（f32 → float64，round 语义一致）。
func rgbToHSL(r, g, b uint8) (uint16, uint8, uint8) {
	rf, gf, bf := float64(r)/255, float64(g)/255, float64(b)/255
	max := math.Max(rf, math.Max(gf, bf))
	min := math.Min(rf, math.Min(gf, bf))
	delta := max - min
	l := (max + min) / 2

	var h float64
	switch {
	case delta == 0:
		h = 0
	case max == rf:
		h = 60 * math.Mod((gf-bf)/delta, 6)
	case max == gf:
		h = 60 * ((bf-rf)/delta + 2)
	default:
		h = 60 * ((rf-gf)/delta + 4)
	}
	if h < 0 {
		h += 360
	}
	var sat float64
	if delta == 0 {
		sat = 0
	} else {
		sat = delta / (1 - math.Abs(2*l-1))
	}
	return uint16(math.Round(h)) % 360, uint8(math.Round(sat * 100)), uint8(math.Round(l * 100))
}

// rgbToCMYK 是 Rust picker.rs::rgb_to_cmyk 的逐行等价。
func rgbToCMYK(r, g, b uint8) (uint8, uint8, uint8, uint8) {
	rf, gf, bf := float64(r)/255, float64(g)/255, float64(b)/255
	k := 1 - math.Max(rf, math.Max(gf, bf))
	if k >= 1 {
		return 0, 0, 0, 100
	}
	inv := 1 - k
	return uint8(math.Round((1 - rf - k) / inv * 100)),
		uint8(math.Round((1 - gf - k) / inv * 100)),
		uint8(math.Round((1 - bf - k) / inv * 100)),
		uint8(math.Round(k * 100))
}
