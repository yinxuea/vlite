package domain

import (
	"math"
	"testing"
)

func TestComputeLayout(t *testing.T) {
	// 高窗口：三条带都在
	l := ComputeLayout(900, 650, false, true, StripHeightDefault)
	if !l.Titlebar || !l.Strip || !l.Bar {
		t.Fatalf("tall layout = %+v", l)
	}
	// 缩略图条 < 520 收起
	l = ComputeLayout(900, 519, false, true, StripHeightDefault)
	if !l.Titlebar || l.Strip || !l.Bar {
		t.Errorf("strip should hide below 520: %+v", l)
	}
	// 底栏 < 420 收起
	l = ComputeLayout(900, 419, false, true, StripHeightDefault)
	if l.Strip || l.Bar {
		t.Errorf("bar should hide below 420: %+v", l)
	}
	// 用户关掉缩略图条：再高也不显示
	l = ComputeLayout(900, 650, false, false, StripHeightDefault)
	if l.Strip {
		t.Errorf("user preference should hide strip: %+v", l)
	}
	// 全屏：全不占
	l = ComputeLayout(900, 300, true, true, StripHeightDefault)
	if l.Titlebar || l.Strip || l.Bar {
		t.Errorf("immersive chrome should be 0: %+v", l)
	}
	// 视口高度至少 1
	vw, vh := ComputeLayout(900, 10, false, true, StripHeightDefault).Viewport(900, 10)
	if vh < 1 {
		t.Errorf("viewport height = %v, want >= 1", vh)
	}
	if math.Abs(vw-900) > 1e-9 {
		t.Errorf("viewport width = %v", vw)
	}
}

func TestStripFunctions(t *testing.T) {
	if math.Abs(ThumbSize(84)-64) > 1e-9 || ThumbSize(56) != ThumbMin || ThumbSize(160) != ThumbMax {
		t.Errorf("ThumbSize wrong: 84=%v 56=%v 160=%v", ThumbSize(84), ThumbSize(56), ThumbSize(160))
	}
	if ClampStripHeight(10) != StripHeightMin || ClampStripHeight(999) != StripHeightMax || ClampStripHeight(120) != 120 {
		t.Errorf("ClampStripHeight wrong")
	}
	// 窗口张数随宽度单调，且夹在 [2,12]
	if StripWindow(0, 64) != StripWinDef || StripWindow(100, 64) != StripWinMin || StripWindow(4000, 64) != StripWinMax {
		t.Errorf("StripWindow wrong")
	}
	prev := StripWindow(50, 64)
	for w := 100; w < 3000; w += 50 {
		if n := StripWindow(float64(w), 64); n < prev {
			t.Errorf("StripWindow(%d)=%d < prev %d", w, n, prev)
		} else {
			prev = n
		}
	}
	// 区间含当前且不越界
	s, e := StripRange(15, 30, 8)
	if s != 7 || e != 23 {
		t.Errorf("StripRange = (%d,%d), want (7,23)", s, e)
	}
	s, e = StripRange(1, 3, 8)
	if s != 0 || e != 2 {
		t.Errorf("StripRange clamp = (%d,%d)", s, e)
	}
	// 省略块跳一屏且不越界
	if MoreTarget(15, 8, true, 30) != 24 || MoreTarget(15, 8, false, 30) != 7 {
		t.Errorf("MoreTarget middle wrong")
	}
	if MoreTarget(3, 8, false, 30) != 0 || MoreTarget(27, 8, true, 30) != 29 {
		t.Errorf("MoreTarget edge wrong")
	}
}

func TestMinimapGeometry(t *testing.T) {
	v := NewViewState(1000, 1000, 500, 500)
	if MinimapNeeded(v) {
		t.Error("whole image visible, minimap should hide")
	}
	v.Mode = ZoomScale
	v.Factor = 2
	v.Resolve()
	if !MinimapNeeded(v) {
		t.Error("overflow image, minimap should show")
	}
	fw, fh := MinimapFrameSize(v.ImgW, v.ImgH)
	if fw > MinimapMaxEdge || fh > MinimapMaxEdge || fw < 1 || fh < 1 {
		t.Errorf("frame size = (%v,%v)", fw, fh)
	}
	x, y, w, h := MinimapRect(v)
	if x < 0 || y < 0 || x+w > v.ViewW+1 || y+h > v.ViewH+1 {
		t.Errorf("minimap rect out of viewport: (%v,%v,%v,%v)", x, y, w, h)
	}
	// 命中测试：图心应该在框内
	if _, _, ok := MinimapHit(v, x+w/2, y+h/2); !ok {
		t.Error("center of minimap should hit")
	}
	if _, _, ok := MinimapHit(v, 0, 0); ok {
		t.Error("top-left should not hit minimap")
	}
	// 点中心后原点居中
	ox, oy := MinimapOriginForPoint(v, fw/2, fh/2)
	if math.Abs((v.ViewW/2-ox)-(v.ImgW*v.Zoom/2)) > 1e-6 {
		t.Errorf("origin x after center click = %v", ox)
	}
	if math.Abs((v.ViewH/2-oy)-(v.ImgH*v.Zoom/2)) > 1e-6 {
		t.Errorf("origin y after center click = %v", oy)
	}
}

func TestMinimapViewportMinSize(t *testing.T) {
	const eps = 1e-9
	v := NewViewState(1000, 1000, 500, 500)
	fw, fh := MinimapFrameSize(v.ImgW, v.ImgH)

	// 20× 放大：按比例算出的视口框只有 ~3.3px，须保底 6px 且不越界。
	v.Mode = ZoomScale
	v.Factor = 20
	v.Resolve()
	v.Center()
	x, y, w, h := MinimapViewportRect(v, fw, fh)
	if w < MinimapViewportMin || h < MinimapViewportMin {
		t.Errorf("20x viewport box too small: (%v,%v,%v,%v)", x, y, w, h)
	}
	if x+w > fw+eps || y+h > fh+eps {
		t.Errorf("20x viewport box out of frame: (%v,%v,%v,%v) frame=(%v,%v)", x, y, w, h, fw, fh)
	}

	// 64× 放大：真实比例仅 ~1px，须由 6px 保底撑起，同时不越出内容区。
	v.Factor = 64
	v.Resolve()
	v.Center()
	x, y, w, h = MinimapViewportRect(v, fw, fh)
	if w < MinimapViewportMin || h < MinimapViewportMin {
		t.Errorf("64x viewport box should hit min size: (%v,%v,%v,%v)", x, y, w, h)
	}
	if x+w > fw+eps || y+h > fh+eps {
		t.Errorf("64x viewport box out of frame: (%v,%v,%v,%v) frame=(%v,%v)", x, y, w, h, fw, fh)
	}
	v.Factor = 20
	v.Resolve()
	v.Center()

	// 拖到右上/左下边缘时，即使剩余内容区不足 6px 也不能越界。
	for _, offset := range [][2]float64{{0, 0}, {v.ViewW - v.ImgW*v.Zoom, v.ViewH - v.ImgH*v.Zoom}} {
		v.OffsetX, v.OffsetY = offset[0], offset[1]
		x, y, w, h = MinimapViewportRect(v, fw, fh)
		if x < -eps || y < -eps || x+w > fw+eps || y+h > fh+eps {
			t.Errorf("edge viewport box out of frame: (%v,%v,%v,%v) frame=(%v,%v)", x, y, w, h, fw, fh)
		}
		if x+w <= eps || y+h <= eps {
			t.Errorf("edge viewport box degenerate: (%v,%v,%v,%v)", x, y, w, h)
		}
	}

	// 内容区剩余宽度不足 6px 时以剩余宽度为兜底，不越界。
	fx := fw / (v.ImgW * v.Zoom)
	v.OffsetX = -((fw - 2) / fx)
	x, y, w, h = MinimapViewportRect(v, fw, fh)
	if x+w > fw+eps || y+h > fh+eps || math.Abs(x+w-fw) > eps {
		t.Errorf("remaining-width fallback wrong: (%v,%v,%v,%v) frame=(%v,%v)", x, y, w, h, fw, fh)
	}
	v.Center()

	// 整图可见（适应窗口）：视口框仍按真实比例覆盖整张导航图，不被强行撑大。
	v.Fit()
	x, y, w, h = MinimapViewportRect(v, fw, fh)
	if math.Abs(x) > eps || math.Abs(y) > eps || math.Abs(w-fw) > eps || math.Abs(h-fh) > eps {
		t.Errorf("fit viewport box should cover frame: (%v,%v,%v,%v) frame=(%v,%v)", x, y, w, h, fw, fh)
	}

	// 小倍率（未覆盖整图）：保持真实比例，不使用 6px 保底。
	v.Mode = ZoomScale
	v.Factor = 0.8
	v.Resolve()
	v.Center()
	_, _, w, h = MinimapViewportRect(v, fw, fh)
	want := v.ViewW * (fw / (v.ImgW * v.Zoom))
	if math.Abs(w-want) > eps || math.Abs(h-want) > eps {
		t.Errorf("0.8x viewport box = (%v,%v), want (%v,%v)", w, h, want, want)
	}

	// 内容区非正时仍返回 0。
	if _, _, w, h = MinimapViewportRect(v, 0, fh); w != 0 || h != 0 {
		t.Errorf("zero frame width should return zero rect, got (%v,%v)", w, h)
	}
	if _, _, w, h = MinimapViewportRect(v, fw, -1); w != 0 || h != 0 {
		t.Errorf("negative frame height should return zero rect, got (%v,%v)", w, h)
	}
}

func TestRotateTurnAndOrient(t *testing.T) {
	if TurnNone.Next() != TurnCw90 || TurnCw270.Next() != TurnNone {
		t.Error("turn cycle wrong")
	}
	if !TurnCw90.SwapsAxes() || TurnCw180.SwapsAxes() || TurnNone.SwapsAxes() {
		t.Error("turn swaps axis wrong")
	}
	if !SwapAxes(6) || !SwapAxes(8) || SwapAxes(2) || SwapAxes(1) {
		t.Error("SwapAxes wrong")
	}
	// 2×1 红/蓝 BGRA
	src := []byte{
		0, 0, 255, 255, // 红
		255, 0, 0, 255, // 蓝
	}
	out, w, h := rotateBGRA(src, 2, 1, TurnCw90)
	if w != 1 || h != 2 {
		t.Fatalf("rotated size = %dx%d", w, h)
	}
	// 顺时针 90：原左像素到上
	if out[0] != 0 || out[2] != 255 {
		t.Errorf("top pixel = %v,%v,%v", out[0], out[1], out[2])
	}
	// EXIF 6 与顺时针 90 等价
	out2, w2, h2 := orientBGRA(src, 2, 1, 6)
	if w2 != 1 || h2 != 2 || out2[0] != out[0] || out2[2] != out[2] {
		t.Error("EXIF 6 should equal CW90")
	}
}
