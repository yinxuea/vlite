package fluent

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// VLite 窗口共用的微动效令牌：只做颜色与透明度过渡，不做位移/缩放入场；
// 系统「减少动态效果」下由 Motion 切到 NoMotion 立即到位。
// 底座、图片查看器、视频播放器、通知浮层共用同一套时长与缓动，避免观感漂移。
var (
	// HoverMotion 用于按钮/菜单项/缩略图等悬停与按下的颜色过渡。
	HoverMotion = &ui.Transition{
		Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true,
	}
	// FadeMotion 用于浮层面板的淡入淡出（不做位移/缩放）。
	FadeMotion = &ui.Transition{
		Animation:    ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut},
		Opacity:      true,
		ExitDuration: 100 * time.Millisecond,
	}
	// SideMotion 用于侧栏/播放列表的宽度过渡与裁剪。
	SideMotion = &ui.Transition{
		Animation: ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut},
		Size:      true,
		Pose:      true,
	}
	// ColorMotion 用于主题浅/深切换时的平滑换色。
	ColorMotion = &ui.Transition{
		Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true,
	}
	// NoMotion 是「减少动态效果」下的即时令牌：负时长让颜色/透明度也不过渡。
	NoMotion = &ui.Transition{
		Animation:    ui.Animation{Duration: -1},
		ExitDuration: -1,
	}
)

// ReduceMotion 报告当前窗口是否启用了系统「减少动态效果」。
func ReduceMotion() bool { return ui.Current().Preferences().ReduceMotion }

// Motion 按系统「减少动态效果」选择动效令牌或即时切换。
// MyGo 的 Transition 在 ReduceMotion 下仍会过渡颜色与透明度（只跳过位移/缩放），
// 因此这里显式返回负时长令牌，保证浮层与悬停色都立即到位。
func Motion(t *ui.Transition) s.Attr {
	if ReduceMotion() {
		return ui.Animate(NoMotion)
	}
	return ui.Animate(t)
}

// DynamicMotion 延迟到样式解析时再按 ReduceMotion 选择动效，
// 因此可用于包级样式常量（初始化期还没有窗口上下文）。
func DynamicMotion(t *ui.Transition) s.Attr {
	return s.Dynamic(func() s.Attr { return Motion(t) })
}

// WithMotion 把动效令牌接到样式上，并在 ReduceMotion 变化时即时重算。
func WithMotion(base s.Attr, t *ui.Transition) s.Attr {
	return s.Of(base, DynamicMotion(t))
}
