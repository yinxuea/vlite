package fluent

import "github.com/egoist/mygo/ui"

// Icon 解析 20×20 的 Fluent 风格线性图标，颜色继承文本颜色。
// 底座、图片查看器、视频播放器共用同一构造器，避免各窗口图标粗细与圆角漂移。
func Icon(shapes string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">` + shapes + `</svg>`))
}

// 跨底座与工具窗口共用的 20×20 图标。
var (
	IconLogo         = Icon(`<rect x="2.5" y="3.5" width="15" height="13" rx="2.5"/><circle cx="7" cy="8" r="1.2"/><path d="M3.5 14l4-4 3 3 2.5-2.5 3.5 3.5"/>`)
	IconInfo         = Icon(`<circle cx="10" cy="10" r="7"/><path d="M10 9v4.5M10 6.5v.2"/>`)
	IconFolder       = Icon(`<path d="M2.5 5.5A1.5 1.5 0 0 1 4 4h3l1.5 1.5H16A1.5 1.5 0 0 1 17.5 7v7A1.5 1.5 0 0 1 16 15.5H4A1.5 1.5 0 0 1 2.5 14z"/>`)
	IconKeys         = Icon(`<rect x="2.5" y="5.5" width="15" height="9" rx="2"/><path d="M5.5 8.5h1M8.5 8.5h1M11.5 8.5h1M14.5 8.5h.2M6.5 11.5h7"/>`)
	IconChevronLeft  = Icon(`<path d="M12.5 4.5L7 10l5.5 5.5"/>`)
	IconChevronRight = Icon(`<path d="M7.5 4.5L13 10l-5.5 5.5"/>`)
	IconChevronUp    = Icon(`<path d="M4.5 12.5L10 7l5.5 5.5"/>`)
)
