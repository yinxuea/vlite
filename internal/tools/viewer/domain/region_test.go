package domain

import "testing"

// 区域几何：可见区必须被缓存块完整覆盖，外扩只是缓冲，输出只跟视口大小走。
func TestNeededRegionCoversVisible(t *testing.T) {
	// 源 400×300，视口 200×100，适应窗口倍率 1/3，整图可见。
	v := NewViewState(400, 300, 200, 100)
	region, outW, outH, d := NeededRegion(v, 400, 300)
	if region != (Region{X: 0, Y: 0, W: 400, H: 300}) {
		t.Errorf("fit region = %+v, want whole image", region)
	}
	if outW != 133 || outH != 100 {
		t.Errorf("fit out = %dx%d, want 133x100", outW, outH)
	}
	if diff := d - 1.0/3; diff > 1e-6 || diff < -1e-6 {
		t.Errorf("fit density = %v, want 1/3", d)
	}

	// 手动放大到 200%：可见 100×50 源像素，四周外扩 50%/25%，输出 200×100。
	v.Mode = ZoomScale
	v.Factor = 2
	v.Resolve()
	v.Center()
	region, outW, outH, d = NeededRegion(v, 400, 300)
	wantVisible := Region{X: 150, Y: 125, W: 100, H: 50}
	if !region.Contains(wantVisible) {
		t.Errorf("zoom region %+v does not contain visible %+v", region, wantVisible)
	}
	if region != (Region{X: 100, Y: 100, W: 200, H: 100}) {
		t.Errorf("zoom region = %+v, want {100 100 200 100}", region)
	}
	if outW != 200 || outH != 100 {
		t.Errorf("zoom out = %dx%d, want 200x100", outW, outH)
	}
	if d != 1 {
		t.Errorf("zoom density = %v, want 1", d)
	}
	if !RegionCovers(region, d, wantVisible, 1) {
		t.Error("cached region/density should cover visible")
	}
	if RegionCovers(region, 0.5, wantVisible, 1) {
		t.Error("insufficient density should not cover")
	}
	outside := Region{X: 0, Y: 0, W: 100, H: 100}
	if RegionCovers(region, 1, outside, 1) {
		t.Error("region outside cached area should not cover")
	}
}

// 屏幕视口本身接近/超过 4096 时，输出不能超过 MaxRegionEdge，且不能牺牲可见区覆盖。
func TestNeededRegionCapsOutputEdge(t *testing.T) {
	// 10000×10000 源图，逻辑视口 1920×1080 @2x，1:1 物理倍率（zoom=0.5）。
	v := NewViewState(10000, 10000, 1920, 1080)
	v.ScaleFactor = 2
	v.Mode = ZoomScale
	v.Factor = 1
	v.Resolve()
	v.Center()
	region, outW, outH, d := NeededRegion(v, 10000, 10000)
	if outW > MaxRegionEdge || outH > MaxRegionEdge {
		t.Errorf("out = %dx%d exceeds max edge %d", outW, outH, MaxRegionEdge)
	}
	if outW < 1 || outH < 1 {
		t.Errorf("out = %dx%d, want positive", outW, outH)
	}
	// 可见源矩形 = 3840×2160（视口物理像素），输出必须包含它。
	vx0, vy0, vx1, vy1 := visibleSourceRect(v, 10000, 10000)
	vx, vy, vw, vh := vx0, vy0, vx1-vx0, vy1-vy0
	if vw != 3840 || vh != 2160 {
		t.Fatalf("visible source = %d×%d, want 3840×2160", vw, vh)
	}
	if !region.Contains(Region{X: vx, Y: vy, W: vw, H: vh}) {
		t.Errorf("region %+v does not contain visible {%d %d %d %d}", region, vx, vy, vw, vh)
	}
	if d != 1 {
		t.Errorf("density = %v, want 1 (budget should shrink margin, not density)", d)
	}
}

// 放大超过 1:1 后不再重解：密度上限 1，输出不超过源尺寸，避免为放大插值浪费内存。
func TestNeededRegionCapsDensityAtSource(t *testing.T) {
	v := NewViewState(100, 100, 800, 600)
	v.Mode = ZoomScale
	v.Factor = 8
	v.Resolve()
	v.Center()
	region, outW, outH, d := NeededRegion(v, 100, 100)
	if d != 1 {
		t.Errorf("density = %v, want 1", d)
	}
	if region.W > 100 || region.H > 100 || region.Empty() {
		t.Errorf("region = %+v, want within source", region)
	}
	if outW > 100 || outH > 100 || outW < 1 || outH < 1 {
		t.Errorf("out = %dx%d, want within 100x100", outW, outH)
	}
}

// 异常/空视口不能除零或产生空矩形。
func TestNeededRegionHandlesEmptyView(t *testing.T) {
	v := NewViewState(400, 300, 0, 0)
	region, outW, outH, d := NeededRegion(v, 400, 300)
	if region != (Region{X: 0, Y: 0, W: 400, H: 300}) {
		t.Errorf("empty view region = %+v, want whole image", region)
	}
	if outW < 1 || outH < 1 || d <= 0 {
		t.Errorf("empty view out = %dx%d d=%v, want positive", outW, outH, d)
	}
	if _, ow, oh, _ := NeededRegion(v, 0, 0); ow != 0 || oh != 0 {
		t.Errorf("zero source should return empty output, got %dx%d", ow, oh)
	}
}

func TestRegionContains(t *testing.T) {
	r := Region{X: 10, Y: 20, W: 30, H: 40}
	if !r.Contains(Region{X: 10, Y: 20, W: 30, H: 40}) {
		t.Error("region should contain itself")
	}
	if !r.Contains(Region{X: 15, Y: 25, W: 10, H: 10}) {
		t.Error("region should contain inner rect")
	}
	if r.Contains(Region{X: 9, Y: 20, W: 30, H: 40}) {
		t.Error("region should not contain shifted rect")
	}
	if !r.ContainsPoint(10, 20) || !r.ContainsPoint(39, 59) {
		t.Error("inclusive top-left / exclusive bottom-right violated")
	}
	if r.ContainsPoint(40, 20) || r.ContainsPoint(10, 60) || r.ContainsPoint(9, 20) {
		t.Error("out-of-region point reported inside")
	}
}
