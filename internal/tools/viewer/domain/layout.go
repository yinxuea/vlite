// Package viewer 的布局自适应：按窗口尺寸与用户偏好决定显示哪几条界面带。
// 对应 Rust viewer/layout.rs：缩略图条高 < 520 收起，底栏高 < 420 收起，
// 标题栏保留（全屏时全部隐藏）。
package domain

const (
	TitleBarHeight = 32.0
	BarHeight      = 32.0

	StripMinWindowHeight = 520.0
	BarMinWindowHeight   = 420.0
)

// Layout 是一次布局计算的结果：哪几条带占位置，以及缩略图条高度。
type Layout struct {
	Titlebar    bool
	Strip       bool
	Bar         bool
	StripHeight float64
}

// ComputeLayout 按客户区尺寸、全屏标志与“用户是否留着缩略图条”算布局。
func ComputeLayout(width, height float64, immersive, stripPref bool, stripHeight float64) Layout {
	if stripHeight <= 0 {
		stripHeight = StripHeightDefault
	}
	if immersive {
		return Layout{StripHeight: stripHeight}
	}
	return Layout{
		Titlebar:    true,
		Strip:       stripPref && height >= StripMinWindowHeight,
		Bar:         height >= BarMinWindowHeight,
		StripHeight: stripHeight,
	}
}

// Chrome 返回这几条带占掉的纵向高度。
func (l Layout) Chrome() float64 {
	total := 0.0
	if l.Titlebar {
		total += TitleBarHeight
	}
	if l.Strip {
		total += l.StripHeight
	}
	if l.Bar {
		total += BarHeight
	}
	return total
}

// Viewport 返回画布可用尺寸；高度至少 1，避免倍率除出 NaN。
func (l Layout) Viewport(width, height float64) (float64, float64) {
	vh := height - l.Chrome()
	if vh < 1 {
		vh = 1
	}
	return width, vh
}
