package domain

import (
	"math"
	"testing"
	"time"
)

// 缩放过渡：倍率单调逼近目标、锚点下的源像素保持不动，结束后落在目标视图上。
func TestZoomAnimSample(t *testing.T) {
	from := NewViewState(400, 300, 200, 100)
	from.Zoom = 0.25
	from.OffsetX, from.OffsetY = 0, 0
	to := from
	to.Mode = ZoomScale
	to.Factor = 2
	to.Resolve()
	to.ZoomAt(1, 100, 50)

	anchorX, anchorY := 100.0, 50.0
	srcX := (anchorX - from.OffsetX) / from.Zoom
	srcY := (anchorY - from.OffsetY) / from.Zoom

	anim := ZoomAnim{
		FromScale: from.Zoom, ToScale: to.Zoom,
		AnchorX: anchorX, AnchorY: anchorY,
		OriginFromX: from.OffsetX, OriginFromY: from.OffsetY,
		Duration: 150 * time.Millisecond, From: from, Target: to,
	}
	start := time.Unix(0, 0)
	anim.Start(start)
	var prev float64
	for _, ms := range []int{0, 30, 60, 100, 140} {
		v, moving := anim.Sample(start.Add(time.Duration(ms)*time.Millisecond), false)
		if !moving {
			t.Fatalf("at %dms animation should still be moving", ms)
		}
		if v.Zoom < prev || v.Zoom >= to.Zoom {
			t.Errorf("at %dms zoom = %v, want increasing below %v (prev %v)", ms, v.Zoom, to.Zoom, prev)
		}
		prev = v.Zoom
		gotX := (anchorX - v.OffsetX) / v.Zoom
		gotY := (anchorY - v.OffsetY) / v.Zoom
		if math.Abs(gotX-srcX) > 1e-6 || math.Abs(gotY-srcY) > 1e-6 {
			t.Errorf("at %dms anchor drifted: src=(%v,%v) want (%v,%v)", ms, gotX, gotY, srcX, srcY)
		}
	}
	v, moving := anim.Sample(start.Add(150*time.Millisecond), false)
	if moving || anim.Active() {
		t.Error("animation should finish at duration")
	}
	if v.Zoom != to.Zoom || v.OffsetX != to.OffsetX || v.OffsetY != to.OffsetY {
		t.Errorf("final view = zoom %v offset (%v,%v), want %v (%v,%v)", v.Zoom, v.OffsetX, v.OffsetY, to.Zoom, to.OffsetX, to.OffsetY)
	}
}

// reduceMotion 时直接落终态。
func TestZoomAnimReduceMotion(t *testing.T) {
	from := NewViewState(400, 300, 200, 100)
	to := from
	to.Zoom = 0.5
	to.OffsetX, to.OffsetY = 10, 20
	anim := ZoomAnim{FromScale: from.Zoom, ToScale: to.Zoom, Duration: time.Second, Target: to}
	anim.Start(time.Unix(0, 0))
	v, moving := anim.Sample(time.Unix(0, 0), true)
	if moving || v.Zoom != to.Zoom || v.OffsetX != 10 || anim.Active() {
		t.Errorf("reduceMotion should land at target at once, got %+v moving=%v", v, moving)
	}
}

// reframe=true 结束时夹回视口；Cancel 取消过渡。
func TestZoomAnimReframeAndCancel(t *testing.T) {
	from := NewViewState(400, 300, 200, 100)
	to := from
	to.OffsetX, to.OffsetY = -500, -500
	anim := ZoomAnim{
		FromScale: from.Zoom, ToScale: to.Zoom,
		AnchorX: 100, AnchorY: 50,
		OriginFromX: from.OffsetX, OriginFromY: from.OffsetY,
		Duration: 100 * time.Millisecond,
		Reframe:  true, From: from, Target: to,
	}
	start := time.Unix(0, 0)
	anim.Start(start)
	v, moving := anim.Sample(start.Add(200*time.Millisecond), false)
	if moving {
		t.Error("should finish")
	}
	want := from
	want.Clamp()
	if v.OffsetX != want.OffsetX || v.OffsetY != want.OffsetY {
		t.Errorf("clamped offset = (%v,%v), want (%v,%v)", v.OffsetX, v.OffsetY, want.OffsetX, want.OffsetY)
	}
	anim.Start(start)
	if !anim.Active() {
		t.Error("Start should mark active")
	}
	anim.Cancel()
	if anim.Active() {
		t.Error("Cancel should clear active")
	}
}
