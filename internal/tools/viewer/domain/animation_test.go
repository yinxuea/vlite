// 动图纯逻辑回归：帧延迟钳制与动图格式识别（静图不启动播放）。
package domain

import (
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFrameDelayClamp(t *testing.T) {
	if got := FrameDelay(0); got != 100*time.Millisecond {
		t.Errorf("0 延迟应钳到 100ms, got %v", got)
	}
	if got := FrameDelay(10 * time.Millisecond); got != 100*time.Millisecond {
		t.Errorf("<20ms 应钳到 100ms, got %v", got)
	}
	if got := FrameDelay(50 * time.Millisecond); got != 50*time.Millisecond {
		t.Errorf("正常延迟应保留, got %v", got)
	}
	if got := FrameDelay(20 * time.Second); got != 10*time.Second {
		t.Errorf("超长延迟应钳到 10s, got %v", got)
	}
	if got := FrameDelay(20 * time.Second); got != MaxFrameDelay {
		t.Errorf("超长延迟应钳到 %v, got %v", MaxFrameDelay, got)
	}
	if MaxFrameDelay != 10*time.Second {
		t.Errorf("MaxFrameDelay = %v, want 10s", MaxFrameDelay)
	}
}

func TestAnimatedFormatGIF(t *testing.T) {
	path := filepath.Join(t.TempDir(), "anim.gif")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	pal := color.Palette{color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}}
	g := &gif.GIF{
		Image: []*image.Paletted{image.NewPaletted(image.Rect(0, 0, 2, 2), pal), image.NewPaletted(image.Rect(0, 0, 2, 2), pal)},
		Delay: []int{0, 5},
	}
	if err := gif.EncodeAll(f, g); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	if got := AnimatedFormat(path); got != FormatGIF {
		t.Errorf("GIF 应识别为动图, got %q", got)
	}
	if got := GIFDelay(g, 0); got != 100*time.Millisecond {
		t.Errorf("0 延迟帧应钳到 100ms, got %v", got)
	}
	if got := GIFDelay(g, 1); got != 50*time.Millisecond {
		t.Errorf("5 厘秒帧应为 50ms, got %v", got)
	}
}

func TestAnimatedFormatStaticPNG(t *testing.T) {
	path := filepath.Join(t.TempDir(), "static.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = png.Encode(f, image.NewRGBA(image.Rect(0, 0, 2, 2)))
	f.Close()
	if got := AnimatedFormat(path); got != "" {
		t.Errorf("静态 PNG 不应识别为动图, got %q", got)
	}
}
