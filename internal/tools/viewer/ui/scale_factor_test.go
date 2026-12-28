package viewerui

import (
	"image/color"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// ui.NewTester 的 SetScale 改变 Context.Scale()（设备像素/DIP），但不动 SetZoom；
// SetZoom 只缩放内容（Scale() 不变）。通过 View() 的 ui.Watch 同步后，
// Controller 的 ScaleFactor 必须跟随 SetScale，并保持画面中心对应的源像素不跳。
func TestControllerScaleFactorFollowsTesterScale(t *testing.T) {
	ctrl := NewControllerForTest(4000, 3000)
	ctrl.SetPostUpdate(func(func()) {})
	t.Cleanup(ctrl.Dispose)
	tt := ui.NewTester(ctrl.View(), 1000, 800)
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("signals read outside bindings at %v", u)
	}
	if sf := ctrl.State.Peek().ScaleFactor; sf != 1 {
		t.Fatalf("initial ScaleFactor = %v, want 1", sf)
	}

	// 先进入 1:1 档：2× 下逻辑倍率应为 0.5，标签仍为 100%。
	ctrl.actualSize()
	v := ctrl.State.Peek()
	if diff := v.Zoom - 1; diff > 1e-9 || diff < -1e-9 {
		t.Fatalf("1x 1:1 zoom = %v, want 1", v.Zoom)
	}
	srcX, srcY := v.CanvasToSource(v.ViewW/2, v.ViewH/2)

	tt.SetScale(2)
	v = ctrl.State.Peek()
	if diff := v.ScaleFactor - 2; diff > 1e-9 || diff < -1e-9 {
		t.Fatalf("ScaleFactor after SetScale(2) = %v, want 2", v.ScaleFactor)
	}
	if diff := v.Zoom - 0.5; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("1:1 zoom @2x = %v, want 0.5", v.Zoom)
	}
	if ctrl.ZoomLbl.Peek() != "100%" {
		t.Errorf("ZoomLbl = %q, want 100%%", ctrl.ZoomLbl.Peek())
	}
	gotX, gotY := v.CanvasToSource(v.ViewW/2, v.ViewH/2)
	if math.Abs(gotX-srcX) > 1e-6 || math.Abs(gotY-srcY) > 1e-6 {
		t.Errorf("center source moved: (%v,%v) -> (%v,%v)", srcX, srcY, gotX, gotY)
	}
	// 2× 密度与预取边长同步提高。
	_, _, _, d := domain.NeededRegion(v, 4000, 3000)
	if diff := d - 1; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("ROI density @2x 1:1 = %v, want 1", d)
	}
	if got := domain.PreviewEdgeFor(v.ViewW, v.ViewH, v.ScaleFactor, 4000, 3000); got != domain.PreviewEdge {
		t.Errorf("PreviewEdgeFor @2x = %d, want %d", got, domain.PreviewEdge)
	}

	// 跨屏回到 1×，居中仍保住；SetZoom 不应改变 ScaleFactor。
	tt.SetScale(1)
	if diff := ctrl.State.Peek().Zoom - 1; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("1:1 zoom back @1x = %v, want 1", ctrl.State.Peek().Zoom)
	}
	tt.SetZoom(1.5)
	if sf := ctrl.State.Peek().ScaleFactor; math.Abs(sf-1) > 1e-9 {
		t.Errorf("SetZoom should not change ScaleFactor, got %v", sf)
	}

	// 同一次 View 里只应有一个跟随 Scale 的 Watch/Effect，不能是无源静态副作用。
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects at %v", se)
	}
}

// 适应窗口档切换 DPI 不应改变逻辑倍率，但密度与居中都应正确。
func TestScaleFactorChangeKeepsFitCentered(t *testing.T) {
	ctrl := NewControllerForTest(4000, 3000)
	ctrl.SetPostUpdate(func(func()) {})
	t.Cleanup(ctrl.Dispose)
	tt := ui.NewTester(ctrl.View(), 1000, 800)
	tt.SetScale(2)
	v := ctrl.State.Peek()
	if v.Mode != domain.ZoomFitWindow {
		t.Fatalf("mode = %v, want fit-window", v.Mode)
	}
	wantZoom := math.Min(v.ViewW/4000, v.ViewH/3000)
	if diff := v.Zoom - wantZoom; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("fit zoom @2x = %v, want %v (DIP-based)", v.Zoom, wantZoom)
	}
	// 适应窗口后居中：图片中心 = 画布中心。
	ix := v.OffsetX + v.ImgW*v.Zoom/2
	iy := v.OffsetY + v.ImgH*v.Zoom/2
	if math.Abs(ix-v.ViewW/2) > 1e-6 || math.Abs(iy-v.ViewH/2) > 1e-6 {
		t.Errorf("fit image center @2x = (%v,%v), canvas center = (%v,%v)", ix, iy, v.ViewW/2, v.ViewH/2)
	}
	if d := domain.NeededDensity(v); math.Abs(d-2*wantZoom) > 1e-9 {
		t.Errorf("fit density @2x = %v, want %v", d, 2*wantZoom)
	}
}

// setScaleFactor 只在变化时更新并 Resolve/Clamp，异常值退回 1。
func TestSetScaleFactorNoopAndClamp(t *testing.T) {
	ctrl := NewControllerForTest(4000, 3000)
	gen := ctrl.loadGen
	ctrl.setScaleFactor(1)
	if ctrl.loadGen != gen {
		t.Error("setScaleFactor(1) should be a no-op")
	}
	ctrl.setScaleFactor(0)
	if ctrl.loadGen != gen {
		t.Error("setScaleFactor(0) should be a no-op")
	}
	ctrl.setScaleFactor(math.NaN())
	if ctrl.loadGen != gen {
		t.Error("setScaleFactor(NaN) should be a no-op")
	}
	ctrl.setScaleFactor(2)
	if ctrl.State.Peek().ScaleFactor != 2 {
		t.Fatalf("ScaleFactor = %v, want 2", ctrl.State.Peek().ScaleFactor)
	}
	ctrl.setScaleFactor(2)
	if ctrl.loadGen != gen {
		t.Error("duplicate setScaleFactor(2) should be a no-op")
	}
}

// LoadForDisplayWithScale：2× 下底图目标长边翻倍（上限 MaxDisplayEdge），
// 且 State.ScaleFactor 随 DPI 设置；旧签名 LoadForDisplay 等价于 scaleFactor=1。
func TestLoadForDisplayWithScale(t *testing.T) {
	// 150×100 的 PNG，逻辑视口 500×400；1× 目标长边 1000（按比例 1000×667），
	// 2× 目标长边 2000 但受原图尺寸约束（WIC 不放大），得到 1200×800。
	path := writeNamedPNG(t, t.TempDir(), "scale.png", 1200, 800, color.RGBA{10, 20, 30, 255})

	v1, err := LoadForDisplay(path, 500, 400)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := LoadForDisplayWithScale(path, 500, 400, 2)
	if err != nil {
		t.Fatal(err)
	}
	w1, h1 := v1.Store.Bounds()
	w2, h2 := v2.Store.Bounds()
	if w1 != 1000 || h1 != 667 {
		t.Errorf("1x store = %dx%d, want 1000x667 (longEdge*2)", w1, h1)
	}
	if w2 != 1200 || h2 != 800 {
		t.Errorf("2x store = %dx%d, want 1200x800 (capped by source)", w2, h2)
	}
	if v1.State.ScaleFactor != 1 || v2.State.ScaleFactor != 2 {
		t.Errorf("State.ScaleFactor = %v / %v, want 1 / 2", v1.State.ScaleFactor, v2.State.ScaleFactor)
	}
	// 适应窗口倍率按 DIP 计算，与 DPI 无关；物理采样密度随 DPI 提高。
	if v1.State.Zoom != v2.State.Zoom {
		t.Errorf("fit zoom should be DPI-independent: 1x=%v 2x=%v", v1.State.Zoom, v2.State.Zoom)
	}
	if d1, d2 := domain.NeededDensity(v1.State), domain.NeededDensity(v2.State); math.Abs(d2-2*d1) > 1e-9 {
		t.Errorf("density 1x=%v 2x=%v, want 2x", d1, d2)
	}
	// 超高 DPI 与超大视口必须夹在 MaxDisplayEdge 内。
	v3, err := LoadForDisplayWithScale(path, 4000, 3000, 3)
	if err != nil {
		t.Fatal(err)
	}
	w3, h3 := v3.Store.Bounds()
	if math.Max(float64(w3), float64(h3)) > MaxDisplayEdge {
		t.Errorf("capped store = %dx%d exceeds MaxDisplayEdge %d", w3, h3, MaxDisplayEdge)
	}
}

// LoadDecoded 同步装配时带上解码 State 的 ScaleFactor，保证首图 1:1 档在 2× 屏逻辑倍率为 0.5。
func TestLoadDecodedAppliesScaleFactor(t *testing.T) {
	path := writeNamedPNG(t, t.TempDir(), "decoded.png", 1200, 800, color.RGBA{40, 50, 60, 255})
	loaded, err := LoadForDisplayWithScale(path, 500, 400, 2)
	if err != nil {
		t.Fatal(err)
	}
	ctrl := NewController(loaded.State, nil, path, domain.NewKeyMap(nil))
	ctrl.SetPostUpdate(func(func()) {})
	t.Cleanup(ctrl.Dispose)
	ctrl.SetPrefs(domain.ViewerPrefs{Fit: false}, nil)
	ctrl.LoadDecoded(path, loaded)
	v := ctrl.State.Peek()
	if v.ScaleFactor != 2 {
		t.Fatalf("ScaleFactor = %v, want 2", v.ScaleFactor)
	}
	if math.Abs(v.Zoom-0.5) > 1e-9 || ctrl.ZoomLbl.Peek() != "100%" {
		t.Errorf("1:1 @2x zoom = %v label = %q, want 0.5 / 100%%", v.Zoom, ctrl.ZoomLbl.Peek())
	}
}

// setScaleFactor 后加载的预览/底图路径使用当前 DPI，不破坏居中。
func TestPrefetchUsesScaleFactor(t *testing.T) {
	dir := t.TempDir()
	a := writeNamedPNG(t, dir, "a.png", 16, 16, color.RGBA{255, 0, 0, 255})
	b := writeNamedPNG(t, dir, "b.png", 1200, 900, color.RGBA{0, 255, 0, 255})

	loaded, err := LoadForDisplay(a, 800, 600)
	if err != nil {
		t.Fatal(err)
	}
	c := NewController(loaded.State, nil, a, domain.NewKeyMap(nil))
	c.SetPostUpdate(func(func()) {})
	t.Cleanup(c.Dispose)
	c.setScaleFactor(2)
	c.LoadDecoded(a, loaded)

	// 邻居 B 的预取边长按 2x 计算：PreviewEdgeFor(800,600,2,1200,900)。
	q := &roiTestQueue{}
	c.SetPostUpdate(q.post)
	c.Coll = domain.CollectionFromPath(a)
	c.clearPreviews()
	c.prefetchNeighbors()
	waitROI(t, q, func() bool { return c.previews[b] != nil && !c.previewLoading[b] })
	store := c.previews[b]
	w, h := store.Bounds()
	want := domain.PreviewEdgeFor(800, 600, 2, 1200, 900)
	if uint32(w) != want {
		t.Errorf("prefetch long edge = %d, want %d", w, want)
	}
	if h > w {
		t.Errorf("prefetch should preserve landscape aspect: %dx%d", w, h)
	}
}

// 后台解码期间 DPI 变化时，LoadDecoded 以控制器当前 DPI 为准，不回退到解码启动时的快照。
func TestLoadDecodedKeepsLiveScaleFactor(t *testing.T) {
	path := writeNamedPNG(t, t.TempDir(), "live.png", 1200, 800, color.RGBA{40, 50, 60, 255})
	// 模拟在 1× 时启动的解码，装配时控制器已切到 2×。
	loaded, err := LoadForDisplay(path, 500, 400)
	if err != nil {
		t.Fatal(err)
	}
	ctrl := NewController(loaded.State, nil, path, domain.NewKeyMap(nil))
	ctrl.SetPostUpdate(func(func()) {})
	t.Cleanup(ctrl.Dispose)
	ctrl.SetPrefs(domain.ViewerPrefs{Fit: false}, nil)
	ctrl.setScaleFactor(2)
	ctrl.LoadDecoded(path, loaded)
	v := ctrl.State.Peek()
	if v.ScaleFactor != 2 {
		t.Errorf("ScaleFactor = %v, want 2 (live DPI)", v.ScaleFactor)
	}
	if math.Abs(v.Zoom-0.5) > 1e-9 || ctrl.ZoomLbl.Peek() != "100%" {
		t.Errorf("1:1 @2x zoom = %v label = %q, want 0.5 / 100%%", v.Zoom, ctrl.ZoomLbl.Peek())
	}
}

// Load / LoadPaged / LoadAsync 走当前 State.ScaleFactor 解码底图（2× 下底图边长更高）。
func TestLoadPathsUseLiveScaleFactor(t *testing.T) {
	path := writeNamedPNG(t, t.TempDir(), "paths.png", 1200, 800, color.RGBA{60, 70, 80, 255})
	ctrl := NewControllerForTest(1200, 800)
	ctrl.SetPostUpdate(func(func()) {})
	t.Cleanup(ctrl.Dispose)
	ctrl.setScaleFactor(2)
	if err := ctrl.Load(path); err != nil {
		t.Fatal(err)
	}
	w, h := ctrl.rgba.Bounds()
	// 逻辑视口 800×600 @2x → 目标长边 800*2*2 = 3200，但受原图 1200×800 限制。
	if w != 1200 || h != 800 {
		t.Errorf("Load @2x store = %dx%d, want 1200x800 (full source)", w, h)
	}
	if ctrl.State.Peek().ScaleFactor != 2 {
		t.Errorf("ScaleFactor = %v, want 2", ctrl.State.Peek().ScaleFactor)
	}
}
