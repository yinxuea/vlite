package viewerui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// 交互清单闭环：以 domain.SHORTCUTS 与右键菜单为权威，逐项确认
// ① 每个动作都有键位映射 ② 每个菜单/快捷键动作都有 dispatch 分支
// ③ 键盘与右键菜单真正经 ui.NewTester 驱动控制器状态（无窗口桌面等价验证）。
func TestViewerInteractionInventory(t *testing.T) {
	controller, err := os.ReadFile("controller.go")
	if err != nil {
		t.Fatal(err)
	}
	keysSrc, err := os.ReadFile(filepath.Join("..", "domain", "keys.go"))
	if err != nil {
		t.Fatal(err)
	}
	ctrl := string(controller)
	consts := map[string]string{}
	for _, line := range strings.Split(string(keysSrc), "\n") {
		line = strings.TrimSpace(line)
		if i := strings.Index(line, `Action = "`); i >= 0 {
			name := strings.TrimSpace(line[:i])
			if j := strings.LastIndex(name, " "); j >= 0 {
				name = name[j+1:]
			}
			val := line[i+len(`Action = "`):]
			if k := strings.IndexByte(val, '"'); k >= 0 {
				consts[val[:k]] = "domain." + name
			}
		}
	}

	actions := map[string]bool{}
	for _, d := range domain.SHORTCUTS {
		actions[d.Action] = true
		if d.Action == "pick" {
			continue // 裸 Alt 由画布 OnKey 承担，ui.Shortcut 不处理裸修饰键
		}
		for _, chord := range domain.SplitKeys(d.Keys) {
			if _, _, ok := chordToKeys(chord); !ok {
				t.Errorf("快捷键 %s (%s) 没有 MyGo 键位映射", chord, d.Action)
			}
		}
	}
	ctx := domain.MenuContext{HasFile: true, MultiFile: true, Keys: domain.NewKeyMap(nil)}
	for _, it := range domain.BuildMenu(ctx, false) {
		if it.Action != "" {
			actions[it.Action] = true
		}
	}
	for action := range actions {
		sym := consts[action]
		if sym != "" {
			if !strings.Contains(ctrl, sym) {
				t.Errorf("动作 %q (%s) 在 controller.go 中缺少 dispatch 分支", action, sym)
			}
		} else if !strings.Contains(ctrl, `"`+action+`"`) {
			t.Errorf("动作 %q 在 controller.go 中缺少 dispatch 分支", action)
		}
	}

	// 键盘路径：G 直方图、I 信息、T 缩略图条、P 地址、F11 全屏、Esc 退出全屏。
	// 浮层打开时会阻止快捷键穿透，逐项关闭后继续。
	c := NewControllerForTest(200, 100)
	t.Cleanup(c.Dispose)
	tt := ui.NewTester(c.View(), 800, 600)
	tt.Frame()
	tt.Key(0, ui.KeyG)
	if !c.HistOn.Peek() {
		t.Error("G 应打开直方图")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyI)
	if !c.InfoOn.Peek() {
		t.Error("I 应打开图片信息")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyT)
	if c.StripOn.Peek() {
		t.Error("T 应隐藏缩略图条")
	}
	tt.Key(0, ui.KeyP)
	if c.PathbarOn.Peek() {
		t.Error("P 应隐藏地址栏")
	}
	tt.Key(0, ui.KeyF11)
	if !c.FullScreen.Peek() {
		t.Error("F11 应进入全屏")
	}
	tt.Key(0, ui.KeyEscape)
	if c.FullScreen.Peek() {
		t.Error("Esc 应退出全屏")
	}

	// 右键菜单路径：打开菜单并点击「直方图」「图片信息」。
	c.HistOn.Set(false)
	c.InfoOn.Set(false)
	tt.RightClickAt(ui.Point{X: 300, Y: 200})
	tt.Frame()
	if !c.MenuOn.Peek() {
		t.Fatal("右键应打开自定义菜单")
	}
	if err := tt.Click("直方图"); err != nil {
		t.Fatalf("右键点击「直方图」失败: %v", err)
	}
	if !c.HistOn.Peek() || c.MenuOn.Peek() {
		t.Errorf("点击直方图后 HistOn=%v MenuOn=%v", c.HistOn.Peek(), c.MenuOn.Peek())
	}
	tt.Key(0, ui.KeyEscape)
	c.HistOn.Set(false)
	tt.RightClickAt(ui.Point{X: 300, Y: 200})
	tt.Frame()
	if err := tt.Click("图片信息"); err != nil {
		t.Fatalf("右键点击「图片信息」失败: %v", err)
	}
	if !c.InfoOn.Peek() || c.MenuOn.Peek() {
		t.Errorf("点击图片信息后 InfoOn=%v MenuOn=%v", c.InfoOn.Peek(), c.MenuOn.Peek())
	}
}

// 查看器提示接入公共通知栈：多条堆叠不互相顶掉，底栏文本仍同步。
func TestViewerToastStack(t *testing.T) {
	c := NewControllerForTest(800, 600)
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	c.notice("第一条提示")
	c.notice("第二条提示")
	tt.Frame()
	if !tt.HasText("第一条提示") || !tt.HasText("第二条提示") {
		t.Fatalf("提示未堆叠: %v", tt.Texts())
	}
	if c.NoticeLbl.Peek() != "第二条提示" || len(c.Toasts.Items()) != 2 {
		t.Errorf("NoticeLbl=%q toasts=%v", c.NoticeLbl.Peek(), c.Toasts.Items())
	}
	c.notice("")
	tt.Frame()
	if c.NoticeLbl.Peek() != "" {
		t.Error("清空提示应同时清空底栏文本")
	}
}
