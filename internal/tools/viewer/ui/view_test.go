package viewerui

import (
	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 图片放大/平移溢出画布时，取样源矩形必须落在位图范围内，
// 这样 Draw 只画可见部分，不会溢出元素框盖住标题栏。
func TestVisibleSourceRectClampsToBitmap(t *testing.T) {
	// 画布 (0,0,100,100)，整图放大后占 (-50,-50,200,200)。
	box := ui.Rect{X: -50, Y: -50, W: 200, H: 200}
	canvas := ui.Rect{X: 0, Y: 0, W: 100, H: 100}
	visible := box.Intersect(canvas)
	if visible != (ui.Rect{X: 0, Y: 0, W: 100, H: 100}) {
		t.Fatalf("visible = %+v", visible)
	}
	src := visibleSourceRect(box, visible, 50, 50) // 位图 50x50
	if src.X < 0 || src.Y < 0 || src.X+src.W > 50 || src.Y+src.H > 50 {
		t.Errorf("source rect %+v out of 50x50 bitmap", src)
	}
	// 可见区 (0..100) 对应源图 (12.5..37.5)。
	if diff := src.X - 12.5; diff > 0.01 || diff < -0.01 {
		t.Errorf("src.X = %v, want 12.5", src.X)
	}
	if diff := src.Y - 12.5; diff > 0.01 || diff < -0.01 {
		t.Errorf("src.Y = %v, want 12.5", src.Y)
	}
}

// 关键验证：MyGo 的视图能无窗口跑起来（对应评估里"UI 行为可用 ui.NewTester 验证"）。
func TestViewRunsHeadless(t *testing.T) {
	a := NewAppStateForTest(200, 100) // 小图适应窗口不放大（Rust f4）→ 100%
	tt := ui.NewTester(View(a), 800, 600)
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read outside bindings at %v", u)
	}
	if !tt.HasText("zoom 100%") {
		t.Errorf("texts %q, want zoom 100%%", tt.Texts())
	}
}

// 点击 Fit / Zoom In / Zoom Out 应改缩放文本，证明 Signal 绑定在测试中真的生效。
func TestViewButtonsUpdateZoom(t *testing.T) {
	a := NewAppStateForTest(200, 100)
	tt := ui.NewTester(View(a), 800, 600)

	// Zoom In: 100% * 1.25 = 125%
	if err := tt.Click("Zoom In"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("zoom 125%") {
		t.Errorf("after Zoom In texts %q, want zoom 125%%", tt.Texts())
	}

	// Zoom Out: 125% * 0.8 = 100%
	if err := tt.Click("Zoom Out"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("zoom 100%") {
		t.Errorf("after Zoom Out texts %q, want zoom 100%%", tt.Texts())
	}

	// 手动放大后 Fit 应回到 100%
	a.State.Update(func(v domain.ViewState) domain.ViewState { v.Factor = 8; v.Resolve(); return v })
	a.ZoomLbl.Set("800%")
	if err := tt.Click("Fit"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("zoom 100%") {
		t.Errorf("after Fit texts %q, want zoom 100%%", tt.Texts())
	}
}

// 取色标签在无 RGBA 存储时给出明确提示，不静默空白。
func TestPickLabelWithoutImage(t *testing.T) {
	a := NewAppStateForTest(200, 100)
	tt := ui.NewTester(View(a), 800, 600)
	a.sampleAt(400, 300)
	texts := tt.Texts()
	joined := strings.Join(texts, " | ")
	if !strings.Contains(joined, "取色不可用") {
		t.Errorf("pick label should warn, texts=%s", joined)
	}
}
