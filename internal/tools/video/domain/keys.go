// Package domain 的视频快捷键：作用域、默认表与键位映射，对应 Rust player/keys.rs。
// 作用域 "video" 与 images 隔离：Config.shortcut_overrides 用 "video.<action>" 存覆盖。
package domain

import "strings"

// Scope 是视频工具的作用域 id，也是配置里的键前缀。
const Scope = "video"

// ShortcutDef 是一条动作的默认键位与说明（与 tools.ShortcutDef 对齐）。
type ShortcutDef struct {
	Action string
	Keys   string // 用 | 分隔等价键
	Label  string
}

// Shortcuts 是唯一权威：窗口级快捷键注册、底座工具页、帮助面板都读它。
var Shortcuts = []ShortcutDef{
	{"toggle-play", "space", "播放 / 暂停"},
	{"seek-back", "left", "后退 5 秒"},
	{"seek-forward", "right", "前进 5 秒"},
	{"volume-up", "up", "音量增大"},
	{"volume-down", "down", "音量减小"},
	{"mute", "m", "静音开关"},
	{"speed-down", "[", "减速"},
	{"speed-up", "]", "加速"},
	{"prev-file", "pageup", "同目录上一个"},
	{"next-file", "pagedown", "同目录下一个"},
	{"toggle-loop", "l", "连播开关"},
	{"ab-set-a", "a", "设定 AB 循环 A 点"},
	{"ab-set-b", "b", "设定 AB 循环 B 点"},
	{"ab-clear", "c", "清除 AB 循环"},
	{"frame-step", ".", "逐帧前进（暂停时）"},
	{"frame-step-back", ",", "逐帧后退（暂停时）"},
	{"toggle-bookmark", "k", "添加 / 移除时间书签"},
	{"bookmark-prev", "shift+left", "跳转到上一个书签"},
	{"bookmark-next", "shift+right", "跳转到下一个书签"},
	{"toggle-playlist", "p", "显示 / 隐藏播放列表"},
	{"toggle-bookmarks", "ctrl+b", "显示 / 隐藏书签列表"},
	{"load-subtitle", "s", "加载字幕（.srt / .ass）"},
	{"toggle-subtitle", "v", "显示 / 隐藏字幕"},
	{"subtitle-size", "shift+s", "切换字幕字号"},
	{"subtitle-style-cycle", "shift+v", "切换字幕样式"},
	{"subtitle-offset-back", "<", "字幕提前 0.5 秒"},
	{"subtitle-offset-forward", ">", "字幕延后 0.5 秒"},
	{"cycle-subtitle", "n", "切换同目录字幕"},
	{"capture", "ctrl+s", "截图（存到视频目录）"},
	{"capture-clipboard", "ctrl+c", "复制当前画面到剪贴板"},
	{"open-file", "ctrl+o", "打开其他视频"},
	{"fullscreen", "f", "全屏"},
	{"toggle-on-top", "t", "窗口置顶开关"},
	{"toggle-mini", "ctrl+m", "迷你模式（小窗置顶）"},
	{"help", "?|h", "快捷键帮助"},
	{"escape", "escape", "退出帮助 / 全屏"},
	{"close", "ctrl+w", "关闭窗口"},
}

// KeyMap 把动作映射到当前生效的键位（默认值 + 用户覆盖）。
type KeyMap struct {
	byAction map[string][]string
}

// NewKeyMap 只认 "video.<action>" 前缀的覆盖，与 images 作用域互不影响。
func NewKeyMap(overrides map[string]string) KeyMap {
	m := KeyMap{byAction: map[string][]string{}}
	for _, d := range Shortcuts {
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
	return m
}

// SplitKeys 按 | 拆等价键位，去掉空段。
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

// KeysWith 返回某动作当前生效的键位串（注册窗口级快捷键用）。
func (m KeyMap) KeysWith(action string) string {
	return strings.Join(m.byAction[action], "|")
}
