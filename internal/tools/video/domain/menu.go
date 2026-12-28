// Package domain 的视频右键菜单：动作与快捷键提示的唯一权威，
// 与 player/keys.rs 的默认表保持一致；ui 只负责渲染。
package domain

// MenuAction 是右键菜单的一个可执行动作。
type MenuAction string

const (
	MenuPlayPause      MenuAction = "toggle-play"
	MenuPrevFile       MenuAction = "prev-file"
	MenuNextFile       MenuAction = "next-file"
	MenuRate           MenuAction = "rate-menu"
	MenuMute           MenuAction = "mute"
	MenuToggleLoop     MenuAction = "toggle-loop"
	MenuCapture        MenuAction = "capture"
	MenuCopyFrame      MenuAction = "capture-clipboard"
	MenuBookmark       MenuAction = "bookmark-menu"
	MenuToggleBookmark MenuAction = "toggle-bookmark"
	MenuBookmarkPrev   MenuAction = "bookmark-prev"
	MenuBookmarkNext   MenuAction = "bookmark-next"
	MenuClearBookmarks MenuAction = "clear-bookmarks"
	MenuFullscreen     MenuAction = "fullscreen"
	MenuOnTop          MenuAction = "toggle-on-top"
	MenuMini           MenuAction = "toggle-mini"
	MenuOpenFile       MenuAction = "open-file"
	MenuSubtitle       MenuAction = "load-subtitle"
	MenuAudioTrack     MenuAction = "audio-track"
	MenuSubtitleTrack  MenuAction = "subtitle-track"
	MenuCycleSubtitle  MenuAction = "cycle-subtitle"
	MenuOffsetBack     MenuAction = "subtitle-offset-back"
	MenuOffsetForward  MenuAction = "subtitle-offset-forward"
	MenuOffsetReset    MenuAction = "subtitle-offset-reset"
	MenuReveal         MenuAction = "reveal"
	MenuCopyPath       MenuAction = "copy-path"
	MenuHelp           MenuAction = "help"
)

// MenuEntry 是一条菜单项；Hint 为 "" 表示分隔线。
type MenuEntry struct {
	Action MenuAction
	Hint   string
}

// Separator 返回一条菜单分隔线。
func Separator() MenuEntry { return MenuEntry{} }

// MenuItems 是右键菜单的固定结构。动态文案（播放/暂停、静音/取消静音等）
// 由 ui 根据当前状态生成，避免两份状态判断漂移。
func MenuItems() []MenuEntry {
	return []MenuEntry{
		{Action: MenuPlayPause, Hint: "Space"},
		Separator(),
		{Action: MenuPrevFile, Hint: "PgUp"},
		{Action: MenuNextFile, Hint: "PgDn"},
		{Action: MenuRate, Hint: "[ / ]"},
		Separator(),
		{Action: MenuMute, Hint: "M"},
		{Action: MenuToggleLoop, Hint: "L"},
		{Action: MenuCapture, Hint: "Ctrl+S"},
		{Action: MenuCopyFrame, Hint: "Ctrl+C"},
		{Action: MenuBookmark, Hint: "K"},
		{Action: MenuFullscreen, Hint: "F"},
		{Action: MenuOnTop, Hint: "T"},
		{Action: MenuMini, Hint: "Ctrl+M"},
		Separator(),
		{Action: MenuOpenFile, Hint: "Ctrl+O"},
		{Action: MenuSubtitle, Hint: "S"},
		{Action: MenuAudioTrack, Hint: ""},
		{Action: MenuSubtitleTrack, Hint: ""},
		{Action: MenuCycleSubtitle, Hint: "N"},
		{Action: MenuOffsetBack, Hint: "<"},
		{Action: MenuOffsetForward, Hint: ">"},
		{Action: MenuOffsetReset, Hint: ""},
		{Action: MenuReveal, Hint: ""},
		{Action: MenuCopyPath, Hint: ""},
		Separator(),
		{Action: MenuHelp, Hint: "?"},
	}
}

// MenuBookmarkState 是当前播放位置附近的书签状态，供 MenuLabel 生成动态文案。
type MenuBookmarkState struct {
	Seconds float64
	Has     bool
}

// CaptureFormat 作为 MenuLabel 的可选变参传入，使截图菜单项显示当前保存格式。
type CaptureFormat int

// MenuLabel 返回某动作在当前状态下的显示文案。
// 可选变参兼容只传前 6 个状态的调用点：bool 表示迷你模式，int 表示当前字幕偏移毫秒数，
// MenuBookmarkState 表示当前位置是否已有书签，CaptureFormat 表示截图保存格式。
func MenuLabel(action MenuAction, playing, muted, loop, fullscreen, onTop bool, extra ...any) string {
	var isMini bool
	var offsetMs, format int
	var bm MenuBookmarkState
	for _, v := range extra {
		switch x := v.(type) {
		case bool:
			isMini = x
		case int:
			offsetMs = x
		case CaptureFormat:
			format = int(x)
		case MenuBookmarkState:
			bm = x
		}
	}
	switch action {
	case MenuPlayPause:
		if playing {
			return "暂停"
		}
		return "播放"
	case MenuPrevFile:
		return "上一个视频"
	case MenuNextFile:
		return "下一个视频"
	case MenuRate:
		return "倍速…"
	case MenuMute:
		if muted {
			return "取消静音"
		}
		return "静音"
	case MenuToggleLoop:
		if loop {
			return "关闭连播"
		}
		return "开启连播"
	case MenuCapture:
		if ClampCaptureFormat(format) == CaptureFormatJPEG {
			return "截图（JPEG）"
		}
		return "截图（PNG）"
	case MenuCopyFrame:
		return "复制当前画面"
	case MenuBookmark:
		return "时间书签"
	case MenuToggleBookmark:
		if bm.Has {
			return "移除书签 " + Clock(bm.Seconds)
		}
		return "添加书签"
	case MenuBookmarkPrev:
		return "上一个书签"
	case MenuBookmarkNext:
		return "下一个书签"
	case MenuClearBookmarks:
		return "清空本片书签"
	case MenuFullscreen:
		if fullscreen {
			return "退出全屏"
		}
		return "全屏"
	case MenuOnTop:
		if onTop {
			return "取消置顶"
		}
		return "置顶窗口"
	case MenuMini:
		if isMini {
			return "退出迷你模式"
		}
		return "迷你模式"
	case MenuOpenFile:
		return "打开其他视频…"
	case MenuSubtitle:
		return "加载字幕…"
	case MenuAudioTrack:
		return "音轨…"
	case MenuSubtitleTrack:
		return "字幕轨道…"
	case MenuCycleSubtitle:
		return "切换同目录字幕"
	case MenuOffsetBack:
		return "字幕提前 0.5 秒"
	case MenuOffsetForward:
		return "字幕延后 0.5 秒"
	case MenuOffsetReset:
		if offsetMs != 0 {
			return "重置字幕延迟（延迟 " + FormatSubtitleOffset(-offsetMs) + "）"
		}
		return "重置字幕延迟"
	case MenuReveal:
		return "在文件夹中显示"
	case MenuCopyPath:
		return "复制文件路径"
	case MenuHelp:
		return "快捷键"
	default:
		return ""
	}
}

// MenuPlace 把右键菜单左上角夹进画布内，越界时向左/上翻转。
func MenuPlace(x, y, w, h, areaW, areaH float64) (float64, float64) {
	const pad = 8.0
	if areaW <= 0 || areaH <= 0 {
		return pad, pad
	}
	if x+w+pad > areaW {
		x -= w + 2*pad
	}
	if y+h+pad > areaH {
		y -= h + 2*pad
	}
	if x < pad {
		x = pad
	}
	if y < pad {
		y = pad
	}
	if x+w+pad > areaW {
		x = areaW - w - pad
	}
	if y+h+pad > areaH {
		y = areaH - h - pad
	}
	return max(x, pad), max(y, pad)
}
