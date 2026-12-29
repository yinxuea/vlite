// 图片查看器的 opener：开窗动作属于工具自己，宿主只注入最近文件与配置回调。
package viewer

import (
	"math"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools"
	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
	viewerui "github.com/yinxuea/vlite-go/internal/tools/viewer/ui"
	"github.com/yinxuea/vlite-go/internal/ui/window"
)

const viewerMinW, viewerMinH = 640, 480

// viewerOpenCount 统计本进程打开过的查看器窗口；多开时按 (n%8)*24 级联偏移，
// 第一次打开不偏移，绕回后不会无限飘出屏幕。
var viewerOpenCount atomic.Uint64

// viewerWindow 是「复用已有窗口」所需的窗口能力（*mygo.Window 满足）。
type viewerWindow interface {
	Show()
	Focus()
	Restore()
	IsMinimized() bool
}

// viewerController 是「复用已有窗口」所需的控制器能力（*viewerui.Controller 满足）。
type viewerController interface {
	OpenPath(path string) error
}

// viewerSession 是一次开窗产生的窗口与控制器；used 记录最近使用顺序。
type viewerSession struct {
	win  viewerWindow
	ctrl viewerController
	used uint64
}

// viewerHost 管理经同一个 opener 打开的查看器窗口。
// 多窗口模式各自独立；「只在一个窗口内打开」复用最近使用的那个窗口。
type viewerHost struct {
	mu       sync.Mutex
	sessions []*viewerSession
	seq      uint64
}

func (h *viewerHost) add(win viewerWindow, ctrl viewerController) *viewerSession {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seq++
	s := &viewerSession{win: win, ctrl: ctrl, used: h.seq}
	h.sessions = append(h.sessions, s)
	return s
}

func (h *viewerHost) remove(s *viewerSession) {
	if s == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, cur := range h.sessions {
		if cur == s {
			h.sessions = append(h.sessions[:i], h.sessions[i+1:]...)
			return
		}
	}
}

// touch 把 s 标记为最近使用（开窗/聚焦/复用打开时调用）。
func (h *viewerHost) touch(s *viewerSession) {
	if s == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seq++
	s.used = h.seq
}

// mostRecent 返回当前仍存活的最近使用窗口；没有则返回 nil。
func (h *viewerHost) mostRecent() *viewerSession {
	h.mu.Lock()
	defer h.mu.Unlock()
	var best *viewerSession
	for _, s := range h.sessions {
		if best == nil || s.used > best.used {
			best = s
		}
	}
	return best
}

// openInExisting 在已有查看器窗口内切换到 path 并置前。
// 返回 false 表示当前没有可复用的窗口；调用方应新开窗口。
func (h *viewerHost) openInExisting(path string) bool {
	s := h.mostRecent()
	if s == nil || s.ctrl == nil || s.win == nil {
		return false
	}
	// OpenPath 自身会在校验失败时就地提示，并取消旧的后台解码；无论成败都不另开窗口。
	_ = s.ctrl.OpenPath(path)
	if s.win.IsMinimized() {
		s.win.Restore()
	}
	s.win.Show()
	s.win.Focus()
	h.touch(s)
	return true
}

// OpenerDeps 是宿主注入的副作用与配置，viewer 不认识底座。
type OpenerDeps struct {
	ViewW, ViewH      float64
	ShortcutOverrides func() map[string]string                   // 延迟读，开窗时才取当前配置
	ViewerPrefs       func() domain.ViewerPrefs                  // 延迟读查看器私有偏好
	SavePrefs         func(domain.ViewerPrefs)                   // 写回查看器私有偏好（含落盘）
	NoteOpened        func(path string)                          // 记最近文件
	RestoreGeometry   func(key string) (x, y, w, h int, ok bool) // 多屏几何恢复（宿主注入）
	RememberGeometry  func(key string, x, y, w, h int)           // 多屏几何记忆（宿主注入）
}

// NewOpener 构造图片查看器的 opener。
//
// 开窗不再同步等解码：先用文件头尺寸（不解码像素）立刻开窗并摆好 fit 占位，
// 再把 WIC 解码放到后台线程，完成后回主线程替换位图。用户点开到看见窗口的
// 时间从「两次完整解码」降到「读文件头」，大图尤其明显。
func NewOpener(deps OpenerDeps) tools.Opener {
	host := &viewerHost{}
	return func(path string) {
		abs, err := filepath.Abs(path)
		if err != nil {
			abs = path
		}

		// 先读偏好：单窗口模式在已有查看器窗口时直接换图，不建新窗。
		prefs := domain.DefaultPrefs()
		if deps.ViewerPrefs != nil {
			prefs = deps.ViewerPrefs()
		}
		if prefs.SingleWindow && host.openInExisting(abs) {
			return
		}

		overrides := map[string]string{}
		if deps.ShortcutOverrides != nil {
			overrides = deps.ShortcutOverrides()
		}
		keys := domain.NewKeyMap(overrides)

		// 只读文件头拿真实尺寸，不解码像素：窗口立刻出现，占位视图已按 fit 摆好。
		initial := viewerui.GeometryFromHeader(abs, deps.ViewW, deps.ViewH)
		c := viewerui.NewController(initial, nil, abs, keys)

		// 注入查看器私有偏好与保存回调（界面带 / 滚轮分工 / 条高 / 窗口几何）。
		c.SetPrefs(prefs, deps.SavePrefs)

		// geoKey 随当前显示的图片更新：单窗口复用换图或窗口内拖入新图后，
		// 关闭窗口时把几何记到当前这张图上，而不是最初开窗的那张。
		geoKey := tools.FileStateKey("images", abs)
		var win *mygo.Window
		c.SetCallbacks(func(p string) {
			if deps.NoteOpened != nil {
				deps.NoteOpened(p)
			}
			if p != "" {
				geoKey = tools.FileStateKey("images", p)
				if win != nil {
					win.SetTitle(title(p))
				}
			}
		}, func(on bool) {
			if win != nil {
				win.SetFullScreen(on)
			}
		}, func() {
			if win != nil {
				win.Close()
			}
		})

		// 多屏几何记忆 + 初始几何：按图片比例/工作区夹取/多开级联计算开窗位置与尺寸。
		cascade := int((viewerOpenCount.Add(1) - 1) % window.CascadeWrap)
		var restore func() (x, y, w, h int, ok bool)
		if deps.RestoreGeometry != nil {
			restore = func() (x, y, w, h int, ok bool) {
				return deps.RestoreGeometry(geoKey)
			}
		}
		imgW, imgH, _ := domain.ImageSize(abs)
		x, y, w, h, needPos := initialViewerGeometry(prefs, imgW, imgH,
			int(deps.ViewW), int(deps.ViewH), cascade, restore, window.AllDisplays(), window.PrimaryWorkArea())
		var pos *mygo.Point
		if needPos {
			pos = &mygo.Point{X: x, Y: y}
		}
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:           title(abs),
			Width:           w,
			Height:          h,
			Position:        pos,
			MinWidth:        viewerMinW,
			MinHeight:       viewerMinH,
			TitleBarStyle:   mygo.TitleBarHidden,
			TitleBarHeight:  32,
			BackgroundColor: "light-dark(#f3f3f3, #202020)",
			Content:         ui.View(c.View()),
		})
		// 平台全屏事件回写：系统 Esc / Alt+Enter / 任务栏退出全屏不会走
		// Controller 的快捷键，这里把真实平台状态同步回 FullScreen 信号，
		// 并请求重绘让标题栏/缩略图条/底栏随之回来。只改信号，不回调
		// win.SetFullScreen，避免和 onFullscreen 回调形成递归。
		onPlatformFullScreen := func(on bool) {
			if c.FullScreen.Peek() == on {
				return
			}
			win.Update(func() {
				c.FullScreen.Set(on)
				ui.Flush()
			})
		}
		win.OnEnterFullScreen(func() { onPlatformFullScreen(true) })
		win.OnLeaveFullScreen(func() { onPlatformFullScreen(false) })
		// 几何必须在 OnClose（窗口仍活着）记录；OnClosed 时 native 已销毁，
		// 读 Position/Size 会得到 0,0——这正是"拖动后重启不回原位"的根因。
		win.OnClose(func(e *mygo.CloseEvent) {
			if deps.RememberGeometry != nil {
				x, y := win.Position()
				ww, hh := win.Size()
				deps.RememberGeometry(geoKey, x, y, ww, hh)
			}
		})
		session := host.add(win, c)
		win.OnFocus(func() { host.touch(session) })
		win.OnClosed(func() {
			host.remove(session)
			c.Dispose()
		})

		// 后台解码的结果必须回主线程装配并请求重绘：MyGo 的 Signal/Bitmap 由 UI 线程
		// 持有，而 mygo.RunOnMain 只执行回调、不会触发新帧；Window.Update 执行完 fn
		// 会 contentChanged 请求重绘，解码完成后画面才会刷新。
		// win 此时已赋值，LoadAsync 起的 goroutine 只会在这之后回调，捕获的是同一个窗口。
		c.SetPostUpdate(func(fn func()) { win.Update(fn) })

		if deps.NoteOpened != nil {
			deps.NoteOpened(abs)
		}

		// 后台解码：解码本身（WIC/COM）在 goroutine 里跑，不阻塞 UI；
		// 结果通过 LoadDecoded 回主线程装配，避免多线程碰 MyGo 的 Bitmap/Signal。
		c.LoadAsync(abs)
	}
}

// winSize / winSizeH 读取记忆的窗口尺寸；没有记录时用默认视口尺寸。
func winSize(p domain.ViewerPrefs, defW, defH int) int {
	if w, _, ok := p.SizeValue(); ok && w >= 640 {
		return int(w)
	}
	return defW
}

func winSizeH(p domain.ViewerPrefs, defH int) int {
	if _, h, ok := p.SizeValue(); ok && h >= 480 {
		return int(h)
	}
	return defH
}

// fitToWorkArea 把窗口尺寸与位置夹进工作区：尺寸不超过工作区的 90%，
// 位置保证标题栏与系统窗口按钮完整可见；工作区无效时只保最小尺寸。
func fitToWorkArea(x, y, w, h int, work mygo.Rectangle) (int, int, int, int) {
	w = max(w, viewerMinW)
	h = max(h, viewerMinH)
	if work.Width <= 0 || work.Height <= 0 {
		return 0, 0, w, h
	}
	w = min(w, max(work.Width*9/10, viewerMinW))
	h = min(h, max(work.Height*9/10, viewerMinH))
	x = window.ClampInt(x, work.X, max(work.X, work.X+work.Width-w))
	y = window.ClampInt(y, work.Y, max(work.Y, work.Y+work.Height-h))
	return x, y, w, h
}

// initialViewerGeometry 计算查看器开窗几何（纯逻辑，便于无窗口测试）：
//   - 有记忆几何：按重叠面积找所在屏工作区，夹进该屏（保证标题栏/按钮可见）；
//     原屏已拔掉则回落主屏居中；叠加多开级联偏移；
//   - 无记忆几何：优先沿用偏好里记忆的尺寸，否则按图片宽高比在默认视口
//     （defW×defH）内取尽量贴合的尺寸，保留 640×480 下限且不超过主屏工作区 90%，
//     由 MyGo 居中；多开时叠加级联偏移并显式定位；
//   - 多开级联：按 (cascade%8)*24 偏移，绕回后不会无限飘出屏幕。
//
// 返回 (x, y, w, h, needPos)：needPos=false 时交给 MyGo 居中，不显式设 Position。
func initialViewerGeometry(
	p domain.ViewerPrefs,
	imgW, imgH, defW, defH, cascade int,
	restore func() (x, y, w, h int, ok bool),
	displays []mygo.Display,
	primary mygo.Rectangle,
) (x, y, w, h int, needPos bool) {
	if defW < viewerMinW {
		defW = viewerMinW
	}
	if defH < viewerMinH {
		defH = viewerMinH
	}
	off := window.CascadeOffset(cascade)
	var cx, cy int
	work := primary
	needPos = false
	fallback := false
	if restore != nil {
		if rx, ry, rw, rh, ok := restore(); ok && rw > 0 && rh > 0 {
			work = window.WorkAreaFor(rx, ry, rw, rh, displays, primary)
			if work.Width <= 0 || work.Height <= 0 {
				// 原屏已拔掉且无有效主屏：居中到主屏。
				work = primary
				fallback = true
			} else if work == primary && (rx < work.X || ry < work.Y ||
				rx >= work.X+work.Width || ry >= work.Y+work.Height) {
				// 记忆坐标不在任何已连接屏的工作区内（原副屏拔掉、主屏仍在）：
				// 不要夹到主屏边缘，而是居中到主屏。
				fallback = true
			}
			cx, cy = rx, ry
			needPos = true
			w, h = rw, rh
		}
	}
	if !needPos {
		if pw, ph, ok := p.SizeValue(); ok && int(pw) >= viewerMinW && int(ph) >= viewerMinH {
			w, h = int(pw), int(ph)
		} else {
			w, h = defaultFittedSize(imgW, imgH, defW, defH)
		}
		cx = work.X + (work.Width-w)/2
		cy = work.Y + (work.Height-h)/2
	} else if fallback {
		cx = work.X + (work.Width-w)/2
		cy = work.Y + (work.Height-h)/2
	}
	x, y, w, h = fitToWorkArea(cx+off, cy+off, w, h, work)
	if off == 0 && !needPos {
		// 首次打开且没有记忆位置，交给 MyGo 居中即可。
		return 0, 0, w, h, false
	}
	return x, y, w, h, true
}

// defaultFittedSize 在 defW×defH 内取与图片宽高比最接近的最大窗口尺寸，
// 保留 640×480 下限；无法得知图片尺寸时直接用默认视口。
func defaultFittedSize(imgW, imgH, defW, defH int) (int, int) {
	defW = max(defW, viewerMinW)
	defH = max(defH, viewerMinH)
	if imgW <= 0 || imgH <= 0 {
		return defW, defH
	}
	ratio := float64(imgW) / float64(imgH)
	// 先按图片比例在默认框内取最大内接矩形，再夹到 640×480 下限；
	// 若比例极端使短边跌破下限，则固定下限边并把长边补到默认边界。
	w, h := float64(defW), float64(defH)
	if ratio > w/h {
		h = w / ratio
	} else {
		w = h * ratio
	}
	if w < viewerMinW {
		w, h = viewerMinW, min(float64(defH), viewerMinW/ratio)
	} else if h < viewerMinH {
		w, h = min(float64(defW), viewerMinH*ratio), viewerMinH
	}
	return int(math.Round(w)), int(math.Round(h))
}

func title(path string) string {
	if path == "" {
		return "VLite · 图片查看器"
	}
	return "VLite · " + filepath.Base(path)
}
