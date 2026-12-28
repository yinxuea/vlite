package viewerui

import (
	"image/color"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// 取色 HUD 标题行显示当前取色点的源坐标；无取色时显示占位 "—"。
// 底部显示简短操作提示，文字不超过一行必要信息。
func TestPickerHUDShowsSourceCoordAndHint(t *testing.T) {
	dir := t.TempDir()
	path := writeNamedPNG(t, dir, "a.png", 8, 8, color.RGBA{20, 40, 60, 255})
	c := NewControllerForTest(8, 8)
	t.Cleanup(c.Dispose)
	tt := ui.NewTester(c.View(), 800, 600)
	if err := c.Load(path); err != nil {
		t.Fatal(err)
	}
	c.setPickMode(true)
	tt.Frame()

	if !tt.HasText("—") || !tt.HasText("点击锁定并复制 · Alt/Esc 退出") {
		t.Fatalf("HUD placeholder/hint missing, texts=%q", tt.Texts())
	}
	if c.PickCoord.Peek() != "—" {
		t.Fatalf("PickCoord = %q, want —", c.PickCoord.Peek())
	}

	// 画布坐标 (1,1) 对应源坐标 (1,1)（8×8 小图适应窗口不放大、居中于 8×8 视口）。
	st := c.State.Peek()
	px := st.OffsetX + 1*st.Zoom
	py := st.OffsetY + 1*st.Zoom
	c.updateLivePick(float32(px), float32(py))
	tt.Frame()

	if got := c.PickCoord.Peek(); got != "X:1 Y:1" {
		t.Fatalf("PickCoord = %q, want X:1 Y:1", got)
	}
	if !tt.HasText("X:1 Y:1") {
		t.Errorf("HUD should show source coord, texts=%q", tt.Texts())
	}
	// 退出取色后坐标复位，提示随 HUD 消失。
	c.setPickMode(false)
	tt.Frame()
	if c.PickCoord.Peek() != "—" {
		t.Errorf("PickCoord after exit = %q, want —", c.PickCoord.Peek())
	}
	if tt.HasText("点击锁定并复制 · Alt/Esc 退出") {
		t.Errorf("HUD hint should hide with HUD, texts=%q", tt.Texts())
	}
}

// 取色 + 信息面板同时打开时，Esc 先退取色 HUD，再退信息面板。
func TestEscapeExitsPickBeforeInfoPanel(t *testing.T) {
	c := NewControllerForTest(200, 100)
	t.Cleanup(c.Dispose)
	tt := ui.NewTester(c.View(), 800, 600)
	c.setPickMode(true)
	c.InfoOn.Set(true)
	tt.Frame()

	c.dispatch(string(domain.ActEscape))
	tt.Frame()
	if c.PickOn.Peek() {
		t.Error("first Esc should exit pick mode before info panel")
	}
	if !c.InfoOn.Peek() {
		t.Error("info panel should remain open after first Esc")
	}

	c.dispatch(string(domain.ActEscape))
	tt.Frame()
	if c.InfoOn.Peek() {
		t.Error("second Esc should close info panel")
	}
}

// 换图（含预览占位与完整装配）只清 live pick，保留锁定色历史供跨图对比。
func TestLockedPicksSurviveImageSwitch(t *testing.T) {
	dir := t.TempDir()
	a := writeNamedPNG(t, dir, "a.png", 8, 8, color.RGBA{255, 0, 0, 255})
	b := writeNamedPNG(t, dir, "b.png", 8, 8, color.RGBA{0, 255, 0, 255})
	c := NewControllerForTest(8, 8)
	t.Cleanup(c.Dispose)
	tt := ui.NewTester(c.View(), 800, 600)
	if err := c.Load(a); err != nil {
		t.Fatal(err)
	}
	c.setPickMode(true)
	st := c.State.Peek()
	px := st.OffsetX + 1*st.Zoom
	py := st.OffsetY + 1*st.Zoom
	c.updateLivePick(float32(px), float32(py))
	c.locked = append(c.locked, c.picked)
	c.PickTick.Update(func(v int) int { return v + 1 })
	tt.Frame()
	if !tt.HasText("#FF0000") {
		t.Fatalf("locked color should show in HUD, texts=%q", tt.Texts())
	}

	// 预览占位先清 live pick。
	c.showPreview(b, solidStore(8, 8, color.RGBA{0, 255, 0, 255}))
	if c.hasPick || c.HasPick.Peek() || c.PickZoom.Peek() != nil || c.PickCoord.Peek() != "—" {
		t.Error("showPreview should clear live pick and source coord")
	}
	if len(c.locked) != 1 || c.locked[0].Hex() != "#FF0000" {
		t.Errorf("showPreview should keep locked history, got %+v", c.locked)
	}

	// 完整装配同样保留锁定色。
	loaded, err := LoadForDisplayWithScale(b, 8, 8, 1)
	if err != nil {
		t.Fatal(err)
	}
	c.LoadDecoded(b, loaded)
	tt.Frame()
	if c.hasPick || c.HasPick.Peek() || c.PickCoord.Peek() != "—" {
		t.Error("LoadDecoded should clear live pick and source coord")
	}
	if len(c.locked) != 1 || c.locked[0].Hex() != "#FF0000" {
		t.Fatalf("LoadDecoded should keep locked history, got %+v", c.locked)
	}
	if !tt.HasText("#FF0000") {
		t.Errorf("locked history should remain visible after image switch, texts=%q", tt.Texts())
	}

	// HUD「清空」按钮仍可显式清空锁定历史。
	if err := tt.Click("清空锁定"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(c.locked) != 0 {
		t.Errorf("clear button should empty locked history, got %+v", c.locked)
	}
	if strings.Join(tt.Texts(), " ") == "" {
		t.Error("view should still render texts after clearing locked history")
	}
}

// 解码失败复位与换目录（OpenPath）仍会清空锁定色历史。
func TestLockedPicksClearedOnDecodeErrorAndDirectoryChange(t *testing.T) {
	dir := t.TempDir()
	other := t.TempDir()
	a := writeNamedPNG(t, dir, "a.png", 8, 8, color.RGBA{255, 0, 0, 255})
	b := writeNamedPNG(t, other, "b.png", 8, 8, color.RGBA{0, 255, 0, 255})

	c := NewControllerForTest(8, 8)
	t.Cleanup(c.Dispose)
	if err := c.Load(a); err != nil {
		t.Fatal(err)
	}
	c.locked = []domain.Picked{{R: 255, G: 0, B: 0, SX: 1, SY: 1}}
	c.PickTick.Update(func(v int) int { return v + 1 })

	if err := c.OpenPath(b); err != nil { // 换目录：清空锁定色
		t.Fatal(err)
	}
	if len(c.locked) != 0 {
		t.Errorf("cross-directory OpenPath should clear locked history, got %d", len(c.locked))
	}

	c.locked = []domain.Picked{{R: 255, G: 0, B: 0, SX: 1, SY: 1}}
	bad := writeCorruptPNG(t, dir, "bad.png")
	if err := c.Load(bad); err == nil {
		t.Fatal("corrupt png should fail to load")
	}
	if len(c.locked) != 0 {
		t.Errorf("decode error should clear locked history, got %d", len(c.locked))
	}
}
