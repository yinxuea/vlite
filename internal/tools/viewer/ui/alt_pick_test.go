package viewerui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// 首次开窗（画布未获得焦点）按 Alt 也应立刻进入/退出取色模式。
// Windows 上裸 Alt 走系统键，OnKey 收不到，必须由窗口级修饰键变化驱动。
func TestAltPickWorksBeforeCanvasFocus(t *testing.T) {
	c := NewControllerForTest(200, 100)
	t.Cleanup(c.Dispose)
	tt := ui.NewTester(c.View(), 800, 600)
	tt.Frame()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if e := tt.StaticEffects(); len(e) > 0 {
		t.Fatalf("static effects: %v", e)
	}
	if c.PickOn.Peek() {
		t.Fatal("pick mode should be off initially")
	}
	// 不点击画布、不给画布焦点，直接按 Alt。
	tt.HoldModifiers(ui.Alt)
	if !c.PickOn.Peek() {
		t.Fatal("Alt on a freshly opened window should turn pick mode on")
	}
	tt.HoldModifiers(0)
	if !c.PickOn.Peek() {
		t.Fatal("releasing Alt should keep pick mode active (toggle on press)")
	}
	// 再按一次 Alt 关闭取色。
	tt.HoldModifiers(ui.Alt)
	if c.PickOn.Peek() {
		t.Fatal("second Alt should turn pick mode off")
	}
	tt.HoldModifiers(0)
}

// 浮层打开时按 Alt 不应穿透触发取色模式。
func TestAltPickBlockedByOverlay(t *testing.T) {
	c := NewControllerForTest(200, 100)
	t.Cleanup(c.Dispose)
	tt := ui.NewTester(c.View(), 800, 600)
	tt.Frame()
	c.InfoOn.Set(true)
	tt.Frame()
	tt.HoldModifiers(ui.Alt)
	if c.PickOn.Peek() {
		t.Error("Alt should not toggle pick while an overlay is open")
	}
	tt.HoldModifiers(0)
}
