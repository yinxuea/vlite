package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestPreviewFloatFadeMotion 验证悬停/点击缩略图浮层与上拉提示走淡入淡出，不做位移/缩放。
func TestPreviewFloatFadeMotion(t *testing.T) {
	c := newViewTestController()
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	c.updateHoverPreview(0.5, 600)
	tt.Frame()
	if !tt.HasText("向上拖动 · 按秒微调") {
		t.Fatalf("pull-up hint missing: %q", tt.Texts())
	}
	if !tt.Animating() {
		t.Error("preview float should fade in")
	}
	tt.Advance(250 * time.Millisecond)
	if tt.Animating() {
		t.Error("preview float fade-in should finish within 250ms")
	}
	c.clearHoverPreview()
	tt.Frame()
	if !tt.Animating() {
		t.Error("preview float should fade out")
	}
	tt.Advance(250 * time.Millisecond)
	if tt.HasText("向上拖动 · 按秒微调") {
		t.Fatalf("pull-up hint should disappear after fade-out: %q", tt.Texts())
	}
}

// TestHUDFadeMotion 验证上拉 HUD 的淡入淡出与提示文案。
func TestHUDFadeMotion(t *testing.T) {
	c := newViewTestController()
	c.probedDur = 30 * time.Second
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	track, ok := tt.Find("进度条轨道")
	if !ok {
		t.Fatal("track missing")
	}
	start := ui.Point{X: track.X + track.W*0.3, Y: track.Y + track.H/2}
	up := ui.Point{X: track.X + track.W*0.5, Y: track.Y - 60}
	tt.PressButton(start, 0, 1)
	tt.MoveTo(up)
	tt.Frame()
	if !tt.HasText("左右按秒定位 · 松手跳转") {
		t.Fatalf("HUD hint missing: %q", tt.Texts())
	}
	if !tt.Animating() {
		t.Error("HUD should fade in")
	}
	tt.Advance(250 * time.Millisecond)
	tt.ReleaseButton(up, 0)
	tt.Frame()
	if !tt.Animating() {
		t.Error("HUD should fade out")
	}
	tt.Advance(250 * time.Millisecond)
	if tt.HasText("左右按秒定位 · 松手跳转") {
		t.Fatalf("HUD hint should disappear after fade-out: %q", tt.Texts())
	}
}
