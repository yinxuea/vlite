// Package ui 的视频窗口主题：与底座、图片查看器共用 internal/fluent 的
// Windows 11 Fluent 浅/深主题令牌与系统强调色（vlite-fluent-ui 技能）。
package ui

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/fluent"
	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
)

// applyVideoTheme 让视频窗口跟随主程序的浅/深主题与系统强调色，
// 设置页切换主题时即时同步到所有已打开的视频窗口。
func applyVideoTheme(c *ui.Context) {
	fluent.Apply(c)
}

// 微动效令牌统一来自 internal/fluent（底座与图片查看器共用），
// 包括 ReduceMotion 下的即时切换。

// 20×20 线性 SVG 图标集（禁止用 emoji/文字字形充当图标）。
var (
	iconPlay         = fluent.Icon(`<path d="M7 4v12l9-6z" fill="currentColor" stroke="none"/>`)
	iconPause        = fluent.Icon(`<rect x="5.5" y="4" width="3.5" height="12" rx="1" fill="currentColor" stroke="none"/><rect x="11" y="4" width="3.5" height="12" rx="1" fill="currentColor" stroke="none"/>`)
	iconReplay       = fluent.Icon(`<path d="M4 10a6 6 0 1 0 2-4.5"/><path d="M4 3.5V6h2.5"/>`)
	iconVolume       = fluent.Icon(`<path d="M3 8h3l4-3.5v11L6 12H3z"/><path d="M13 7a4 4 0 0 1 0 6"/>`)
	iconVolumeLow    = fluent.Icon(`<path d="M3 8h3l4-3.5v11L6 12H3z"/><path d="M13 9a2 2 0 0 1 0 2"/>`)
	iconMuted        = fluent.Icon(`<path d="M3 8h3l4-3.5v11L6 12H3z"/><path d="M13 7l4 6M17 7l-4 6"/>`)
	iconFull         = fluent.Icon(`<path d="M3 7V3h4M13 3h4v4M17 13v4h-4M7 17H3v-4"/>`)
	iconRestore      = fluent.Icon(`<path d="M7 3v4H3M13 3v4h4M17 13v4h-4M7 17v-4H3"/>`)
	iconLoop         = fluent.Icon(`<path d="M4 8a6 6 0 0 1 10.5-3.5L16.5 6M16 12a6 6 0 0 1-10.5 3.5L3.5 14"/><path d="M16.5 3v3h-3M3.5 17v-3h3"/>`)
	iconLoopOff      = fluent.Icon(`<path d="M4 8a6 6 0 0 1 10.5-3.5L16.5 6M16 12a6 6 0 0 1-10.5 3.5L3.5 14"/><path d="M16.5 3v3h-3M3.5 17v-3h3"/><path d="M3 3l14 14"/>`)
	iconCamera       = fluent.Icon(`<path d="M3 6.5h3l1.2-2h5.6L14 6.5h3v9H3z"/><circle cx="10" cy="11" r="2.8"/>`)
	iconFolder       = fluent.IconFolder
	iconKeys         = fluent.IconKeys
	iconOpen         = fluent.Icon(`<path d="M3 7V4.5A1.5 1.5 0 0 1 4.5 3H8l1.5 1.5h6A1.5 1.5 0 0 1 17 6v1"/><path d="M3 8h14v7.5A1.5 1.5 0 0 1 15.5 17h-11A1.5 1.5 0 0 1 3 15.5z"/>`)
	iconChevronLeft  = fluent.IconChevronLeft
	iconChevronRight = fluent.IconChevronRight
	iconChevronUp    = fluent.IconChevronUp
	iconInfo         = fluent.IconInfo
	iconCopy         = fluent.Icon(`<rect x="7" y="7" width="10" height="10" rx="1.5"/><path d="M13 7V5A1.5 1.5 0 0 0 11.5 3.5h-7A1.5 1.5 0 0 0 3 5v6.5A1.5 1.5 0 0 0 4.5 13H7"/>`)
	iconMore         = fluent.Icon(`<circle cx="4.5" cy="10" r="1.2" fill="currentColor" stroke="none"/><circle cx="10" cy="10" r="1.2" fill="currentColor" stroke="none"/><circle cx="15.5" cy="10" r="1.2" fill="currentColor" stroke="none"/>`)
	iconList         = fluent.Icon(`<path d="M3 5h14M3 10h14M3 15h14"/>`)
	iconClose        = fluent.Icon(`<path d="M5 5l10 10M15 5L5 15"/>`)
	iconArrowUp      = fluent.Icon(`<path d="M10 16V4M5 9l5-5 5 5"/>`)
	iconArrowDown    = fluent.Icon(`<path d="M10 4v12M5 11l5 5 5-5"/>`)
)

var (
	pageStyle      = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background), s.TextColor(s.Palette.Text))
	titleBarStyle  = s.Of(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(8), s.Padding(0, 12), s.Background(s.Palette.Surface), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border))
	titleTextStyle = s.Of(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text), s.NoShrink(true))
	stageStyle     = s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Position(s.Relative), s.Background(s.Palette.Background))
	// 画面本身保持黑色影院底，与 Fluent 浅/深外壳分离（与查看器画布一致）。
	videoBoxStyle = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#000000")))
	// 同目录播放列表侧栏：宽度由 Signal 动态给出，Fluent Surface 层 + 1px 右描边。
	playlistSidebarStyle = s.Of(
		s.NoShrink(true), s.Height(s.Fill),
		s.Background(s.Palette.Surface), s.BorderWidth(0, 1, 0, 0), s.BorderColor(s.Palette.Border),
	)
	// 外层裁剪盒负责侧栏展开/收起的宽度动画；拖拽调宽时临时关闭动画以跟手。
	playlistClipStyle = s.Of(s.NoShrink(true), s.Height(s.Fill), s.Overflow(s.Clip))
	// 右边缘 6px 拖拽命中区：可见 1px 描边由侧栏绘制，命中区保持透明。
	playlistSplitterStyle = s.Of(
		s.Width(6), s.NoShrink(true), s.Height(s.Fill),
		s.Cursor(s.CursorResizeColumn), s.Background(s.Transparent),
	)
	playlistSplitterActive = s.Of(s.Background(s.LightDark(s.RGBA(0, 95, 184, 0.35), s.RGBA(96, 205, 255, 0.35))))
	playlistHeaderStyle    = s.Of(
		s.Width(s.Fill), s.Height(40), s.Padding(0, 8, 0, 12),
		s.Align(s.Center), s.Gap(8), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border),
	)
	playlistCountStyle = s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	playlistTitleStyle = s.Of(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text), s.Grow(1))
)

// abMarkerStyle 是进度条上的 A/B 循环区间标记。
func abMarkerStyle(ratio float64) s.Attr {
	return s.Of(
		s.Position(s.Absolute), s.Left(s.Percent(float32(ratio*100))),
		s.Top(4), s.Width(2), s.Height(16), s.Radius(1),
		s.Background(s.Palette.Accent),
	)
}

// subtitleColorFromHex 把 "#RRGGBB" 转成 MyGo 颜色；非法返回零值。
func subtitleColorFromHex(hex string) (s.Color, bool) {
	if len(hex) != 7 || hex[0] != '#' {
		return s.Color{}, false
	}
	v, err := strconv.ParseUint(hex[1:], 16, 32)
	if err != nil {
		return s.Color{}, false
	}
	return s.RGBA(uint8(v>>16), uint8(v>>8), uint8(v), 255), true
}

// subtitleTextColor 按「用户自定义颜色 → ASS 颜色 → 样式预设」的优先级决定文字颜色。
func subtitleTextColor(style int, assColor, custom string) s.Color {
	for _, hex := range []string{custom, assColor} {
		if c, ok := subtitleColorFromHex(hex); ok {
			return c
		}
	}
	if domain.ClampSubtitleStyle(style) == 1 {
		return s.RGBA(255, 230, 120, 255)
	}
	return s.RGBA(255, 255, 255, 255)
}

// subtitleStyleAttr 返回字幕文字/底板样式（含 ASS 覆盖标签与自定义描边）。
func subtitleStyleAttr(style int, fontSize float64, customColor string, outline int, app domain.SubtitleAppearance) s.Attr {
	textColor := subtitleTextColor(style, app.Color, customColor)
	size := float32(fontSize)
	if app.FontSize > 0 {
		size = max(12, min(48, float32(app.FontSize)))
	}
	bg := s.RGBA(0, 0, 0, 0.62)
	pad := float32(12)
	switch domain.ClampSubtitleStyle(style) {
	case 1:
		bg = s.RGBA(0, 0, 0, 0.78)
	case 2:
		bg = s.RGBA(0, 0, 0, 0.92)
		pad = 14
	}
	attr := s.Of(
		s.FontSize(size), s.TextColor(textColor), s.Background(bg),
		s.Padding(4, pad), s.Radius(4),
		s.Align(s.Center), s.Justify(s.Center), s.MaxLines(3), s.Ellipsis("…"),
	)
	if app.Bold {
		attr = s.Of(attr, s.FontWeight(s.Semibold))
	}
	if app.Italic {
		attr = s.Of(attr, s.Italic(true))
	}
	stroke := domain.ClampSubtitleOutline(outline)
	if stroke > 0 {
		if app.Outline > stroke {
			stroke = min(2, app.Outline)
		}
		attr = s.Of(attr, ui.TextStroke(float32(stroke), s.RGBA(0, 0, 0, 0.9)))
	}
	return attr
}

// subtitleSpanAttr 返回 ASS 行内片段覆盖样式（仅覆盖有显式指定的属性）。
func subtitleSpanAttr(sp domain.SubtitleSpan, baseSize float32, customColor string, outline int) s.Attr {
	var parts []s.Attr
	if c, ok := subtitleColorFromHex(sp.Color); ok && customColor == "" {
		if sp.Alpha > 0 {
			// ASS \alpha 为透明度（00 不透明，FF 全透明），折算到文字 alpha。
			v, _ := strconv.ParseUint(strings.TrimPrefix(sp.Color, "#"), 16, 32)
			a := float32(255-min(255, sp.Alpha)) / 255
			c = s.RGBA(uint8(v>>16), uint8(v>>8), uint8(v), a)
		}
		parts = append(parts, s.TextColor(c))
	}
	if sp.FontSize > 0 {
		parts = append(parts, s.FontSize(max(12, min(48, float32(sp.FontSize)))))
	} else {
		parts = append(parts, s.FontSize(baseSize))
	}
	if sp.Bold {
		parts = append(parts, s.FontWeight(s.Semibold))
	}
	if sp.Italic {
		parts = append(parts, s.Italic(true))
	}
	if stroke := domain.ClampSubtitleOutline(outline); stroke > 0 && sp.Outline >= 0 {
		parts = append(parts, ui.TextStroke(float32(max(stroke, min(2, sp.Outline))), s.RGBA(0, 0, 0, 0.9)))
	}
	return s.Of(parts...)
}

// subtitleBoxAttr 返回字幕浮层的位置样式：支持用户位置预设与 ASS \pos/\an。
func subtitleBoxAttr(style, position int, app domain.SubtitleAppearance) s.Attr {
	base := s.Of(s.Position(s.Absolute), s.Padding(0, 24))
	if app.HasPos {
		return s.Of(base,
			s.Left(s.Percent(float32(app.PosX*100))),
			s.Top(s.Percent(float32(app.PosY*100))), s.MaxWidth(s.Percent(80)),
			s.Align(s.Center), s.Justify(s.Center),
		)
	}
	base = s.Of(base, s.Left(0), s.Right(0))
	top := domain.ClampSubtitlePosition(position) == domain.SubtitlePosTop || app.Align >= 7
	if top {
		return s.Of(base, s.Top(24), s.Align(s.Center), s.Justify(s.Center))
	}
	return s.Of(base, s.Bottom(subtitleBottom(style)), s.Align(s.Center), s.Justify(s.Center))
}

// subtitleBottom 返回字幕浮层距底部的距离（高对比档或上移避让档避开传输控件）。
func subtitleBottom(style int) float32 {
	if domain.ClampSubtitleStyle(style) == 2 {
		return 96
	}
	return 72
}

// bookmarkMarkerStyle 是进度条上的时间书签刻度（暖色，与 AB 循环标记区分）。
func bookmarkMarkerStyle(ratio float64) s.Attr {
	return s.Of(
		s.Position(s.Absolute), s.Left(s.Percent(float32(ratio*100))),
		s.MarginLeft(-1), s.Top(6), s.Width(2), s.Height(12), s.Radius(1),
		s.Background(s.Palette.Warning),
	)
}

// hoverPreviewStyle 是进度条悬停/点击缩略图浮层：淡入淡出并跟随进度夹边。
func hoverPreviewStyle(ratio float64) s.Attr {
	return s.Of(
		s.Position(s.Absolute), s.Left(s.Percent(float32(ratio*100))),
		s.Bottom(28), s.MarginLeft(-domain.HoverThumbWidth/2),
		s.Width(domain.HoverThumbWidth), s.Gap(4), s.Align(s.Center),
		s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)),
		fluent.DynamicMotion(fluent.FadeMotion),
	)
}

// hudStyle 是拖动上拉秒级 HUD 浮层：淡入淡出并跟随进度夹边。
func hudStyle(ratio float64) s.Attr {
	return s.Of(
		s.Position(s.Absolute), s.Left(s.Percent(float32(ratio*100))),
		s.Bottom(28), s.MarginLeft(-domain.HudWidth/2),
		s.Width(domain.HudWidth), s.Gap(6), s.Align(s.Center),
		s.Padding(8), s.Radius(8),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)),
		fluent.DynamicMotion(fluent.FadeMotion),
	)
}

// pullTipStyle 是「向上拖动 · 按秒微调」提示条：Accent 实底 + AccentText 文字，
// 完全不透明、高对比，避免在画面上发虚看不清；悬停只做实底颜色平滑过渡。
func pullTipStyle() s.Attr {
	return s.Of(
		s.Width(domain.HoverThumbWidth), s.Height(20),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center), s.Gap(4), s.Radius(4),
		s.Background(s.Palette.Accent),
		s.Hover(s.Background(s.Palette.AccentHover)),
		fluent.DynamicMotion(fluent.HoverMotion),
	)
}

// transportStyle 是 WinUI 3 单行传输控件（IsCompact=true）整条浮层：
// 与主题同步的半透明 Surface、1px 描边、顶左/顶右 8px 圆角，整条一起出现/隐藏。
func transportStyle() s.Attr {
	return s.Of(
		s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.Padding(8, 12),
		s.Radius(8, 8, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.Border),
		s.Background(s.LightDark(s.RGBA(255, 255, 255, 0.94), s.RGBA(32, 32, 32, 0.94))),
		s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)),
		fluent.DynamicMotion(fluent.FadeMotion),
	)
}

// playBtnStyle 是 32px 圆形主播放按钮（Fluent Accent 实底 + AccentText 图标）。
// 必须显式清零 Button 默认的 Padding(6,14)，否则内容区只剩 20×4 会把图标挤歪。
func playBtnStyle() s.Attr {
	return s.Of(
		s.Width(32), s.Height(32), s.Padding(0), s.Radius(16), s.BorderWidth(0),
		s.Align(s.Center), s.Justify(s.Center), s.Gap(0),
		s.Background(s.Palette.Accent),
		s.Hover(s.Background(s.Palette.AccentHover)),
		s.Pressed(s.Background(s.Palette.AccentPressed)),
		fluent.DynamicMotion(fluent.HoverMotion),
	)
}

func ctrlBtnStyle() s.Attr {
	return s.Of(
		s.Height(32), s.MinWidth(32), s.Padding(0, 8), s.Radius(4),
		s.BorderWidth(0), s.Background(s.Transparent),
		s.FontSize(12), s.TextColor(s.Palette.Text),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.Pressed(s.Background(s.Palette.SurfacePressed)),
		fluent.DynamicMotion(fluent.HoverMotion),
	)
}

func ctrlBtnActiveStyle() s.Attr {
	return s.Of(
		s.Height(32), s.MinWidth(32), s.Padding(0, 8), s.Radius(4),
		s.BorderWidth(0), s.Background(s.LightDark(s.RGBA(0, 95, 184, 0.12), s.RGBA(96, 205, 255, 0.16))),
		s.FontSize(12), s.TextColor(s.Palette.Accent),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.Pressed(s.Background(s.Palette.SurfacePressed)),
		fluent.DynamicMotion(fluent.HoverMotion),
	)
}

func timeStyle() s.Attr {
	return s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.NoShrink(true), s.MinWidth(80))
}

func overlayBackdrop() s.Attr {
	return s.Of(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
		s.Background(s.LightDark(s.RGBA(0, 0, 0, 0.25), s.RGBA(0, 0, 0, 0.40))),
		s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)),
		fluent.DynamicMotion(fluent.FadeMotion),
	)
}

func overlayCenter() s.Attr {
	return s.Of(s.Position(s.Absolute), s.Align(s.Center), s.Justify(s.Center), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0))
}

func overlayPanel() s.Attr {
	return s.Of(
		s.Width(420), s.Padding(20), s.Radius(8),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Gap(12), s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)),
		fluent.DynamicMotion(fluent.FadeMotion),
	)
}

var (
	panelTitle = s.Of(s.FontSize(16), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
	keyChip    = s.Of(s.FontSize(11), s.TextColor(s.Palette.Text), s.Padding(2, 6), s.Radius(4), s.Background(s.Palette.SurfaceHover), s.NoShrink(true))
)

func menuItemStyle(active bool) s.Attr {
	base := s.Of(
		s.Width(s.Fill), s.Height(32), s.Padding(0, 10), s.Radius(4),
		s.Align(s.Center), s.Gap(10), s.BorderWidth(0), s.Background(s.Transparent),
		s.FontSize(13), s.TextColor(s.Palette.Text),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.Pressed(s.Background(s.Palette.SurfacePressed)),
	)
	if active {
		base = s.Of(base, s.Background(s.LightDark(s.RGBA(0, 95, 184, 0.10), s.RGBA(96, 205, 255, 0.14))), s.TextColor(s.Palette.Accent))
	}
	return fluent.WithMotion(base, fluent.HoverMotion)
}
