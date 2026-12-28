package viewerui

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"

	"github.com/egoist/mygo/ui"
)

// roiTestQueue 模拟 Window.Update：后台解码结果排队，由测试线程逐一执行，
// 这样测试断言仍在 UI 线程读写 Signal/Bitmap，不需要真实的窗口消息循环。
type roiTestQueue struct {
	mu  sync.Mutex
	fns []func()
}

func (q *roiTestQueue) post(fn func()) {
	q.mu.Lock()
	q.fns = append(q.fns, fn)
	q.mu.Unlock()
}

func (q *roiTestQueue) flush() {
	for {
		q.mu.Lock()
		fns := q.fns
		q.fns = nil
		q.mu.Unlock()
		if len(fns) == 0 {
			return
		}
		for _, fn := range fns {
			fn()
		}
	}
}

func waitROI(t *testing.T, q *roiTestQueue, cond func() bool, diag ...func() string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		q.flush()
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			for _, d := range diag {
				if d != nil {
					t.Logf("ROI 超时状态: %s", d())
				}
			}
			t.Fatal("timeout waiting for ROI condition")
		}
		time.Sleep(time.Millisecond)
	}
}

func solidStore(w, h int, c color.RGBA) *domain.RGBAStore {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	return domain.NewRGBAStore(img)
}

func writeROIPNG(t *testing.T, w, h int, c color.RGBA) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	path := filepath.Join(t.TempDir(), "big.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	return path
}

// 高清区域块要叠在整图底图上，取色优先读块内像素；清除后回落到底图。
func TestTileOverlaysBaseAndPickPriority(t *testing.T) {
	red := color.RGBA{255, 0, 0, 255}
	green := color.RGBA{0, 255, 0, 255}
	base := solidStore(4, 4, red)
	a := NewAppState(domain.NewViewState(4, 4, 400, 300), base)
	tt := ui.NewTester(View(a), 400, 300)
	tt.Frame()

	if !hasColor(tt.Image(), func(r, g, b uint8) bool { return r > 200 && g < 80 && b < 80 }) {
		t.Fatal("base red image should be drawn before tile")
	}

	tile := solidStore(2, 4, green)
	a.SetTile(tile, domain.Region{X: 0, Y: 0, W: 2, H: 4})
	if p, ok := a.pickSource(1, 1); !ok || p.Hex() != "#00FF00" {
		t.Errorf("pick inside tile = %+v ok=%v, want #00FF00", p, ok)
	}
	if p, ok := a.pickSource(3, 1); !ok || p.Hex() != "#FF0000" {
		t.Errorf("pick outside tile = %+v ok=%v, want base #FF0000", p, ok)
	}
	// 取色返回的 SX/SY 仍是整图显示坐标（放大镜按它取样）。
	if p, _ := a.pickSource(1, 1); p.SX != 1 || p.SY != 1 {
		t.Errorf("picked coords = %d,%d, want 1,1", p.SX, p.SY)
	}

	tt.Frame()
	if !hasColor(tt.Image(), func(r, g, b uint8) bool { return g > 200 && r < 80 && b < 80 }) {
		t.Error("tile should be drawn over base")
	}

	a.ClearTile()
	if p, ok := a.pickSource(1, 1); !ok || p.Hex() != "#FF0000" {
		t.Errorf("after ClearTile pick = %+v ok=%v, want base #FF0000", p, ok)
	}
	tt.Frame()
	if hasColor(tt.Image(), func(r, g, b uint8) bool { return g > 200 && r < 80 && b < 80 }) {
		t.Error("tile should disappear after ClearTile")
	}
}

func hasColor(img *image.RGBA, match func(r, g, b uint8) bool) bool {
	if img == nil {
		return false
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			i := img.PixOffset(x, y)
			if match(img.Pix[i], img.Pix[i+1], img.Pix[i+2]) {
				return true
			}
		}
	}
	return false
}

// 换图 / 动图帧 / 旋转 / 关窗都必须释放高清区域块，避免旧块叠到新画面上。
func TestTileClearedOnStoreFrameRotateDispose(t *testing.T) {
	base := solidStore(4, 4, color.RGBA{255, 0, 0, 255})
	tile := solidStore(2, 2, color.RGBA{0, 255, 0, 255})
	region := domain.Region{X: 0, Y: 0, W: 2, H: 2}
	a := NewAppState(domain.NewViewState(4, 4, 400, 300), base)

	a.SetTile(tile, region)
	a.SetStore(solidStore(4, 4, color.RGBA{255, 0, 0, 255}))
	if !a.tileRegion.Empty() || a.tileStore != nil || a.tileBmp != nil {
		t.Error("SetStore should clear tile")
	}

	a.SetTile(tile, region)
	a.SetFrame(solidStore(4, 4, color.RGBA{255, 0, 0, 255}))
	if !a.tileRegion.Empty() || a.tileStore != nil || a.tileBmp != nil {
		t.Error("SetFrame should clear tile")
	}

	a.SetTile(tile, region)
	a.rotate()
	if !a.tileRegion.Empty() || a.tileStore != nil || a.tileBmp != nil {
		t.Error("rotate should clear tile")
	}

	a.SetTile(tile, region)
	a.Dispose()
	if !a.tileRegion.Empty() || a.tileStore != nil || a.tileBmp != nil || a.onChange != nil {
		t.Error("Dispose should clear tile and onChange hook")
	}
}

// 底图是缩放预览：取色要把显示源坐标映射回底图像素坐标，越界仍返回 false。
func TestPickMapsSourceToBasePixels(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.SetRGBA(0, 0, color.RGBA{255, 0, 0, 255})
	img.SetRGBA(1, 0, color.RGBA{0, 255, 0, 255})
	img.SetRGBA(0, 1, color.RGBA{0, 0, 255, 255})
	img.SetRGBA(1, 1, color.RGBA{255, 255, 255, 255})
	a := NewAppState(domain.NewViewState(4, 4, 400, 300), domain.NewRGBAStore(img))

	cases := []struct {
		x, y int
		want string
	}{
		{0, 0, "#FF0000"}, {3, 0, "#00FF00"},
		{0, 3, "#0000FF"}, {3, 3, "#FFFFFF"},
	}
	for _, c := range cases {
		p, ok := a.pickSource(c.x, c.y)
		if !ok || p.Hex() != c.want {
			t.Errorf("pickSource(%d,%d) = %+v ok=%v, want %s", c.x, c.y, p, ok, c.want)
		}
		if p.SX != uint32(c.x) || p.SY != uint32(c.y) {
			t.Errorf("pickSource(%d,%d) coords = %d,%d, want display coords", c.x, c.y, p.SX, p.SY)
		}
	}
	for _, pt := range [][2]int{{-1, 0}, {4, 0}, {0, 4}} {
		if _, ok := a.pickSource(pt[0], pt[1]); ok {
			t.Errorf("pickSource(%d,%d) should be out of bounds", pt[0], pt[1])
		}
	}
}

// 手动旋转后源尺寸交换宽高，但底图仍是缩放预览（不能被当成源尺寸）。
func TestRotatePreservesSourceDimensions(t *testing.T) {
	base := solidStore(200, 150, color.RGBA{255, 0, 0, 255})
	a := NewAppState(domain.NewViewState(400, 300, 200, 100), base)
	a.rotate()
	if a.State.Peek().ImgW != 300 || a.State.Peek().ImgH != 400 {
		t.Fatalf("after 90° source size = %vx%v, want 300x400", a.State.Peek().ImgW, a.State.Peek().ImgH)
	}
	a.rotate()
	if a.State.Peek().ImgW != 400 || a.State.Peek().ImgH != 300 {
		t.Fatalf("after 180° source size = %vx%v, want 400x300", a.State.Peek().ImgW, a.State.Peek().ImgH)
	}
	a.rotate()
	a.rotate()
	if a.State.Peek().ImgW != 400 || a.State.Peek().ImgH != 300 {
		t.Fatalf("after 360° source size = %vx%v, want 400x300", a.State.Peek().ImgW, a.State.Peek().ImgH)
	}
}

func TestTileDestRect(t *testing.T) {
	box := ui.Rect{X: 10, Y: 20, W: 200, H: 100}
	r := tileDestRect(box, domain.Region{X: 20, Y: 10, W: 50, H: 25}, 0.5)
	want := ui.Rect{X: 20, Y: 25, W: 25, H: 12.5}
	if r != want {
		t.Errorf("tileDestRect = %+v, want %+v", r, want)
	}
}

// 放大后控制器应去抖并调度区域解码；同视图不重复解码，缩小到适应窗口释放图块。
func TestControllerSchedulesROIOnZoom(t *testing.T) {
	path := writeROIPNG(t, 8, 8, color.RGBA{1, 2, 3, 255})
	base := solidStore(200, 150, color.RGBA{255, 0, 0, 255}) // 源 400×300 的 1/2 底图
	c := NewController(domain.NewViewState(400, 300, 200, 100), base, path, domain.NewKeyMap(nil))
	q := &roiTestQueue{}
	c.SetPostUpdate(q.post)
	c.tileDelay = time.Millisecond
	t.Cleanup(c.Dispose)

	var mu sync.Mutex
	var calls int
	var gotRegion domain.Region
	var gotOutW, gotOutH int
	c.decodeTile = func(p string, region domain.Region, outW, outH int) (*domain.RGBAStore, error) {
		mu.Lock()
		calls++
		gotRegion, gotOutW, gotOutH = region, outW, outH
		mu.Unlock()
		return solidStore(outW, outH, color.RGBA{0, 255, 0, 255}), nil
	}

	// 放大到 200%：可见 100×50 源像素，底图密度 0.5 不够（需要 1.0）。
	v := c.State.Peek()
	v.Mode = domain.ZoomScale
	v.Factor = 2
	v.Resolve()
	v.Center()
	c.changed(v)

	wantRegion := domain.Region{X: 100, Y: 100, W: 200, H: 100}
	waitROI(t, q, func() bool { return c.tileRegion == wantRegion })
	if c.tilePath != path || c.tileDensity != 1 {
		t.Errorf("tile path/density = %q/%v, want %q/1", c.tilePath, c.tileDensity, path)
	}
	if c.AppState.tileBmp == nil || c.AppState.tileRegion != wantRegion {
		t.Errorf("AppState tile = %v/%+v, want set/%+v", c.AppState.tileBmp, c.AppState.tileRegion, wantRegion)
	}
	mu.Lock()
	if calls != 1 || gotRegion != wantRegion || gotOutW != 200 || gotOutH != 100 {
		t.Errorf("decode calls=%d region=%+v out=%dx%d, want 1/%+v/200x100", calls, gotRegion, gotOutW, gotOutH, wantRegion)
	}
	mu.Unlock()

	// 同一视图再次 changed：缓存块已覆盖，不得重复解码。
	c.changed(v)
	time.Sleep(30 * time.Millisecond)
	q.flush()
	mu.Lock()
	if calls != 1 {
		t.Errorf("same view should not re-decode, calls=%d", calls)
	}
	mu.Unlock()

	// 回到适应窗口：底图密度 0.5 >= 所需 1/3，高清块必须释放。
	v.Fit()
	c.changed(v)
	if !c.tileRegion.Empty() || c.AppState.tileBmp != nil {
		t.Error("fitting window should clear tile")
	}
	waitROI(t, q, func() bool { return c.tileRegion.Empty() && c.AppState.tileBmp == nil })
	mu.Lock()
	if calls != 1 {
		t.Errorf("fit should not decode new tile, calls=%d", calls)
	}
	mu.Unlock()
}

// 区域解码在途时缩小到适应窗口（或换图）必须使旧结果失效，不能再叠回画面。
func TestControllerROIStaleResultIgnored(t *testing.T) {
	path := writeROIPNG(t, 8, 8, color.RGBA{1, 2, 3, 255})
	base := solidStore(200, 150, color.RGBA{255, 0, 0, 255})
	c := NewController(domain.NewViewState(400, 300, 200, 100), base, path, domain.NewKeyMap(nil))
	q := &roiTestQueue{}
	c.SetPostUpdate(q.post)
	c.tileDelay = time.Millisecond
	t.Cleanup(c.Dispose)

	started := make(chan struct{})
	release := make(chan struct{})
	c.decodeTile = func(p string, region domain.Region, outW, outH int) (*domain.RGBAStore, error) {
		close(started)
		<-release
		return solidStore(outW, outH, color.RGBA{0, 255, 0, 255}), nil
	}

	v := c.State.Peek()
	v.Mode = domain.ZoomScale
	v.Factor = 2
	v.Resolve()
	v.Center()
	c.changed(v)

	deadline := time.Now().Add(20 * time.Second)
	for {
		q.flush()
		select {
		case <-started:
			goto decodeStarted
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for ROI decode to start")
		}
		time.Sleep(time.Millisecond)
	}
decodeStarted:

	// 缩小回适应窗口：图块已不再需要，在途请求作废。
	fit := c.State.Peek()
	fit.Fit()
	c.changed(fit)

	close(release)
	time.Sleep(20 * time.Millisecond)
	q.flush()
	if !c.tileRegion.Empty() || c.AppState.tileBmp != nil {
		t.Errorf("stale ROI result should be ignored: region=%+v bmp=%v", c.tileRegion, c.AppState.tileBmp)
	}
}

// 手动旋转后 ROI 坐标对不上，不再调度区域解码（由整图底图拉伸兜底）。
func TestControllerROIDisabledWhileRotated(t *testing.T) {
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

	c.AppState.rotate() // 顺时针 90°，内部走 changed
	v := c.State.Peek()
	v.Mode = domain.ZoomScale
	v.Factor = 2
	v.Resolve()
	v.Center()
	c.changed(v)
	time.Sleep(30 * time.Millisecond)
	q.flush()
	if c.tileRegion != (domain.Region{}) || c.AppState.tileBmp != nil {
		t.Error("rotated view should not have an ROI tile")
	}
	mu.Lock()
	if calls != 0 {
		t.Errorf("rotated view should not decode ROI, calls=%d", calls)
	}
	mu.Unlock()
}

// 端到端：真实 WIC 区域解码大图中心块，验证 tile store 像素与请求区域匹配。
func TestControllerROIDecodeRealPNG(t *testing.T) {
	yellow := color.RGBA{250, 220, 30, 255}
	path := writeROIPNG(t, 1200, 900, yellow)

	loaded, err := LoadForDisplay(path, 200, 100)
	if err != nil {
		t.Fatalf("LoadForDisplay: %v", err)
	}
	// 视口 200×100，1/2 长边解码 = 400×300 → 底图密度 1/3。
	if bw, bh := loaded.Store.Bounds(); bw != 400 || bh != 300 {
		t.Fatalf("base store = %dx%d, want 400x300", bw, bh)
	}
	// 状态里的源尺寸必须是文件头真实尺寸 1200×900，不是底图的 400×300。
	if loaded.State.ImgW != 1200 || loaded.State.ImgH != 900 {
		t.Fatalf("state source size = %vx%v, want 1200x900", loaded.State.ImgW, loaded.State.ImgH)
	}
	if diff := loaded.State.Zoom - 1.0/9; diff > 1e-6 || diff < -1e-6 {
		t.Fatalf("fit zoom = %v, want 1/9", loaded.State.Zoom)
	}
	c := NewController(loaded.State, nil, path, domain.NewKeyMap(nil))
	q := &roiTestQueue{}
	c.SetPostUpdate(q.post)
	c.tileDelay = time.Millisecond
	t.Cleanup(c.Dispose)
	c.LoadDecoded(path, loaded)

	// 放大到 300%（zoom=3）：底图密度 1/3 不足，需要 ROI 块（密度上限 1）。
	v := c.State.Peek()
	v.Mode = domain.ZoomScale
	v.Factor = 3
	v.Resolve()
	v.Center()
	c.changed(v)

	waitROI(t, q, func() bool { return !c.tileRegion.Empty() && c.AppState.tileBmp != nil })
	if c.tileDensity != 1 {
		t.Errorf("tile density = %v, want 1", c.tileDensity)
	}
	if c.AppState.tileStore == nil {
		t.Fatal("tile store missing after ROI decode")
	}
	w, h := c.AppState.tileStore.Bounds()
	if w <= 0 || h <= 0 || w > domain.MaxRegionEdge || h > domain.MaxRegionEdge {
		t.Errorf("tile size = %dx%d, want within %d", w, h, domain.MaxRegionEdge)
	}
	if p, ok := c.AppState.pickSource(c.tileRegion.X+1, c.tileRegion.Y+1); !ok || p.Hex() != "#FADC1E" {
		t.Errorf("tile pixel = %+v ok=%v, want #FADC1E", p, ok)
	}
	// 可见区必须被图块覆盖：源 1200×900 @ zoom 3 → 可见 66×33。
	vis := domain.Region{X: 566, Y: 433, W: 68, H: 34}
	if !c.tileRegion.Contains(vis) {
		t.Errorf("tile region %+v does not cover visible %+v", c.tileRegion, vis)
	}
}
