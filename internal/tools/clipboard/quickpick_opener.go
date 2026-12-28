package clipboard

import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/platform"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/store"
	clipboardui "github.com/yinxuea/vlite-go/internal/tools/clipboard/ui"
	"github.com/yinxuea/vlite-go/internal/ui/window"
)

const (
	quickPickW, quickPickH       = 420, 440
	quickPickMinW, quickPickMinH = 340, 280
	quickPickGeoKey              = "vlite-clipboard-quick"
)

// quickPickWin 是当前打开的快选小窗（全局热键再次按下时切换关闭）。
var quickPickWin *mygo.Window

// QuickPickDeps 是宿主注入的快选小窗依赖。
type QuickPickDeps struct {
	LoadPayload      func() store.Payload
	SavePayload      func(store.Payload)
	DataDir          func() string
	RestoreGeometry  func(key string) (x, y, w, h int, ok bool)
	RememberGeometry func(key string, x, y, w, h int)
	OpenFull         func()
	AutoPaste        func() bool
	Foreground       func() uintptr
	Paste            func(uintptr) error
}

// OpenQuickPick 呼出（或再次按下热键时关闭）Win+V 风格的置顶快选小窗。
func OpenQuickPick(deps QuickPickDeps) {
	if quickPickWin != nil {
		quickPickWin.Close()
		quickPickWin = nil
		return
	}
	prevHWND := uintptr(0)
	if deps.Foreground != nil {
		prevHWND = deps.Foreground()
	}
	p := store.Payload{Prefs: domain.DefaultPrefs()}
	if deps.LoadPayload != nil {
		p = deps.LoadPayload()
	}
	dataDir := ""
	if deps.DataDir != nil {
		dataDir = deps.DataDir()
	}
	q := clipboardui.NewQuickPickController(p, clipboardui.MyGoBackend{}, dataDir)
	q.LoadFn = deps.LoadPayload
	q.SaveFn = deps.SavePayload
	q.OpenFullFn = func() {
		if quickPickWin != nil {
			quickPickWin.Close()
			quickPickWin = nil
		}
		if deps.OpenFull != nil {
			deps.OpenFull()
		}
	}
	q.Post = mygo.RunOnMain

	w, h := quickPickW, quickPickH
	var pos *mygo.Point
	if deps.RestoreGeometry != nil {
		if x, y, gw, gh, ok := deps.RestoreGeometry(quickPickGeoKey); ok && gw >= quickPickMinW && gh >= quickPickMinH {
			w, h = gw, gh
			pos = &mygo.Point{X: x, Y: y}
		}
	}
	if pos == nil {
		// 在光标附近弹出并夹进主屏工作区，避免贴边或跑到屏幕外。
		cx, cy := platform.CursorPos()
		wa := window.PrimaryWorkArea()
		if wa.Width > 0 && wa.Height > 0 {
			x := window.ClampInt(cx-40, wa.X, wa.X+wa.Width-w)
			y := window.ClampInt(cy-40, wa.Y, wa.Y+wa.Height-h)
			pos = &mygo.Point{X: x, Y: y}
		}
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:           "VLite · 快选剪贴板",
		Width:           w,
		Height:          h,
		Position:        pos,
		MinWidth:        quickPickMinW,
		MinHeight:       quickPickMinH,
		TitleBarStyle:   mygo.TitleBarHidden,
		TitleBarHeight:  32,
		AlwaysOnTop:     true,
		Vibrancy:        mygo.VibrancyMica,
		BackgroundColor: "light-dark(#f3f3f3, #202020)",
		Content:         ui.View(q.View()),
	})
	quickPickWin = win
	q.CloseFn = func() { win.Close() }
	q.AutoPaste = deps.AutoPaste != nil && deps.AutoPaste()
	if q.AutoPaste && deps.Paste != nil {
		paste := deps.Paste
		q.PasteFn = func() {
			if err := paste(prevHWND); err != nil {
				mygo.RunOnMain(func() { q.Notice("自动粘贴失败：" + err.Error()) })
			}
		}
	}
	// 失焦自动关闭（Win+V 体验）：开窗 400ms 内忽略失焦，避免初始焦点切换误关。
	ready := false
	readyTimer := time.AfterFunc(400*time.Millisecond, func() { ready = true })
	win.OnFocus(func() { readyTimer.Stop(); ready = true })
	win.OnBlur(func() {
		// 钉住后不再因失焦自动关闭，可一直浮在屏幕上随时取用。
		if ready && !q.Stick.Peek() {
			mygo.RunOnMain(func() { win.Close() })
		}
	})
	win.OnClose(func(e *mygo.CloseEvent) {
		readyTimer.Stop()
		if deps.RememberGeometry != nil {
			x, y := win.Position()
			ww, hh := win.Size()
			deps.RememberGeometry(quickPickGeoKey, x, y, ww, hh)
		}
	})
	win.OnClosed(func() {
		q.Dispose()
		if quickPickWin == win {
			quickPickWin = nil
		}
	})
	q.Start()
}
