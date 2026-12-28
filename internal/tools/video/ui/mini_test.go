package ui

import (
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
)

// fakeWindow 用纯内存模拟 MyGo Window 的几何、最小尺寸与置顶，验证小窗切换的回调序列。
type fakeWindow struct {
	x, y, w, h int
	onTop      bool
	minW, minH int
	sets       []MiniGeometry
	miniFlags  []bool
}

func (f *fakeWindow) get() (int, int, int, int, bool) {
	return f.x, f.y, f.w, f.h, f.onTop
}

func (f *fakeWindow) set(x, y, w, h int, onTop, mini bool) {
	if mini {
		f.minW, f.minH = MiniMinWidth, MiniMinHeight
	}
	// 模拟平台的最小尺寸约束：未先放宽下限则 360×240 会被夹回 560×360。
	if w < f.minW {
		w = f.minW
	}
	if h < f.minH {
		h = f.minH
	}
	f.x, f.y, f.w, f.h = x, y, w, h
	f.onTop = onTop
	if !mini {
		f.minW, f.minH = int(domain.MinWidth), int(domain.MinHeight)
	}
	f.sets = append(f.sets, MiniGeometry{X: x, Y: y, W: w, H: h, OnTop: onTop})
	f.miniFlags = append(f.miniFlags, mini)
}

// newMiniTestController 造一个带窗口 IO 回调的无窗口控制器。
func newMiniTestController(t *testing.T) (*Controller, *fakeWindow, *ui.Tester) {
	t.Helper()
	c := newViewTestController()
	c.Keys = domain.NewKeyMap(nil)
	c.prefs = domain.DefaultPrefs()
	c.siblings = []string{`D:\vids\a.mp4`, `D:\vids\b.mp4`}
	c.Path = `D:\vids\b.mp4`
	c.playlistOn.Set(true)
	win := &fakeWindow{
		x: 120, y: 80, w: 960, h: 600,
		minW: int(domain.MinWidth), minH: int(domain.MinHeight),
	}
	c.SetOnTopCallback(func(on bool) { win.onTop = on })
	c.SetWindowIO(win.get, win.set)
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	return c, win, tt
}

// TestMiniShortcutAndMenuDefs 验证 Ctrl+M 定义、菜单位置、提示与动态文案。
func TestMiniShortcutAndMenuDefs(t *testing.T) {
	var def *domain.ShortcutDef
	for i := range domain.Shortcuts {
		if domain.Shortcuts[i].Action == "toggle-mini" {
			def = &domain.Shortcuts[i]
			break
		}
	}
	if def == nil || def.Keys != "ctrl+m" || def.Label != "迷你模式（小窗置顶）" {
		t.Fatalf("toggle-mini shortcut = %+v", def)
	}
	if keys := domain.NewKeyMap(nil).KeysWith("toggle-mini"); keys != "ctrl+m" {
		t.Errorf("keymap = %q, want ctrl+m", keys)
	}

	items := domain.MenuItems()
	idx := -1
	for i, it := range items {
		if it.Action == domain.MenuMini {
			idx = i
			break
		}
	}
	if idx < 1 || items[idx].Hint != "Ctrl+M" || items[idx-1].Action != domain.MenuOnTop {
		t.Fatalf("MenuMini entry not next to MenuOnTop with Ctrl+M hint: %+v", items)
	}
	if got := domain.MenuLabel(domain.MenuMini, false, false, false, false, false); got != "迷你模式" {
		t.Errorf("off label = %q, want 迷你模式", got)
	}
	if got := domain.MenuLabel(domain.MenuMini, false, false, false, false, false, false); got != "迷你模式" {
		t.Errorf("explicit off label = %q, want 迷你模式", got)
	}
	if got := domain.MenuLabel(domain.MenuMini, false, false, false, false, true, true); got != "退出迷你模式" {
		t.Errorf("on label = %q, want 退出迷你模式", got)
	}
}

// TestMiniCtrlMSavesAndRestoresGeometry 验证 Ctrl+M 进入/退出：保存与恢复几何、
// 小窗尺寸与置顶、侧栏折叠与恢复、控件条常驻、OSD 文案，且不持久化到偏好。
func TestMiniCtrlMSavesAndRestoresGeometry(t *testing.T) {
	c, win, tt := newMiniTestController(t)
	wantSaved := MiniGeometry{X: 120, Y: 80, W: 960, H: 600, OnTop: false}

	tt.Key(ui.Ctrl, ui.KeyM)
	if !c.Mini() || !c.OnTop() || !win.onTop {
		t.Fatalf("enter mini: mini=%v onTop=%v win.onTop=%v", c.Mini(), c.OnTop(), win.onTop)
	}
	if got := c.SavedGeometry(); got != wantSaved {
		t.Errorf("saved geometry = %+v, want %+v", got, wantSaved)
	}
	if win.w != MiniWidth || win.h != MiniHeight || win.x != 120 || win.y != 80 {
		t.Errorf("mini window = %d,%d %dx%d, want 120,80 %dx%d",
			win.x, win.y, win.w, win.h, MiniWidth, MiniHeight)
	}
	if win.minW != MiniMinWidth || win.minH != MiniMinHeight {
		t.Errorf("mini min size = %dx%d, want %dx%d", win.minW, win.minH, MiniMinWidth, MiniMinHeight)
	}
	if len(win.sets) != 1 || win.sets[0] != (MiniGeometry{X: 120, Y: 80, W: MiniWidth, H: MiniHeight, OnTop: true}) {
		t.Errorf("enter set calls = %+v", win.sets)
	}
	if c.playlistOn.Get() || c.osd.Peek() != "已切换迷你模式" {
		t.Errorf("enter state: playlist=%v osd=%q", c.playlistOn.Get(), c.osd.Peek())
	}
	if !c.overlayVisible() {
		t.Error("mini mode must keep controls visible")
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if r, ok := tt.Find("播放列表侧栏"); !ok || r.W != 0 {
		t.Errorf("playlist sidebar should fold in mini mode: %v (%v)", r, ok)
	}
	if _, ok := tt.Find("音量轨道"); ok {
		t.Error("volume slider should give way to seek bar in mini mode")
	}
	c.autoHide.Hide()
	c.controlsOn.Set(c.autoHide.Visible())
	if !c.overlayVisible() {
		t.Error("mini mode must override autohide")
	}

	tt.Key(ui.Ctrl, ui.KeyM)
	if c.Mini() || c.OnTop() || win.onTop {
		t.Fatalf("exit mini: mini=%v onTop=%v win.onTop=%v", c.Mini(), c.OnTop(), win.onTop)
	}
	if win.x != 120 || win.y != 80 || win.w != 960 || win.h != 600 {
		t.Errorf("restored window = %d,%d %dx%d, want 120,80 960x600", win.x, win.y, win.w, win.h)
	}
	if win.minW != int(domain.MinWidth) || win.minH != int(domain.MinHeight) {
		t.Errorf("restored min size = %dx%d", win.minW, win.minH)
	}
	if len(win.sets) != 2 || win.sets[1] != wantSaved || win.miniFlags[1] {
		t.Errorf("exit set calls = %+v flags = %v", win.sets, win.miniFlags)
	}
	if !c.playlistOn.Get() || c.osd.Peek() != "已退出迷你模式" {
		t.Errorf("exit state: playlist=%v osd=%q", c.playlistOn.Get(), c.osd.Peek())
	}
	if !reflect.DeepEqual(c.prefs, domain.DefaultPrefs()) {
		t.Errorf("mini mode must not persist into prefs: %+v", c.prefs)
	}
	tt.Frame()
	if !tt.HasText("a.mp4") {
		t.Errorf("playlist sidebar should reappear after exit: %v", tt.Texts())
	}
}

// TestMiniRestoresOriginalOnTopAfterToggle 验证迷你期间置顶开关不打架：
// 退出时精确恢复进入前的置顶状态。
func TestMiniRestoresOriginalOnTopAfterToggle(t *testing.T) {
	c, win, tt := newMiniTestController(t)
	win.onTop = true
	c.onTop = true

	tt.Key(ui.Ctrl, ui.KeyM)
	if !c.Mini() || c.SavedGeometry().OnTop != true {
		t.Fatalf("enter mini saved onTop = %+v", c.SavedGeometry())
	}
	// 迷你中按 T 取消置顶，再退出应恢复进入前的置顶。
	tt.Key(0, ui.KeyT)
	if c.OnTop() || win.onTop {
		t.Fatalf("T inside mini should turn onTop off: c=%v win=%v", c.OnTop(), win.onTop)
	}
	tt.Key(ui.Ctrl, ui.KeyM)
	if c.Mini() || !c.OnTop() || !win.onTop {
		t.Errorf("exit mini should restore onTop: mini=%v c=%v win=%v", c.Mini(), c.OnTop(), win.onTop)
	}
	if win.w != 960 || win.h != 600 {
		t.Errorf("geometry not restored: %dx%d", win.w, win.h)
	}
}

// TestMiniMenusToggle 验证右键菜单、⋯ 溢出菜单与 runMenu 的迷你入口。
func TestMiniMenusToggle(t *testing.T) {
	c, win, tt := newMiniTestController(t)

	tt.RightClickAt(ui.Point{X: 300, Y: 250})
	if err := tt.ChooseMenuItem("迷你模式"); err != nil {
		t.Fatalf("choose context mini item: %v", err)
	}
	if !c.Mini() || win.w != MiniWidth || win.h != MiniHeight {
		t.Fatalf("context menu did not enter mini: mini=%v %dx%d", c.Mini(), win.w, win.h)
	}

	// 迷你中侧栏快捷键不能把侧栏重新展开。
	c.dispatch("toggle-playlist")
	if c.playlistOn.Get() {
		t.Error("playlist must stay folded while mini")
	}

	tt.Frame()
	if err := tt.Click("更多"); err != nil {
		t.Fatalf("click more: %v", err)
	}
	if !tt.HasText("退出迷你模式") || !tt.HasText("Ctrl+M") {
		t.Errorf("overflow menu missing mini item: %v", tt.Texts())
	}
	if err := tt.Click("退出迷你模式"); err != nil {
		t.Fatalf("click overflow mini item: %v", err)
	}
	if c.Mini() || win.w != 960 || win.h != 600 {
		t.Errorf("overflow menu did not exit mini: mini=%v %dx%d", c.Mini(), win.w, win.h)
	}

	// 右键菜单在迷你态显示「退出迷你模式」，与 runMenu 共用同一分发路径。
	c.runMenu(domain.MenuMini)
	if !c.Mini() {
		t.Fatal("runMenu(MenuMini) should enter mini")
	}
	tt.Frame()
	tt.RightClickAt(ui.Point{X: 300, Y: 250})
	if err := tt.ChooseMenuItem("退出迷你模式"); err != nil {
		t.Fatalf("choose context exit-mini item: %v", err)
	}
	if c.Mini() {
		t.Error("context menu did not exit mini")
	}
}

// TestMiniAutoHideTickKeepsControls 验证心跳 Tick 在迷你模式下永不隐藏控件条。
func TestMiniAutoHideTickKeepsControls(t *testing.T) {
	c, _, _ := newMiniTestController(t)
	c.autoHide = domain.NewAutoHide(time.Now())
	c.dispatch("toggle-mini")
	if c.autoHide.Tick(time.Now().Add(10*domain.AutoHideDelay), c.overlayVisible(), true) || !c.overlayVisible() {
		t.Error("mini mode must keep overlay visible after autohide delay")
	}
}
