// 视频工具的窗口几何：按视频比例首开、工作区夹取、多开级联，纯逻辑便于无窗口测试。
package video

import (
	"math"

	"github.com/egoist/mygo"

	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
	"github.com/yinxuea/vlite-go/internal/ui/window"
)

// initialWindowGeometry 计算视频窗口的初始尺寸与位置：
//   - 有记忆几何：按重叠面积找所在屏工作区，夹进该屏（原屏拔掉则居中到主屏）；
//   - 无记忆几何：优先用偏好尺寸，否则按视频宽高比（srcW/srcH）在默认视口
//     （defW×defH）内取尽量贴合的尺寸，兜底 960×540；
//   - 多开：叠加 (step%8)*24 级联偏移并夹进工作区，尺寸不超过工作区 90%；
//
// 返回 (x, y, w, h, needPos)：needPos=false 时交给 MyGo 居中。
func initialWindowGeometry(
	savedSize []float64, srcW, srcH, defW, defH float64,
	cascade int,
	restore func() (x, y, w, h int, ok bool),
	displays []mygo.Display, primary mygo.Rectangle,
) (x, y, w, h int, needPos bool) {
	off := float64(window.CascadeOffset(cascade))
	work := primary
	cx, cy, fw, fh := 0.0, 0.0, 0.0, 0.0
	fallback := false
	if restore != nil {
		if rx, ry, rw, rh, ok := restore(); ok && rw > 0 && rh > 0 {
			work = window.WorkAreaFor(rx, ry, rw, rh, displays, primary)
			if work.Width <= 0 || work.Height <= 0 {
				work = primary
				fallback = true
			} else if work == primary && (rx < work.X || ry < work.Y ||
				rx >= work.X+work.Width || ry >= work.Y+work.Height) {
				// 记忆坐标不在任何已连接屏的工作区内（原副屏拔掉、主屏仍在）：
				// 不夹到主屏边缘，而是居中到主屏。
				fallback = true
			}
			cx, cy = float64(rx), float64(ry)
			fw, fh = float64(rw), float64(rh)
			needPos = true
		}
	}
	if !needPos {
		if sw, sh, ok := sizeFromSaved(savedSize); ok {
			fw, fh = sw, sh
		} else {
			fw, fh = domain.InitialSize(0, 0, srcW, srcH, defW, defH)
		}
		cx = float64(work.X) + (float64(work.Width)-fw)/2
		cy = float64(work.Y) + (float64(work.Height)-fh)/2
	} else if fallback {
		cx = float64(work.X) + (float64(work.Width)-fw)/2
		cy = float64(work.Y) + (float64(work.Height)-fh)/2
	}
	// 尺寸不超过工作区 90%，位置保证标题栏与系统按钮完整可见。
	fw, fh = domain.ClampSize(fw, fh, float64(work.Width)*0.9, float64(work.Height)*0.9)
	px, py := domain.ClampPosition(cx-float64(work.X)+off, cy-float64(work.Y)+off,
		fw, fh, float64(work.Width), float64(work.Height))
	x = int(math.Round(px + float64(work.X)))
	y = int(math.Round(py + float64(work.Y)))
	w, h = int(math.Round(fw)), int(math.Round(fh))
	if off == 0 && !needPos {
		return 0, 0, w, h, false
	}
	return x, y, w, h, true
}

func sizeFromSaved(saved []float64) (float64, float64, bool) {
	if len(saved) < 2 || saved[0] <= 0 || saved[1] <= 0 {
		return 0, 0, false
	}
	return saved[0], saved[1], true
}
