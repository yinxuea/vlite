package domain

import (
	"math"
	"testing"
)

func TestFitZoom(t *testing.T) {
	cases := []struct {
		iw, ih, vw, vh, want float64
	}{
		{100, 100, 400, 400, 1},    // 小图适应窗口不放大超过 1:1（Rust f4）
		{400, 200, 100, 100, 0.25}, // 宽图按宽适配
		{200, 400, 100, 100, 0.25}, // 高图按高适配
		{0, 100, 100, 100, 0},      // 零尺寸防除零
		{100, 100, 0, 100, 0},
	}
	for _, c := range cases {
		got := FitZoom(c.iw, c.ih, c.vw, c.vh)
		if diff := got - c.want; diff > 1e-9 || diff < -1e-9 {
			t.Errorf("FitZoom(%v,%v,%v,%v) = %v, want %v", c.iw, c.ih, c.vw, c.vh, got, c.want)
		}
	}
}

func TestFitCentersAndCapsSmallImage(t *testing.T) {
	v := NewViewState(200, 100, 800, 400)
	if math.Abs(v.Zoom-1) > 1e-9 {
		t.Errorf("zoom = %v, want 1 (不放大)", v.Zoom)
	}
	if math.Abs(v.OffsetX-300) > 1e-9 || math.Abs(v.OffsetY-150) > 1e-9 {
		t.Errorf("offset = (%v,%v), want (300,150)", v.OffsetX, v.OffsetY)
	}
	if math.Abs(v.ZoomPercent()-100) > 1e-9 {
		t.Errorf("zoom percent = %v, want 100", v.ZoomPercent())
	}
	// 大图按紧轴适配
	v2 := NewViewState(1000, 500, 400, 400)
	if math.Abs(v2.Zoom-0.4) > 1e-9 {
		t.Errorf("zoom = %v, want 0.4", v2.Zoom)
	}
	// 适应宽度忽略高度
	v3 := NewViewState(1000, 5000, 400, 400)
	v3.Mode = ZoomFitWidth
	v3.Resolve()
	if math.Abs(v3.Zoom-0.4) > 1e-9 {
		t.Errorf("fit-width zoom = %v, want 0.4", v3.Zoom)
	}
}

func TestZoomAtKeepsAnchor(t *testing.T) {
	v := NewViewState(1000, 1000, 500, 500)
	v.Mode = ZoomScale
	v.Factor = 1
	v.Resolve()
	v.Center()
	anchorX, anchorY := 250.0, 250.0
	beforeX, beforeY := v.CanvasToSource(anchorX, anchorY)
	v.ZoomAt(2, anchorX, anchorY)
	afterX, afterY := v.CanvasToSource(anchorX, anchorY)
	if math.Abs(beforeX-afterX) > 1e-6 || math.Abs(beforeY-afterY) > 1e-6 {
		t.Errorf("anchor moved: before (%v,%v) after (%v,%v)", beforeX, beforeY, afterX, afterY)
	}
	if math.Abs(v.Factor-2) > 1e-9 || math.Abs(v.Zoom-2) > 1e-9 {
		t.Errorf("factor=%v zoom=%v, want 2", v.Factor, v.Zoom)
	}
}

func TestCanvasToSource(t *testing.T) {
	v := ViewState{Zoom: 2, OffsetX: 100, OffsetY: 50}
	x, y := v.CanvasToSource(180, 150)
	if math.Abs(x-40) > 1e-9 || math.Abs(y-50) > 1e-9 {
		t.Errorf("source = (%v,%v), want (40,50)", x, y)
	}
}

func TestPanUnboundedAndClampCenters(t *testing.T) {
	v := NewViewState(100, 100, 400, 400)
	// f4：小图适应窗口不放大，zoom=1，居中 (150,150)
	if math.Abs(v.Zoom-1) > 1e-9 || math.Abs(v.OffsetX-150) > 1e-9 || math.Abs(v.OffsetY-150) > 1e-9 {
		t.Fatalf("small fit = zoom %v offset (%v,%v)", v.Zoom, v.OffsetX, v.OffsetY)
	}
	v.Pan(999, -999)
	if v.OffsetX != 150+999 || v.OffsetY != 150-999 {
		t.Errorf("pan should be unbounded, got (%v,%v)", v.OffsetX, v.OffsetY)
	}
	v.Clamp()
	if math.Abs(v.OffsetX-150) > 1e-9 || math.Abs(v.OffsetY-150) > 1e-9 {
		t.Errorf("clamp should center small image, got (%v,%v)", v.OffsetX, v.OffsetY)
	}

	// 手动 1:1 下大图溢出视口，夹取不露白边
	big := NewViewState(1000, 1000, 400, 400)
	big.Mode = ZoomScale
	big.Factor = 1
	big.Resolve()
	big.OffsetX, big.OffsetY = -9999, 9999
	big.Clamp()
	if big.OffsetX != -600 || big.OffsetY != 0 {
		t.Errorf("clamp big = (%v,%v), want (-600,0)", big.OffsetX, big.OffsetY)
	}
}

func TestToggleFitAndActualSize(t *testing.T) {
	v := NewViewState(4000, 3000, 1000, 800)
	if v.Mode != ZoomFitWindow || math.Abs(v.Zoom-0.25) > 1e-9 {
		t.Fatalf("initial = %+v", v)
	}
	v.ToggleFit()
	if v.Mode != ZoomScale || math.Abs(v.Factor-1) > 1e-9 || math.Abs(v.Zoom-1) > 1e-9 {
		t.Errorf("toggle to actual = %+v", v)
	}
	v.ToggleFit()
	if v.Mode != ZoomFitWindow || math.Abs(v.Zoom-0.25) > 1e-9 {
		t.Errorf("toggle back to fit = %+v", v)
	}
	v.SetZoomMode(ZoomFitWidth)
	if v.Mode != ZoomFitWidth || math.Abs(v.Zoom-0.25) > 1e-9 {
		t.Errorf("fit width = %+v", v)
	}
	v.ToggleFit()
	if v.Mode != ZoomFitWindow {
		t.Errorf("toggle from fit-width should go fit-window, got %v", v.Mode)
	}
}

func TestResizeKeepsCenterUnderManualZoom(t *testing.T) {
	v := ViewState{
		ImgW: 1000, ImgH: 1000, ViewW: 400, ViewH: 400,
		Mode: ZoomScale, Factor: 2, Zoom: 2, OffsetX: -300, OffsetY: -300, ScaleFactor: 1,
	}
	v.Resize(600, 600)
	// 新中心 (300,300) 仍落在源像素 250：origin = 300 - 250*2 = -200
	if math.Abs(v.OffsetX+200) > 1e-3 || math.Abs(v.OffsetY+200) > 1e-3 {
		t.Errorf("resize origin = (%v,%v), want (-200,-200)", v.OffsetX, v.OffsetY)
	}
}

func TestSettleKeepsUserPan(t *testing.T) {
	v := NewViewState(100, 100, 400, 400)
	v.PanTo(170, 150)
	v.Settle()
	if v.OffsetX != 170 || v.OffsetY != 150 {
		t.Errorf("settle moved user pan to (%v,%v)", v.OffsetX, v.OffsetY)
	}
	v.Reset()
	v.ImgW, v.ImgH = 200, 100
	v.Resolve()
	v.Settle()
	if math.Abs(v.OffsetX-100) > 1e-9 || math.Abs(v.OffsetY-150) > 1e-9 {
		t.Errorf("new image should recenter, got (%v,%v)", v.OffsetX, v.OffsetY)
	}
}

// 手动倍率上下限 [FactorMin, FactorMax] 必须稳定，ZoomLabel 反映百分比。
func TestResolveFactorExtremesAndZoomLabel(t *testing.T) {
	cases := []struct {
		name       string
		factor     float64
		sf         float64
		wantFactor float64
		wantZoom   float64
		wantLabel  string
	}{
		{"below-min", 0.0001, 1, FactorMin, FactorMin, "1%"},
		{"at-min", FactorMin, 1, FactorMin, FactorMin, "1%"},
		{"at-max", FactorMax, 1, FactorMax, FactorMax, "6400%"},
		{"above-max", 1e6, 1, FactorMax, FactorMax, "6400%"},
		{"nonpositive", 0, 1, 1, 1, "100%"},
		{"negative", -2, 1, 1, 1, "100%"},
		{"hidpi-one-to-one", 1, 2, 1, 0.5, "100%"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := NewViewState(1000, 1000, 400, 400)
			v.Mode = ZoomScale
			v.ScaleFactor = c.sf
			v.Factor = c.factor
			v.Resolve()
			if math.Abs(v.Factor-c.wantFactor) > 1e-9 || math.Abs(v.Zoom-c.wantZoom) > 1e-9 {
				t.Errorf("factor=%v zoom=%v, want %v/%v", v.Factor, v.Zoom, c.wantFactor, c.wantZoom)
			}
			if got := v.ZoomLabel(); got != c.wantLabel {
				t.Errorf("ZoomLabel = %q, want %q", got, c.wantLabel)
			}
		})
	}
	// 适应档位在高 DPI 下 Factor 带有 ScaleFactor，但仍夹在合法区间。
	fit := NewViewState(1000, 500, 400, 400)
	fit.ScaleFactor = 2
	fit.Resolve()
	if math.Abs(fit.Zoom-0.4) > 1e-9 || math.Abs(fit.Factor-0.8) > 1e-9 || fit.ZoomLabel() != "80%" {
		t.Errorf("fit-window hidpi = zoom %v factor %v label %q", fit.Zoom, fit.Factor, fit.ZoomLabel())
	}
	fit.Mode = ZoomFitWidth
	fit.Resolve()
	if math.Abs(fit.Zoom-0.4) > 1e-9 || math.Abs(fit.Factor-0.8) > 1e-9 || fit.ZoomLabel() != "80%" {
		t.Errorf("fit-width hidpi = zoom %v factor %v label %q", fit.Zoom, fit.Factor, fit.ZoomLabel())
	}
}

// ZoomByFactor 以画面中心为锚点：无论放大还是缩小，中心像素必须保持不动。
func TestZoomByFactorCenterPixelInvariance(t *testing.T) {
	v := NewViewState(1000, 800, 400, 300)
	v.Mode = ZoomScale
	v.Factor = 1
	v.Resolve()
	v.Center()
	cx, cy := v.ViewW/2, v.ViewH/2
	beforeX, beforeY := v.CanvasToSource(cx, cy)
	for _, factor := range []float64{1.25, 0.8, 4, 0.0001, 1e6} {
		v.ZoomByFactor(factor)
		afterX, afterY := v.CanvasToSource(cx, cy)
		if math.Abs(beforeX-afterX) > 1e-6 || math.Abs(beforeY-afterY) > 1e-6 {
			t.Errorf("factor %v moved center source: before (%v,%v) after (%v,%v)",
				factor, beforeX, beforeY, afterX, afterY)
		}
		if math.IsNaN(v.Zoom) || math.IsNaN(v.Factor) || math.IsNaN(v.OffsetX) || math.IsNaN(v.OffsetY) {
			t.Fatalf("factor %v produced NaN: %+v", factor, v)
		}
	}
}

// 未知缩放档位回落到 ZoomFitWindow，不产生 NaN。
func TestSetZoomModeInvalidFallback(t *testing.T) {
	v := NewViewState(1000, 1000, 400, 400)
	v.Mode = ZoomScale
	v.Factor = 2
	v.Resolve()
	v.Pan(-50, 40)
	v.SetZoomMode(ZoomMode("not-a-mode"))
	if v.Mode != ZoomFitWindow {
		t.Errorf("mode = %q, want %q", v.Mode, ZoomFitWindow)
	}
	if math.Abs(v.Zoom-0.4) > 1e-9 || math.Abs(v.Factor-0.4) > 1e-9 {
		t.Errorf("resolved zoom=%v factor=%v, want 0.4", v.Zoom, v.Factor)
	}
	if math.IsNaN(v.Zoom) || math.IsNaN(v.Factor) || math.IsNaN(v.OffsetX) || math.IsNaN(v.OffsetY) {
		t.Fatalf("invalid mode produced NaN: %+v", v)
	}
	if math.Abs(v.OffsetX) > 1e-9 || math.Abs(v.OffsetY) > 1e-9 {
		t.Errorf("offset = (%v,%v), want centered (0,0)", v.OffsetX, v.OffsetY)
	}
}

// Reset 清掉用户平移与 settled 快照，使下一次 Settle 重新摆位。
func TestResetClearsOffsetAndSnapshot(t *testing.T) {
	v := NewViewState(1000, 1000, 400, 400)
	v.Mode = ZoomScale
	v.Factor = 2
	v.Resolve()
	v.PanTo(-42, 17)
	v.Reset()
	if v.Mode != ZoomFitWindow || v.Factor != 1 || v.Zoom != 1 {
		t.Errorf("reset mode/zoom = %q/%v/%v, want fit-window/1/1", v.Mode, v.Zoom, v.Factor)
	}
	if v.OffsetX != 0 || v.OffsetY != 0 || v.settledW != 0 || v.settledH != 0 {
		t.Errorf("reset did not clear offset/snapshot: (%v,%v) settled (%v,%v)",
			v.OffsetX, v.OffsetY, v.settledW, v.settledH)
	}
	// 快照已清掉：同一源尺寸下 Settle 也会按当前倍率重新夹取偏移。
	v.OffsetX, v.OffsetY = -999, 999
	v.Settle()
	if math.Abs(v.OffsetX+600) > 1e-9 || math.Abs(v.OffsetY) > 1e-9 {
		t.Errorf("settle after reset = (%v,%v), want (-600,0)", v.OffsetX, v.OffsetY)
	}
}

// ClampOffset 忽略 margin，等价于 Clamp。
func TestClampOffsetEqualsClamp(t *testing.T) {
	cases := []struct {
		imgW, imgH, viewW, viewH, ox, oy float64
	}{
		{100, 100, 400, 400, 999, -999},
		{1000, 1000, 400, 400, -9999, 9999},
		{1000, 1000, 400, 400, 999, -999},
	}
	for _, c := range cases {
		a := NewViewState(c.imgW, c.imgH, c.viewW, c.viewH)
		a.Mode = ZoomScale
		a.Factor = 1
		a.Resolve()
		a.PanTo(c.ox, c.oy)
		b := a
		a.ClampOffset(999)
		b.Clamp()
		if a.OffsetX != b.OffsetX || a.OffsetY != b.OffsetY {
			t.Errorf("ClampOffset(999)=(%v,%v) != Clamp()=(%v,%v)",
				a.OffsetX, a.OffsetY, b.OffsetX, b.OffsetY)
		}
	}
}
