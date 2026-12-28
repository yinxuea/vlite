package viewerui

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"

	"github.com/egoist/mygo/ui"
)

// 控制器接线回归：快捷键表→Shortcut→dispatch 必须真的驱动缩放/取色/信息面板。
// 用无窗口 Tester 发按键，证明这些纯逻辑不再是"孤儿代码"。
func TestControllerShortcutsDriveState(t *testing.T) {
	c := NewControllerForTest(200, 100) // 小图适应窗口不放大 → 100%
	tt := ui.NewTester(c.View(), 800, 600)

	// 放大：= 键（domain.SHORTCUTS 的 zoom-in）→ 125%（底栏档位直接显示百分比）
	tt.Key(0, ui.KeyEqual)
	if !tt.HasText("125%") {
		t.Errorf("after = key texts %q, want 125%%", tt.Texts())
	}

	// 原始大小：1 键 → 100%
	tt.Key(0, ui.Key1)
	if !tt.HasText("100%") {
		t.Errorf("after 1 key texts %q, want 100%%", tt.Texts())
	}

	// 信息面板：i 键打开。无文件路径时面板内容为空，故断言开关信号而非文本。
	tt.Key(0, ui.KeyI)
	if !c.InfoOn.Peek() {
		t.Error("i key should toggle info panel on")
	}
}

// 帮助面板：? 键（Shift+/）打开，展示快捷键表。
func TestControllerHelpShortcut(t *testing.T) {
	c := NewControllerForTest(200, 100)
	tt := ui.NewTester(c.View(), 800, 600)
	tt.Key(ui.Shift, ui.KeySlash)
	if !tt.HasText("上一张") || !tt.HasText("幻灯片播放 / 停止") {
		t.Errorf("help texts %q, want shortcut list", tt.Texts())
	}
}

// 集合导航：Step 靠 domain.Collection 翻页；无真实图片时 Load 失败也不改变游标以外状态。
func TestControllerStepUsesCollection(t *testing.T) {
	c := NewControllerForTest(200, 100)
	c.Coll = domain.Collection{Dir: "d", Files: []string{"a.png", "b.png", "c.png"}, Index: 0}
	if got := c.Coll.Position(); got != "1 / 3" {
		t.Fatalf("position = %q", got)
	}
	if !c.Coll.Move(1, false) || c.Coll.Index != 1 {
		t.Error("Move(1) failed")
	}
	if !c.Coll.Move(-1, false) || c.Coll.Index != 0 {
		t.Error("Move(-1) failed")
	}
	if c.Coll.Move(-1, false) {
		t.Error("Move before first should fail without wrap")
	}
	c.wrapNav = true
	if !c.Coll.Move(-1, true) || c.Coll.Index != 2 {
		t.Errorf("wrap Move(-1) should land on last, got %d", c.Coll.Index)
	}
}

// 幻灯片状态机：起停与计时推进（逻辑层已单测，这里确认控制器接线不 panic）。
func TestControllerSlideshowToggle(t *testing.T) {
	c := NewControllerForTest(200, 100)
	c.Coll = domain.Collection{Dir: "d", Files: []string{"a.png", "b.png"}, Index: 0}
	c.toggleSlide()
	if !c.Slide.Playing {
		t.Fatal("toggleSlide should start playing with 2+ files")
	}
	if got := c.SlideLbl.Peek(); got == "" {
		t.Error("slide label should show playing status")
	}
	c.stopSlide()
	if c.Slide.Playing {
		t.Error("stopSlide should stop playing")
	}
}

// chordToKeys 覆盖 domain.SHORTCUTS 表中的每一个键位（除 alt 单键），保证没有漏映射。
func TestChordToKeysCoversShortcuts(t *testing.T) {
	for _, def := range domain.SHORTCUTS {
		if def.Action == "pick" {
			continue // alt 单键由工具栏按钮承担
		}
		for _, chord := range domain.SplitKeys(def.Keys) {
			if _, _, ok := chordToKeys(chord); !ok {
				t.Errorf("chord %q (action %s) has no MyGo key mapping", chord, def.Action)
			}
		}
	}
}

// 全屏切换：进入全屏时隐藏标题栏/底栏/缩略图条，Esc 先退出全屏。
func TestControllerFullscreenAndEscape(t *testing.T) {
	c := NewControllerForTest(200, 100)
	tt := ui.NewTester(c.View(), 800, 600)

	c.dispatch(string(domain.ActFullscreen))
	tt.Frame()
	if !c.FullScreen.Peek() {
		t.Fatal("fullscreen should be on")
	}
	if tt.HasText("缩略图条") || tt.HasText("0 / 0") {
		t.Errorf("chrome should hide in fullscreen, texts=%q", tt.Texts())
	}

	c.dispatch(string(domain.ActEscape))
	tt.Frame()
	if c.FullScreen.Peek() {
		t.Error("escape should exit fullscreen first")
	}
	if !tt.HasText("0 / 0") {
		t.Errorf("bottom bar should return after leaving fullscreen, texts=%q", tt.Texts())
	}
}

// 拖入图片文件：在同一窗口内加载并更新标题/状态；非图片文件给出提示。
func TestControllerFileDrop(t *testing.T) {
	path := writeTestPNG(t)
	c := NewControllerForTest(200, 100)
	tt := ui.NewTester(c.View(), 800, 600)

	if !tt.DropFiles(ui.Point{X: 400, Y: 300}, path) {
		t.Fatal("window should accept file drop")
	}
	if c.Path != path {
		t.Errorf("dropped path = %q, want %q", c.Path, path)
	}
	// 标题栏已去掉文件名，改为断言底栏出现了该图的元信息（尺寸·格式）。
	if !tt.HasText("8 × 8 · PNG") {
		t.Errorf("dropped image meta not shown, texts=%q", tt.Texts())
	}

	tt.DropFiles(ui.Point{X: 400, Y: 300}, "notes.txt")
	if !tt.HasText("拖入的内容里没有图片") {
		t.Errorf("non-image drop should show notice, texts=%q", tt.Texts())
	}
}

// 关闭窗口后 Dispose 必须断开所有大图像引用，且后续 Load 不再重新解码分配。
func TestControllerDisposeReleasesImages(t *testing.T) {
	path := writeTestPNG(t)
	c := NewControllerForTest(80, 80)
	if err := c.Load(path); err != nil {
		t.Fatal(err)
	}
	if c.bm == nil || c.rgba == nil {
		t.Fatal("load should populate bitmap and pixel store")
	}
	c.thumbs[path] = ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 4, 4)))

	c.Dispose()
	if c.bm != nil || c.baseBmp != nil || c.rgba != nil || c.baseStore != nil || c.minimap != nil {
		t.Error("Dispose should clear image fields")
	}
	if c.thumbs != nil {
		t.Error("Dispose should clear thumbnail cache")
	}
	if !c.disposed {
		t.Error("Dispose should mark controller disposed")
	}
	// 关闭后排队中的 Load 应静默跳过，不再解码分配像素。
	if err := c.Load(path); err != nil {
		t.Errorf("post-dispose Load should be a no-op, got %v", err)
	}
	if c.bm != nil || c.rgba != nil {
		t.Error("post-dispose Load must not reallocate image buffers")
	}
}

// 自定义快捷键必须真正生效：改键后新键触发、旧默认键不再触发。
func TestShortcutOverridesTakeEffect(t *testing.T) {
	c := NewController(domain.NewViewState(200, 100, 800, 600), nil, "", domain.NewKeyMap(map[string]string{
		"images.zoom-in": "z", // 把放大从 = 改成 z
	}))
	tt := ui.NewTester(c.View(), 800, 600)

	// 新键 z 生效。
	tt.Key(0, ui.KeyZ)
	if !tt.HasText("125%") {
		t.Errorf("custom key z should zoom in, texts=%q", tt.Texts())
	}
	// 旧默认键 = 不再生效（仍是 125%，再按一次不会变 156%）。
	tt.Key(0, ui.KeyEqual)
	if !tt.HasText("125%") || tt.HasText("156%") {
		t.Errorf("default key = should no longer zoom, texts=%q", tt.Texts())
	}
}

// 浮层打开时快捷键不得穿透：信息面板开着按方向键不能换图/改缩放。
func TestShortcutsBlockedByOverlay(t *testing.T) {
	c := NewControllerForTest(200, 100)
	tt := ui.NewTester(c.View(), 800, 600)
	c.InfoOn.Set(true)

	before := c.State.Peek().Zoom
	tt.Key(0, ui.KeyEqual) // 放大键
	if c.State.Peek().Zoom != before {
		t.Error("zoom shortcut should be blocked while info panel is open")
	}
}

// 删除确认态的菜单条目必须正确渲染（菜单在确认态保持打开，才能看到这组条目）。
func TestDeleteConfirmMenuItems(t *testing.T) {
	c := NewControllerForTest(200, 100)
	_ = ui.NewTester(c.View(), 800, 600)
	c.MenuConfirm.Set(true)
	if items := c.menuItems(); len(items) == 0 || items[0].Label != "删除当前图片到回收站？" {
		t.Errorf("confirm menu items = %+v", items)
	}
}

// 退出取色模式应保留锁定的颜色历史（供对比复用），只清当前悬停态。
func TestPickModePreservesLockedHistory(t *testing.T) {
	c := NewControllerForTest(80, 80)
	path := writeTestPNG(t)
	if err := c.Load(path); err != nil {
		t.Fatal(err)
	}
	c.setPickMode(true)
	// 用实际状态算画布中心对应的源坐标，避免假设 fit 后的偏移。
	st := c.State.Peek()
	px := st.OffsetX + st.ImgW*st.Zoom/2
	py := st.OffsetY + st.ImgH*st.Zoom/2
	c.updateLivePick(float32(px), float32(py))
	if !c.hasPick {
		t.Fatalf("live pick should capture a color (state %+v, point %v,%v)", st, px, py)
	}
	// 取色时放大镜应有内容。
	if c.PickZoom.Peek() == nil {
		t.Error("magnifier should be populated after pick")
	}
	// 直接写入锁定历史（lockPick 会同步写剪贴板，测试线程无法泵事件循环）。
	c.locked = append(c.locked, c.picked)

	c.setPickMode(false)
	if len(c.locked) != 1 {
		t.Errorf("locked history should survive exiting pick mode, got %d", len(c.locked))
	}
	if c.hasPick {
		t.Error("hover state should be cleared on exit")
	}
}

func writeTestPNG(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(1, 1, color.RGBA{20, 40, 60, 255})
	path := filepath.Join(t.TempDir(), "drop.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}
