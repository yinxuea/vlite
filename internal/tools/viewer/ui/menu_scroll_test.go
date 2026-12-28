package viewerui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// 矮窗口下菜单高度按窗口夹取，滚动后底部条目（如「关闭窗口」）可点。
func TestMenuScrollsInShortWindow(t *testing.T) {
	c := NewControllerForTest(200, 100)
	t.Cleanup(c.Dispose)
	ctx := domain.MenuContext{HasFile: true, MultiFile: true, Keys: domain.NewKeyMap(nil)}
	items := domain.BuildMenu(ctx, false)
	fullH := domain.MenuHeight(items, 800)
	maxH := domain.MenuMaxHeight(260)
	fitH := domain.MenuFittedHeight(items, 800, 260)
	if fullH <= maxH {
		t.Fatalf("menu should overflow 260px window: full=%v max=%v", fullH, maxH)
	}
	if fitH != maxH {
		t.Errorf("fitted height = %v, want %v", fitH, maxH)
	}

	// 在 800×260 窗口打开菜单，滚动到末尾后点击底部「关闭窗口」。
	tt := ui.NewTester(c.View(), 800, 260)
	tt.Frame()
	c.MenuOn.Set(true)
	tt.Frame()
	if _, ok := tt.Find("关闭窗口"); !ok {
		t.Fatalf("menu should be open, texts=%q", tt.Texts())
	}
	x, y := domain.MenuPlace(100, 100, domain.MenuWidth(800), fitH, 800, 260)
	tt.Scroll(ui.Point{X: float32(x + 100), Y: float32(y + 40)}, 0, 1000)
	tt.Frame()
	if err := tt.Click("关闭窗口"); err != nil {
		t.Fatalf("bottom menu item should be reachable after scroll: %v", err)
	}
	if c.MenuOn.Peek() {
		t.Error("menu should close after clicking an item")
	}
}

func TestMenuMaxHeightFloor(t *testing.T) {
	if got := domain.MenuMaxHeight(60); got != 120 {
		t.Errorf("MenuMaxHeight(60) = %v, want 120", got)
	}
	if got := domain.MenuMaxHeight(300); got != 284 {
		t.Errorf("MenuMaxHeight(300) = %v, want 284", got)
	}
}
