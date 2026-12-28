package dialog

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/fluent"
)

const (
	dialogWidth  = 460
	dialogHeight = 320
)

var (
	iconError   = fluent.Icon(`<circle cx="10" cy="10" r="7.5"/><path d="M7.2 7.2l5.6 5.6M12.8 7.2l-5.6 5.6"/>`)
	iconWarning = fluent.Icon(`<path d="M10 3L17.5 16.5H2.5L10 3z"/><path d="M10 8v4M10 14.2v.2"/>`)
)

// Show 在应用主线程弹出 Fluent 风格的自绘提示窗。
// 与原生 MessageBox 相比：正文是完整的中文说明，原始错误默认收进可折叠区，
// 颜色/圆角/字号与底座、查看器、播放器完全共用语义令牌。
func Show(m Message) {
	mygo.RunOnMain(func() { show(m) })
}

func show(m Message) {
	techOpen := ui.NewSignal(false)
	var win *mygo.Window
	closeDialog := func() {
		if win != nil {
			win.Close()
		}
	}

	win = mygo.NewWindow(mygo.WindowOptions{
		Title:           "VLite",
		Width:           dialogWidth,
		Height:          dialogHeight,
		MinWidth:        380,
		MinHeight:       260,
		DisableResize:   true,
		DisableMinimize: true,
		DisableMaximize: true,
		AlwaysOnTop:     true,
		TitleBarStyle:   mygo.TitleBarHidden,
		TitleBarHeight:  32,
		BackgroundColor: "light-dark(#f3f3f3, #202020)",
		Content:         ui.View(view(m, techOpen, closeDialog)),
	})
}

// view 构造提示窗内容；独立出来便于用 ui.NewTester 验证文案与交互。
func view(m Message, techOpen *ui.Signal[bool], closeDialog func()) func() {
	return func() {
		c := ui.Current()
		fluent.Apply(c)

		// 32px 自绘标题栏：只留拖动区与系统窗口按钮让位，不重复画标题文字。
		bar := c.TitleBar()
		ui.Row().Style(s.Dynamic(func() s.Attr {
			h := float32(32)
			if bar.Get().Height > 0 {
				h = bar.Get().Height
			}
			return s.Of(titleBarStyle(), s.Height(h), s.Padding(0, bar.Get().Right+8, 0, 20))
		})).DragWindow().Children(func() {
			ui.Spacer()
		})

		ui.Box().Style(cardStyle()).Focusable().OnKey(func(e ui.KeyEvent) bool {
			if e.Key == ui.KeyEscape {
				closeDialog()
				return true
			}
			return false
		}).Children(func() {
			ui.Row().Style(headerStyle()).Children(func() {
				ui.Box().Style(iconBoxStyle).Children(func() {
					ui.Icon(iconFor(m.Kind)).Style(s.Of(s.Width(20), s.Height(20), s.TextColor(accentFor(m.Kind))))
				})
				ui.Text(m.Title).Style(titleStyle)
			})
			if m.Detail != "" {
				ui.Text(m.Detail).Style(detailStyle)
			}
			if m.HasTechnical() {
				ui.Column().Style(s.Of(s.Gap(6))).Children(func() {
					ui.Button("").Label("展开或收起技术信息").Style(expandBtnStyle).OnClick(func() {
						techOpen.Set(!techOpen.Get())
					}).Children(func() {
						ui.Icon(fluent.IconChevronRight).Style(s.Dynamic(func() s.Attr {
							a := s.Of(s.Width(14), s.Height(14), s.TextColor(s.Palette.Accent))
							if techOpen.Get() {
								return s.Of(s.Width(14), s.Height(14), s.TextColor(s.Palette.Accent), s.Rotate(90))
							}
							return a
						}))
						ui.Text("技术信息").Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.Accent)))
					})
					ui.Show(techOpen, func() {
						ui.ScrollView().Style(techScrollStyle).Children(func() {
							ui.Text(m.Technical).Style(techTextStyle)
						})
					})
				})
			}
			ui.Spacer()
			ui.Row().Style(actionsStyle).Children(func() {
				ui.Spacer()
				if m.HasAction() {
					label := m.ActionLabel
					fn := m.OnAction
					ui.Button(label).Label(label).Style(secondaryBtnStyle).OnClick(fn)
				}
				ui.Button("知道了").Label("知道了").Style(primaryBtnStyle).OnClick(closeDialog)
			})
		})
	}
}

func iconFor(kind Kind) *ui.SVG {
	switch kind {
	case Warning:
		return iconWarning
	case Error:
		return iconError
	default:
		return fluent.IconInfo
	}
}

func accentFor(kind Kind) s.Color {
	switch kind {
	case Warning:
		return s.Palette.Warning
	case Error:
		return s.Palette.Danger
	default:
		return s.Palette.Accent
	}
}

// 样式全部用 Fluent 语义令牌动态求值，随浅/深主题与系统强调色联动。
func titleBarStyle() s.Attr {
	return s.Of(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(10), s.Padding(0, 16))
}

func cardStyle() s.Attr {
	return s.Of(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Padding(20, 22, 18, 22), s.Gap(14), s.Radius(8),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
	)
}

func headerStyle() s.Attr {
	return s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(12))
}

var iconBoxStyle = s.Of(
	s.Width(36), s.Height(36), s.Radius(8), s.NoShrink(true),
	s.Align(s.Center), s.Justify(s.Center),
	s.Background(s.Palette.SurfaceHover),
)

var titleStyle = s.Of(
	s.FontSize(18), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text),
)

var detailStyle = s.Of(
	s.FontSize(14), s.LineHeight(1.55), s.TextColor(s.Palette.Text),
)

var expandBtnStyle = s.Of(
	s.Height(26), s.Padding(0, 6), s.Radius(4), s.BorderWidth(0),
	s.Background(s.Transparent), s.Align(s.Center), s.Justify(s.Start), s.Gap(4),
	s.Hover(s.Background(s.Palette.SurfaceHover)),
	s.Pressed(s.Background(s.Palette.SurfacePressed)),
	fluent.DynamicMotion(fluent.HoverMotion),
)

var techScrollStyle = s.Of(
	s.MaxHeight(110), s.Padding(10, 12), s.Radius(4),
	s.Background(s.Palette.SurfaceHover), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
)

var techTextStyle = s.Of(
	s.FontSize(12), s.LineHeight(1.5), s.TextColor(s.Palette.TextMuted),
)

var actionsStyle = s.Of(
	s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.NoShrink(true),
)

var secondaryBtnStyle = s.Of(
	s.Height(32), s.Padding(0, 14), s.Radius(4), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
	s.Background(s.Palette.Surface), s.FontSize(13), s.TextColor(s.Palette.Text),
	s.Hover(s.Background(s.Palette.SurfaceHover)),
	s.Pressed(s.Background(s.Palette.SurfacePressed)),
	fluent.DynamicMotion(fluent.HoverMotion),
)

var primaryBtnStyle = s.Of(
	s.Height(32), s.Padding(0, 18), s.Radius(4), s.BorderWidth(0),
	s.Background(s.Palette.Accent), s.FontSize(13), s.TextColor(s.Palette.AccentText),
	s.Hover(s.Background(s.Palette.Accent)),
	s.Pressed(s.Background(s.Palette.Accent)),
)
