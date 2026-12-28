package shell

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/tools"
)

func TestChordFromShortcut(t *testing.T) {
	cases := []struct {
		ks   ui.KeyShortcut
		want string
	}{
		{ui.KeyShortcut{Mods: ui.Ctrl, Key: ui.KeyW}, "ctrl+w"},
		{ui.KeyShortcut{Mods: ui.Ctrl | ui.Shift, Key: ui.KeyK}, "ctrl+shift+k"},
		{ui.KeyShortcut{Key: ui.KeyF11}, "f11"},
		{ui.KeyShortcut{Mods: ui.Ctrl, Key: ui.KeyEqual}, "ctrl+="},
		{ui.KeyShortcut{Mods: ui.Alt, Key: ui.KeyMinus}, "alt+-"},
	}
	for _, c := range cases {
		if got := ChordFromShortcut(c.ks); got != c.want {
			t.Errorf("ChordFromShortcut(%+v) = %q, want %q", c.ks, got, c.want)
		}
	}
	if got := ChordFromShortcut(ui.KeyShortcut{}); got != "" {
		t.Errorf("empty shortcut = %q", got)
	}
}

func TestShortcutFromChord(t *testing.T) {
	for _, chord := range []string{"ctrl+w", "f11", "ctrl+=", "alt+-", "space"} {
		ks := ShortcutFromChord(chord)
		if ks.IsZero() {
			t.Errorf("ShortcutFromChord(%q) is zero", chord)
			continue
		}
		// 往返：解析后再转回应稳定（大小写归一）
		if got := ChordFromShortcut(ks); got != chord {
			t.Errorf("roundtrip %q -> %q", chord, got)
		}
	}
}

func TestChordFromKeyEvent(t *testing.T) {
	cases := []struct {
		e    ui.KeyEvent
		want string
	}{
		{ui.KeyEvent{Key: ui.KeyF}, "f"}, // 裸键（ShortcutRecorder 录不到，录制面板可录）
		{ui.KeyEvent{Key: ui.KeyLeft}, "left"},
		{ui.KeyEvent{Key: ui.KeyPageUp}, "pageup"},
		{ui.KeyEvent{Key: ui.KeyEqual}, "="},
		{ui.KeyEvent{Key: ui.KeySpace}, "space"},
		{ui.KeyEvent{Mods: ui.Ctrl, Key: ui.KeyK}, "ctrl+k"},
		{ui.KeyEvent{Mods: ui.Ctrl | ui.Shift, Key: ui.KeyK}, "ctrl+shift+k"},
		{ui.KeyEvent{Mods: ui.Alt, Key: ui.KeyF4}, "alt+f4"},
	}
	for _, c := range cases {
		if got := ChordFromKeyEvent(c.e); got != c.want {
			t.Errorf("ChordFromKeyEvent(%+v) = %q, want %q", c.e, got, c.want)
		}
	}
	if got := ChordFromKeyEvent(ui.KeyEvent{Key: ui.KeyUnknown}); got != "" {
		t.Errorf("unknown key = %q", got)
	}
}

func TestScopeKey(t *testing.T) {
	if got := ScopeKey("images", "next"); got != "images.next" {
		t.Errorf("ScopeKey = %q", got)
	}
}

// 表里每个动作都必须对应一个真实行为；页面切换槽位随导航顺序变化，
// 且键位表不会超出 9 页上限。
func TestHostShortcutsTable(t *testing.T) {
	reg := tools.BuiltinRegistry()
	defs := HostShortcuts(reg)
	pages := hostPages(reg)
	want := len(pages)
	if want > pageKeyCount {
		want = pageKeyCount
	}
	if len(defs) != want+len(hostStaticShortcuts) {
		t.Fatalf("HostShortcuts len = %d, want %d", len(defs), want+len(hostStaticShortcuts))
	}
	cfg := core.DefaultConfig()
	for i := 0; i < want; i++ {
		def := defs[i]
		if def.Action != hostPageActions[i] || def.Keys != hostPageKeys[i] || def.Label != PageLabel(pages[i], reg) {
			t.Errorf("page def %d = %+v", i, def)
		}
		if got, ok := HostActionFor(cfg, reg, hostPageKeys[i]); !ok || got.Kind != HostActionPage || got.Page != pages[i] {
			t.Errorf("HostActionFor(%q) = %+v, %v", hostPageKeys[i], got, ok)
		}
	}
	for _, def := range defs[want:] {
		_, ok := HostActionFor(cfg, reg, strings.Split(def.Keys, "|")[0])
		if !ok {
			t.Errorf("static action %q has no handler", def.Action)
		}
	}
	// 超出页面数的 Ctrl+N 不对应任何动作。
	if _, ok := HostActionFor(cfg, reg, "ctrl+9"); want < 9 && ok {
		t.Error("Ctrl+9 should not be bound when there are fewer than 9 pages")
	}
}

// 主窗口不抢单字母键，与 Rust 对齐（留给未来的搜索框/输入框）。
func TestHostDoesNotClaimBareLetters(t *testing.T) {
	cfg := core.DefaultConfig()
	reg := tools.BuiltinRegistry()
	for _, chord := range []string{"t", "p", "i", "j", "space", "h", "f"} {
		if got, ok := HostActionFor(cfg, reg, chord); ok {
			t.Errorf("host claimed bare key %q: %+v", chord, got)
		}
	}
}

// 覆盖只影响 host 作用域，改过的键立刻生效、旧键失效；images 的覆盖不串台。
func TestHostOverridesScoped(t *testing.T) {
	cfg := core.DefaultConfig()
	reg := tools.BuiltinRegistry()
	cfg.SetOverride(hostScope, "refresh", "ctrl+9")
	if got, ok := HostActionFor(cfg, reg, "ctrl+9"); !ok || got.Kind != HostActionRefresh {
		t.Errorf("ctrl+9 = %+v, %v, want refresh", got, ok)
	}
	if _, ok := HostActionFor(cfg, reg, "f5"); ok {
		t.Error("f5 should be unbound after overriding refresh")
	}
	other := core.DefaultConfig()
	other.SetOverride("images", "refresh", "ctrl+9")
	if _, ok := HostActionFor(other, reg, "ctrl+9"); ok {
		t.Error("images override must not affect host")
	}
}

// 冲突只在 host 作用域内算；绑回自己不算冲突。
func TestHostConflictIsScoped(t *testing.T) {
	cfg := core.DefaultConfig()
	reg := tools.BuiltinRegistry()
	if got := HostConflict(cfg, reg, "help", "f5"); got != "刷新文件关联状态" {
		t.Errorf("conflict = %q", got)
	}
	if got := HostConflict(cfg, reg, "refresh", "f5"); got != "" {
		t.Errorf("self binding should not conflict, got %q", got)
	}
}

// 录制流程：Esc 取消、冲突拒绝且不退出、成功落盘到 host.<action>。
func TestApplyHostCapture(t *testing.T) {
	cfg := core.DefaultConfig()
	reg := tools.BuiltinRegistry()
	if res := ApplyHostCapture(&cfg, reg, "help", "escape"); res.OK || res.Chord != "" {
		t.Errorf("escape capture = %+v", res)
	}
	if res := ApplyHostCapture(&cfg, reg, "help", "f5"); res.OK || res.Conflict == "" {
		t.Errorf("conflicting capture = %+v", res)
	}
	if got := cfg.ShortcutOverrides["host.help"]; got != "" {
		t.Errorf("conflict should not write config, got %q", got)
	}
	if res := ApplyHostCapture(&cfg, reg, "help", "f1"); !res.OK || res.Conflict != "" {
		t.Errorf("valid capture = %+v", res)
	}
	if got := cfg.ShortcutOverrides["host.help"]; got != "f1" {
		t.Errorf("override = %q, want f1", got)
	}
	if _, ok := HostActionFor(cfg, reg, "f1"); !ok {
		t.Error("f1 should still map after rebinding help to its default")
	}
}

// 窗口级按键归一化：Alt/AltGr 不参与 host 快捷键，Shift 不进规范串。
func TestChordFromKeys(t *testing.T) {
	cases := []struct {
		mods ui.Modifiers
		key  ui.Key
		want string
	}{
		{ui.Ctrl, ui.Key1, "ctrl+1"},
		{0, ui.KeyF5, "f5"},
		{0, ui.KeySpace, "space"},
		{ui.Shift, ui.Key1, "1"},
		{ui.Ctrl | ui.Alt, ui.Key1, ""}, // AltGr
		{ui.Alt, ui.KeyF4, ""},
	}
	for _, c := range cases {
		if got := ChordFromKeys(c.mods, c.key); got != c.want {
			t.Errorf("ChordFromKeys(%v, %v) = %q, want %q", c.mods, c.key, got, c.want)
		}
	}
}
