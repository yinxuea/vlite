package domain

import "testing"

func TestKeyMapResolveDefaults(t *testing.T) {
	m := NewKeyMap(nil)
	cases := map[string]string{
		"ctrl+w":   "close",
		"f11":      "fullscreen",
		"left":     "prev",
		"pageup":   "prev",
		"pagedown": "next",
		"space":    "slideshow",
		"alt":      "pick",
		"=":        "zoom-in",
		"+":        "zoom-in",
		"CTRL+W":   "close",
	}
	for chord, want := range cases {
		if got := m.Resolve(chord); got != want {
			t.Errorf("Resolve(%q) = %q, want %q", chord, got, want)
		}
	}
	if got := m.Resolve("shift+z"); got != "" {
		t.Errorf("unknown chord resolved to %q", got)
	}
}

func TestKeyMapOverrides(t *testing.T) {
	m := NewKeyMap(map[string]string{
		"images.next": "j",
		"host.next":   "k", // 不同作用域，忽略
	})
	if got := m.Resolve("next-key-unused"); got != "" {
		t.Errorf("unexpected %q", got)
	}
	if got := m.Resolve("j"); got != "next" {
		t.Errorf("override next = %q, want next", got)
	}
	if got := m.Resolve("right"); got != "" {
		t.Errorf("old key right should be replaced, got %q", got)
	}
	if got := m.Resolve("k"); got != "" {
		t.Errorf("host scope must not leak: %q", got)
	}
}

func TestFirstKeyAndHint(t *testing.T) {
	m := NewKeyMap(nil)
	if got := m.FirstKey("prev"); got != "left" {
		t.Errorf("FirstKey(prev) = %q", got)
	}
	if got := m.KeysOf("prev"); got != "left / up / pageup" {
		t.Errorf("KeysOf(prev) = %q", got)
	}
}

func TestShortcutsUniqueAndNonEmpty(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range SHORTCUTS {
		if d.Action == "" || d.Keys == "" {
			t.Errorf("empty shortcut: %+v", d)
		}
		if seen[d.Action] {
			t.Errorf("duplicate action %q", d.Action)
		}
		seen[d.Action] = true
	}
	// 每个动作都要有对应的 Action 常量（由菜单/分发使用）。
	for _, a := range []Action{ActClose, ActEscape, ActPrev, ActNext, ActFirst, ActLast,
		ActToggleFit, ActFitWindow, ActActual, ActFitWidth, ActZoomIn, ActZoomOut,
		ActSlideshow, ActInfo, ActStrip, ActPathbar, ActFullscreen, ActCopyImage,
		ActPick, ActCopyColor, ActHelp} {
		if !seen[string(a)] {
			t.Errorf("action %q has no shortcut", a)
		}
	}
}
