package viewerui

import (
	"fmt"
	"image/color"
	"math"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// 缩略图条悬停时滚轮横向滚动，到边界退回翻页；当前图切换时重新居中。
func TestStripScrollAndHoverWheel(t *testing.T) {
	dir := t.TempDir()
	files := make([]string, 12)
	for i := range files {
		c := color.RGBA{uint8(i * 20), 100, 200, 255}
		files[i] = writeNamedPNG(t, dir, filepath.Base(filepath.Join(dir, "img"+string(rune('a'+i))+".png")), 8, 8, c)
	}
	loaded, err := LoadForDisplay(files[0], 800, 600)
	if err != nil {
		t.Fatal(err)
	}
	c := NewController(loaded.State, nil, files[0], domain.NewKeyMap(nil))
	q := &roiTestQueue{}
	c.SetPostUpdate(q.post)
	t.Cleanup(c.Dispose)
	c.LoadDecoded(files[0], loaded)
	tt := ui.NewTester(c.View(), 800, 600)
	tt.Frame()

	// 悬停缩略图条区域：stripView 在画布区下方（标题栏32 + 画布452 + 手柄8 = 492 起）。
	const stripY = float32(520)
	tt.MoveTo(ui.Point{X: 400, Y: stripY})
	tt.Frame()
	if !c.StripHovered.Peek() {
		t.Fatal("strip hover should be true while pointer is over strip")
	}
	startX := c.StripScroll.X()
	if startX <= 0 {
		t.Fatalf("initial strip scroll X = %v, want > 0 (current centered)", startX)
	}

	// 向下滚（dy>0）应向右滚内容，X 变大；不翻页。
	idxBefore := c.Coll.Index
	tt.Scroll(ui.Point{X: 400, Y: stripY}, 0, 30)
	tt.Frame()
	if c.Coll.Index != idxBefore {
		t.Errorf("strip scroll should not flip page, index=%d", c.Coll.Index)
	}
	if c.StripScroll.X() <= startX {
		t.Errorf("strip scroll X after dy=30 = %v, want > %v", c.StripScroll.X(), startX)
	}

	// 向上滚（dy<0）滚回较前位置，再继续向上应退回上一张/下一张翻页。
	tt.Scroll(ui.Point{X: 400, Y: stripY}, 0, -1000)
	tt.Frame()
	if c.StripScroll.X() != 0 {
		t.Fatalf("strip scroll should clamp at start, X=%v", c.StripScroll.X())
	}
	tt.Scroll(ui.Point{X: 400, Y: stripY}, 0, -60)
	tt.Frame()
	if c.Coll.Index == idxBefore {
		t.Errorf("wheel at strip boundary should fall back to page navigation, index=%d", c.Coll.Index)
	}
}

// 切下一张时当前缩略图留在视口正中，不能整条向右推；切上一张反向。
func TestStripScrollsLeftOnNextImage(t *testing.T) {
	dir := t.TempDir()
	files := make([]string, 30)
	for i := range files {
		files[i] = writeNamedPNG(t, dir, fmt.Sprintf("img%02d.png", i), 8, 8, color.RGBA{uint8(i * 8), 100, 200, 255})
	}
	loaded, err := LoadForDisplay(files[8], 800, 600)
	if err != nil {
		t.Fatal(err)
	}
	c := NewController(loaded.State, nil, files[8], domain.NewKeyMap(nil))
	q := &roiTestQueue{}
	c.SetPostUpdate(q.post)
	t.Cleanup(c.Dispose)
	c.Coll = domain.Collection{Dir: dir, Files: files, Index: 8}
	c.LoadDecoded(files[8], loaded)
	tt := ui.NewTester(c.View(), 800, 600)
	tt.Frame()

	centerOf := func() float32 {
		r, ok := tt.Find(fmt.Sprintf("img%02d.png", c.Coll.Index))
		if !ok {
			t.Fatalf("current thumb %d not visible, texts=%q", c.Coll.Index, tt.Texts())
		}
		return r.X + r.W/2
	}
	first, second := centerOf(), c.StripScroll.X()
	if math.Abs(float64(first-400)) > 6 {
		t.Fatalf("initial current thumb center = %v, want canvas center 400", first)
	}
	for range 4 {
		c.Step(1)
		tt.Frame()
	}
	if got := centerOf(); math.Abs(float64(got-400)) > 6 {
		t.Errorf("after 4 next steps current thumb center = %v, want 400", got)
	}
	// 视觉方向：切下一张时共同缩略图应向左移动（新图从右侧进入），不能向右推。
	anchor := c.Coll.Index - 4
	anchorBefore, ok := tt.Find(fmt.Sprintf("img%02d.png", anchor))
	if !ok {
		t.Fatalf("anchor thumb %d not visible", anchor)
	}
	c.Step(1)
	tt.Frame()
	anchorAfter, ok := tt.Find(fmt.Sprintf("img%02d.png", anchor))
	if ok && anchorAfter.X >= anchorBefore.X {
		t.Errorf("next image should move shared thumbs left, got %v -> %v", anchorBefore.X, anchorAfter.X)
	}
	for range 3 {
		c.Step(-1)
		tt.Frame()
	}
	if got := centerOf(); math.Abs(float64(got-400)) > 6 {
		t.Errorf("after 4 prev steps current thumb center = %v, want 400", got)
	}
	_ = second
}

func TestStripCentersCurrentOnSwitch(t *testing.T) {
	dir := t.TempDir()
	files := make([]string, 12)
	for i := range files {
		files[i] = writeNamedPNG(t, dir, "img"+string(rune('a'+i))+".png", 8, 8, color.RGBA{uint8(i * 20), 100, 200, 255})
	}
	loaded, err := LoadForDisplay(files[0], 800, 600)
	if err != nil {
		t.Fatal(err)
	}
	c := NewController(loaded.State, nil, files[0], domain.NewKeyMap(nil))
	q := &roiTestQueue{}
	c.SetPostUpdate(q.post)
	t.Cleanup(c.Dispose)
	c.LoadDecoded(files[0], loaded)
	tt := ui.NewTester(c.View(), 800, 600)
	tt.Frame()
	if c.stripCenteredIndex != 0 {
		t.Fatalf("stripCenteredIndex = %d, want 0", c.stripCenteredIndex)
	}
	c.Step(5)
	tt.Frame()
	if c.stripCenteredIndex != 5 {
		t.Errorf("stripCenteredIndex after Step(5) = %d, want 5", c.stripCenteredIndex)
	}
	waitROI(t, q, func() bool { return c.Coll.Index == 5 && c.rgba != nil })
	tt.Frame()
	if c.stripCenteredIndex != 5 {
		t.Errorf("stripCenteredIndex after decode = %d, want 5", c.stripCenteredIndex)
	}
}
