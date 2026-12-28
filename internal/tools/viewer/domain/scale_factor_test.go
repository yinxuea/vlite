package domain

import "testing"

// HiDPI 下 1:1 档：逻辑倍率 0.5（源像素=物理像素），Factor=1，标签 100%。
func TestActualSizeAtHiDPI(t *testing.T) {
	v := NewViewState(4000, 3000, 1000, 800)
	v.ScaleFactor = 2
	v.Resolve()
	v.Center()
	v.ActualSize()
	if v.Mode != ZoomScale || v.Factor != 1 {
		t.Errorf("mode/factor = %v/%v, want scale/1", v.Mode, v.Factor)
	}
	if diff := v.Zoom - 0.5; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("1:1 zoom @2x = %v, want 0.5", v.Zoom)
	}
	if got := v.ZoomLabel(); got != "100%" {
		t.Errorf("ZoomLabel = %q, want 100%%", got)
	}
	// 逻辑显示尺寸 = 2000×1500 DIP，对应 4000×3000 物理像素。
	dw, dh := v.DisplaySize()
	if diff := dw - 2000; diff > 1e-6 || diff < -1e-6 {
		t.Errorf("display width in DIP = %v, want 2000", dw)
	}
	if diff := dh - 1500; diff > 1e-6 || diff < -1e-6 {
		t.Errorf("display height in DIP = %v, want 1500", dh)
	}
	if diff := ActualScale(0); diff != 1 {
		t.Errorf("ActualScale(0) = %v, want 1", diff)
	}
	if diff := ActualScale(1.5); diff > 2.0/3+1e-9 || diff < 2.0/3-1e-9 {
		t.Errorf("ActualScale(1.5) = %v, want 2/3", diff)
	}
}

// 2× 屏 1:1 档的可见源矩形正好是视口的物理像素数；ROI 密度保持 1（源像素=物理像素）。
func TestNeededRegionAtHiDPIActualSize(t *testing.T) {
	v := NewViewState(4000, 3000, 1000, 800)
	v.ScaleFactor = 2
	v.ActualSize()
	region, outW, outH, d := NeededRegion(v, 4000, 3000)
	if diff := d - 1; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("density @2x 1:1 = %v, want 1", d)
	}
	// 可见 2000×1600 源像素；外扩 50% 后受 MaxRegionEdge 预算约束压到 4096×3277 内。
	wantVisible := Region{X: 1000, Y: 700, W: 2000, H: 1600}
	if !region.Contains(wantVisible) {
		t.Errorf("region %+v does not contain visible %+v", region, wantVisible)
	}
	if outW > MaxRegionEdge || outH > MaxRegionEdge {
		t.Errorf("out = %dx%d exceeds MaxRegionEdge", outW, outH)
	}
	if outW < wantVisible.W || outH < wantVisible.H {
		t.Errorf("out = %dx%d smaller than visible %dx%d", outW, outH, wantVisible.W, wantVisible.H)
	}

	// 同视口 1× 下 1:1 档：zoom=1，可见源矩形 1000×800，所需密度 1（物理像素=源像素）。
	v1 := NewViewState(4000, 3000, 1000, 800)
	v1.ActualSize()
	_, _, _, d1 := NeededRegion(v1, 4000, 3000)
	if diff := d1 - 1; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("density @1x 1:1 = %v, want 1", d1)
	}
	// 2× 下 zoom=0.5，相同物理视口对应 2× 源像素，但密度上限仍是 1（源像素=物理像素）。
	if d != d1 {
		t.Errorf("2x density %v should equal 1x density %v at 1:1 (both 1 physical px per source px)", d, d1)
	}
	// 2× 可见源矩形比 1× 大（2000 vs 1000），ROI 输出边长随之提高。
	region1, _, _, _ := NeededRegion(v1, 4000, 3000)
	if region.W <= region1.W || region.H <= region1.H {
		t.Errorf("2x region %+v should be larger than 1x region %+v", region, region1)
	}
}

// 2× 屏适应窗口：逻辑倍率不变（fit 用 DIP），但物理采样密度翻倍。
func TestNeededDensityFollowsScaleFactor(t *testing.T) {
	v1 := NewViewState(4000, 3000, 1000, 800)
	v2 := v1
	v2.ScaleFactor = 2
	v2.Resolve()
	if v1.Zoom != v2.Zoom {
		t.Errorf("fit zoom should be DPI-independent: 1x=%v 2x=%v", v1.Zoom, v2.Zoom)
	}
	d1, d2 := NeededDensity(v1), NeededDensity(v2)
	if diff := d2 - 2*d1; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("NeededDensity 1x=%v 2x=%v, want 2x", d1, d2)
	}
}

// 预取预览边长随 DPI 提高（但不超过 PreviewEdge）。
func TestPreviewEdgeForHiDPI(t *testing.T) {
	if got := PreviewEdgeFor(200, 100, 2, 1200, 900); got != 307 {
		t.Errorf("PreviewEdgeFor(200,100,2,1200,900) = %d, want 307", got)
	}
	if got := PreviewEdgeFor(200, 100, 4, 1200, 900); got != PreviewEdge {
		t.Errorf("PreviewEdgeFor(200,100,4,...) = %d, want clamped %d", got, PreviewEdge)
	}
	if got := PreviewEdgeFor(200, 100, 0, 1200, 900); got != 153 {
		t.Errorf("PreviewEdgeFor scaleFactor=0 = %d, want 153 (treated as 1)", got)
	}
}
