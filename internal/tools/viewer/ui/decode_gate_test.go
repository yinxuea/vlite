package viewerui

import (
	"errors"
	"fmt"
	"image/color"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// 预取预览命中期间不能为低清预览排 ROI 解码；完整底图装配后按真实视口补一次。
func TestDecodeGatePreviewNoROI(t *testing.T) {
	dir := t.TempDir()
	red := color.RGBA{255, 0, 0, 255}
	green := color.RGBA{0, 255, 0, 255}
	// 1200×900 真实源尺寸，预览边长 512 → 底图密度 < 0.5，放大到 200% 需要 ROI。
	a := writeNamedPNG(t, dir, "a.png", 1200, 900, red)
	b := writeNamedPNG(t, dir, "b.png", 1200, 900, green)

	q := &roiTestQueue{}
	c := NewControllerForTest(200, 100)
	c.SetPostUpdate(q.post)
	c.tileDelay = time.Millisecond
	t.Cleanup(c.Dispose)

	var mu sync.Mutex
	calls := 0
	c.decodeTile = func(p string, region domain.Region, outW, outH int) (*domain.RGBAStore, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return solidStore(outW, outH, green), nil
	}

	// 先装配 A 并预取邻居 B 的低清预览。
	loadedA, err := LoadForDisplay(a, 200, 100)
	if err != nil {
		t.Fatal(err)
	}
	c.Path = a
	c.Coll = domain.Collection{Dir: dir, Files: []string{a, b}, Index: 0}
	c.LoadDecoded(a, loadedA)
	waitROI(t, q, func() bool { return c.previews[b] != nil && !c.previewLoading[b] })

	// 切到 200%：A 的 ROI 块落地。
	v := c.State.Peek()
	v.Mode = domain.ZoomScale
	v.Factor = 2
	v.Resolve()
	v.Center()
	c.changed(v)
	waitROI(t, q, func() bool { return !c.tileRegion.Empty() && c.AppState.tileBmp != nil })
	mu.Lock()
	before := calls
	mu.Unlock()

	// 翻到 B：命中预取预览，showPreview 内部 changed 不应排 ROI。
	c.Step(1)
	if c.previewPending != b {
		t.Fatalf("previewPending = %q, want %q", c.previewPending, b)
	}
	if c.tileRegion != (domain.Region{}) || c.AppState.tileBmp != nil {
		t.Fatal("preview should clear existing ROI tile")
	}
	// 预览期间缩放/平移也不排 ROI。
	pv := c.State.Peek()
	pv.Mode = domain.ZoomScale
	pv.Factor = 3
	pv.Resolve()
	pv.Center()
	c.changed(pv)
	time.Sleep(30 * time.Millisecond)
	q.flush()
	mu.Lock()
	if calls != before {
		t.Errorf("preview should not schedule ROI decode, calls=%d want %d", calls, before)
	}
	mu.Unlock()

	// 完整底图装配后，预览闸门解除；按真实视口排一次 ROI。
	loadedB, err := LoadForDisplay(b, 200, 100)
	if err != nil {
		t.Fatal(err)
	}
	// Step(1) 的 LoadPaged 仍在后台解完整底图；这里手动装配等价于该回调落地，
	// 先作废旧 loadGen，避免异步回调稍后再次 LoadDecoded 把视图重置回 fit。
	c.nextLoadGen()
	c.LoadDecoded(b, loadedB)
	if c.previewPending != "" {
		t.Errorf("LoadDecoded should clear previewPending, got %q", c.previewPending)
	}
	zv := c.State.Peek()
	zv.Mode = domain.ZoomScale
	zv.Factor = 2
	zv.Resolve()
	zv.Center()
	c.changed(zv)
	waitROI(t, q, func() bool { return !c.tileRegion.Empty() && c.AppState.tileBmp != nil }, func() string {
		st := c.State.Peek()
		return fmt.Sprintf("path=%q loaded=%q pending=%q static=%v gen=%d inflight=%q region=%+v tileBmp=%v calls=%d anim=%v zoomAnim=%v drag=%q tilePending=%v view=(%v,%v,%v,%v) needed=%v",
			c.Path, c.tileLoadedPath, c.previewPending, c.tileStatic, c.tileGen,
			c.tileInflightPath, c.tileRegion, c.AppState.tileBmp != nil, calls,
			c.anim != nil, c.zoomAnim != nil && c.zoomAnim.Active(), c.dragKind, c.tilePending,
			st.Mode, st.Factor, st.Zoom, st.ScaleFactor, c.tileNeeded(st))
	})
	mu.Lock()
	if calls != before+1 {
		t.Errorf("after LoadDecoded should decode ROI once, calls=%d want %d", calls, before+1)
	}
	mu.Unlock()
}

// 预览期间解码失败（showDecodeError）也要解除闸门，避免影响后续图。
func TestDecodeGatePreviewErrorClearsPending(t *testing.T) {
	dir := t.TempDir()
	red := color.RGBA{255, 0, 0, 255}
	a := writeNamedPNG(t, dir, "a.png", 1200, 900, red)
	q := &roiTestQueue{}
	c := NewControllerForTest(200, 100)
	c.SetPostUpdate(q.post)
	c.tileDelay = time.Millisecond
	t.Cleanup(c.Dispose)

	store := solidStore(256, 192, red)
	c.showPreview(a, store)
	if c.previewPending != a {
		t.Fatalf("previewPending = %q, want %q", c.previewPending, a)
	}
	c.showDecodeError(a, errors.New("bad image"))
	if c.previewPending != "" {
		t.Errorf("showDecodeError should clear previewPending, got %q", c.previewPending)
	}
}

// 拖动平移/导航图期间不排 ROI（也不清已有块），松手后补一次。
func TestDecodeGatePanNoROIUntilRelease(t *testing.T) {
	path := writeROIPNG(t, 8, 8, color.RGBA{1, 2, 3, 255})
	base := solidStore(200, 150, color.RGBA{255, 0, 0, 255})
	c := NewController(domain.NewViewState(400, 300, 200, 100), base, path, domain.NewKeyMap(nil))
	q := &roiTestQueue{}
	c.SetPostUpdate(q.post)
	c.tileDelay = time.Millisecond
	t.Cleanup(c.Dispose)

	var mu sync.Mutex
	calls := 0
	c.decodeTile = func(p string, region domain.Region, outW, outH int) (*domain.RGBAStore, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return solidStore(outW, outH, color.RGBA{0, 255, 0, 255}), nil
	}

	// 放大到 200%（zoom=2，视口 100×50 源像素 → 可见 50×25），先落地一块。
	v := c.State.Peek()
	v.Mode = domain.ZoomScale
	v.Factor = 2
	v.Resolve()
	v.Center()
	c.changed(v)
	waitROI(t, q, func() bool { return !c.tileRegion.Empty() && c.AppState.tileBmp != nil })
	firstRegion := c.tileRegion
	mu.Lock()
	before := calls
	mu.Unlock()

	// 按下开始平移，连续 Pan + changed 都不排 ROI，不清已有块。
	c.handleCanvasPointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, X: 50, Y: 50})
	if c.dragKind != "pan" {
		t.Fatalf("dragKind = %q, want pan", c.dragKind)
	}
	for i := 0; i < 5; i++ {
		pv := c.State.Peek()
		pv.Pan(-10, -5)
		c.changed(pv)
		c.handleCanvasPointer(ui.PointerEvent{Kind: ui.PointerMove, Button: 0, X: float32(50 - 10*(i+1)), Y: float32(50 - 5*(i+1))})
	}
	time.Sleep(30 * time.Millisecond)
	q.flush()
	mu.Lock()
	if calls != before {
		t.Errorf("pan drag should not schedule ROI, calls=%d want %d", calls, before)
	}
	mu.Unlock()
	if c.AppState.tileBmp == nil || c.tileRegion != firstRegion {
		t.Errorf("pan drag should keep existing tile: region=%+v bmp=%v", c.tileRegion, c.AppState.tileBmp)
	}

	// 松手后补一次：新视口对应的区域落地。
	c.handleCanvasPointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, X: 0, Y: 25})
	waitROI(t, q, func() bool { return !c.tileRegion.Empty() && c.tileRegion != firstRegion })
	mu.Lock()
	if calls != before+1 {
		t.Errorf("release should schedule ROI once, calls=%d want %d", calls, before+1)
	}
	mu.Unlock()
}

// 补解码必须遵守世代守卫：拖到过期/关窗时不因松手补解码而复活。
func TestDecodeGateReleaseGenerationGuard(t *testing.T) {
	path := writeROIPNG(t, 8, 8, color.RGBA{1, 2, 3, 255})
	base := solidStore(200, 150, color.RGBA{255, 0, 0, 255})

	// 关窗后松手：Dispose 递增 tileGen，补解码不得落地。
	c := NewController(domain.NewViewState(400, 300, 200, 100), base, path, domain.NewKeyMap(nil))
	q := &roiTestQueue{}
	c.SetPostUpdate(q.post)
	c.tileDelay = time.Millisecond
	var mu sync.Mutex
	calls := 0
	c.decodeTile = func(p string, region domain.Region, outW, outH int) (*domain.RGBAStore, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return solidStore(outW, outH, color.RGBA{0, 255, 0, 255}), nil
	}
	v := c.State.Peek()
	v.Mode = domain.ZoomScale
	v.Factor = 2
	v.Resolve()
	v.Center()
	c.changed(v)
	waitROI(t, q, func() bool { return !c.tileRegion.Empty() && c.AppState.tileBmp != nil })

	c.handleCanvasPointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, X: 50, Y: 50})
	pv := c.State.Peek()
	pv.Pan(-20, -10)
	c.changed(pv)
	c.Dispose()
	c.handleCanvasPointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, X: 30, Y: 40})
	time.Sleep(30 * time.Millisecond)
	q.flush()
	mu.Lock()
	if calls != 1 {
		t.Errorf("disposed controller should not decode ROI after release, calls=%d", calls)
	}
	mu.Unlock()
	if !c.tileRegion.Empty() || c.AppState.tileBmp != nil {
		t.Error("disposed controller should not revive ROI tile")
	}

	// 松手已排出补解码后关窗：在途结果被世代守卫丢弃，不复活。
	c2 := NewController(domain.NewViewState(400, 300, 200, 100), base, path, domain.NewKeyMap(nil))
	q2 := &roiTestQueue{}
	c2.SetPostUpdate(q2.post)
	c2.tileDelay = time.Millisecond
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	c2.decodeTile = func(p string, region domain.Region, outW, outH int) (*domain.RGBAStore, error) {
		once.Do(func() { close(started) })
		<-release
		return solidStore(outW, outH, color.RGBA{0, 255, 0, 255}), nil
	}
	v2 := c2.State.Peek()
	v2.Mode = domain.ZoomScale
	v2.Factor = 2
	v2.Resolve()
	v2.Center()
	c2.changed(v2)
	waitROI(t, q2, func() bool {
		select {
		case <-started:
			return true
		default:
			return false
		}
	})
	close(release)
	waitROI(t, q2, func() bool { return !c2.tileRegion.Empty() && c2.AppState.tileBmp != nil })

	// 第二次补解码（松手触发）在途时关窗。
	started2 := make(chan struct{})
	release2 := make(chan struct{})
	var once2 sync.Once
	c2.decodeTile = func(p string, region domain.Region, outW, outH int) (*domain.RGBAStore, error) {
		once2.Do(func() { close(started2) })
		<-release2
		return solidStore(outW, outH, color.RGBA{0, 255, 0, 255}), nil
	}
	c2.handleCanvasPointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, X: 50, Y: 50})
	pv2 := c2.State.Peek()
	pv2.Pan(-20, -10)
	c2.changed(pv2)
	c2.handleCanvasPointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, X: 30, Y: 40})
	deadline := time.Now().Add(3 * time.Second)
	for {
		q2.flush()
		select {
		case <-started2:
			goto inFlight
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for release-triggered ROI decode")
		}
		time.Sleep(time.Millisecond)
	}
inFlight:
	c2.Dispose()
	close(release2)
	time.Sleep(20 * time.Millisecond)
	q2.flush()
	if !c2.tileRegion.Empty() || c2.AppState.tileBmp != nil {
		t.Error("in-flight release ROI decode should be discarded after Dispose")
	}
}
