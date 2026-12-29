package main

import (
	_ "embed"
	"strings"
	"sync"

	"github.com/egoist/mygo"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/shell"
	"github.com/yinxuea/vlite-go/internal/tools"
)

//go:embed tray.png
var trayIconPNG []byte

var (
	trayInstance  *mygo.Tray
	trayPauseItem *mygo.MenuItem

	// quitting 标记应用正在退出：此时主窗口的关闭是真正关闭，
	// 而不是用户点 × 时隐藏到托盘。
	quitting bool
)

// trayAction 是托盘菜单项的语义动作，菜单模型与执行逻辑共用同一套值。
type trayAction string

const (
	trayActionShowShell    trayAction = "show-shell"
	trayActionPageDash     trayAction = "page:dashboard"
	trayActionPageRecent   trayAction = "page:recent"
	trayActionPageSettings trayAction = "page:settings"
	trayActionQuickPick    trayAction = "quick-pick"
	trayActionOpenClip     trayAction = "open:clipboard"
	trayActionTogglePause  trayAction = "toggle-pause"
	trayActionQuit         trayAction = "quit"

	trayActionPickPrefix trayAction = "pick:"
	trayActionOpenPrefix trayAction = "open:"
)

// trayMenuItem 是托盘菜单的纯数据描述，便于无窗口测试菜单声明与实现的闭环。
type trayMenuItem struct {
	Label     string
	Action    trayAction
	Separator bool
}

// trayMenuModel 生成底座托盘的菜单模型：
// 底座页面入口 + 已启用工具入口 + 剪贴板后台控制 + 退出。
func trayMenuModel(reg *tools.Registry, paused bool) []trayMenuItem {
	items := []trayMenuItem{
		{Label: "打开 VLite 底座", Action: trayActionShowShell},
		{Label: "工作台", Action: trayActionPageDash},
		{Label: "最近文件", Action: trayActionPageRecent},
		{Label: "设置", Action: trayActionPageSettings},
		{Separator: true},
	}
	if reg != nil {
		for _, t := range reg.Enabled() {
			switch {
			case t.ID == "clipboard":
				pauseLabel := "暂停后台捕获"
				if paused {
					pauseLabel = "恢复后台捕获"
				}
				items = append(items,
					trayMenuItem{Label: "快选剪贴板（Alt+V）", Action: trayActionQuickPick},
					trayMenuItem{Label: "打开剪贴板历史", Action: trayActionOpenClip},
					trayMenuItem{Label: pauseLabel, Action: trayActionTogglePause},
				)
			case len(t.Extensions) > 0:
				items = append(items, trayMenuItem{
					Label:  "打开" + t.Name + "…",
					Action: trayActionPickPrefix + trayAction(t.ID),
				})
			default:
				items = append(items, trayMenuItem{
					Label:  "打开" + t.Name,
					Action: trayActionOpenPrefix + trayAction(t.ID),
				})
			}
		}
	}
	items = append(items,
		trayMenuItem{Separator: true},
		trayMenuItem{Label: "退出 VLite", Action: trayActionQuit},
	)
	return items
}

// trayActionHandler 把菜单动作映射到真实执行函数；未知动作返回 nil。
func trayActionHandler(a trayAction) func() {
	switch {
	case a == trayActionShowShell:
		return showShellWindow
	case a == trayActionPageDash:
		return func() { showShellPage(shell.PageDashboard) }
	case a == trayActionPageRecent:
		return func() { showShellPage(shell.PageRecent) }
	case a == trayActionPageSettings:
		return func() { showShellPage(shell.PageSettings) }
	case a == trayActionQuickPick:
		return triggerQuickPick
	case a == trayActionOpenClip:
		return func() { openByTool("clipboard", "") }
	case a == trayActionTogglePause:
		return toggleClipboardPause
	case a == trayActionQuit:
		return func() { mygo.App.Quit() }
	case strings.HasPrefix(string(a), string(trayActionPickPrefix)):
		id := strings.TrimPrefix(string(a), string(trayActionPickPrefix))
		if id == "" {
			return nil
		}
		return func() { pickByTool(id) }
	case strings.HasPrefix(string(a), string(trayActionOpenPrefix)):
		id := strings.TrimPrefix(string(a), string(trayActionOpenPrefix))
		if id == "" {
			return nil
		}
		return func() { openByTool(id, "") }
	}
	return nil
}

func handleTrayAction(a trayAction) {
	if fn := trayActionHandler(a); fn != nil {
		fn()
	}
}

// setupTray 创建底座级系统托盘：
//   - 左键点击托盘图标：打开/激活底座窗口；
//   - 右键点击：弹出底座菜单（工作台 / 最近文件 / 设置 / 工具入口 / 剪贴板控制 / 退出）；
//   - 关闭底座窗口时隐藏到托盘，进程继续驻留，直到托盘菜单选择「退出 VLite」。
func setupTray() {
	menu, pauseItem := buildTrayMenu(trayMenuModel(registry, clipboardDaemon != nil && clipboardDaemon.Paused()))
	trayPauseItem = pauseItem
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "vlite",
		Icon:    trayIconPNG,
		ToolTip: "VLite · 工具底座（左键打开，右键菜单）",
	})
	if err != nil {
		core.Warn("系统托盘创建失败，底座窗口仍可正常使用: %v", err)
		return
	}
	trayInstance = tray
	tray.OnClick(showShellWindow)
	// MyGo 在 Windows 上带菜单的托盘左键也会弹菜单；这里只在右键时临时挂上菜单，
	// 弹出后立刻清掉，保留「左键打开底座、右键菜单」的原生习惯。
	tray.OnRightClick(func() {
		tray.SetMenu(menu)
		tray.PopUpMenu()
		tray.SetMenu(nil)
	})
	syncTrayPauseLabel()
	core.Info("VLite 已常驻系统托盘")
}

func buildTrayMenu(items []trayMenuItem) (*mygo.Menu, *mygo.MenuItem) {
	var pauseItem *mygo.MenuItem
	menuItems := make([]*mygo.MenuItem, 0, len(items))
	for _, it := range items {
		if it.Separator {
			menuItems = append(menuItems, mygo.Separator())
			continue
		}
		action := it.Action
		mi := &mygo.MenuItem{
			Label: it.Label,
			Click: func(*mygo.MenuItem, *mygo.Window) { handleTrayAction(action) },
		}
		if action == trayActionTogglePause {
			pauseItem = mi
		}
		menuItems = append(menuItems, mi)
	}
	return mygo.NewMenu(menuItems), pauseItem
}

func toggleClipboardPause() {
	if clipboardDaemon == nil {
		return
	}
	clipboardDaemon.SetPaused(!clipboardDaemon.Paused())
	syncTrayPauseLabel()
}

func syncTrayPauseLabel() {
	if trayPauseItem == nil || clipboardDaemon == nil {
		return
	}
	if clipboardDaemon.Paused() {
		trayPauseItem.SetLabel("恢复后台捕获")
	} else {
		trayPauseItem.SetLabel("暂停后台捕获")
	}
}

// shellCloseAction 决定用户点主窗口关闭按钮时的动作：隐藏到托盘，还是直接退出应用。
// 退出流程已在进行中（quitting）时两者都不需要；托盘不可用时无法隐藏，也直接退出。
func shellCloseAction(quitting, trayReady, closeToTray bool) (hide, quit bool) {
	if quitting {
		return false, false
	}
	if trayReady && closeToTray {
		return true, false
	}
	return false, true
}

var trayHintOnce sync.Once

// notifyTrayHint 在第一次把底座窗口收进托盘时轻提示一次，
// 避免 Windows 11 把新托盘图标收进溢出区后用户以为程序已经退出。
func notifyTrayHint() {
	trayHintOnce.Do(func() {
		n := mygo.NewNotification(mygo.NotificationOptions{
			ID:     "vlite-tray-hint",
			Title:  "VLite 仍在运行",
			Body:   "已最小化到系统托盘。左键点击托盘图标可重新打开，右键可打开菜单或退出。",
			Silent: true,
		})
		n.OnClick(showShellWindow)
		if err := n.Show(); err != nil {
			core.Warn("托盘提示通知发送失败: %v", err)
		}
	})
}
