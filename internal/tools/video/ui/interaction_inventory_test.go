package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
)

// 交互清单闭环：以 domain.Shortcuts 与 domain.MenuItems 为权威，逐项确认
// ① 每个默认键位都有 MyGo 映射 ② 每个快捷键/菜单动作都有实际处理分支
// ③ 键盘与右键菜单经 ui.NewTester 真正驱动窗口状态（无窗口桌面等价验证）。
func TestVideoInteractionInventory(t *testing.T) {
	ctrlBytes, err := os.ReadFile("controller.go")
	if err != nil {
		t.Fatal(err)
	}
	viewBytes, err := os.ReadFile("view.go")
	if err != nil {
		t.Fatal(err)
	}
	ctrl, view := string(ctrlBytes), string(viewBytes)
	menuSrc, err := os.ReadFile(filepath.Join("..", "domain", "menu.go"))
	if err != nil {
		t.Fatal(err)
	}
	consts := map[string]string{}
	for _, line := range strings.Split(string(menuSrc), "\n") {
		line = strings.TrimSpace(line)
		if i := strings.Index(line, `MenuAction = "`); i >= 0 {
			name := strings.TrimSpace(line[:i])
			if j := strings.LastIndex(name, " "); j >= 0 {
				name = name[j+1:]
			}
			val := line[i+len(`MenuAction = "`):]
			if k := strings.IndexByte(val, '"'); k >= 0 {
				consts[val[:k]] = "domain." + name
			}
		}
	}

	actions := map[string]bool{}
	for _, def := range domain.Shortcuts {
		actions[def.Action] = true
		for _, chord := range domain.SplitKeys(def.Keys) {
			if _, _, ok := chordToKeys(chord); !ok {
				t.Errorf("快捷键 %s (%s) 没有 MyGo 键位映射", chord, def.Action)
			}
		}
	}
	for _, entry := range domain.MenuItems() {
		if entry.Action != "" {
			actions[string(entry.Action)] = true
		}
	}
	for action := range actions {
		sym := consts[action]
		if sym != "" {
			if !strings.Contains(ctrl, sym) && !strings.Contains(view, sym) {
				t.Errorf("菜单动作 %q (%s) 缺少实现分支", action, sym)
			}
		} else if !strings.Contains(ctrl, `"`+action+`"`) && !strings.Contains(view, `"`+action+`"`) {
			t.Errorf("动作 %q 缺少实现分支", action)
		}
	}

	// 键盘路径：T 置顶、Ctrl+M 迷你小窗、Ctrl+B 书签侧栏、< 字幕提前。
	c := newViewTestController()
	c.Keys = domain.NewKeyMap(nil)
	c.bookmarkSideOn = ui.NewSignal(false)
	c.windowGet = func() (int, int, int, int, bool) { return 100, 100, 960, 600, false }
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()
	tt.Key(0, ui.KeyT)
	if !c.onTop {
		t.Error("T 应切换窗口置顶")
	}
	tt.Key(ui.Ctrl, ui.KeyM)
	if !c.Mini() {
		t.Error("Ctrl+M 应进入迷你模式")
	}
	tt.Key(ui.Ctrl, ui.KeyM)
	if c.Mini() {
		t.Error("再次 Ctrl+M 应退出迷你模式")
	}
	tt.Key(ui.Ctrl, ui.KeyB)
	if !c.bookmarkSideOn.Peek() {
		t.Error("Ctrl+B 应打开书签侧栏")
	}
	tt.Key(ui.Shift, ui.KeyComma)
	if c.subtitleOffset != 500e6 {
		t.Errorf("< 应使字幕提前 0.5 秒，得到 %v", c.subtitleOffset)
	}

	// 右键菜单路径：倍速子菜单、音轨子菜单、字幕轨道子菜单、时间书签子菜单。
	tt.RightClickAt(ui.Point{X: 300, Y: 250})
	if err := tt.ChooseMenuItem("倍速…", "倍速 1.5×"); err != nil {
		t.Fatalf("右键倍速子菜单失败: %v", err)
	}
	if c.speed != domain.SpeedFromValue(1.5) {
		t.Error("倍速 1.5× 未生效")
	}
	tt.RightClickAt(ui.Point{X: 300, Y: 250})
	if err := tt.ChooseMenuItem("音轨", "当前视频没有可切换的音轨"); err == nil {
		t.Error("无音轨说明项应为禁用")
	}
	tt.RightClickAt(ui.Point{X: 300, Y: 250})
	if err := tt.ChooseMenuItem("字幕轨道", "加载字幕文件…"); err != nil {
		t.Fatalf("字幕轨道子菜单失败: %v", err)
	}
	tt.RightClickAt(ui.Point{X: 300, Y: 250})
	if err := tt.ChooseMenuItem("时间书签", "添加书签"); err != nil {
		t.Fatalf("时间书签子菜单失败: %v", err)
	}
}

// 右键截图闭环：无视频时禁用并给出明确 OSD，不再静默无反应；菜单文案跟随截图格式。
func TestRightClickCaptureFeedback(t *testing.T) {
	c := newViewTestController()
	c.Keys = domain.NewKeyMap(nil)
	tt := ui.NewTester(c.View(), 960, 600)
	tt.Frame()

	tt.RightClickAt(ui.Point{X: 300, Y: 250})
	menu := tt.SystemMenu()
	states := map[string]bool{}
	for _, it := range menu.Items {
		states[it.Label] = it.Enabled
	}
	for _, label := range []string{"截图（PNG）", "复制当前画面"} {
		if states[label] {
			t.Errorf("无视频时 %q 应禁用", label)
		}
	}
	if err := tt.ChooseMenuItem("截图（PNG）"); err == nil {
		t.Error("无视频时点击右键截图应被拒绝")
	}

	c.captureFrame()
	if got := c.osd.Peek(); got != "没有可截图的画面" {
		t.Errorf("空状态截图提示 = %q", got)
	}
	c.copyFrameToClipboard()
	if got := c.osd.Peek(); got != "没有可复制的画面" {
		t.Errorf("空状态复制画面提示 = %q", got)
	}

	c.prefs.CaptureFormat = domain.CaptureFormatJPEG
	tt.RightClickAt(ui.Point{X: 300, Y: 250})
	if err := tt.ChooseMenuItem("截图（PNG）"); err == nil {
		t.Error("JPEG 偏好下不应再显示「截图（PNG）」")
	}
	if err := tt.ChooseMenuItem("截图（JPEG）"); err == nil {
		t.Error("JPEG 偏好下「截图（JPEG）」在无视频时仍应禁用")
	}
}
