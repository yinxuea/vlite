package ui

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
)

// 书签快捷键定义无冲突，且 chordToKeys 覆盖全部默认键位（含 Shift+方向键）。
func TestBookmarkShortcutDefs(t *testing.T) {
	want := map[string]struct{ keys, label string }{
		"toggle-bookmark": {"k", "添加 / 移除时间书签"},
		"bookmark-prev":   {"shift+left", "跳转到上一个书签"},
		"bookmark-next":   {"shift+right", "跳转到下一个书签"},
	}
	seen := map[string]string{}
	for _, def := range domain.Shortcuts {
		for _, chord := range domain.SplitKeys(def.Keys) {
			if other, ok := seen[chord]; ok {
				t.Errorf("duplicate key %q: %s and %s", chord, other, def.Action)
			}
			seen[chord] = def.Action
			if _, _, ok := chordToKeys(chord); !ok {
				t.Errorf("chordToKeys(%q) failed for %s", chord, def.Action)
			}
		}
		if w, ok := want[def.Action]; ok {
			if def.Keys != w.keys || def.Label != w.label {
				t.Errorf("%s = %q/%q, want %q/%q", def.Action, def.Keys, def.Label, w.keys, w.label)
			}
		}
	}
	for chord, key := range map[string]ui.Key{"shift+left": ui.KeyLeft, "shift+right": ui.KeyRight} {
		mods, k, ok := chordToKeys(chord)
		if !ok || mods != ui.Shift || k != key {
			t.Errorf("chordToKeys(%q) = %v/%v/%v", chord, mods, k, ok)
		}
	}
}

// K 在 ±1 秒内切换书签，Shift+方向键跳转并回绕；即时落盘且刷新进度条刻度。
func TestBookmarkKeysJumpAndPersistence(t *testing.T) {
	c := newSubtitleOffsetTestController(t)
	c.bookmarkVer = ui.NewSignal(0)
	var saved []domain.VideoPrefs
	c.savePrefs = func(p domain.VideoPrefs) { saved = append(saved, p) }
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()

	// seekableTestDecoder 的 Seek 会让 Player.Position 停在目标时间。
	c.Player.Seek(10 * time.Second)
	tt.Key(0, ui.KeyK)
	if len(c.bookmarks) != 1 || c.bookmarks[0].Seconds != 10 || c.osd.Peek() != "已添加书签 0:10" {
		t.Fatalf("first K: marks=%+v osd=%q", c.bookmarks, c.osd.Peek())
	}
	if got := c.bookmarkVer.Peek(); got == 0 {
		t.Fatal("bookmark version did not bump")
	}
	if got := domain.BookmarkRatios(c.bookmarks, 100); len(got) != 1 || got[0] != 0.1 {
		t.Fatalf("bookmark ratios = %v, want [0.1]", got)
	}
	c.Player.Seek(30 * time.Second)
	tt.Key(0, ui.KeyK)
	c.Player.Seek(35 * time.Second)
	tt.Key(0, ui.KeyK) // 35 秒处再添加一个
	if len(c.bookmarks) != 3 {
		t.Fatalf("after three bookmarks: %+v", c.bookmarks)
	}
	// Shift+← 从 35 秒回到 30 秒，再按跳到 10 秒，再按回绕到 35 秒。
	// Tester 每帧会推进约 16ms，故位置断言允许 1 秒容差。
	near := func(want float64) bool { return math.Abs(c.Player.Position().Seconds()-want) < 1 }
	tt.Key(ui.Shift, ui.KeyLeft)
	if !near(30) || c.osd.Peek() != "跳转到书签 0:30" {
		t.Fatalf("prev 1: pos=%v osd=%q", c.Player.Position(), c.osd.Peek())
	}
	tt.Key(ui.Shift, ui.KeyLeft)
	if !near(10) {
		t.Fatalf("prev 2: pos=%v", c.Player.Position())
	}
	tt.Key(ui.Shift, ui.KeyLeft)
	if !near(35) {
		t.Fatalf("wrap prev: pos=%v", c.Player.Position())
	}
	tt.Key(ui.Shift, ui.KeyRight)
	if !near(10) {
		t.Fatalf("next wrap: pos=%v", c.Player.Position())
	}
	// 在当前书签 ±1 秒内再按 K 移除它。
	tt.Key(0, ui.KeyK)
	if len(c.bookmarks) != 2 || c.bookmarks[0].Seconds != 30 || c.osd.Peek() != "已移除书签 0:10" {
		t.Fatalf("remove near 10: marks=%+v osd=%q", c.bookmarks, c.osd.Peek())
	}
	if len(saved) == 0 || len(saved[len(saved)-1].BookmarksFor(c.Path)) != 2 {
		t.Fatalf("bookmarks not persisted: %+v", saved)
	}
	// 清空本片书签后刻度与偏好一并清空。
	c.dispatch("clear-bookmarks")
	if len(c.bookmarks) != 0 || len(domain.BookmarkRatios(c.bookmarks, 100)) != 0 || c.osd.Peek() != "已清空本片书签" {
		t.Fatalf("clear: marks=%+v osd=%q", c.bookmarks, c.osd.Peek())
	}
	if got := saved[len(saved)-1].BookmarksFor(c.Path); len(got) != 0 {
		t.Errorf("cleared bookmarks still persisted: %+v", got)
	}
}

// 右键菜单与 ⋯ 菜单包含书签动作，文案随当前位置是否已有书签变化。
func TestBookmarkMenus(t *testing.T) {
	c := newSubtitleOffsetTestController(t)
	c.bookmarkVer = ui.NewSignal(0)
	c.bookmarks = []domain.Bookmark{{Seconds: 12}}
	c.Player.Seek(12 * time.Second)
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()

	tt.RightClickAt(ui.Point{X: 300, Y: 250})
	if !contains(tt.Menu(), "时间书签") {
		t.Errorf("context menu missing 时间书签: %v", tt.Menu())
	}
	if err := tt.ChooseMenuItem("时间书签", "移除书签 0:12"); err != nil {
		t.Fatal(err)
	}
	if len(c.bookmarks) != 0 {
		t.Fatalf("menu remove bookmark: %+v", c.bookmarks)
	}
	tt.RightClickAt(ui.Point{X: 300, Y: 250})
	if err := tt.ChooseMenuItem("时间书签", "添加书签"); err != nil {
		t.Fatal(err)
	}
	if len(c.bookmarks) != 1 || c.bookmarks[0].Seconds < 11.9 || c.bookmarks[0].Seconds > 13 {
		t.Fatalf("menu add bookmark: %+v", c.bookmarks)
	}
	if err := tt.Click("更多"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("时间书签"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"上一个书签", "下一个书签", "清空本片书签"} {
		if !tt.HasText(want) {
			t.Errorf("overflow bookmark submenu missing %q: %v", want, tt.Texts())
		}
	}
	if err := tt.Click("清空本片书签"); err != nil {
		t.Fatal(err)
	}
	if len(c.bookmarks) != 0 {
		t.Errorf("overflow clear: %+v", c.bookmarks)
	}
}

// 无书签时跳转与清空给出可见提示，不 panic。
func TestBookmarkEmptyNotices(t *testing.T) {
	c := newSubtitleOffsetTestController(t)
	c.bookmarkVer = ui.NewSignal(0)
	c.dispatch("bookmark-next")
	if c.osd.Peek() != "当前视频没有时间书签" {
		t.Errorf("next OSD = %q", c.osd.Peek())
	}
	c.runMenu(domain.MenuClearBookmarks)
	if c.osd.Peek() != "当前视频没有时间书签" {
		t.Errorf("clear OSD = %q", c.osd.Peek())
	}
}
