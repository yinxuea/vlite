package viewerui

import (
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// newNavArrowTestController 造一个已载入首图的控制器与 Tester。
// 用空投递器吞掉后台解码回调，测试只关心箭头显隐与 Index，避免异步结果改状态。
func newNavArrowTestController(t *testing.T, files ...string) (*Controller, *ui.Tester) {
	t.Helper()
	loaded, err := LoadForDisplay(files[0], 800, 600)
	if err != nil {
		t.Fatal(err)
	}
	c := NewController(loaded.State, loaded.Store, files[0], domain.NewKeyMap(nil))
	c.SetPostUpdate(func(func()) {})
	t.Cleanup(c.Dispose)
	c.LoadDecoded(files[0], loaded)
	tt := ui.NewTester(c.View(), 800, 600)
	tt.Frame()
	return c, tt
}

func navTestPNGs(t *testing.T) (string, string, string) {
	t.Helper()
	dir := t.TempDir()
	red := color.RGBA{255, 0, 0, 255}
	green := color.RGBA{0, 255, 0, 255}
	blue := color.RGBA{0, 0, 255, 255}
	a := writeNamedPNG(t, dir, "a.png", 16, 16, red)
	b := writeNamedPNG(t, dir, "b.png", 16, 16, green)
	c := writeNamedPNG(t, dir, "c.png", 16, 16, blue)
	return a, b, c
}

// 未 hover 画布时没有箭头；进入画布显示左右两个箭头；移到箭头按钮上不消失；
// 移出画布（标题栏）两个箭头一起消失。
func TestNavArrowsFollowCanvasHover(t *testing.T) {
	a, b, cPath := navTestPNGs(t)
	c, tt := newNavArrowTestController(t, a, b, cPath)

	if c.CanvasHovered.Peek() {
		t.Fatal("canvas should not be hovered before the pointer enters it")
	}
	if _, ok := tt.Find("画布下一张"); ok {
		t.Fatal("canvas next arrow should be hidden before hover")
	}
	if _, ok := tt.Find("画布上一张"); ok {
		t.Fatal("canvas prev arrow should be hidden before hover")
	}

	tt.MoveTo(ui.Point{X: 400, Y: 250})
	tt.Frame()
	if !c.CanvasHovered.Peek() {
		t.Fatal("hovering the canvas should set CanvasHovered")
	}
	left, ok := tt.Find("画布上一张")
	if !ok {
		t.Fatalf("canvas prev arrow should show on hover, texts=%q", tt.Texts())
	}
	right, ok := tt.Find("画布下一张")
	if !ok {
		t.Fatalf("canvas next arrow should show on hover, texts=%q", tt.Texts())
	}
	// 两个圆形按钮分居画布左右两端（距边缘 16px），而不是挤在一起。
	if left.X > 100 || right.X < 700 {
		t.Errorf("arrows should sit at canvas edges: prev=%+v next=%+v", left, right)
	}
	if left.W < 40 || left.W > 48 || left.H < 40 || left.H > 48 || right.W < 40 || right.W > 48 || right.H < 40 || right.H > 48 {
		t.Errorf("arrows should be 44px buttons: prev=%+v next=%+v", left, right)
	}
	// 两个按钮都要在画布垂直中线上（画布区 = 标题栏下方到缩略图条/底栏上方）。
	layout := domain.ComputeLayout(800, 600, false, true, domain.StripHeightDefault)
	_, vh := layout.Viewport(800, 600)
	centerY := float32(domain.TitleBarHeight + vh/2)
	for _, rect := range []ui.Rect{left, right} {
		if math.Abs(float64(rect.Y+rect.H/2-centerY)) > 1 {
			t.Errorf("arrow %+v should be centered on canvas y=%.1f", rect, centerY)
		}
	}
	// 进入画布时箭头用 Opacity 淡入，不是硬切出现。
	if !tt.Animating() {
		t.Error("showing nav arrows on hover should animate")
	}
	tt.Advance(200 * time.Millisecond)
	if _, ok := tt.Find("画布下一张"); !ok {
		t.Fatalf("canvas next arrow should remain after enter animation, texts=%q", tt.Texts())
	}
	// 箭头图形（亮色像素）的包围盒也要落在按钮垂直中心：SVG chevron 不能有字体基线偏移。
	img := tt.Image()
	for _, rect := range []ui.Rect{left, right} {
		minY, maxY := 1<<30, -1
		for y := int(rect.Y) + 1; y < int(rect.Y+rect.H)-1; y++ {
			for x := int(rect.X) + 1; x < int(rect.X+rect.W)-1; x++ {
				c := img.RGBAAt(x, y)
				if c.R > 140 && c.G > 140 && c.B > 140 {
					if y < minY {
						minY = y
					}
					if y > maxY {
						maxY = y
					}
				}
			}
		}
		if maxY < 0 {
			t.Fatalf("no bright chevron pixels found inside arrow %+v", rect)
		}
		iconCenter := float32(minY+maxY+1) / 2
		btnCenter := rect.Y + rect.H/2
		if math.Abs(float64(iconCenter-btnCenter)) > 2 {
			t.Errorf("chevron ink center y=%.1f, button center y=%.1f (rect %+v)", iconCenter, btnCenter, rect)
		}
	}

	// 指针移到右侧箭头按钮上：hover 仍属于画布，两个箭头都不应消失；
	// 按钮自身的悬停色通过 Transition 过渡。
	r, ok := tt.Find("画布下一张")
	if !ok {
		t.Fatal("canvas next arrow should be visible before moving onto it")
	}
	tt.MoveTo(r.Center())
	tt.Frame()
	if !c.CanvasHovered.Peek() {
		t.Fatal("hovering an arrow button should keep CanvasHovered true")
	}
	if !tt.Animating() {
		t.Error("hovering the arrow button should animate its color transition")
	}
	if _, ok := tt.Find("画布上一张"); !ok {
		t.Fatalf("canvas prev arrow should stay visible over next arrow, texts=%q", tt.Texts())
	}
	if _, ok := tt.Find("画布下一张"); !ok {
		t.Fatalf("canvas next arrow should stay visible under the pointer, texts=%q", tt.Texts())
	}
	tt.Advance(200 * time.Millisecond)

	// 移到画布外的标题栏：两个箭头先淡出，动画结束后节点移除，不再可见/可点。
	tt.MoveTo(ui.Point{X: 400, Y: 10})
	tt.Frame()
	if c.CanvasHovered.Peek() {
		t.Fatal("moving out of the canvas should clear CanvasHovered")
	}
	if !tt.Animating() {
		t.Error("hiding nav arrows after leaving canvas should animate an exit")
	}
	tt.Advance(250 * time.Millisecond)
	if _, ok := tt.Find("画布上一张"); ok {
		t.Fatalf("canvas prev arrow should hide after leaving canvas, texts=%q", tt.Texts())
	}
	if _, ok := tt.Find("画布下一张"); ok {
		t.Fatalf("canvas next arrow should hide after leaving canvas, texts=%q", tt.Texts())
	}
}

// 点击箭头应翻页，且不能把点击传给画布（不启动拖动、不改变缩放/偏移）。
func TestNavArrowsClickStepsWithoutCanvasDrag(t *testing.T) {
	a, b, cPath := navTestPNGs(t)
	c, tt := newNavArrowTestController(t, a, b, cPath)

	tt.MoveTo(ui.Point{X: 400, Y: 250})
	tt.Frame()
	if _, ok := tt.Find("画布下一张"); !ok {
		t.Fatalf("canvas next arrow should show on hover, texts=%q", tt.Texts())
	}
	before := c.State.Peek()

	if err := tt.Click("画布下一张"); err != nil {
		t.Fatal(err)
	}
	if c.Coll.Index != 1 {
		t.Fatalf("index after clicking canvas next = %d, want 1", c.Coll.Index)
	}
	if c.dragKind != "" || c.moved != 0 {
		t.Fatalf("clicking canvas next must not start a canvas drag: kind=%q moved=%v", c.dragKind, c.moved)
	}
	if st := c.State.Peek(); st.Mode != before.Mode || st.OffsetX != before.OffsetX || st.OffsetY != before.OffsetY {
		t.Errorf("clicking canvas next changed view state: before=%+v after=%+v", before, st)
	}
	// 点击后指针仍在箭头按钮上，箭头保持可见、可继续点。
	if !c.CanvasHovered.Peek() {
		t.Fatal("arrow click should keep CanvasHovered true")
	}
	if _, ok := tt.Find("画布上一张"); !ok {
		t.Fatalf("canvas prev arrow should remain visible after click, texts=%q", tt.Texts())
	}

	if err := tt.Click("画布上一张"); err != nil {
		t.Fatal(err)
	}
	if c.Coll.Index != 0 {
		t.Fatalf("index after clicking canvas prev = %d, want 0", c.Coll.Index)
	}
	if c.dragKind != "" || c.moved != 0 {
		t.Fatalf("clicking canvas prev must not start a canvas drag: kind=%q moved=%v", c.dragKind, c.moved)
	}
	if st := c.State.Peek(); st.Mode != before.Mode || st.OffsetX != before.OffsetX || st.OffsetY != before.OffsetY {
		t.Errorf("clicking canvas prev changed view state: before=%+v after=%+v", before, st)
	}
}

// 箭头容器 PassThrough：箭头显示时，画布中间按下仍由画布接住拖动。
func TestNavArrowsLayerPassesPointerToCanvas(t *testing.T) {
	a, b, cPath := navTestPNGs(t)
	c, tt := newNavArrowTestController(t, a, b, cPath)

	tt.MoveTo(ui.Point{X: 400, Y: 250})
	tt.Frame()
	if _, ok := tt.Find("画布下一张"); !ok {
		t.Fatalf("canvas next arrow should show on hover, texts=%q", tt.Texts())
	}
	tt.PressButton(ui.Point{X: 400, Y: 250}, 0, 1)
	if c.dragKind != "pan" {
		t.Fatalf("pressing canvas center should start pan, kind=%q", c.dragKind)
	}
	tt.ReleaseButton(ui.Point{X: 400, Y: 250}, 0)
	if c.dragKind != "" {
		t.Fatalf("releasing canvas center should end pan, kind=%q", c.dragKind)
	}
}

// 只含一张图的目录：hover 画布也不显示画布翻页箭头。
func TestNavArrowsHiddenForSingleFile(t *testing.T) {
	dir := t.TempDir()
	a := writeNamedPNG(t, dir, "only.png", 16, 16, color.RGBA{255, 0, 0, 255})
	c, tt := newNavArrowTestController(t, a)

	tt.MoveTo(ui.Point{X: 400, Y: 250})
	tt.Frame()
	if !c.CanvasHovered.Peek() {
		t.Fatal("hovering the canvas should set CanvasHovered even for one file")
	}
	if len(c.Coll.Files) != 1 {
		t.Fatalf("collection files = %d, want 1", len(c.Coll.Files))
	}
	if _, ok := tt.Find("画布下一张"); ok {
		t.Fatalf("canvas next arrow should be hidden for a single file, texts=%q", tt.Texts())
	}
	if _, ok := tt.Find("画布上一张"); ok {
		t.Fatalf("canvas prev arrow should be hidden for a single file, texts=%q", tt.Texts())
	}
}
