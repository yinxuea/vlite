// Package fluent 是 VLite 窗口共用的 Windows 11 Fluent（WinUI）主题令牌：
// 底座窗口与图片查看器等工具窗口共用同一套浅/深色阶、圆角与桌面偏好接入
// （系统强调色、高对比度、文字缩放），保证各窗口与主程序主题一致。
package fluent

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Apply 让窗口使用 Fluent 浅/深主题：跟随系统强调色与辅助功能设置，
// 浅/深由 mygo.Theme.SetSource 控制（设置页切换即时同步到所有窗口）。
func Apply(c *ui.Context) {
	// 在视图构建期读取桌面偏好，不应被视为漏绑定的 Signal 读取。
	prefs := ui.Untrack(func() ui.Preferences { return c.Preferences() })
	light, dark := Themes(prefs)
	c.SetThemes(light, dark)
}

// Themes 返回 Fluent 浅色/深色主题；强调色和辅助功能设置来自桌面。
func Themes(prefs ui.Preferences) (*ui.Theme, *ui.Theme) {
	light := &ui.Theme{
		Background:      s.Hex("#F3F3F3"),
		Surface:         s.Hex("#FFFFFF"),
		SurfaceHover:    s.Hex("#F0F0F0"),
		SurfacePressed:  s.Hex("#E8E8E8"),
		Border:          s.Hex("#E5E5E5"),
		Text:            s.Hex("#1B1B1B"),
		TextMuted:       s.Hex("#5F5F5F"),
		Accent:          s.Hex("#005FB8"),
		AccentHover:     s.Hex("#1A6FC4"),
		AccentPressed:   s.Hex("#3A7DBF"),
		AccentText:      s.Hex("#FFFFFF"),
		InactiveAccent:  s.Hex("#9A9A9A"),
		Danger:          s.Hex("#C42B1C"),
		Warning:         s.Hex("#9D5D00"),
		Success:         s.Hex("#0F7B0F"),
		Selection:       s.RGBA(0, 95, 184, 0.25),
		Focus:           s.RGBA(0, 95, 184, 0.75),
		FocusRingWidth:  2,
		FocusRingOffset: 1,
		Scrollbar:       s.RGBA(0, 0, 0, 0.35),
		Radius:          4,
		FontSize:        14,
		Spacing:         4,
	}
	dark := &ui.Theme{
		Dark:            true,
		Background:      s.Hex("#202020"),
		Surface:         s.Hex("#2C2C2C"),
		SurfaceHover:    s.Hex("#333333"),
		SurfacePressed:  s.Hex("#3D3D3D"),
		Border:          s.Hex("#3D3D3D"),
		Text:            s.Hex("#FFFFFF"),
		TextMuted:       s.Hex("#C5C5C5"),
		Accent:          s.Hex("#60CDFF"),
		AccentHover:     s.Hex("#57B8E5"),
		AccentPressed:   s.Hex("#4CA6CF"),
		AccentText:      s.Hex("#000000"),
		InactiveAccent:  s.Hex("#9A9A9A"),
		Danger:          s.Hex("#FF99A4"),
		Warning:         s.Hex("#FCE100"),
		Success:         s.Hex("#6CCB5F"),
		Selection:       s.RGBA(96, 205, 255, 0.35),
		Focus:           s.RGBA(96, 205, 255, 0.75),
		FocusRingWidth:  2,
		FocusRingOffset: 1,
		Scrollbar:       s.RGBA(255, 255, 255, 0.4),
		Radius:          4,
		FontSize:        14,
		Spacing:         4,
	}
	return light.WithPreferences(prefs), dark.WithPreferences(prefs)
}
