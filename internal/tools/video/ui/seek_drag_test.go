package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestSeekPointerHoverAndDrag 是端到端指针回归：
// MyGo 只在按住时向 OnPointer 派发 PointerMove，未按住的悬停必须走 OnPointerMove；
// 两者分别驱动悬停气泡/缩略图与拖动预览/提交，不能互相串台。
func TestSeekPointerHoverAndDrag(t *testing.T) {
	c := newViewTestController()
	c.probedDur = 5 * time.Second
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	track, ok := tt.Find("进度条轨道")
	if !ok {
		t.Fatal("track missing")
	}
	from := ui.Point{X: track.X + track.W*0.2, Y: track.Y + track.H/2}
	to := ui.Point{X: track.X + track.W*0.8, Y: track.Y + track.H/2}

	// 未按住的悬停：应更新气泡位置与时间，而不是进入拖动状态。
	tt.MoveTo(from)
	tt.Frame()
	if c.seeking {
		t.Fatal("hover must not enter seeking state")
	}
	if c.hoverRatio.Peek() < 0.19 || c.hoverRatio.Peek() > 0.21 || c.hoverLabel.Peek() != "0:01" {
		t.Errorf("hover preview = %v / %q, want ~0.2 / 0:01", c.hoverRatio.Peek(), c.hoverLabel.Peek())
	}

	// 按住拖动：进度比例与预览目标跟随指针，松手提交。
	tt.PressButton(from, 0, 1)
	tt.MoveTo(to)
	tt.Frame()
	if !c.seeking {
		t.Fatal("dragging should set seeking")
	}
	if c.seekFill.Peek() < 0.79 || c.seekFill.Peek() > 0.81 || c.seekTarget != 4*time.Second {
		t.Errorf("drag preview = %v / %v, want ~0.8 / 4s", c.seekFill.Peek(), c.seekTarget)
	}
	// 拖动时浮层同步显示当前进度时间码（点击/拖动即显进度与缩略图）。
	if c.hoverLabel.Peek() != "0:04" {
		t.Errorf("drag float label = %q, want 0:04", c.hoverLabel.Peek())
	}
	tt.ReleaseButton(to, 0)
	tt.Frame()
	if c.seeking {
		t.Error("release should end seeking")
	}
}

// TestSeekPullUpHUD 是端到端上拉 HUD 回归：按住进度条向上拉超过阈值应出现
// 整秒 HUD（精确时间码 + ±5 秒刻度），快速滑动按逐秒追击，松手提交最终目标秒。
func TestSeekPullUpHUD(t *testing.T) {
	c := newViewTestController()
	c.probedDur = 30 * time.Second
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	track, ok := tt.Find("进度条轨道")
	if !ok {
		t.Fatal("track missing")
	}
	// 按住 30% 位置（约 9s）。
	start := ui.Point{X: track.X + track.W*0.3, Y: track.Y + track.H/2}
	tt.PressButton(start, 0, 1)
	tt.Frame()
	if c.hudOn.Peek() {
		t.Fatal("HUD should not open without pulling up")
	}
	// 向上拉出轨道并快滑到 50.6%（30s × 0.506 = 15.18s → 目标 15s）。
	up := ui.Point{X: track.X + track.W*0.506, Y: track.Y - 60}
	tt.MoveTo(up)
	tt.Frame()
	if !c.hudOn.Peek() || !c.hudPulled {
		t.Fatalf("pull-up HUD did not open: on=%v pulled=%v", c.hudOn.Peek(), c.hudPulled)
	}
	if c.hudStepper.Target() != 15 {
		t.Errorf("HUD target = %d, want 15", c.hudStepper.Target())
	}
	// 快滑瞬间游标仍从 9s 起逐秒追击，不直接跳到 15s。
	if c.hudSec.Peek() != "00:00:09" || c.hudCurrent.Peek() != 9 {
		t.Errorf("HUD chase start = %q / %d, want 00:00:09 / 9", c.hudSec.Peek(), c.hudCurrent.Peek())
	}
	ticks := c.hudTicks.Peek()
	if len(ticks) != 11 || ticks[0] != 4 || ticks[len(ticks)-1] != 14 {
		t.Errorf("HUD ticks = %v, want 4..14", ticks)
	}
	// 松手提交最终目标秒 15s，即使追击动画尚未走完。
	tt.ReleaseButton(up, 0)
	tt.Frame()
	if c.hudOn.Peek() || c.seeking {
		t.Error("release should close HUD and end seeking")
	}
	if c.seekTarget != 15*time.Second {
		t.Errorf("committed target = %v, want 15s", c.seekTarget)
	}
}

// TestSeekPullUpHUDStepChase 验证快滑后节拍器逐秒推进游标，且拉回轨道即退出 HUD。
func TestSeekPullUpHUDStepChase(t *testing.T) {
	c := newViewTestController()
	c.probedDur = 60 * time.Second
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	track, _ := tt.Find("进度条轨道")
	start := ui.Point{X: track.X + track.W*0.1, Y: track.Y + track.H/2}
	tt.PressButton(start, 0, 1)
	up := ui.Point{X: track.X + track.W*0.5, Y: track.Y - 60}
	tt.MoveTo(up) // 6s → 30s，跨度 24 秒
	tt.Frame()
	if c.hudStepper.Target() != 30 {
		t.Fatalf("target = %d, want 30", c.hudStepper.Target())
	}
	time.Sleep(120 * time.Millisecond) // 约 4–5 拍，每拍 1 秒
	tt.Frame()
	cur := c.hudCurrent.Peek()
	if cur <= 6 || cur >= 30 {
		t.Errorf("chase cursor after 120ms = %d, want between 6 and 30 (step-by-step)", cur)
	}
	back := ui.Point{X: track.X + track.W*0.6, Y: track.Y + track.H/2}
	tt.MoveTo(back)
	tt.Frame()
	if c.hudOn.Peek() || !c.seeking {
		t.Errorf("pull-back should close HUD but keep seeking: hud=%v seeking=%v", c.hudOn.Peek(), c.seeking)
	}
	tt.ReleaseButton(back, 0)
	tt.Frame()
}

// TestKeyframeCacheNearest 验证预缓存关键帧按时间取最近不晚于目标的一帧。
func TestKeyframeCacheNearest(t *testing.T) {
	var k keyframeCache
	if k.nearest(3*time.Second) != nil {
		t.Fatal("empty cache should return nil")
	}
	a := &ui.YUVImage{Format: ui.NV12, Width: 4, Height: 4, Planes: [3][]byte{make([]byte, 16), make([]byte, 8)}, Strides: [3]int{4, 4}}
	b := &ui.YUVImage{Format: ui.NV12, Width: 4, Height: 4, Planes: [3][]byte{make([]byte, 16), make([]byte, 8)}, Strides: [3]int{4, 4}}
	k.frames = []cachedKeyframe{{at: 0, yuv: a}, {at: 2 * time.Second, yuv: b}}
	k.ats = []time.Duration{0, 2 * time.Second}
	if got := k.nearest(time.Second); got != a {
		t.Errorf("nearest(1s) = %p, want a=%p", got, a)
	}
	if got := k.nearest(3 * time.Second); got != b {
		t.Errorf("nearest(3s) = %p, want b=%p", got, b)
	}
	k.clear()
	if got := k.nearest(3 * time.Second); got != nil {
		t.Errorf("nearest after clear = %p, want nil", got)
	}
}

// TestSeekClickShowsProgressAndThumb 验证单击进度条即显示当前进度时间码、
// 缩略图与「向上拖动」提示，松手后仍短暂保留。
func TestSeekClickShowsProgressAndThumb(t *testing.T) {
	c := newViewTestController()
	c.probedDur = 30 * time.Second
	yuv := &ui.YUVImage{
		Format: ui.NV12, Width: 4, Height: 4,
		Planes: [3][]byte{make([]byte, 16), make([]byte, 8)}, Strides: [3]int{4, 4},
	}
	c.keyframes.frames = []cachedKeyframe{{at: 0, yuv: yuv}}
	c.keyframes.ats = []time.Duration{0}
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	track, ok := tt.Find("进度条轨道")
	if !ok {
		t.Fatal("track missing")
	}
	at := ui.Point{X: track.X + track.W*0.5, Y: track.Y + track.H/2}
	tt.PressButton(at, 0, 1)
	tt.Frame()
	if c.hoverLabel.Peek() != "0:15" || c.hoverThumb.Peek() == nil {
		t.Fatalf("press float = %q / %v, want 0:15 / thumb", c.hoverLabel.Peek(), c.hoverThumb.Peek())
	}
	tt.ReleaseButton(at, 0)
	tt.Frame()
	if c.seeking {
		t.Error("release should end seeking")
	}
	if c.hoverLabel.Peek() != "0:15" || c.hoverThumb.Peek() == nil {
		t.Errorf("click float = %q / %v, want 0:15 / thumb", c.hoverLabel.Peek(), c.hoverThumb.Peek())
	}
	if !tt.HasText("向上拖动 · 按秒微调") {
		t.Errorf("pull-up hint not visible after click: %q", tt.Texts())
	}
}

// TestShowPreviewYUVReusesBitmap 验证预览帧复用同一 Bitmap（NV12 直传，不逐帧分配 RGBA）。
func TestShowPreviewYUVReusesBitmap(t *testing.T) {
	c := newViewTestController()
	yuv := &ui.YUVImage{
		Format: ui.NV12, Width: 4, Height: 4,
		Planes: [3][]byte{make([]byte, 16), make([]byte, 8)}, Strides: [3]int{4, 4},
	}
	c.showPreviewYUV(c.scrubFrame, &c.scrubBmp, yuv)
	first := c.scrubBmp
	if first == nil || c.scrubFrame.Peek() != first {
		t.Fatal("first preview frame not shown")
	}
	c.showPreviewYUV(c.scrubFrame, &c.scrubBmp, yuv)
	if c.scrubBmp != first || c.scrubFrame.Peek() != first {
		t.Fatal("preview bitmap was reallocated instead of reused")
	}
	c.showPreviewYUV(c.scrubFrame, &c.scrubBmp, nil)
	if c.scrubBmp != nil || c.scrubFrame.Peek() != nil {
		t.Fatal("clearing preview should release bitmap reference")
	}
}

// TestCloneNV12 验证紧凑 NV12 拷贝：去 stride padding，I420 交错成 NV12。
func TestCloneNV12(t *testing.T) {
	src := &ui.YUVImage{
		Format: ui.I420, Width: 4, Height: 4,
		Planes: [3][]byte{
			{1, 2, 3, 4, 9, 0, 0, 0, 5, 6, 7, 8, 9, 0, 0, 0,
				9, 9, 9, 9, 9, 0, 0, 0, 9, 9, 9, 9, 9, 0, 0, 0}, // stride 8
			{10, 11, 9, 0, 12, 13, 9, 0}, // stride 4
			{20, 21, 9, 0, 22, 23, 9, 0},
		},
		Strides: [3]int{8, 4, 4},
		Matrix:  ui.BT709, FullRange: true,
	}
	got := cloneNV12(src)
	if got == nil {
		t.Fatal("cloneNV12 returned nil")
	}
	if got.Format != ui.NV12 || got.Width != 4 || got.Height != 4 ||
		got.Matrix != ui.BT709 || !got.FullRange {
		t.Errorf("unexpected header: %+v", got)
	}
	if want := make([]byte, 16); len(got.Planes[0]) != len(want) ||
		got.Strides[0] != 4 || got.Strides[1] != 4 {
		t.Errorf("unexpected strides/len: strides=%v ylen=%d uvlen=%d", got.Strides, len(got.Planes[0]), len(got.Planes[1]))
	}
	if got.Planes[0][0] != 1 || got.Planes[0][4] != 5 || got.Planes[1][0] != 10 || got.Planes[1][1] != 20 {
		t.Errorf("unexpected pixels: y=%v uv=%v", got.Planes[0], got.Planes[1])
	}
}
