package ui

import (
	"reflect"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
)

// TestOnTopShortcutAndMenuLabels 验证 T 快捷键定义、右键菜单位置与动态文案。
func TestOnTopShortcutAndMenuLabels(t *testing.T) {
	var def *domain.ShortcutDef
	for i := range domain.Shortcuts {
		if domain.Shortcuts[i].Action == "toggle-on-top" {
			def = &domain.Shortcuts[i]
			break
		}
	}
	if def == nil || def.Keys != "t" || def.Label != "窗口置顶开关" {
		t.Fatalf("toggle-on-top shortcut = %+v", def)
	}
	if keys := domain.NewKeyMap(nil).KeysWith("toggle-on-top"); keys != "t" {
		t.Errorf("keymap = %q, want t", keys)
	}

	items := domain.MenuItems()
	idx := -1
	for i, it := range items {
		if it.Action == domain.MenuOnTop {
			idx = i
			break
		}
	}
	if idx < 1 || items[idx].Hint != "T" || items[idx-1].Action != domain.MenuFullscreen {
		t.Fatalf("MenuOnTop entry not next to fullscreen with T hint: %+v", items)
	}
	if got := domain.MenuLabel(domain.MenuOnTop, false, false, false, false, false); got != "置顶窗口" {
		t.Errorf("off label = %q, want 置顶窗口", got)
	}
	if got := domain.MenuLabel(domain.MenuOnTop, true, true, true, true, true); got != "取消置顶" {
		t.Errorf("on label = %q, want 取消置顶", got)
	}
}

// TestOnTopShortcutTogglesStateCallbackAndOSD 验证 T 键翻转状态、回调与 OSD，
// 且置顶不写入持久偏好。
func TestOnTopShortcutTogglesStateCallbackAndOSD(t *testing.T) {
	c := newViewTestController()
	c.Keys = domain.NewKeyMap(nil)
	c.prefs = domain.DefaultPrefs()
	var got []bool
	c.SetOnTopCallback(func(on bool) { got = append(got, on) })
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()

	tt.Key(0, ui.KeyT)
	if !c.OnTop() || !reflect.DeepEqual(got, []bool{true}) || c.osd.Peek() != "已置顶" {
		t.Fatalf("first T: onTop=%v callback=%v osd=%q", c.OnTop(), got, c.osd.Peek())
	}
	tt.Key(0, ui.KeyT)
	if c.OnTop() || !reflect.DeepEqual(got, []bool{true, false}) || c.osd.Peek() != "已取消置顶" {
		t.Fatalf("second T: onTop=%v callback=%v osd=%q", c.OnTop(), got, c.osd.Peek())
	}
	if !reflect.DeepEqual(c.prefs, domain.DefaultPrefs()) {
		t.Errorf("on-top must not persist into prefs: %+v", c.prefs)
	}
}

// TestOnTopMenusToggle 验证右键菜单与 ⋯ 溢出菜单的置顶项文案与点击行为。
func TestOnTopMenusToggle(t *testing.T) {
	c := newViewTestController()
	var got []bool
	c.SetOnTopCallback(func(on bool) { got = append(got, on) })
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()

	// 右键菜单：点击「置顶窗口」触发置顶。
	tt.RightClickAt(ui.Point{X: 300, Y: 250})
	if err := tt.ChooseMenuItem("置顶窗口"); err != nil {
		t.Fatalf("choose context menu item: %v", err)
	}
	if !c.OnTop() || c.osd.Peek() != "已置顶" {
		t.Errorf("context menu on-top: onTop=%v osd=%q", c.OnTop(), c.osd.Peek())
	}

	// ⋯ 溢出菜单：文案随状态变为「取消置顶」，点击后恢复。
	if err := tt.Click("更多"); err != nil {
		t.Fatalf("click more: %v", err)
	}
	if !tt.HasText("取消置顶") || !tt.HasText("T") {
		t.Errorf("overflow menu missing on-top item: %v", tt.Texts())
	}
	if err := tt.Click("取消置顶"); err != nil {
		t.Fatalf("click overflow on-top item: %v", err)
	}
	if c.OnTop() || c.osd.Peek() != "已取消置顶" {
		t.Errorf("overflow menu on-top: onTop=%v osd=%q", c.OnTop(), c.osd.Peek())
	}
	if !reflect.DeepEqual(got, []bool{true, false}) {
		t.Errorf("callback = %v, want [true false]", got)
	}

	// runMenu 与快捷键共用同一分发路径。
	c.runMenu(domain.MenuOnTop)
	if !c.OnTop() || !reflect.DeepEqual(got, []bool{true, false, true}) {
		t.Errorf("runMenu(MenuOnTop): onTop=%v callback=%v", c.OnTop(), got)
	}
}
