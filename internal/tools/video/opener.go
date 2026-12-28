// 视频工具的 opener：开窗动作属于工具自己，宿主只注入配置与最近文件回调。
package video

import (
	"math"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	videoutil "github.com/egoist/mygo/ui/video"

	"github.com/yinxuea/vlite-go/internal/core"
	"github.com/yinxuea/vlite-go/internal/platform"
	"github.com/yinxuea/vlite-go/internal/tools"
	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
	viewerui "github.com/yinxuea/vlite-go/internal/tools/video/ui"
	"github.com/yinxuea/vlite-go/internal/ui/dialog"
	"github.com/yinxuea/vlite-go/internal/ui/window"
)

// videoOpenCount 统计本进程打开过的视频窗口；多开时按 (n%8)*24 级联偏移，
// 第一次打开不偏移，绕回后不会无限飘出屏幕。
var videoOpenCount atomic.Uint64

// OpenerDeps 是宿主注入的副作用与配置。
type OpenerDeps struct {
	ShortcutOverrides func() map[string]string
	VideoPrefs        func() domain.VideoPrefs
	SavePrefs         func(domain.VideoPrefs)
	NoteOpened        func(string)
	OpenPath          func(string) // 换片：宿主按 toolID 分发，新开窗口
	RestoreGeometry   func(key string) (x, y, w, h int, ok bool)
	RememberGeometry  func(key string, x, y, w, h int)
}

// NewOpener 构造视频播放器的 opener。
func NewOpener(deps OpenerDeps) tools.Opener {
	return func(path string) {
		abs, err := filepath.Abs(path)
		if err != nil {
			abs = path
		}
		// 已有活动视频窗口：直接在当前窗口内换片，不堆叠新窗口。
		// 播放列表点击、同目录翻页、文件关联双击与第二实例请求都收敛到这里。
		if s := currentVideoSession(); s != nil {
			s.open(abs)
			return
		}
		overrides := map[string]string{}
		if deps.ShortcutOverrides != nil {
			overrides = deps.ShortcutOverrides()
		}
		keys := domain.NewKeyMap(overrides)
		prefs := domain.DefaultPrefs()
		if deps.VideoPrefs != nil {
			prefs = deps.VideoPrefs()
		}

		// CENC/DRM 加密的 MP4（如平台离线缓存）Media Foundation 无密钥无法解码，
		// 直接给出中文原因，避免打开后只显示黑屏。
		if domain.IsEncryptedMedia(abs) {
			logOpenError(abs, domain.ErrEncryptedMedia)
			return
		}

		// 系统媒体框架解码（Windows 用 Media Foundation）；打不开时给可见提示。
		player, err := videoutil.Open(abs)
		if err != nil {
			logOpenError(abs, err)
			return
		}

		c := viewerui.NewController(abs, player, keys, prefs, deps.SavePrefs, deps.NoteOpened)
		var win *mygo.Window
		c.SetPlaybackErrorCallback(func(err error) {
			logOpenError(abs, err)
			if win != nil {
				win.Close()
			}
		})
		// 自动发现同目录字幕：候选表始终注入，便于按 N 循环切换；自动加载仍受 AutoSubtitle 控制。
		if subs := domain.FindSubtitles(abs); len(subs) > 0 {
			c.SetSubtitleCandidates(subs)
			if prefs.AutoSubtitle {
				c.LoadSubtitle(subs[0])
			}
		}
		c.SetCallbacks(func() {
			if win != nil {
				win.Close()
			}
		}, func() {
			if win != nil {
				win.SetFullScreen(!win.IsFullScreen())
			}
		}, deps.OpenPath)

		// 只读视频头拿真实尺寸与帧率（不解码帧），供首开几何与逐帧步进使用。
		srcW, srcH, fps, dur := probeVideoInfo(abs)
		if srcW > 0 && srcH > 0 {
			c.SetVideoInfo(srcW, srcH, fps, dur)
		}
		geoKey := tools.FileStateKey("video", abs)
		cascade := int((videoOpenCount.Add(1) - 1) % window.CascadeWrap)
		var restore func() (x, y, w, h int, ok bool)
		if deps.RestoreGeometry != nil {
			restore = func() (x, y, w, h int, ok bool) {
				return deps.RestoreGeometry(geoKey)
			}
		}
		work := window.PrimaryWorkArea()
		defW, defH := domain.FallbackWidth, domain.FallbackHeight
		if work.Width > 0 && work.Height > 0 {
			defW = max(min(float64(work.Width)*0.75, 1280.0), domain.MinWidth)
			defH = max(min(float64(work.Height)*0.75, 800.0), domain.MinHeight)
		}
		x, y, w, h, needPos := initialWindowGeometry(
			prefs.Size, float64(srcW), float64(srcH), defW, defH,
			cascade, restore, window.AllDisplays(), work)
		var pos *mygo.Point
		if needPos {
			pos = &mygo.Point{X: x, Y: y}
		}
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:           title(abs),
			Width:           w,
			Height:          h,
			Position:        pos,
			MinWidth:        int(domain.MinWidth),
			MinHeight:       int(domain.MinHeight),
			TitleBarStyle:   mygo.TitleBarHidden,
			TitleBarHeight:  int(domain.TitleBarHeight),
			BackgroundColor: "light-dark(#f3f3f3, #202020)",
			Content:         ui.View(c.View()),
		})
		// 换片后同步平台窗口标题；置顶状态由控制器维护（初始为 false）。
		c.SetTitleCallback(func(name string) { win.SetTitle(name) })
		c.SetOnTopCallback(func(on bool) { win.SetAlwaysOnTop(on) })
		// 迷你小窗几何与置顶读写：进入时先放宽最小尺寸再缩到 360×240，退出时恢复常规下限。
		c.SetWindowIO(func() (x, y, w, h int, onTop bool) {
			x, y = win.Position()
			w, h = win.Size()
			return x, y, w, h, win.IsAlwaysOnTop()
		}, func(x, y, w, h int, onTop bool, mini bool) {
			if mini {
				win.SetMinimumSize(viewerui.MiniMinWidth, viewerui.MiniMinHeight)
			}
			win.SetSize(w, h)
			win.SetPosition(x, y)
			if !mini {
				win.SetMinimumSize(int(domain.MinWidth), int(domain.MinHeight))
			}
			win.SetAlwaysOnTop(onTop)
		})
		// 平台全屏状态回写：系统 Esc / Alt+Enter / 任务栏退出全屏后
		// 标题栏与控件条随之恢复；只改信号，不回调 win.SetFullScreen。
		onPlatformFullScreen := func(on bool) {
			if c.Fullscreen() == on {
				return
			}
			win.Update(func() {
				c.SetFullscreenState(on)
				ui.Flush()
			})
		}
		win.OnEnterFullScreen(func() { onPlatformFullScreen(true) })
		win.OnLeaveFullScreen(func() { onPlatformFullScreen(false) })
		// 几何必须在 OnClose（窗口仍活着）记录；OnClosed 时读 Position 会得到 0,0。
		win.OnClose(func(e *mygo.CloseEvent) {
			// 迷你小窗是窗口内状态，不把临时几何写进持久化位置记忆。
			if deps.RememberGeometry != nil && !win.IsFullScreen() && !c.Mini() {
				x, y := win.Position()
				ww, hh := win.Size()
				deps.RememberGeometry(geoKey, x, y, ww, hh)
			}
		})
		// 登记活动会话：后续打开请求在当前窗口内换片；窗口关闭时注销。
		session := registerVideoSession(func(next string) {
			mygo.RunOnMain(func() {
				if err := c.SwitchPath(next); err != nil {
					logOpenError(next, err)
				}
			})
		})
		win.OnClosed(func() {
			unregisterVideoSession(session)
			c.Dispose()
		})
		c.SetPostUpdate(func(fn func()) { win.Update(fn) })
		c.Start()

		// 续播：≥10s 且 <95% 且 30 天内才从上次位置继续。
		if at, ok := prefs.Resume(abs, uint64(time.Now().Unix())); ok {
			if seek, ok := resumeSeekTarget(abs, at, dur); ok {
				player.Seek(seek)
				c.Notice("已从上次位置继续")
			}
		}
		if prefs.Fullscreen {
			win.SetFullScreen(true)
		}
		if deps.NoteOpened != nil {
			deps.NoteOpened(abs)
		}
	}
}

// probeVideoInfo 只读视频流信息拿 upright 尺寸、帧率与时长（不解码帧），失败返回零值交由兜底。
func probeVideoInfo(path string) (int, int, float64, time.Duration) {
	w, h, fps, dur := viewerui.ProbeVideoInfo(path)
	if w == 0 || h == 0 {
		// 首开几何与逐帧步进有兜底，不弹窗打扰用户，只留 WARN 供排障。
		core.Warn("读取视频流信息失败（使用默认几何）: path=%s", path)
	}
	return w, h, fps, dur
}

// resumeSeekTarget 校验续播位置；异常时只记 WARN 日志，不弹窗、不 Seek。
func resumeSeekTarget(path string, at float64, dur time.Duration) (time.Duration, bool) {
	if at != at || at <= 0 || at > float64(math.MaxInt64)/float64(time.Second) {
		core.Warn("续播位置无效，跳过 Seek: path=%s at=%v duration=%v", path, at, dur)
		return 0, false
	}
	seek := time.Duration(at * float64(time.Second))
	if seek <= 0 || (dur > 0 && seek >= dur) {
		core.Warn("续播位置超出视频时长，跳过 Seek: path=%s at=%.2f duration=%v", path, at, dur)
		return 0, false
	}
	return seek, true
}

// logOpenError 把原始错误写入运行日志，并用 Fluent 自绘提示窗告诉用户，
// 避免原生 MessageBox 的粗糙观感，也避免双击视频"没反应"。
func logOpenError(path string, err error) {
	title, detail := recordOpenError(path, err)
	message, tech := domain.SplitTechnicalInfo(detail)
	dialog.Show(dialog.Message{
		Title:       title,
		Detail:      message,
		Technical:   tech,
		Kind:        dialog.Error,
		ActionLabel: "查看日志",
		OnAction: func() {
			go func() {
				if p := core.LogFilePath(); p != "" {
					_ = platform.OpenWithDefault(p)
				}
			}()
		},
	})
}

// recordOpenError 负责写日志与生成文案；与弹窗分离，便于无 GUI 环境测试。
func recordOpenError(path string, err error) (string, string) {
	title, detail := domain.ExplainOpenError(path, err)
	core.Error("视频打开失败[%s]: path=%s err=%v", title, path, err)
	return title, detail
}

func title(path string) string {
	if path == "" {
		return "VLite · 视频播放器"
	}
	return "VLite · " + filepath.Base(path)
}
