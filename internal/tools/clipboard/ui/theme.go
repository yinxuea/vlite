package clipboardui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/fluent"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
)

// applyTheme 让剪贴板窗口跟随主程序的 Fluent 浅/深主题与系统强调色。
func applyTheme(c *ui.Context) { fluent.Apply(c) }

var (
	cBg       = s.Palette.Background
	cSurface  = s.Palette.Surface
	cHover    = s.Palette.SurfaceHover
	cPressed  = s.Palette.SurfacePressed
	cLine     = s.Palette.Border
	cText     = s.Palette.Text
	cMuted    = s.Palette.TextMuted
	cAccent   = s.Palette.Accent
	cAccentH  = s.Palette.AccentHover
	cAccentP  = s.Palette.AccentPressed
	cOnAccent = s.Palette.AccentText
	cDanger   = s.Palette.Danger
	cWarning  = s.Palette.Warning
	cSuccess  = s.Palette.Success
	// 日志 DEBUG/TRACE 与语法高亮用的补充色（跟随浅/深主题）。
	cDebug  = s.LightDark(s.Hex("#0E7490"), s.Hex("#67E8F9"))
	cSubtle = s.LightDark(s.RGBA(0, 0, 0, 0.045), s.RGBA(255, 255, 255, 0.06))

	// 轻微选中底色三档：普通 / 悬停 / 按压。
	// MyGo 的状态层（Hover/Pressed）总覆盖普通属性，激活态样式必须自带同档状态，
	// 否则鼠标停在刚点过的按钮上时会退回中性悬停色，看起来像「切换没生效」。
	cAccentSoft   = s.LightDark(s.RGBA(0, 95, 184, 0.10), s.RGBA(96, 205, 255, 0.14))
	cAccentSoftH  = s.LightDark(s.RGBA(0, 95, 184, 0.16), s.RGBA(96, 205, 255, 0.21))
	cAccentSoftP  = s.LightDark(s.RGBA(0, 95, 184, 0.23), s.RGBA(96, 205, 255, 0.28))
	cDangerSubtle = s.LightDark(s.RGBA(196, 43, 28, 0.10), s.RGBA(255, 153, 164, 0.14))
	cDangerH      = s.LightDark(s.Hex("#A62418"), s.Hex("#FFB0B9"))
	cDangerP      = s.LightDark(s.Hex("#8E1E14"), s.Hex("#FFC3CA"))

	rootStyle = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.TextColor(cText), fluent.DynamicMotion(fluent.ColorMotion))
	titleRow  = s.Of(s.Width(s.Fill), s.NoShrink(true), s.Height(32), s.Align(s.Center), s.Gap(8), s.Padding(0, 10))

	toolbarStyle = s.Of(
		s.Width(s.Fill), s.NoShrink(true), s.Padding(8, 12), s.Gap(10), s.Align(s.Center),
		s.Background(cSurface), s.BorderWidth(0, 0, 1, 0), s.BorderColor(cLine),
	)
	searchInputStyle = s.Of(
		s.Width(220), s.Height(32), s.Radius(4), s.Padding(0, 10),
		s.Background(cBg), s.BorderWidth(1), s.BorderColor(cLine),
		s.FontSize(13), s.TextColor(cText),
		s.FocusWithin(s.BorderColor(cAccent)),
		fluent.DynamicMotion(fluent.ColorMotion),
	)
	toolBtnStyle = s.Of(
		s.Height(30), s.Padding(0, 10), s.Radius(4), s.BorderWidth(1), s.BorderColor(cLine),
		s.Background(cSurface), s.FontSize(12), s.TextColor(cText), s.NoShrink(true),
		s.Hover(s.Background(cHover)), s.Pressed(s.Background(cPressed)),
		fluent.DynamicMotion(fluent.HoverMotion),
	)
	toolBtnActive = s.Of(
		s.Background(cAccentSoft), s.TextColor(cAccent), s.BorderColor(cAccent),
		s.Hover(s.Background(cAccentSoftH), s.TextColor(cAccent), s.BorderColor(cAccent)),
		s.Pressed(s.Background(cAccentSoftP), s.TextColor(cAccent), s.BorderColor(cAccent)),
	)
	// 分段筛选控件：选中项用强调色实心，悬停/按压仍保持强调色家族。
	filterBtnStyle = s.Of(
		s.Height(26), s.Padding(0, 10), s.Radius(4), s.BorderWidth(0),
		s.Background(s.Transparent), s.FontSize(12), s.TextColor(cText), s.NoShrink(true),
		s.Hover(s.Background(cHover)), s.Pressed(s.Background(cPressed)),
		fluent.DynamicMotion(fluent.HoverMotion),
	)
	filterBtnActive = s.Of(
		s.Background(cAccent), s.TextColor(cOnAccent), s.FontWeight(s.Semibold),
		s.Hover(s.Background(cAccentH), s.TextColor(cOnAccent)),
		s.Pressed(s.Background(cAccentP), s.TextColor(cOnAccent)),
	)
	primaryBtnStyle = s.Of(
		s.Height(30), s.Padding(0, 14), s.Radius(4), s.BorderWidth(0),
		s.Background(cAccent), s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(cOnAccent), s.NoShrink(true),
		s.Hover(s.Background(cAccentH)), s.Pressed(s.Background(cAccentP)),
		fluent.DynamicMotion(fluent.HoverMotion),
	)
	smallToolBtn = s.Of(
		s.Height(24), s.Padding(0, 8), s.Radius(4), s.BorderWidth(1), s.BorderColor(cLine),
		s.Background(cBg), s.FontSize(11), s.TextColor(cText), s.NoShrink(true),
		s.Hover(s.Background(cHover)), s.Pressed(s.Background(cPressed)),
		fluent.DynamicMotion(fluent.HoverMotion),
	)
	smallToolBtnActive = s.Of(
		s.Background(cAccentSoft), s.TextColor(cAccent), s.BorderColor(cAccent),
		s.Hover(s.Background(cAccentSoftH), s.TextColor(cAccent), s.BorderColor(cAccent)),
		s.Pressed(s.Background(cAccentSoftP), s.TextColor(cAccent), s.BorderColor(cAccent)),
	)
	// 注意：When 内只能放常量属性，故 dangerBtnStyle 不含 DynamicMotion。
	dangerBtnStyle = s.Of(
		s.Background(cDanger), s.TextColor(cOnAccent), s.BorderColor(cDanger),
		s.Hover(s.Background(cDangerH), s.TextColor(cOnAccent), s.BorderColor(cDangerH)),
		s.Pressed(s.Background(cDangerP), s.TextColor(cOnAccent), s.BorderColor(cDangerP)),
	)
	iconBtnStyle = s.Of(
		s.Width(26), s.Height(26), s.Padding(0), s.Radius(4), s.BorderWidth(0),
		s.Background(s.Transparent), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Hover(s.Background(cHover)), s.Pressed(s.Background(cPressed)),
		fluent.DynamicMotion(fluent.HoverMotion),
	)
	iconDangerBtnStyle = s.Of(
		s.Width(26), s.Height(26), s.Padding(0), s.Radius(4), s.BorderWidth(0),
		s.Background(s.Transparent), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Hover(s.Background(cDangerSubtle)), s.Pressed(s.Background(cDangerSubtle)),
		fluent.DynamicMotion(fluent.HoverMotion),
	)
	icon16     = s.Of(s.Width(16), s.Height(16), s.NoShrink(true), s.TextColor(cMuted))
	icon20     = s.Of(s.Width(20), s.Height(20), s.NoShrink(true), s.TextColor(cAccent))
	metaText   = s.Of(s.FontSize(11), s.TextColor(cMuted), s.SingleLine(true))
	statusText = s.Of(s.FontSize(12), s.TextColor(cMuted))
	statusWarn = s.Of(s.FontSize(12), s.TextColor(cWarning), s.FontWeight(s.Semibold))

	bodyStyle     = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinHeight(0), s.Direction(s.Horizontal))
	listPaneStyle = s.Of(s.Width(360), s.NoShrink(true), s.Height(s.Fill), s.BorderWidth(0, 1, 0, 0), s.BorderColor(cLine), s.Overflow(s.Clip))
	listColumn    = s.Of(s.Width(s.Fill), s.Padding(8), s.Gap(4))
	rowStyle      = s.Of(
		s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8),
		s.Padding(8, 10), s.Radius(4), s.BorderWidth(0), s.Background(s.Transparent),
		s.Hover(s.Background(cHover)), s.Pressed(s.Background(cPressed)),
		fluent.DynamicMotion(fluent.HoverMotion),
	)
	rowSelected = s.Of(
		s.Background(cAccentSoft),
		s.Hover(s.Background(cAccentSoftH)),
		s.Pressed(s.Background(cAccentSoftP)),
	)
	rowIndicator   = s.Of(s.Width(3), s.Height(18), s.Radius(1.5), s.NoShrink(true), s.Background(s.Transparent))
	rowIndicatorOn = s.Of(s.Background(cAccent))
	rowText        = s.Of(s.FontSize(13), s.TextColor(cText), s.SingleLine(true), s.Grow(1), s.MinWidth(0), s.TextAlign(s.Start))

	detailPaneStyle = s.Of(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Direction(s.Vertical))
	detailHeadStyle = s.Of(s.Width(s.Fill), s.NoShrink(true), s.Padding(10, 16), s.Gap(8), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(cLine))
	detailTitle     = s.Of(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(cText), s.Grow(1), s.SingleLine(true))
	detailBodyStyle = s.Of(s.Grow(1), s.MinHeight(0), s.Padding(16), s.Overflow(s.Scroll))
	detailTextStyle = s.Of(s.FontSize(14), s.TextColor(cText))
	editAreaStyle   = s.Of(s.Width(s.Fill), s.MinHeight(260), s.MaxHeight(520), s.Font("monospace"), s.FontSize(13))
	docBadgeStyle   = s.Of(s.Padding(3, 8), s.Radius(4), s.Background(cSubtle), s.FontSize(11), s.TextColor(cMuted), s.NoShrink(true))
	docHeadStyle    = s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.NoShrink(true))
	logRowStyle     = s.Of(s.Width(s.Fill), s.Align(s.Start), s.Gap(8), s.Padding(2, 4), s.Radius(4))
	logLevelStyle   = s.Of(s.FontSize(11), s.FontWeight(s.Semibold), s.Font("monospace"), s.Width(52), s.NoShrink(true), s.Padding(1, 4), s.Radius(3), s.Align(s.Center))
	logTimeStyle    = s.Of(s.FontSize(11), s.TextColor(cMuted), s.Font("monospace"), s.NoShrink(true))
	logMsgStyle     = s.Of(s.FontSize(13), s.TextColor(cText), s.Font("monospace"), s.Grow(1), s.MinWidth(0))
	logFieldStyle   = s.Of(s.FontSize(11), s.TextColor(cMuted), s.Font("monospace"))
	logDetailStyle  = s.Of(s.FontSize(12), s.TextColor(cMuted), s.Font("monospace"), s.Padding(0, 0, 0, 56))
	detailEmpty     = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.Padding(24))
	emptyTitle      = s.Of(s.FontSize(16), s.FontWeight(s.Semibold), s.TextColor(cText))
	emptyDesc       = s.Of(s.FontSize(13), s.TextColor(cMuted), s.TextAlign(s.Center))

	statusBarStyle = s.Of(
		s.Width(s.Fill), s.NoShrink(true), s.Height(32), s.Padding(0, 14),
		s.Align(s.Center), s.Gap(12), s.Background(cSurface), s.BorderWidth(1, 0, 0, 0), s.BorderColor(cLine),
	)

	// 20×20 Fluent 线性图标，统一由 internal/fluent 构造器生成。
	iconText    = fluent.Icon(`<rect x="3" y="3.5" width="14" height="13" rx="2"/><path d="M6.5 7.5h7M6.5 10.5h7M6.5 13.5h4"/>`)
	iconLink    = fluent.Icon(`<path d="M8.5 11.5a3.5 3.5 0 0 0 5 0l2-2a3.5 3.5 0 0 0-5-5l-1 1"/><path d="M11.5 8.5a3.5 3.5 0 0 0-5 0l-2 2a3.5 3.5 0 0 0 5 5l1-1"/>`)
	iconFiles   = fluent.Icon(`<path d="M2.5 6.5A1.5 1.5 0 0 1 4 5h3.2l1.3 1.5H16A1.5 1.5 0 0 1 17.5 8v6.5A1.5 1.5 0 0 1 16 16H4A1.5 1.5 0 0 1 2.5 14.5z"/>`)
	iconImage   = fluent.Icon(`<rect x="2.5" y="3.5" width="15" height="13" rx="2"/><circle cx="7" cy="8" r="1.2"/><path d="M3.5 14l4-4 3 3 2.5-2.5 3.5 3.5"/>`)
	iconPin     = fluent.Icon(`<path d="M11.5 2.5l6 6-2 2-1.5-.5-1.5 3.5v3.5l-1 1-2-3-3.5 1-.5-1.5 3.5-1.5L7.5 9l-.5-1.5 2 2 2-1.5-1.5-1.5z"/>`)
	iconCopy    = fluent.Icon(`<rect x="7" y="7" width="10" height="10" rx="1.5"/><path d="M13 7V4.5A1.5 1.5 0 0 0 11.5 3h-7A1.5 1.5 0 0 0 3 4.5v7A1.5 1.5 0 0 0 4.5 13H7"/>`)
	iconTrash   = fluent.Icon(`<path d="M4 5.5h12M7.5 5.5V3.8h5v1.7M5.5 5.5l.7 10.2h7.6l.7-10.2M8.5 8.5v5M11.5 8.5v5"/>`)
	iconPause   = fluent.Icon(`<path d="M7 4.5v11M13 4.5v11"/>`)
	iconPlay    = fluent.Icon(`<path d="M6.5 4.5l9 5.5-9 5.5z"/>`)
	iconRefresh = fluent.Icon(`<path d="M16 10a6 6 0 1 1-1.8-4.3M16 3.5V6.5H13"/>`)
	iconFolder  = fluent.IconFolder
	iconLogo    = fluent.IconLogo
)

func kindIcon(k string) *ui.SVG {
	switch k {
	case string(domain.KindLink):
		return iconLink
	case string(domain.KindFiles):
		return iconFiles
	case string(domain.KindImage):
		return iconImage
	default:
		return iconText
	}
}
