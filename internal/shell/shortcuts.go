package shell

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/tools"
)

// hostScope 是主窗口快捷键的作用域 id；配置里按 "host.<action>" 存覆盖值，
// 与工具作用域（如 "images.<action>"）完全隔离。
const hostScope = "host"

// pageKeyCount 是 Ctrl+1..9 的槽位数。页面列表随启用工具动态生成，
// 超过 9 页的部分不占快捷键，仍可从侧栏点进去。
const pageKeyCount = 9

// hostPageKeys / hostPageActions 是页面切换的固定槽位（与 Rust shortcuts.rs 对齐）。
var (
	hostPageKeys = [pageKeyCount]string{
		"ctrl+1", "ctrl+2", "ctrl+3", "ctrl+4", "ctrl+5",
		"ctrl+6", "ctrl+7", "ctrl+8", "ctrl+9",
	}
	hostPageActions = [pageKeyCount]string{
		"page-1", "page-2", "page-3", "page-4", "page-5",
		"page-6", "page-7", "page-8", "page-9",
	}
)

// hostStaticShortcuts 是主窗口自己的固定动作（页面切换由 HostShortcuts 动态拼上）。
// 刻意不抢单字母键：主窗口常驻，占掉 T/P 会与未来的搜索框/输入框打架。
var hostStaticShortcuts = []tools.ShortcutDef{
	{Action: "refresh", Keys: "f5", Label: "刷新文件关联状态"},
	{Action: "help", Keys: "f1", Label: "打开快捷键设置"},
	{Action: "dismiss", Keys: "escape", Label: "取消录制 / 清除底部提示"},
}

// HostAction 是一次按键要触发的主窗口动作。
type HostAction struct {
	Kind HostActionKind
	Page Page // Kind == HostActionPage 时有效
}

// HostActionKind 区分主窗口动作类型。
type HostActionKind int

const (
	HostActionPage    HostActionKind = iota // 切到某一页
	HostActionRefresh                       // 重新读取文件关联状态
	HostActionHelp                          // 打开设置页的主界面分区
	HostActionDismiss                       // 取消录制 / 清除提示
)

// hostPages 按 NavGroups 的展开顺序返回当前导航里的全部页面。
// 页面列表随启用工具变化，快捷键表跟着页面走，不会留下指向空页面的 Ctrl+N。
func hostPages(reg *tools.Registry) []Page {
	var out []Page
	for _, g := range NavGroups(reg) {
		out = append(out, g.Pages...)
	}
	return out
}

// HostShortcuts 返回当前生效的主窗口快捷键表：先列页面切换（按导航顺序），
// 再列固定动作。标签直接取页面显示名，与侧栏一一对应。
func HostShortcuts(reg *tools.Registry) []tools.ShortcutDef {
	pages := hostPages(reg)
	if len(pages) > pageKeyCount {
		pages = pages[:pageKeyCount]
	}
	defs := make([]tools.ShortcutDef, 0, len(pages)+len(hostStaticShortcuts))
	for i, p := range pages {
		defs = append(defs, tools.ShortcutDef{
			Action: hostPageActions[i],
			Keys:   hostPageKeys[i],
			Label:  PageLabel(p, reg),
		})
	}
	return append(defs, hostStaticShortcuts...)
}

// HostKeysWith 返回某动作当前生效的键位串（有覆盖值就用覆盖值，否则用默认）。
func HostKeysWith(cfg core.ConfigWithLegacy, def tools.ShortcutDef) string {
	if v, ok := cfg.OverrideFor(hostScope, def.Action); ok && v != "" {
		return v
	}
	return def.Keys
}

// ChordContains 判断键位串（"a|b" 任一段）是否含有 chord。
func ChordContains(keys, chord string) bool {
	if chord == "" {
		return false
	}
	for _, k := range strings.Split(keys, "|") {
		if strings.TrimSpace(k) == chord {
			return true
		}
	}
	return false
}

// HostActionFor 把规范 chord 解析成主窗口动作。只认 host 作用域的覆盖值，
// 工具作用域的覆盖不会串台。未绑定的键返回 ok=false（不吞按键）。
func HostActionFor(cfg core.ConfigWithLegacy, reg *tools.Registry, chord string) (HostAction, bool) {
	if chord == "" {
		return HostAction{}, false
	}
	for _, def := range HostShortcuts(reg) {
		if !ChordContains(HostKeysWith(cfg, def), chord) {
			continue
		}
		switch def.Action {
		case "refresh":
			return HostAction{Kind: HostActionRefresh}, true
		case "help":
			return HostAction{Kind: HostActionHelp}, true
		case "dismiss":
			return HostAction{Kind: HostActionDismiss}, true
		default:
			if p, ok := hostPageForAction(def.Action, reg); ok {
				return HostAction{Kind: HostActionPage, Page: p}, true
			}
		}
	}
	return HostAction{}, false
}

// hostPageForAction 把 "page-N" 映射到当前导航里的第 N 页。
func hostPageForAction(action string, reg *tools.Registry) (Page, bool) {
	n, err := strconv.Atoi(strings.TrimPrefix(action, "page-"))
	if err != nil || !strings.HasPrefix(action, "page-") || n < 1 || n > pageKeyCount {
		return "", false
	}
	pages := hostPages(reg)
	if n > len(pages) {
		return "", false
	}
	return pages[n-1], true
}

// HostConflict 检查 chord 在 host 作用域内是否已被别的动作占用，返回被占用动作的名字。
// 冲突只在同作用域内算：主界面的 F5 与查看器的键位互不影响。
func HostConflict(cfg core.ConfigWithLegacy, reg *tools.Registry, action, chord string) string {
	for _, def := range HostShortcuts(reg) {
		if def.Action == action {
			continue
		}
		if ChordContains(HostKeysWith(cfg, def), chord) {
			return def.Label
		}
	}
	return ""
}

// HostCapture 是录制流程的纯逻辑结果，由视图层写入配置与状态信号。
type HostCapture struct {
	Action   string // 动作 id，写 "host.<action>"
	Chord    string // 规范化 chord 或 ""（取消）
	Conflict string // 同作用域内冲突动作名（空表示可落盘）
	OK       bool   // 是否成功落盘
}

// ApplyHostCapture 处理一次录制按键：Esc 取消、冲突拒绝且不退出录制、
// 其余写入 Config.shortcut_overrides["host.<action>"]。返回的结果供视图层更新提示。
func ApplyHostCapture(cfg *core.ConfigWithLegacy, reg *tools.Registry, action, chord string) HostCapture {
	if chord == "escape" {
		return HostCapture{Action: action}
	}
	if chord == "" {
		return HostCapture{Action: action, Conflict: "无法识别的按键"}
	}
	if other := HostConflict(*cfg, reg, action, chord); other != "" {
		return HostCapture{Action: action, Chord: chord, Conflict: other}
	}
	if cfg.ShortcutOverrides == nil {
		cfg.ShortcutOverrides = map[string]string{}
	}
	cfg.SetOverride(hostScope, action, chord)
	return HostCapture{Action: action, Chord: chord, OK: true}
}

// ChordFromShortcut 把 MyGo 录制的 KeyShortcut 转成我们配置里的规范 chord
// （小写修饰键 + 键名，如 ctrl+shift+k / f11 / =）。
// 我们的快捷键表与 chordToKeys 都读这种格式。
func ChordFromShortcut(k ui.KeyShortcut) string {
	if k.IsZero() {
		return ""
	}
	s := strings.ToLower(k.Accelerator())
	parts := strings.Split(s, "+")
	if len(parts) > 0 {
		last := parts[len(parts)-1]
		switch last {
		case "equal":
			parts[len(parts)-1] = "="
		case "minus":
			parts[len(parts)-1] = "-"
		case "slash":
			parts[len(parts)-1] = "/"
		}
	}
	return strings.Join(parts, "+")
}

// ShortcutFromChord 把配置里的 chord 转成 KeyShortcut（录制器的初值）。
func ShortcutFromChord(chord string) ui.KeyShortcut {
	k, err := ui.ParseKeyShortcut(chord)
	if err != nil {
		return ui.KeyShortcut{}
	}
	return k
}

// ChordFromKeyEvent 把录制面板捕获的按键事件转成规范 chord（支持裸键）。
// 修饰键按 ctrl/alt/shift 顺序，主键用 Accelerator 的名字（f / left / = / space...）。
func ChordFromKeyEvent(e ui.KeyEvent) string {
	if e.Key == ui.KeyUnknown {
		return ""
	}
	accel := (ui.KeyShortcut{Key: e.Key}).Accelerator()
	key := strings.ToLower(accel)
	switch key {
	case "equal":
		key = "="
	case "minus":
		key = "-"
	case "slash":
		key = "/"
	}
	var parts []string
	if e.Mods&ui.Ctrl != 0 {
		parts = append(parts, "ctrl")
	}
	if e.Mods&ui.Alt != 0 {
		parts = append(parts, "alt")
	}
	if e.Mods&ui.Shift != 0 {
		parts = append(parts, "shift")
	}
	parts = append(parts, key)
	return strings.Join(parts, "+")
}

// ChordFromKeys 把 MyGo 的 (修饰键, 主键) 转成规范 chord，供窗口级快捷键路由使用。
// Alt 修饰的键（含 AltGr = Ctrl+Alt）返回空串，不参与 host 快捷键：
// Windows 上 AltGr 用来输入符号，误当成 Ctrl+1 会直接切页。
func ChordFromKeys(mods ui.Modifiers, key ui.Key) string {
	if mods&ui.Alt != 0 || key == ui.KeyUnknown {
		return ""
	}
	return ChordFromKeyEvent(ui.KeyEvent{Mods: mods &^ ui.Shift, Key: key})
}
