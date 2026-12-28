//go:build windows

package wic

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// 验证 WIC 直解链路可用、尺寸正确、输出非零像素。
// 逐字节与 Rust 的一致性已用一次性探针验证（相同 GUID/调用序列），
// 这里留一个不依赖 Rust 的永久回归测试。
func TestDecodeScaled(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	for y := 0; y < 30; y++ {
		for x := 0; x < 40; x++ {
			img.SetRGBA(x, y, color.RGBA{uint8(x * 6), uint8(y * 8), 128, 255})
		}
	}
	path := filepath.Join(t.TempDir(), "a.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	r, err := DecodeScaled(path, 10)
	if err != nil {
		t.Fatalf("DecodeScaled: %v", err)
	}
	// 40×30 缩到 10：scale=0.25，高 7.5 按 Rust f64::round 进位到 8。
	if r.Width != 10 || r.Height != 8 {
		t.Errorf("size = %dx%d, want 10x8", r.Width, r.Height)
	}
	if len(r.BGRA) != int(r.Width)*int(r.Height)*4 {
		t.Errorf("bgra len = %d", len(r.BGRA))
	}
	// BGRA：最后通道 alpha 必须为 255
	allOpaque := true
	for i := 3; i < len(r.BGRA); i += 4 {
		if r.BGRA[i] != 255 {
			allOpaque = false
			break
		}
	}
	if !allOpaque {
		t.Error("alpha channel not all 255")
	}
}

// 区域解码：Clipper 先裁出指定象限，Scaler 再缩放；输出像素必须来自裁剪区域，
// 不能把整图缩放后再裁（那样颜色会被别的象限污染）。
func TestDecodeRegionCropsAndScales(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	red := color.RGBA{255, 0, 0, 255}
	green := color.RGBA{0, 255, 0, 255}
	blue := color.RGBA{0, 0, 255, 255}
	white := color.RGBA{255, 255, 255, 255}
	for y := 0; y < 30; y++ {
		for x := 0; x < 40; x++ {
			c := red
			switch {
			case x >= 20 && y < 15:
				c = green
			case x < 20 && y >= 15:
				c = blue
			case x >= 20 && y >= 15:
				c = white
			}
			img.SetRGBA(x, y, c)
		}
	}
	path := filepath.Join(t.TempDir(), "quad.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	cases := []struct {
		name string
		rect Rect
		want color.RGBA
	}{
		{"left-top red", Rect{X: 0, Y: 0, Width: 20, Height: 15}, red},
		{"right-top green", Rect{X: 20, Y: 0, Width: 20, Height: 15}, green},
		{"left-bottom blue", Rect{X: 0, Y: 15, Width: 20, Height: 15}, blue},
		{"right-bottom white", Rect{X: 20, Y: 15, Width: 20, Height: 15}, white},
	}
	for _, c := range cases {
		r, err := DecodeRegion(path, c.rect, 10, 5)
		if err != nil {
			t.Fatalf("%s: DecodeRegion: %v", c.name, err)
		}
		if r.Width != 10 || r.Height != 5 {
			t.Fatalf("%s: size = %dx%d, want 10x5", c.name, r.Width, r.Height)
		}
		if len(r.BGRA) != 10*5*4 {
			t.Fatalf("%s: bgra len = %d", c.name, len(r.BGRA))
		}
		want := [4]byte{c.want.B, c.want.G, c.want.R, c.want.A}
		for i := 0; i < len(r.BGRA); i += 4 {
			for k := 0; k < 4; k++ {
				if r.BGRA[i+k] != want[k] {
					t.Fatalf("%s: pixel %d BGRA = %v, want %v", c.name, i/4, r.BGRA[i:i+4], want)
				}
			}
		}
	}

	if _, err := DecodeRegion(path, Rect{X: 0, Y: 0, Width: 20, Height: 15}, 0, 5); err == nil {
		t.Error("zero output width should fail")
	}
	if _, err := DecodeRegion(path, Rect{X: 0, Y: 0, Width: 0, Height: 15}, 10, 5); err == nil {
		t.Error("empty region should fail")
	}
	if _, err := DecodeRegion(path, Rect{X: 100, Y: 100, Width: 10, Height: 10}, 10, 5); err == nil {
		t.Error("region outside image should fail")
	}
}

// 与 Rust fit_into 的契约：绝不放大，且保持宽高比。
func TestFitIntoMatchesRust(t *testing.T) {
	cases := []struct {
		w, h, max    uint32
		wantW, wantH uint32
	}{
		{16000, 8000, 64, 64, 32},
		{8000, 16000, 64, 32, 64},
		{50, 25, 64, 50, 25},
		{40, 30, 10, 10, 8},
	}
	for _, c := range cases {
		w, h := fitInto(c.w, c.h, c.max)
		if w != c.wantW || h != c.wantH {
			t.Errorf("fitInto(%d,%d,%d) = %d×%d, want %d×%d", c.w, c.h, c.max, w, h, c.wantW, c.wantH)
		}
	}
}
