// 剪贴板工具的 opener：开窗动作属于工具自己，宿主只注入配置回调与几何记忆。
package clipboard

import (
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/platform"
	"github.com/yinxuea/vlite-go/internal/tools"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/domain"
	"github.com/yinxuea/vlite-go/internal/tools/clipboard/store"
	clipboardui "github.com/yinxuea/vlite-go/internal/tools/clipboard/ui"
)

const (
	clipboardMinW, clipboardMinH         = 720, 480
	clipboardDefaultW, clipboardDefaultH = 960, 640
	clipboardGeoKey                      = "vlite-clipboard"
)

// OpenerDeps 是宿主注入的副作用与配置，clipboard 不认识底座。
type OpenerDeps struct {
	ShortcutOverrides func() map[string]string
	LoadPayload       func() store.Payload
	SavePayload       func(store.Payload)
	DataDir           func() string
	QuickPickFn       func()
	RestoreGeometry   func(key string) (x, y, w, h int, ok bool)
	RememberGeometry  func(key string, x, y, w, h int)
}

// NewOpener 构造剪贴板工具的 opener；path 参数被忽略（剪贴板不对应文件）。
func NewOpener(deps OpenerDeps) tools.Opener {
	return func(_ string) {
		overrides := map[string]string{}
		if deps.ShortcutOverrides != nil {
			overrides = deps.ShortcutOverrides()
		}
		p := store.Payload{Prefs: domain.DefaultPrefs()}
		if deps.LoadPayload != nil {
			p = deps.LoadPayload()
		}
		dataDir := ""
		if deps.DataDir != nil {
			dataDir = deps.DataDir()
		}
		c := clipboardui.NewController(p, domain.NewKeyMap(overrides), clipboardui.MyGoBackend{}, dataDir)
		c.LoadFn = deps.LoadPayload
		c.SaveFn = deps.SavePayload
		c.QuickPickFn = deps.QuickPickFn

		w, h := clipboardDefaultW, clipboardDefaultH
		var pos *mygo.Point
		if deps.RestoreGeometry != nil {
			if x, y, gw, gh, ok := deps.RestoreGeometry(clipboardGeoKey); ok && gw >= clipboardMinW && gh >= clipboardMinH {
				w, h = gw, gh
				pos = &mygo.Point{X: x, Y: y}
			}
		}
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:           "VLite · 剪贴板",
			Width:           w,
			Height:          h,
			Position:        pos,
			MinWidth:        clipboardMinW,
			MinHeight:       clipboardMinH,
			TitleBarStyle:   mygo.TitleBarHidden,
			TitleBarHeight:  32,
			BackgroundColor: "light-dark(#f3f3f3, #202020)",
			Content:         ui.View(c.View()),
		})
		c.CloseFn = func() { win.Close() }
		c.AlwaysOnTopFn = func(on bool) { win.SetAlwaysOnTop(on) }
		c.RevealFn = func(path string) {
			go func() {
				if err := platform.OpenInExplorer(path); err != nil {
					mygo.RunOnMain(func() { c.Notice("无法在资源管理器中定位：" + err.Error()) })
				}
			}()
		}
		c.OpenURLFn = func(url string) {
			go func() {
				if err := platform.OpenWithDefault(url); err != nil {
					mygo.RunOnMain(func() { c.Notice("无法打开链接：" + err.Error()) })
				}
			}()
		}
		c.SaveImageFn = func(png []byte, name string) {
			go func() {
				to, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
					Title:       "另存剪贴板图片",
					DefaultPath: name,
					Filters:     []mygo.FileFilter{{Name: "PNG 图片", Extensions: []string{".png"}}},
				})
				if err != nil || to == "" {
					return
				}
				if err := os.WriteFile(to, png, 0o644); err != nil {
					mygo.RunOnMain(func() { c.Notice("保存图片失败：" + err.Error()) })
					return
				}
				mygo.RunOnMain(func() { c.Notice("图片已保存：" + filepath.Base(to)) })
			}()
		}
		win.OnClose(func(e *mygo.CloseEvent) {
			if deps.RememberGeometry != nil {
				x, y := win.Position()
				ww, hh := win.Size()
				deps.RememberGeometry(clipboardGeoKey, x, y, ww, hh)
			}
		})
		win.OnClosed(func() { c.Dispose() })
		c.Start()
	}
}
