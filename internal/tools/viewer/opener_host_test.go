package viewer

import (
	"errors"
	"testing"
)

type fakeViewerWin struct {
	shown, focused, restored int
	minimized                bool
}

func (f *fakeViewerWin) Show()             { f.shown++ }
func (f *fakeViewerWin) Focus()            { f.focused++ }
func (f *fakeViewerWin) Restore()          { f.restored++; f.minimized = false }
func (f *fakeViewerWin) IsMinimized() bool { return f.minimized }

type fakeViewerCtrl struct {
	opened []string
	err    error
}

func (f *fakeViewerCtrl) OpenPath(path string) error {
	f.opened = append(f.opened, path)
	return f.err
}

// 单窗口复用：没有窗口时返回 false 让调用方新开；
// 有多个窗口时复用最近使用（最近创建或最近聚焦）的那个，并置前（最小化先还原）。
func TestViewerHostOpenInExisting(t *testing.T) {
	h := &viewerHost{}
	if h.openInExisting("a.png") {
		t.Fatal("empty host should not report a reusable window")
	}

	win1, ctrl1 := &fakeViewerWin{}, &fakeViewerCtrl{}
	win2, ctrl2 := &fakeViewerWin{}, &fakeViewerCtrl{}
	s1 := h.add(win1, ctrl1)
	s2 := h.add(win2, ctrl2)

	if !h.openInExisting("b.png") {
		t.Fatal("host with live windows should reuse one")
	}
	if len(ctrl2.opened) != 1 || ctrl2.opened[0] != "b.png" {
		t.Errorf("newest window opened %v, want [b.png]", ctrl2.opened)
	}
	if len(ctrl1.opened) != 0 {
		t.Errorf("older window should not be touched: %v", ctrl1.opened)
	}
	if win2.shown != 1 || win2.focused != 1 {
		t.Errorf("reused window show/focus = %d/%d, want 1/1", win2.shown, win2.focused)
	}

	// 聚焦旧窗口后，它成为最近使用；后续打开应复用它而不是新建的第二个。
	h.touch(s1)
	win1.minimized = true
	if !h.openInExisting("c.png") {
		t.Fatal("should reuse most recently used window")
	}
	if len(ctrl1.opened) != 1 || ctrl1.opened[0] != "c.png" {
		t.Errorf("MRU window opened %v, want [c.png]", ctrl1.opened)
	}
	if win1.minimized || win1.restored != 1 || win1.focused != 1 {
		t.Errorf("minimized window should be restored and focused: minimized=%v restored=%d focused=%d",
			win1.minimized, win1.restored, win1.focused)
	}

	// 关闭后不再可复用；全部关闭后回落到新开窗口。
	h.remove(s1)
	if !h.openInExisting("d.png") || len(ctrl2.opened) != 2 {
		t.Errorf("after closing s1 should reuse remaining s2: opened=%v", ctrl2.opened)
	}
	h.remove(s2)
	if h.openInExisting("e.png") {
		t.Error("after closing all windows host should report no reusable window")
	}

	// 即便换图校验失败，也留在同一窗口（由控制器就地提示），不另开新窗。
	h3 := &viewerHost{}
	badWin, badCtrl := &fakeViewerWin{}, &fakeViewerCtrl{err: errors.New("bad image")}
	h3.add(badWin, badCtrl)
	if !h3.openInExisting("missing.png") {
		t.Error("failed OpenPath should still count as handled in reused window")
	}
	if badWin.focused != 1 || len(badCtrl.opened) != 1 {
		t.Errorf("failed reuse focus=%d opened=%v, want 1/[missing.png]", badWin.focused, badCtrl.opened)
	}
}
