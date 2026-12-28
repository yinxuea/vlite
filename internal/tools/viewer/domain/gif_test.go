package domain

import (
	"image"
	"image/color"
	"image/gif"
	"testing"
)

var gifTestPalette = color.Palette{
	color.RGBA{255, 0, 0, 255}, // 0 红
	color.RGBA{0, 255, 0, 255}, // 1 绿
	color.RGBA{0, 0, 255, 255}, // 2 蓝
	color.RGBA{},               // 3 透明
}

func gifFrame(rect image.Rectangle, at func(x, y int) uint8) *image.Paletted {
	m := image.NewPaletted(rect, gifTestPalette)
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			m.SetColorIndex(x, y, at(x, y))
		}
	}
	return m
}

func gifConfig() image.Config {
	return image.Config{ColorModel: gifTestPalette, Width: 4, Height: 4}
}

// 子帧偏移与透明：透明像素不能覆盖上一帧画布，输出必须是完整逻辑屏幕尺寸。
func TestComposeGIFFramesOffsetsAndTransparency(t *testing.T) {
	f0 := gifFrame(image.Rect(0, 0, 4, 4), func(x, y int) uint8 { return 0 })
	f1 := gifFrame(image.Rect(1, 1, 3, 3), func(x, y int) uint8 {
		return [][2]uint8{{2, 3}, {0, 2}}[y-1][x-1] // (1,1)=蓝 (2,1)=透明 (1,2)=红 (2,2)=蓝
	})
	g := &gif.GIF{Config: gifConfig(), Image: []*image.Paletted{f0, f1}}
	frames := ComposeGIFFrames(g)
	if len(frames) != 2 {
		t.Fatalf("frames = %d, want 2", len(frames))
	}
	for i, fr := range frames {
		if b := fr.Bounds(); b.Dx() != 4 || b.Dy() != 4 {
			t.Fatalf("frame %d bounds = %v, want 4x4", i, b)
		}
	}
	red := color.RGBA{255, 0, 0, 255}
	blue := color.RGBA{0, 0, 255, 255}
	if got := frames[0].RGBAAt(2, 2); got != red {
		t.Errorf("frame0 center = %v, want red", got)
	}
	cases := []struct {
		x, y int
		want color.RGBA
	}{
		{1, 1, blue},
		{2, 1, red}, // 透明像素不覆盖
		{1, 2, red}, // 子帧里的红像素
		{2, 2, blue},
		{0, 0, red}, // 子帧之外保持上一帧
	}
	for _, c := range cases {
		if got := frames[1].RGBAAt(c.x, c.y); got != c.want {
			t.Errorf("frame1(%d,%d) = %v, want %v", c.x, c.y, got, c.want)
		}
	}
}

// DisposalBackground：下一帧绘制前清空上一帧区域（透明），不留下残影。
func TestComposeGIFFramesDisposalBackground(t *testing.T) {
	f0 := gifFrame(image.Rect(0, 0, 4, 4), func(x, y int) uint8 { return 0 })
	f1 := gifFrame(image.Rect(1, 1, 3, 3), func(x, y int) uint8 { return 2 })
	f2 := gifFrame(image.Rect(0, 0, 2, 2), func(x, y int) uint8 { return 1 })
	g := &gif.GIF{
		Config:   gifConfig(),
		Image:    []*image.Paletted{f0, f1, f2},
		Disposal: []byte{gif.DisposalNone, gif.DisposalBackground, gif.DisposalNone},
	}
	frames := ComposeGIFFrames(g)
	if len(frames) != 3 {
		t.Fatalf("frames = %d, want 3", len(frames))
	}
	green := color.RGBA{0, 255, 0, 255}
	red := color.RGBA{255, 0, 0, 255}
	transparent := color.RGBA{}
	cases := []struct {
		x, y int
		want color.RGBA
	}{
		{0, 0, green},
		{1, 1, green},
		{2, 2, transparent}, // 上一帧蓝色区域被清空
		{2, 1, transparent},
		{2, 0, red}, // 清空区域之外保留首帧红色
		{3, 3, red},
	}
	for _, c := range cases {
		if got := frames[2].RGBAAt(c.x, c.y); got != c.want {
			t.Errorf("frame2(%d,%d) = %v, want %v", c.x, c.y, got, c.want)
		}
	}
}

// DisposalPrevious：下一帧绘制前恢复上一帧绘制前的画布（蓝块消失）。
func TestComposeGIFFramesDisposalPrevious(t *testing.T) {
	f0 := gifFrame(image.Rect(0, 0, 4, 4), func(x, y int) uint8 { return 0 })
	f1 := gifFrame(image.Rect(1, 1, 3, 3), func(x, y int) uint8 { return 2 })
	f2 := gifFrame(image.Rect(0, 0, 1, 1), func(x, y int) uint8 { return 1 })
	g := &gif.GIF{
		Config:   gifConfig(),
		Image:    []*image.Paletted{f0, f1, f2},
		Disposal: []byte{gif.DisposalNone, gif.DisposalPrevious, gif.DisposalNone},
	}
	frames := ComposeGIFFrames(g)
	if len(frames) != 3 {
		t.Fatalf("frames = %d, want 3", len(frames))
	}
	red := color.RGBA{255, 0, 0, 255}
	green := color.RGBA{0, 255, 0, 255}
	if got := frames[2].RGBAAt(0, 0); got != green {
		t.Errorf("frame2(0,0) = %v, want green", got)
	}
	if got := frames[2].RGBAAt(1, 1); got != red {
		t.Errorf("frame2(1,1) = %v, want red (previous restored)", got)
	}
	if got := frames[2].RGBAAt(2, 2); got != red {
		t.Errorf("frame2(2,2) = %v, want red (previous restored)", got)
	}
}

func TestGIFScreenSizeFallback(t *testing.T) {
	pal := gifTestPalette
	g := &gif.GIF{Image: []*image.Paletted{image.NewPaletted(image.Rect(2, 3, 5, 7), pal)}}
	if w, h := GIFScreenSize(g); w != 5 || h != 7 {
		t.Errorf("GIFScreenSize fallback = %dx%d, want 5x7", w, h)
	}
}
