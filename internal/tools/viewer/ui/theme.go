package viewerui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/fluent"
)

// navArrowMotion 驱动翻页箭头的淡入淡出与悬停/按下颜色过渡（150ms ease-out）。
// 其余悬停/淡入淡出/ReduceMotion 令牌全部共用 internal/fluent。
var navArrowMotion = &ui.Transition{
	Animation: ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut},
	Colors:    true,
	Opacity:   true,
}

// applyViewerTheme 让查看器窗口跟随主程序的 Windows 11 Fluent 主题：
// 与底座共用 internal/fluent 的浅/深色阶与系统强调色，设置页切浅/深色时即时同步
// （不再固定深色外观）。
func applyViewerTheme(c *ui.Context) {
	fluent.Apply(c)
}

// histogramChannelColor 返回直方图数据通道色（随浅/深主题调整透明度与亮度）。
// 它们只用于数据可视化，不用于界面框架；顺序 0=R, 1=G, 2=B, 3=亮度。
func histogramChannelColor(ch int) s.Color {
	switch ch {
	case 0:
		return s.LightDark(s.RGBA(220, 38, 38, 0.60), s.RGBA(255, 99, 99, 0.62))
	case 1:
		return s.LightDark(s.RGBA(22, 163, 74, 0.60), s.RGBA(74, 222, 128, 0.62))
	case 2:
		return s.LightDark(s.RGBA(37, 99, 235, 0.60), s.RGBA(96, 165, 250, 0.62))
	default:
		return s.Palette.Accent
	}
}

var (
	iconViewerLogo   = fluent.IconLogo
	iconViewerInfo   = fluent.IconInfo
	iconViewerFolder = fluent.IconFolder
	iconViewerKeys   = fluent.IconKeys
	// 画布左右翻页箭头：用 SVG chevron 而不是文字字形「‹/›」，避免字体基线导致视觉偏移。
	iconViewerChevronLeft  = fluent.IconChevronLeft
	iconViewerChevronRight = fluent.IconChevronRight
)
