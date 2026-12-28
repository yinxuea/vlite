package viewerui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 缩放按钮/滚轮触发平滑过渡：档位标签立刻更新，画面 Zoom 按帧逼近目标，结束后落定。
func TestZoomAnimOnButtonAndWheel(t *testing.T) {
	c := NewControllerForTest(400, 300)
	t.Cleanup(c.Dispose)
	tt := ui.NewTester(c.View(), 800, 600)
	tt.Frame()

	// 按 = 放大：目标倍率立刻反映到标签，但 State.Zoom 仍在过渡起点。
	tt.Key(0, ui.KeyEqual)
	if !tt.HasText("125%") {
		t.Fatalf("zoom label should jump to target 125%%, texts=%q", tt.Texts())
	}
	if c.zoomAnim == nil || !c.zoomAnim.Active() {
		t.Fatal("zoom animation should be active after = key")
	}
	target := c.zoomAnim.Target.Zoom
	if c.zoomAnim.From.Zoom >= target {
		t.Fatalf("animation should start from below target: from=%v target=%v", c.zoomAnim.From.Zoom, target)
	}
	// 中间帧的绘制倍率介于起点与目标之间（State 保持目标供连续操作）。
	tt.Advance(50 * time.Millisecond)
	if !c.zoomAnim.Active() {
		t.Fatal("animation should still be moving at 50ms")
	}
	tt.Advance(200 * time.Millisecond)
	if c.zoomAnim.Active() {
		t.Error("zoom animation should finish")
	}
	if c.State.Peek().Zoom != target {
		t.Errorf("final zoom = %v, want %v", c.State.Peek().Zoom, target)
	}

	// 滚轮缩放同样触发过渡（移动指针到画布中心、非缩略图条区）。
	before := c.State.Peek().Zoom
	tt.MoveTo(ui.Point{X: 400, Y: 250})
	tt.Frame()
	tt.HoldModifiers(ui.Ctrl) // 默认 Ctrl+滚轮缩放
	tt.Scroll(ui.Point{X: 400, Y: 250}, 0, -40)
	tt.HoldModifiers(0)
	if c.zoomAnim == nil || !c.zoomAnim.Active() {
		t.Fatalf("wheel zoom should trigger smooth animation (hovered=%v)", c.StripHovered.Peek())
	}
	if c.zoomAnim.Target.Zoom <= before {
		t.Errorf("wheel up should target larger zoom than %v", before)
	}
	tt.Advance(200 * time.Millisecond)
}

// 动画期间按下画布（拖动/双击）应先取消过渡，避免和拖动打架。
func TestZoomAnimCancelOnPointerPress(t *testing.T) {
	c := NewControllerForTest(400, 300)
	t.Cleanup(c.Dispose)
	tt := ui.NewTester(c.View(), 800, 600)
	tt.Frame()
	tt.Key(0, ui.KeyEqual)
	if c.zoomAnim == nil || !c.zoomAnim.Active() {
		t.Fatal("animation should be active")
	}
	tt.PressButton(ui.Point{X: 400, Y: 250}, 0, 1)
	if c.zoomAnim.Active() {
		t.Error("pointer press should cancel zoom animation")
	}
	if c.zoomAnim != nil {
		t.Error("cancel should clear animation")
	}
	tt.ReleaseButton(ui.Point{X: 400, Y: 250}, 0)
}

// ReduceMotion 下直接落终态，不产生逐帧动画。
func TestZoomAnimReducedMotion(t *testing.T) {
	c := NewControllerForTest(400, 300)
	t.Cleanup(c.Dispose)
	tt := ui.NewTester(c.View(), 800, 600)
	tt.SetReduceMotion(true)
	tt.Frame()
	tt.Key(0, ui.KeyEqual)
	if c.zoomAnim != nil && c.zoomAnim.Active() {
		t.Error("reduce motion should not animate")
	}
	if !tt.HasText("125%") || c.State.Peek().Zoom != 1.25 {
		t.Errorf("reduce motion should land at target zoom, texts=%q", tt.Texts())
	}
}
