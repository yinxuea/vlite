// Package viewer 的键盘契约：动作表 + 键位映射，对应 Rust viewer/keys.rs。
// SHORTCUTS 是唯一权威：菜单、帮助面板、快捷键设置页都读它。纯逻辑可单测。
package domain

import (
	"sort"
	"strings"
)

// ShortcutDef 是一个动作的默认键位与说明。
type ShortcutDef struct {
	Action string
	Keys   string // 用 | 分隔等价键
	Label  string
}

// SHORTCUTS 与 Rust viewer/keys.rs 的 SHORTCUTS 逐条对齐（顺序也一致）。
var SHORTCUTS = []ShortcutDef{
	{"prev", "left|up|pageup", "上一张"},
	{"next", "right|down|pagedown", "下一张"},
	{"first", "home", "第一张"},
	{"last", "end", "最后一张"},
	{"toggle-fit", "f", "适应窗口 ↔ 原始大小"},
	{"fit-window", "0", "适应窗口"},
	{"actual-size", "1", "原始大小（1:1）"},
	{"fit-width", "2", "适应宽度"},
	{"zoom-in", "=|+", "放大"},
	{"zoom-out", "-", "缩小"},
	{"slideshow", "space", "幻灯片播放 / 停止"},
	{"info", "i", "图片信息（尺寸 / EXIF / GPS）"},
	{"histogram", "g", "显示 / 隐藏直方图"},
	{"strip", "t", "缩略图条显示 / 隐藏"},
	{"pathbar", "p", "地址显示 / 隐藏"},
	{"fullscreen", "f11", "全屏"},
	{"copy-image", "ctrl+c", "复制图片到剪贴板"},
	{"pick", "alt", "取色开关（点一下切换）"},
	{"copy-color", "c", "复制当前取到的颜色（取色时）"},
	{"help", "?|h", "快捷键帮助"},
	{"close", "ctrl+w", "关闭窗口"},
	{"escape", "escape", "逐层退出（菜单 → 信息 → 帮助 → 全屏）"},
}

// Scope 是快捷键作用域，存进 Config.shortcut_overrides 的键前缀。
const Scope = "images"

// KeyMap 把动作映射到当前生效的键位（默认值 + 用户覆盖）。
type KeyMap struct {
	byAction map[string][]string
}

// NewKeyMap 用默认表建映射；overrides 是 config.shortcut_overrides，
// 只认 "images.<action>" 前缀的条目；fullscreen 兼容旧的 images.immersive 覆盖。
func NewKeyMap(overrides map[string]string) KeyMap {
	m := KeyMap{byAction: map[string][]string{}}
	for _, d := range SHORTCUTS {
		m.byAction[d.Action] = SplitKeys(d.Keys)
	}
	prefix := Scope + "."
	for k, v := range overrides {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		action := strings.TrimPrefix(k, prefix)
		if _, ok := m.byAction[action]; ok {
			m.byAction[action] = SplitKeys(v)
		}
	}
	if _, ok := overrides[prefix+"fullscreen"]; !ok {
		if v, ok := overrides[prefix+"immersive"]; ok {
			m.byAction["fullscreen"] = SplitKeys(v)
		}
	}
	return m
}

func SplitKeys(s string) []string {
	parts := strings.Split(s, "|")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Resolve 把 chord 翻译成动作 id；无匹配返回 ""。chord 形如 "ctrl+w" / "f11" / "left"。
func (m KeyMap) Resolve(chord string) string {
	chord = normalizeChord(chord)
	// 排序保证确定性：同一 chord 映射到多个动作时取字典序最小的动作 id。
	actions := make([]string, 0, len(m.byAction))
	for action, keys := range m.byAction {
		for _, k := range keys {
			if normalizeChord(k) == chord {
				actions = append(actions, action)
				break
			}
		}
	}
	if len(actions) == 0 {
		return ""
	}
	sort.Strings(actions)
	return actions[0]
}

// FirstKey 返回动作的第一个等价键位（菜单提示用）。
func (m KeyMap) FirstKey(action string) string {
	keys := m.byAction[action]
	if len(keys) == 0 {
		return ""
	}
	return keys[0]
}

// KeysOf 返回动作的键位提示（用 / 连接），帮助面板用。
func (m KeyMap) KeysOf(action string) string {
	return strings.Join(m.byAction[action], " / ")
}

// KeysWith 返回某动作当前生效的键位串（用于设置页展示）。
func (m KeyMap) KeysWith(action string) string {
	return strings.Join(m.byAction[action], "|")
}

// normalizeChord 统一大小写与分隔符：Ctrl+W / ctrl+w / CTRL+W → ctrl+w。
func normalizeChord(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	parts := strings.Split(s, "+")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return strings.Join(parts, "+")
}

// PrettyKeys 把键位串转成展示文本（left|up|pageup → ← / ↑ / PgUp）。
func PrettyKeys(s string) string {
	names := map[string]string{
		"left": "←", "up": "↑", "right": "→", "down": "↓",
		"pageup": "PgUp", "pagedown": "PgDn", "escape": "Esc",
		"space": "Space", "ctrl": "Ctrl", "alt": "Alt", "shift": "Shift",
	}
	var parts []string
	for _, chord := range SplitKeys(s) {
		segs := strings.Split(chord, "+")
		for i, seg := range segs {
			low := strings.ToLower(strings.TrimSpace(seg))
			if pretty, ok := names[low]; ok {
				segs[i] = pretty
			} else if len(low) == 1 {
				segs[i] = strings.ToUpper(low)
			} else if strings.HasPrefix(low, "f") && len(low) <= 3 {
				segs[i] = strings.ToUpper(low)
			} else {
				segs[i] = seg
			}
		}
		parts = append(parts, strings.Join(segs, "+"))
	}
	return strings.Join(parts, " / ")
}

// Action 是快捷键对应的动作枚举（供 UI 分发用）。
type Action string

const (
	ActClose      Action = "close"
	ActEscape     Action = "escape"
	ActPrev       Action = "prev"
	ActNext       Action = "next"
	ActFirst      Action = "first"
	ActLast       Action = "last"
	ActToggleFit  Action = "toggle-fit"
	ActFitWindow  Action = "fit-window"
	ActActual     Action = "actual-size"
	ActFitWidth   Action = "fit-width"
	ActZoomIn     Action = "zoom-in"
	ActZoomOut    Action = "zoom-out"
	ActSlideshow  Action = "slideshow"
	ActInfo       Action = "info"
	ActHistogram  Action = "histogram"
	ActStrip      Action = "strip"
	ActPathbar    Action = "pathbar"
	ActFullscreen Action = "fullscreen"
	ActCopyImage  Action = "copy-image"
	ActPick       Action = "pick"
	ActCopyColor  Action = "copy-color"
	ActHelp       Action = "help"
)
