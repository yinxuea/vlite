package shell

import (
	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/fluent"
)

// applyFluentTheme 让窗口使用 Windows 11 Fluent（WinUI）调色板：
// 中性层色阶、4px 控件圆角、系统强调色，并跟随桌面高对比度/文字缩放。
// 浅色/深色由 mygo.Theme.SetSource 控制（设置页切换即时生效）；
// 令牌定义在 internal/fluent，与图片查看器等工具窗口共用。
func applyFluentTheme(c *ui.Context) {
	fluent.Apply(c)
}

// 图标构造器与跨窗口共用图标均来自 internal/fluent。
var (
	iconLogo        = fluent.IconLogo
	iconDashboard   = fluent.Icon(`<rect x="3" y="3" width="5.5" height="5.5" rx="1"/><rect x="11.5" y="3" width="5.5" height="5.5" rx="1"/><rect x="3" y="11.5" width="5.5" height="5.5" rx="1"/><rect x="11.5" y="11.5" width="5.5" height="5.5" rx="1"/>`)
	iconRecent      = fluent.Icon(`<circle cx="10" cy="10" r="7"/><path d="M10 6v4l2.5 1.5"/>`)
	iconImages      = fluent.IconLogo
	iconVideo       = fluent.Icon(`<rect x="2.5" y="4.5" width="15" height="11" rx="2.5"/><path d="M8.5 7.5l4 2.5-4 2.5z" fill="currentColor" stroke="none"/>`)
	iconSettings    = fluent.Icon(`<circle cx="10" cy="10" r="2.5"/><path d="M10 2.5v2M10 15.5v2M2.5 10h2M15.5 10h2M4.7 4.7l1.4 1.4M13.9 13.9l1.4 1.4M15.3 4.7l-1.4 1.4M6.1 13.9l-1.4 1.4"/>`)
	iconIntegration = fluent.Icon(`<path d="M8.5 11.5a3 3 0 0 0 4.2 0l2-2a3 3 0 0 0-4.2-4.2l-1 1"/><path d="M11.5 8.5a3 3 0 0 0-4.2 0l-2 2a3 3 0 0 0 4.2 4.2l1-1"/>`)
	iconChevron     = fluent.Icon(`<path d="M8 5l5 5-5 5"/>`)
	iconSidebar     = fluent.Icon(`<rect x="2.5" y="3.5" width="15" height="13" rx="2.5"/><path d="M7.5 3.5v13"/>`)
	iconFile        = fluent.Icon(`<path d="M5.5 2.5h6l3 3v10a1.5 1.5 0 0 1-1.5 1.5h-7.5A1.5 1.5 0 0 1 4 15.5V4A1.5 1.5 0 0 1 5.5 2.5z"/><path d="M11.5 2.5v3h3"/>`)
	iconInfo        = fluent.IconInfo
	iconFolder      = fluent.IconFolder
	iconKeys        = fluent.IconKeys
)

// iconForPage 按页面/工具选择导航图标；未知工具用文件夹图标兜底。
func iconForPage(p Page) *ui.SVG {
	switch p {
	case PageDashboard:
		return iconDashboard
	case PageRecent:
		return iconRecent
	case PageSettings:
		return iconSettings
	case PageIntegration:
		return iconIntegration
	}
	if id, ok := ToolPageID(p); ok {
		switch id {
		case "images":
			return iconImages
		case "video":
			return iconVideo
		}
	}
	return iconFolder
}
