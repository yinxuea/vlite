// Package window 提供底座与工具窗口共用的窗口几何辅助：
// 显示器工作区选择、多开级联偏移与整数夹取。各工具只需保留自己的尺寸策略。
package window

import "github.com/egoist/mygo"

const (
	// CascadeWrap 是多开级联的绕回组数。
	CascadeWrap = 8
	// CascadeStep 是每多开一个窗口的像素偏移。
	CascadeStep = 24
)

// AllDisplays 返回当前连接的显示器列表；MyGo 尚未启动时返回 nil。
func AllDisplays() []mygo.Display {
	ds := mygo.Screen.Displays()
	if len(ds) == 0 {
		return nil
	}
	return ds
}

// PrimaryWorkArea 取主屏工作区（避开任务栏）；MyGo 尚未启动时返回零值，
// 让纯几何计算退回默认尺寸与居中规则。
func PrimaryWorkArea() mygo.Rectangle {
	ds := AllDisplays()
	for _, d := range ds {
		if d.Primary {
			return d.WorkArea
		}
	}
	if len(ds) > 0 {
		return ds[0].WorkArea
	}
	return mygo.Rectangle{}
}

// ClampInt 把 v 夹进 [lo, hi]；hi < lo 时返回 lo。
func ClampInt(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// WorkAreaFor 选择几何矩形所在的工作区：与哪块屏重叠最多就用哪块；
// 都不重叠（原屏已拔掉）时回落到主屏工作区。
func WorkAreaFor(x, y, w, h int, displays []mygo.Display, primary mygo.Rectangle) mygo.Rectangle {
	r := mygo.Rectangle{X: x, Y: y, Width: w, Height: h}
	best, bestArea := primary, -1
	for _, d := range displays {
		b := d.WorkArea
		ow := min(b.X+b.Width, r.X+r.Width) - max(b.X, r.X)
		oh := min(b.Y+b.Height, r.Y+r.Height) - max(b.Y, r.Y)
		if area := max(ow, 0) * max(oh, 0); area > bestArea {
			best, bestArea = b, area
		}
	}
	return best
}

// CascadeOffset 计算多开级联偏移：(step % CascadeWrap) * CascadeStep，第一次打开为 0。
func CascadeOffset(step int) int {
	return (step % CascadeWrap) * CascadeStep
}
