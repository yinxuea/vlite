package domain

import "strings"

// 快选小窗全局热键候选（Win+V 由 Windows 系统占用，不作为候选）。
const (
	QuickPickHotkeyOff     = "off"
	QuickPickHotkeyDefault = "alt+v"
	QuickPickLimit         = 12
	QuickPickPinnedLimit   = 3
)

var quickPickHotkeys = []string{
	QuickPickHotkeyOff,
	QuickPickHotkeyDefault,
	"ctrl+alt+v",
	"ctrl+shift+v",
	"alt+shift+v",
}

func validQuickPickHotkey(s string) bool {
	for _, k := range quickPickHotkeys {
		if k == s {
			return true
		}
	}
	return false
}

// NextQuickPickHotkey 循环切换快选热键。
func NextQuickPickHotkey(cur string) string {
	for i, k := range quickPickHotkeys {
		if k == cur {
			return quickPickHotkeys[(i+1)%len(quickPickHotkeys)]
		}
	}
	return quickPickHotkeys[1]
}

// HotkeyLabel 返回设置页展示的中文热键名。
func HotkeyLabel(key string) string {
	switch key {
	case QuickPickHotkeyOff:
		return "已关闭"
	case "alt+v":
		return "Alt+V"
	case "ctrl+alt+v":
		return "Ctrl+Alt+V"
	case "ctrl+shift+v":
		return "Ctrl+Shift+V"
	case "alt+shift+v":
		return "Alt+Shift+V"
	default:
		return "已关闭"
	}
}

// HotkeyAccelerator 把偏好键转成 MyGo 全局热键的 Electron 风格加速器字符串；
// 已关闭时返回空串。
func HotkeyAccelerator(key string) string {
	switch key {
	case "alt+v":
		return "Alt+V"
	case "ctrl+alt+v":
		return "Ctrl+Alt+V"
	case "ctrl+shift+v":
		return "Ctrl+Shift+V"
	case "alt+shift+v":
		return "Alt+Shift+V"
	default:
		return ""
	}
}

// QuickPickEntries 返回快选小窗展示的条目：固定项（最多 3 条）在前，
// 其后按当前排序取近期/常用条目，总数不超过 QuickPickLimit。
func QuickPickEntries(h *History, query string, sortMode int) []*Entry {
	if h == nil {
		return nil
	}
	all := h.FilterWith(FilterOptions{Query: query, Sort: sortMode})
	if all == nil {
		return nil
	}
	out := make([]*Entry, 0, QuickPickLimit)
	pinned := 0
	for _, e := range all {
		if e.Pinned && pinned < QuickPickPinnedLimit {
			out = append(out, e)
			pinned++
		}
		if len(out) >= QuickPickLimit {
			return out
		}
	}
	for _, e := range all {
		if e.Pinned {
			continue
		}
		out = append(out, e)
		if len(out) >= QuickPickLimit {
			break
		}
	}
	return out
}

// MatchesQuickPickHotkey 供测试核对热键字符串大小写无关。
func MatchesQuickPickHotkey(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}
