package viewerui

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// WebP 动图：用真实 ANIM/ANMF 夹具逐帧解码，确认帧内容与延迟都可解析。
func TestDecodeAnimatedWebP(t *testing.T) {
	path := filepath.Join("testdata", "anim.webp")
	frames, err := decodeAnimatedWebP(path)
	if err != nil {
		t.Fatalf("decodeAnimatedWebP: %v", err)
	}
	if len(frames) != 2 {
		t.Fatalf("frames = %d, want 2", len(frames))
	}
	for i, f := range frames {
		if f.img.Bounds().Dx() != 32 || f.img.Bounds().Dy() != 32 {
			t.Errorf("frame %d size = %v, want 32x32", i, f.img.Bounds())
		}
		want := []time.Duration{200 * time.Millisecond, 40 * time.Millisecond}[i]
		if f.delay != want {
			t.Errorf("frame %d delay = %v, want %v", i, f.delay, want)
		}
	}
	// 两帧颜色必须不同（红 → 蓝），否则等于没在播。
	c0 := frames[0].img.RGBAAt(16, 16)
	c1 := frames[1].img.RGBAAt(16, 16)
	if c0 == c1 {
		t.Errorf("both frames identical: %v", c0)
	}
	if c0.R < 200 || c0.G > 50 || c0.B > 50 {
		t.Errorf("frame 0 = %v, want red", c0)
	}
	if c1.B < 200 || c1.R > 50 || c1.G > 50 {
		t.Errorf("frame 1 = %v, want blue", c1)
	}
}

// StartAnimation 识别 WebP 动图并真的投递帧；Stop 后不再投递。
func TestStartAnimationWebP(t *testing.T) {
	path := filepath.Join("testdata", "anim.webp")
	if domain.AnimatedFormat(path) != domain.FormatWebP {
		t.Fatal("fixture should be detected as animated WebP")
	}
	delivered := make(chan int, 8)
	done := make(chan struct{})
	a := StartAnimation(path, func(fn func()) { go fn() }, func(store *domain.RGBAStore, w, h int) {
		select {
		case delivered <- w:
		default:
		}
	})
	if a == nil {
		t.Fatal("StartAnimation returned nil for animated WebP")
	}
	defer a.Stop()
	select {
	case w := <-delivered:
		if w != 32 {
			t.Errorf("frame width = %d, want 32", w)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no WebP frame delivered")
	}
	a.Stop()
	// 排空 Stop 之前已投递的帧，再确认没有新帧。
	time.Sleep(20 * time.Millisecond)
	for len(delivered) > 0 {
		<-delivered
	}
	select {
	case <-delivered:
		t.Error("frame delivered after Stop")
	case <-time.After(250 * time.Millisecond):
	}
	_ = done
}
