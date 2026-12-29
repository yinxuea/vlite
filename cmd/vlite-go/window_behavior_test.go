package main

import "testing"

type fakeShellWindow struct {
	minimized bool
	visible   bool
	restored  int
	shown     int
	focused   int
}

func (f *fakeShellWindow) IsMinimized() bool { return f.minimized }
func (f *fakeShellWindow) Restore()          { f.restored++; f.minimized = false }
func (f *fakeShellWindow) Show()             { f.shown++; f.visible = true }
func (f *fakeShellWindow) Focus()            { f.focused++ }

func TestActivateShellWindow(t *testing.T) {
	cases := []struct {
		name         string
		minimized    bool
		visible      bool
		wantRestored int
		wantShown    int
		wantFocused  int
	}{
		{"最小化的窗口先 Restore 再 Show/Focus", true, true, 1, 1, 1},
		{"隐藏在托盘的窗口直接 Show/Focus", false, false, 0, 1, 1},
		{"普通窗口只置前，不重复 Restore", false, true, 0, 1, 1},
	}
	for _, tc := range cases {
		w := &fakeShellWindow{minimized: tc.minimized, visible: tc.visible}
		activateShellWindow(w)
		if w.restored != tc.wantRestored || w.shown != tc.wantShown || w.focused != tc.wantFocused {
			t.Errorf("%s: restored=%d shown=%d focused=%d, want %d/%d/%d",
				tc.name, w.restored, w.shown, w.focused, tc.wantRestored, tc.wantShown, tc.wantFocused)
		}
		if !w.visible || w.minimized {
			t.Errorf("%s: window should end up visible and not minimized", tc.name)
		}
	}
	// nil 保护：没有窗口时什么也不做。
	activateShellWindow(nil)
}

func TestShellNeedsActivation(t *testing.T) {
	cases := []struct {
		minimized, visible bool
		want               bool
	}{
		{true, true, true},   // 最小化（仍算 visible）
		{true, false, true},  // 最小化且隐藏
		{false, false, true}, // 隐藏到托盘
		{false, true, false}, // 已经显示且未最小化：不打扰
	}
	for _, c := range cases {
		if got := shellNeedsActivation(c.minimized, c.visible); got != c.want {
			t.Errorf("shellNeedsActivation(minimized=%v, visible=%v) = %v, want %v", c.minimized, c.visible, got, c.want)
		}
	}
}
