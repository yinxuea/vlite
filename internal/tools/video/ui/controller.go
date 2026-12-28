// Package ui 的视频播放器视图与控制器：把 domain 纯逻辑接到 MyGo 的
// VideoPlayer（系统媒体框架后端，Windows 用 Media Foundation）上。
package ui

import (
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	videoreader "github.com/egoist/mygo/ui/video"

	"github.com/yinxuea/vlite-go/internal/platform"
	"github.com/yinxuea/vlite-go/internal/tools/video/domain"
	"github.com/yinxuea/vlite-go/internal/ui/toast"
)

const (
	// MiniWidth / MiniHeight 是迷你小窗的外框尺寸（含 32px 标题栏）。
	MiniWidth, MiniHeight = 360, 240
	// MiniMinWidth / MiniMinHeight 是小窗允许手动拖到的下限，低于常规窗口的 domain.MinWidth/MinHeight。
	MiniMinWidth, MiniMinHeight = 320, 200
	// playlistSplitterWidth 是播放列表右边缘拖拽命中区宽度（DIP）。
	playlistSplitterWidth = 6
)

// MiniGeometry 记录进入迷你模式前的窗口几何与置顶状态。
type MiniGeometry struct {
	X, Y, W, H int
	OnTop      bool
}

// Controller 是视频窗口的完整状态。
type Controller struct {
	Path   string
	Player *ui.VideoPlayer

	Keys       domain.KeyMap
	prefs      domain.VideoPrefs
	savePrefs  func(domain.VideoPrefs)
	noteOpened func(string)
	siblings   []string

	speed         domain.Speed
	loop          bool
	muted         bool
	onTop         bool // 窗口置顶：窗口内状态，不持久化到配置
	mini          bool // 迷你小窗：窗口内状态，不持久化到配置
	miniOn        *ui.Signal[bool]
	savedGeo      MiniGeometry // 进入迷你前的窗口几何与置顶状态
	savedPlaylist bool         // 进入迷你前的播放列表侧栏开关
	volume        float64
	disposed      bool
	endedHandled  bool
	errReported   bool // 异步播放错误只上报一次，避免每 100ms 弹窗
	rateApplied   bool // 当前播放器是否已安全应用倍速（1× 为引擎默认值，无需调用 SetRate）
	rateRecovered bool // 当前视频是否因倍速不受支持自动恢复过 1×，避免无限重开

	onPlaybackError     func(error)     // 引擎异步失败回调（由 opener 注入，显示提示并关窗）
	setTitle            func(string)    // 更新平台窗口标题（换片后同步文件名）
	playerVer           *ui.Signal[int] // 播放器实例版本号，驱动 ui.Video 子树重建
	pendingSwitchNotice string          // 连播切集时暂存提示，待换片完成后显示，避免被字幕/续播覆盖

	// 拖动进度条期间停在预览目标上，不被播放进度轮询覆盖。
	seeking    bool
	seekTarget time.Duration

	// AB 循环、逐帧步进、播放列表侧栏与外挂字幕。
	ab                 domain.ABLoop
	abOn               *ui.Signal[bool]
	fps                float64
	probedDur          time.Duration // 探测到的视频时长，播放器就绪前的拖动兜底
	playlistOn         *ui.Signal[bool]
	playlistWidth      *ui.Signal[int]
	playlistDrag       *ui.Signal[bool]
	playlistVer        *ui.Signal[int] // 列表条目重建版本（换片/排序后刷新当前高亮）
	playlistDragOff    float32         // 按下分隔条时指针 X 与侧栏宽度的差值
	subtitleCues       []domain.SubtitleCue
	subtitlePath       string
	subtitleSize       int
	subtitleStyle      int
	subtitleColor      string
	subtitlePosition   int
	subtitleOutline    int
	subtitleSpans      []domain.SubtitleSpan
	subtitleAppearance domain.SubtitleAppearance
	subtitleOn         *ui.Signal[bool]
	subtitleText       *ui.Signal[string]
	subtitleFont       *ui.Signal[float64]
	subtitleVer        *ui.Signal[int] // 字幕片段/外观变化版本，驱动富文本重建
	// subtitleOffset 是字幕查询时间偏移（正=字幕提前，负=字幕延后），
	// 与 prefs.SubtitleOffsetMs 同步；subtitleCandidates 是同目录匹配字幕列表。
	subtitleOffset     time.Duration
	subtitleCandidates []string
	audioTracks        []platform.AudioTrack          // 原生音轨（按需从 IMFMediaEngineEx 枚举）
	subtitleTracks     []platform.SubtitleTrack       // MF 流级内嵌字幕轨（仅引擎暴露时）
	embeddedTracks     []domain.EmbeddedSubtitleTrack // 容器提取的内嵌字幕轨（MKV / MP4）
	embeddedTrackPath  string                         // embeddedTracks 对应的视频路径缓存
	embeddedTrackIndex int                            // 当前选中的内嵌字幕轨下标，-1 表示未选

	// 时间书签（按文件持久化）：bookmarkVer 版本号信号驱动进度条刻度重建。
	bookmarks      []domain.Bookmark
	bookmarkVer    *ui.Signal[int]
	bookmarkSideOn *ui.Signal[bool]
	bookmarkDur    float64

	// 控件自动隐藏、通知栈与双击判定。
	autoHide   domain.AutoHide
	barHovered bool
	// Toasts 是本窗口的多条通知栈；osd 仅镜像最新一条文本供既有断言使用。
	Toasts *toast.Stack
	osd    *ui.Signal[string]
	// 截图提示按钮的打开动作；nil 时走系统默认程序 / 资源管理器，测试可替换。
	openCapture    func(string) error
	openCaptureDir func(string) error
	lastClick      time.Time
	lastToggle     bool
	wheelAcc       float64

	helpOn       *ui.Signal[bool]
	controlsOn   *ui.Signal[bool]
	fullscreenOn *ui.Signal[bool]
	mutedOn      *ui.Signal[bool]
	loopOn       *ui.Signal[bool]
	volumeVal    *ui.Signal[float64]
	titleLbl     *ui.Signal[string]
	posLbl       *ui.Signal[string]
	seekFill     *ui.Signal[float64]
	seekKnob     *ui.Signal[float64]
	hoverRatio   *ui.Signal[float64]
	hoverLabel   *ui.Signal[string]
	hoverThumb   *ui.Signal[ui.ImageSource]
	scrubFrame   *ui.Signal[ui.ImageSource]
	hoverBmp     *ui.Bitmap // 复用位图：UpdateYUV 直接上传 NV12，零逐帧 RGBA 分配
	scrubBmp     *ui.Bitmap
	// 拖动上拉 HUD：整秒吸附 + 精确帧 + 秒级刻度尺，避免关键帧间隔导致的几秒跳。
	hudPulled      bool
	trackWidth     float64
	hudOn          *ui.Signal[bool]
	hudSec         *ui.Signal[string]
	hudRatio       *ui.Signal[float64]
	hudTicks       *ui.Signal[[]int]
	hudCurrent     *ui.Signal[int]
	hudStepper     domain.SecondStepper // 快滑逐秒追击游标
	hudStop        chan struct{}
	hoverGen       uint64
	scrubGen       uint64
	previewTimer   *time.Timer
	floatHideTimer *time.Timer
	previewQueue   domain.PreviewQueue
	previewMu      sync.Mutex
	previewWake    chan struct{}
	previewStop    chan struct{}
	lastDecodeCost time.Duration
	keyframes      keyframeCache
	infoOn         *ui.Signal[bool]
	infoText       *ui.Signal[string]
	speedLbl       *ui.Signal[string]
	loopLbl        *ui.Signal[string]
	volLbl         *ui.Signal[string]
	fullscreen     bool

	onClose       func()
	onFullscreen  func()
	onTopCallback func(bool) // 置顶状态变更回调，由 opener 接到 Window.SetAlwaysOnTop
	windowGet     func() (x, y, w, h int, onTop bool)
	windowSet     func(x, y, w, h int, onTop bool, mini bool)
	onOpenPath    func(string) // 换片（同目录翻页 / 打开其他）
	postUpdate    func(func()) // 后台结果回主线程并请求重绘
	videoSize     [2]int       // 后台探测的视频尺寸（宽, 高）

	saveTicker *time.Ticker
	saveStop   chan struct{}
}

// pullTipOnce 让「进度条上拉可按秒微调」的 OSD 提示每个进程只出现一次，避免反复打扰。
var pullTipOnce sync.Once

// NewController 造控制器。player 由 opener 用 ui/video.Open 打开后传入。
func NewController(path string, player *ui.VideoPlayer, keys domain.KeyMap,
	prefs domain.VideoPrefs, save func(domain.VideoPrefs), note func(string)) *Controller {
	now := time.Now()
	if prefs.PlaylistWidth <= 0 {
		prefs.PlaylistWidth = domain.PlaylistWidthDefault
	}
	prefs.PlaylistWidth = domain.ClampPlaylistWidth(prefs.PlaylistWidth)
	sibs := domain.SiblingsCustom(filepath.Dir(path), prefs.OrderFor(filepath.Dir(path)), prefs.PlaylistSort)
	mode := domain.ClampPlayMode(prefs.PlayMode)
	loop := domain.PlayModeLoopPlay(mode)
	marks := prefs.BookmarksFor(path)
	playlistOpen := len(sibs) > 1
	if prefs.PlaylistOpen != nil {
		playlistOpen = *prefs.PlaylistOpen
	}
	c := &Controller{
		Path: path, Player: player, Keys: keys,
		prefs: prefs, savePrefs: save, noteOpened: note,
		speed:              domain.SpeedFromValue(prefs.Rate),
		rateApplied:        domain.SpeedFromValue(prefs.Rate) == domain.SpeedOne,
		loop:               loop,
		volume:             prefs.Volume,
		siblings:           sibs,
		autoHide:           domain.NewAutoHide(now),
		ab:                 domain.NewABLoop(),
		abOn:               ui.NewSignal(false),
		playlistOn:         ui.NewSignal(playlistOpen),
		playlistWidth:      ui.NewSignal(prefs.PlaylistWidth),
		playlistDrag:       ui.NewSignal(false),
		playlistVer:        ui.NewSignal(0),
		playerVer:          ui.NewSignal(0),
		subtitleSize:       prefs.SubtitleSize,
		subtitleStyle:      domain.ClampSubtitleStyle(prefs.SubtitleStyle),
		subtitleColor:      prefs.SubtitleColor,
		subtitlePosition:   domain.ClampSubtitlePosition(prefs.SubtitlePosition),
		subtitleOutline:    domain.ClampSubtitleOutline(prefs.SubtitleOutline),
		subtitleOffset:     time.Duration(domain.ClampSubtitleOffsetMs(prefs.SubtitleOffsetMs)) * time.Millisecond,
		subtitleOn:         ui.NewSignal(false),
		subtitleText:       ui.NewSignal(""),
		subtitleFont:       ui.NewSignal(subtitleFontSize(prefs.SubtitleSize)),
		subtitleVer:        ui.NewSignal(0),
		embeddedTrackIndex: -1,
		bookmarks:          marks,
		bookmarkVer:        ui.NewSignal(0),
		bookmarkSideOn:     ui.NewSignal(false),
		helpOn:             ui.NewSignal(false),
		controlsOn:         ui.NewSignal(true),
		fullscreenOn:       ui.NewSignal(false),
		miniOn:             ui.NewSignal(false),
		mutedOn:            ui.NewSignal(false),
		loopOn:             ui.NewSignal(loop),
		volumeVal:          ui.NewSignal(prefs.Volume),
		titleLbl:           ui.NewSignal(filepath.Base(path)),
		osd:                ui.NewSignal(""),
		posLbl:             ui.NewSignal("0:00 / 0:00"),
		seekFill:           ui.NewSignal(0.0),
		seekKnob:           ui.NewSignal(0.0),
		hoverRatio:         ui.NewSignal(0.0),
		hoverLabel:         ui.NewSignal(""),
		// equal 为 nil：同一 Bitmap 复用时每次 UpdateYUV 都唤醒绑定视图重绘。
		hoverThumb:  ui.NewSignalFunc[ui.ImageSource](nil, nil),
		scrubFrame:  ui.NewSignalFunc[ui.ImageSource](nil, nil),
		hudOn:       ui.NewSignal(false),
		hudSec:      ui.NewSignal("00:00:00"),
		hudRatio:    ui.NewSignal(0.0),
		hudTicks:    ui.NewSignalFunc[[]int](nil, nil),
		hudCurrent:  ui.NewSignal(-1),
		previewWake: make(chan struct{}, 1),
		previewStop: make(chan struct{}),
		infoOn:      ui.NewSignal(false),
		infoText:    ui.NewSignal(""),
		speedLbl:    ui.NewSignal(domain.SpeedFromValue(prefs.Rate).Label()),
		loopLbl:     ui.NewSignal(domain.PlayModeLabel(mode)),
		volLbl:      ui.NewSignal(fmt.Sprintf("%d%%", int(prefs.Volume*100))),
	}
	c.prefs.PlayMode = mode
	c.prefs.LoopPlay = loop
	c.prefs.SubtitleOffsetMs = int(c.subtitleOffset.Milliseconds())
	// 刚打开时 Media Foundation 仍在异步加载媒体源，此刻调用 SetRate（哪怕 1×）
	// 偶发 MF_E_UNSUPPORTED_RATE 并触发异步播放失败。1× 本就是引擎默认速率，
	// 非 1× 倍速留到首帧就绪后再由心跳应用；避免打开竞态。
	player.SetVolume(prefs.Volume).SetLoop(false)
	return c
}

// setPlayMode 切换播放模式并同步旧连播状态、菜单/底栏信号与 OSD；
// 新模式写入 c.prefs，由 Dispose 的 savePrefs 持久化。
func (c *Controller) setPlayMode(mode int) {
	c.prefs.PlayMode = domain.ClampPlayMode(mode)
	c.prefs.LoopPlay = domain.PlayModeLoopPlay(c.prefs.PlayMode)
	c.loop = c.prefs.LoopPlay
	c.loopOn.Set(c.loop)
	c.loopLbl.Set(domain.PlayModeLabel(c.prefs.PlayMode))
	c.notice("播放模式：" + domain.PlayModeLabel(c.prefs.PlayMode))
}

// handleEnded 按播放模式分派播放结束动作；由 100ms 心跳调用，也可无窗口单测。
func (c *Controller) handleEnded() {
	if c.Player == nil {
		return
	}
	switch domain.OnEndedAction(c.prefs.PlayMode) {
	case domain.EndedActionNextFile:
		if next := domain.Neighbor(c.siblings, c.Path, 1, true); next != "" {
			c.pendingSwitchNotice = "连播下一集：" + filepath.Base(next)
		}
		c.nextFile(1, true)
	case domain.EndedActionReplay:
		c.Player.Seek(0)
		c.endedHandled = false
	default:
		// 播完停止：唤出控件条并只提示一次，直到重新播放或跳转。
		if c.endedHandled {
			return
		}
		c.endedHandled = true
		c.bumpActivity()
		c.notice("播放结束：" + domain.PlayModeLabel(domain.PlayModeStop))
	}
}

// SetCallbacks 注入宿主回调（关窗 / 全屏 / 换片）。
func (c *Controller) SetCallbacks(onClose, onFullscreen func(), onOpenPath func(string)) {
	c.onClose, c.onFullscreen, c.onOpenPath = onClose, onFullscreen, onOpenPath
}

// SetPlaybackErrorCallback 注入播放引擎异步失败回调；错误只会触发一次。
func (c *Controller) SetPlaybackErrorCallback(fn func(error)) { c.onPlaybackError = fn }

// SetTitleCallback 注入平台窗口标题更新回调（换片后同步文件名）。
func (c *Controller) SetTitleCallback(fn func(string)) { c.setTitle = fn }

// SetOnTopCallback 注入窗口置顶状态变更回调；由 opener 接到 Window.SetAlwaysOnTop。
func (c *Controller) SetOnTopCallback(fn func(bool)) { c.onTopCallback = fn }

// OnTop 返回当前窗口置顶状态。
func (c *Controller) OnTop() bool { return c.onTop }

// ToggleOnTop 翻转窗口置顶状态、通知平台窗口并给出 OSD 反馈；
// 置顶是窗口内状态，与静音类似不写入偏好。
func (c *Controller) ToggleOnTop() {
	c.onTop = !c.onTop
	if c.onTopCallback != nil {
		c.onTopCallback(c.onTop)
	}
	c.bumpActivity()
	c.notice(map[bool]string{true: "已置顶", false: "已取消置顶"}[c.onTop])
}

// SetWindowIO 注入窗口几何与置顶状态的读写回调，由 opener 接到 MyGo Window。
// get 返回当前 (x, y, w, h, onTop)；set 写回目标几何、置顶与迷你最小尺寸标记。
func (c *Controller) SetWindowIO(
	get func() (x, y, w, h int, onTop bool),
	set func(x, y, w, h int, onTop bool, mini bool),
) {
	c.windowGet, c.windowSet = get, set
}

// Mini 返回当前是否处于迷你小窗模式。
func (c *Controller) Mini() bool { return c.mini }

// SavedGeometry 返回进入迷你模式前保存的窗口几何（供关闭窗口时避免持久化小窗尺寸）。
func (c *Controller) SavedGeometry() MiniGeometry { return c.savedGeo }

// toggleMini 切换迷你小窗：进入时记住原几何与置顶状态、缩到 360×240 并置顶、
// 折叠播放列表侧栏；退出时精确恢复原几何与原置顶状态。
func (c *Controller) toggleMini() {
	if c.mini {
		c.exitMini()
	} else {
		c.enterMini()
	}
}

// enterMini 进入迷你模式；与置顶一致，只改窗口内状态，不写偏好。
func (c *Controller) enterMini() {
	if c.mini {
		return
	}
	saved := MiniGeometry{OnTop: c.onTop}
	if c.windowGet != nil {
		x, y, w, h, onTop := c.windowGet()
		if w > 0 && h > 0 {
			saved = MiniGeometry{X: x, Y: y, W: w, H: h, OnTop: onTop}
		}
	}
	c.mini = true
	c.miniOn.Set(true)
	c.savedGeo = saved
	c.savedPlaylist = c.playlistOn.Get()
	c.playlistOn.Set(false)
	c.onTop = true
	if c.fullscreen {
		c.setFullscreen(false)
	}
	if c.windowSet != nil {
		// 位置沿用原左上角，尺寸缩到小窗并强制置顶；mini=true 让宿主先放宽最小尺寸。
		c.windowSet(saved.X, saved.Y, MiniWidth, MiniHeight, true, true)
	} else if c.onTopCallback != nil {
		c.onTopCallback(true)
	}
	c.bumpActivity()
	c.notice("已切换迷你模式")
}

// exitMini 退出迷你模式并精确恢复进入前的几何、置顶与侧栏状态。
func (c *Controller) exitMini() {
	if !c.mini {
		return
	}
	saved := c.savedGeo
	c.mini = false
	c.miniOn.Set(false)
	c.savedGeo = MiniGeometry{}
	c.onTop = saved.OnTop
	c.playlistOn.Set(c.savedPlaylist)
	if c.windowSet != nil && saved.W > 0 && saved.H > 0 {
		c.windowSet(saved.X, saved.Y, saved.W, saved.H, saved.OnTop, false)
	} else if c.onTopCallback != nil {
		c.onTopCallback(c.onTop)
	}
	c.bumpActivity()
	c.notice("已退出迷你模式")
}

// Start 开始进度记忆、控件自动隐藏与连播轮询（100ms 心跳）。
func (c *Controller) Start() {
	c.saveStop = make(chan struct{})
	pullTipOnce.Do(func() { c.Notice("进度条向上拖动可按秒精确定位") })
	go c.keyframes.build(c.Path, c.previewStop)
	go c.previewWorker()
	go func() {
		c.saveTicker = time.NewTicker(100 * time.Millisecond)
		for {
			select {
			case <-c.saveStop:
				return
			case <-c.saveTicker.C:
				mygo.RunOnMain(func() {
					if c.disposed || c.Player == nil {
						return
					}
					// 非 1× 倍速等首帧就绪后再下发，避开媒体源异步加载期的速率竞态。
					if !c.rateApplied && c.Player.Ready() {
						c.rateApplied = true
						if c.speed.Value() != 1 {
							c.Player.SetRate(c.speed.Value())
						}
					}
					// Media Foundation 对加密/无法解码的文件可能在 Open 成功后才异步报错；
					// 必须接住并提示用户，否则窗口只剩黑屏。
					if err := c.Player.Err(); err != nil && !c.errReported {
						// 速率不受支持属于可恢复错误：自动回退 1× 重开，不弹窗关窗。
						if domain.IsUnsupportedRateError(err) && c.recoverUnsupportedRate() {
							return
						}
						c.errReported = true
						if c.onPlaybackError != nil {
							c.onPlaybackError(err)
						}
						return
					}
					now := time.Now()
					playing := c.Player.Playing()
					if c.autoHide.Tick(now, c.overlayVisible(), playing) {
						c.controlsOn.Set(c.autoHide.Visible())
					}
					c.updatePosition()
					if at, ok := c.ab.RewindTarget(c.Player.Position().Seconds()); ok && !c.Player.Ended() {
						c.Player.Seek(time.Duration(at * float64(time.Second)))
					}
					if c.Player.Ended() {
						c.recordProgress()
						c.handleEnded()
					} else {
						c.endedHandled = false
					}
				})
			}
		}
	}()
}

// recoverUnsupportedRate 处理 Media Foundation 的 MF_E_UNSUPPORTED_RATE：
// 关掉失败的引擎，以 1× 重新打开当前视频，尽量恢复进度并提示用户。
// 仅在主线程心跳里调用；重开失败时返回 false，交由上层弹可读错误。
func (c *Controller) recoverUnsupportedRate() bool {
	if c.disposed || c.rateRecovered || c.Player == nil {
		return false
	}
	pos := c.Player.Position()
	player, err := videoreader.Open(c.Path)
	if err != nil {
		return false
	}
	c.rateRecovered = true
	c.rateApplied = true // 1× 为引擎默认速率，不再调用 SetRate
	c.errReported = false
	c.speed = domain.SpeedOne
	c.prefs.Rate = domain.SpeedOne.Value()
	c.speedLbl.Set(domain.SpeedOne.Label())
	if c.savePrefs != nil {
		c.savePrefs(c.prefs)
	}
	player.SetVolume(c.volume).SetMuted(c.muted).SetLoop(c.loop)
	if pos > 0 {
		player.Seek(pos)
	}
	old := c.Player
	c.Player = player
	c.playerVer.Update(func(v int) int { return v + 1 })
	if old != nil {
		old.Close()
	}
	c.notice("当前视频不支持所选倍速，已恢复 1× 播放")
	return true
}

// Dispose 停掉轮询、写回进度并关闭播放器。由 opener 在窗口关闭时调用。
func (c *Controller) Dispose() {
	if c.disposed {
		return
	}
	c.disposed = true
	if c.saveTicker != nil {
		c.saveTicker.Stop()
	}
	if c.saveStop != nil {
		close(c.saveStop)
	}
	if c.previewTimer != nil {
		c.previewTimer.Stop()
	}
	if c.floatHideTimer != nil {
		c.floatHideTimer.Stop()
	}
	if c.previewStop != nil {
		close(c.previewStop)
	}
	if c.previewWake != nil {
		select {
		case c.previewWake <- struct{}{}:
		default:
		}
	}
	c.keyframes.clear()
	c.clearHUD()
	c.showPreviewYUV(c.hoverThumb, &c.hoverBmp, nil)
	c.showPreviewYUV(c.scrubFrame, &c.scrubBmp, nil)
	if c.Player != nil {
		c.recordProgress()
		c.Player.Close()
	}
	if c.savePrefs != nil {
		c.savePrefs(c.prefs)
	}
}

func (c *Controller) updatePosition() {
	if c.Player == nil {
		return
	}
	c.syncSubtitle()
	if c.seeking {
		return
	}
	pos := c.Player.Position().Seconds()
	dur := c.durationSeconds()
	c.setSeekProgress(pos, dur)
	c.posLbl.Set(domain.Clock(pos) + " / " + domain.Clock(dur))
	c.syncBookmarkRatios(dur)
}

// syncBookmarkRatios 在视频时长变化（播放器就绪）后刷新进度条书签刻度。
func (c *Controller) syncBookmarkRatios(dur float64) {
	if dur <= 0 || dur == c.bookmarkDur {
		return
	}
	c.bookmarkDur = dur
	c.bumpBookmarkVer()
}

// bumpBookmarkVer 通知视图按当前 bookmarks 与 bookmarkDur 重建刻度。
func (c *Controller) bumpBookmarkVer() {
	if c.bookmarkVer != nil {
		c.bookmarkVer.Set(c.bookmarkVer.Peek() + 1)
	}
}

// bookmarkAt 返回当前播放位置附近的书签状态，供菜单生成动态文案。
func (c *Controller) bookmarkAt() domain.MenuBookmarkState {
	pos := 0.0
	if c.Player != nil {
		pos = c.Player.Position().Seconds()
	}
	if i := domain.BookmarkIndexNear(c.bookmarks, pos, domain.BookmarkSnapSeconds); i >= 0 {
		return domain.MenuBookmarkState{Seconds: c.bookmarks[i].Seconds, Has: true}
	}
	return domain.MenuBookmarkState{Seconds: pos}
}

// toggleBookmark 在当前播放位置添加或移除书签，立即落盘并刷新进度条刻度。
func (c *Controller) toggleBookmark() {
	if c.Player == nil || c.Path == "" {
		return
	}
	pos := c.Player.Position().Seconds()
	dur := c.durationSeconds()
	marks, added := domain.ToggleBookmark(c.bookmarks, pos, dur)
	c.bookmarks = marks
	c.prefs.SetBookmarks(c.Path, marks)
	if c.savePrefs != nil {
		c.savePrefs(c.prefs)
	}
	c.syncBookmarkRatios(dur)
	c.bumpBookmarkVer()
	if added {
		c.notice("已添加书签 " + domain.Clock(pos))
	} else {
		c.notice("已移除书签 " + domain.Clock(pos))
	}
}

// jumpBookmark 跳到上一个（-1）或下一个（+1）书签，到末尾回绕。
func (c *Controller) jumpBookmark(dir int) {
	if c.Player == nil || len(c.bookmarks) == 0 {
		c.notice("当前视频没有时间书签")
		return
	}
	b, ok := domain.NextBookmark(c.bookmarks, c.Player.Position().Seconds(), dir, domain.BookmarkSnapSeconds)
	if !ok {
		c.notice("当前视频没有时间书签")
		return
	}
	c.Player.Seek(time.Duration(b.Seconds * float64(time.Second)))
	c.bumpActivity()
	c.notice("跳转到书签 " + b.Clock())
}

// clearBookmarks 清空本片书签并落盘。
func (c *Controller) clearBookmarks() {
	if c.Path == "" || len(c.bookmarks) == 0 {
		c.notice("当前视频没有时间书签")
		return
	}
	c.bookmarks = nil
	c.prefs.SetBookmarks(c.Path, nil)
	if c.savePrefs != nil {
		c.savePrefs(c.prefs)
	}
	c.bumpBookmarkVer()
	c.notice("已清空本片书签")
}

// samePlaybackPath 判断两个路径是否指向同一文件（Windows 大小写不敏感，兼容相对路径）。
func samePlaybackPath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if strings.EqualFold(a, b) {
		return true
	}
	aa, errA := filepath.Abs(a)
	bb, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return false
	}
	return strings.EqualFold(aa, bb)
}

// siblingIndex 返回当前文件在播放列表中的位置（大小写不敏感），不在列表返回 -1。
func siblingIndex(siblings []string, path string) int {
	if path == "" {
		return -1
	}
	for i, p := range siblings {
		if strings.EqualFold(p, path) {
			return i
		}
	}
	return -1
}

// reorderSibling 把当前视频在播放列表中上移(-1)或下移(+1)，并保存目录自定义顺序。
func (c *Controller) reorderSibling(dir int) {
	if c.Path == "" || len(c.siblings) < 2 {
		c.notice("当前目录没有其他视频可排序")
		return
	}
	idx := siblingIndex(c.siblings, c.Path)
	if idx < 0 {
		return
	}
	target := idx + dir
	if target < 0 || target >= len(c.siblings) {
		c.notice("当前视频已在列表顶部或底部")
		return
	}
	order := append([]string(nil), c.siblings...)
	order[idx], order[target] = order[target], order[idx]
	c.siblings = order
	c.prefs.SetOrder(filepath.Dir(c.Path), order)
	if c.savePrefs != nil {
		c.savePrefs(c.prefs)
	}
	c.playlistVer.Update(func(v int) int { return v + 1 })
	c.notice("播放列表顺序已调整")
}

// playlistWidthFromPointer 把指针窗口横坐标换算成夹取后的侧栏宽度。
func playlistWidthFromPointer(windowX, offset float32) int {
	return domain.ClampPlaylistWidth(int(math.Round(float64(windowX + offset))))
}

// onPlaylistSplitterPointer 处理播放列表右边缘分隔条的拖拽：拖动期间关闭宽度动画以跟手，
// 松手才把最终宽度写进偏好，避免拖动过程中频繁落盘。
func (c *Controller) onPlaylistSplitterPointer(e ui.PointerEvent) {
	switch e.Kind {
	case ui.PointerPress:
		if e.Button != 0 {
			return
		}
		c.playlistDragOff = float32(c.playlistWidth.Get()) - e.Window.X
		c.playlistDrag.Set(true)
	case ui.PointerMove:
		if !c.playlistDrag.Get() {
			return
		}
		w := playlistWidthFromPointer(e.Window.X, c.playlistDragOff)
		if w != c.playlistWidth.Get() {
			c.playlistWidth.Set(w)
		}
	case ui.PointerRelease, ui.PointerCancel:
		c.endPlaylistDrag()
	}
}

func (c *Controller) endPlaylistDrag() {
	if !c.playlistDrag.Get() {
		return
	}
	c.playlistDrag.Set(false)
	w := domain.ClampPlaylistWidth(c.playlistWidth.Get())
	if w == c.prefs.PlaylistWidth {
		return
	}
	c.prefs.PlaylistWidth = w
	if c.savePrefs != nil {
		c.savePrefs(c.prefs)
	}
	c.notice(fmt.Sprintf("播放列表宽度：%d 像素", w))
	c.bumpActivity()
}

// refreshPlaylist 重新扫描当前目录，拾取新增/移除的视频并保持自定义顺序。
func (c *Controller) refreshPlaylist() {
	if c.Path == "" {
		return
	}
	dir := filepath.Dir(c.Path)
	c.siblings = domain.SiblingsCustom(dir, c.prefs.OrderFor(dir), c.prefs.PlaylistSort)
	c.playlistVer.Update(func(v int) int { return v + 1 })
	if !c.playlistOn.Get() {
		c.playlistOn.Set(len(c.siblings) > 1)
		open := c.playlistOn.Get()
		c.prefs.PlaylistOpen = &open
		if c.savePrefs != nil {
			c.savePrefs(c.prefs)
		}
	}
	c.notice(fmt.Sprintf("播放列表已刷新：%d 个视频", len(c.siblings)))
	c.bumpActivity()
}

// playlistItemContextMenu 是播放列表单个条目的右键菜单。
func (c *Controller) playlistItemContextMenu(path string) func(*ui.Menu) {
	return func(m *ui.Menu) {
		name := filepath.Base(path)
		if samePlaybackPath(path, c.Path) {
			m.Item("正在播放中：" + name)
		} else {
			m.Item("播放 " + name).OnClick(func() {
				if c.onOpenPath != nil {
					c.onOpenPath(path)
				}
			})
		}
		m.Item("在资源管理器中显示").OnClick(func() {
			go func() {
				if err := platform.OpenInExplorer(path); err != nil {
					mygo.RunOnMain(func() {
						if !c.disposed {
							c.notice("打开所在文件夹失败：" + err.Error())
						}
					})
				}
			}()
		})
		m.Item("复制文件名").OnClick(func() {
			mygo.Clipboard.WriteText(name)
			c.notice("已复制文件名：" + name)
		})
	}
}

// playlistAreaContextMenu 是播放列表空白区域的右键菜单。
func (c *Controller) playlistAreaContextMenu() func(*ui.Menu) {
	return func(m *ui.Menu) {
		// 重建条目触发当前高亮项 ScrollIntoView。
		m.Item("定位当前播放").OnClick(func() {
			c.playlistVer.Update(func(v int) int { return v + 1 })
		})
		m.Item("刷新列表").OnClick(func() { c.refreshPlaylist() })
	}
}

// toggleBookmarkSidebar 开关书签列表侧栏（列表为空时也可以打开，便于发现入口）。
func (c *Controller) toggleBookmarkSidebar() {
	if c.bookmarkSideOn == nil {
		return
	}
	c.bookmarkSideOn.Update(func(b bool) bool { return !b })
	c.bumpActivity()
}

// jumpToBookmark 从列表点击跳转到某个书签时刻。
func (c *Controller) jumpToBookmark(b domain.Bookmark) {
	if c.Player == nil {
		return
	}
	c.Player.Seek(time.Duration(b.Seconds * float64(time.Second)))
	c.bumpActivity()
	c.notice("跳转到书签 " + b.Clock())
}

// removeBookmark 从列表中删除某个书签并落盘。
func (c *Controller) removeBookmark(b domain.Bookmark) {
	idx := -1
	for i, item := range c.bookmarks {
		if item.Seconds == b.Seconds {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	c.bookmarks = append(append([]domain.Bookmark(nil), c.bookmarks[:idx]...), c.bookmarks[idx+1:]...)
	c.prefs.SetBookmarks(c.Path, c.bookmarks)
	if c.savePrefs != nil {
		c.savePrefs(c.prefs)
	}
	c.bumpBookmarkVer()
	c.notice("已移除书签 " + b.Clock())
}

// syncSubtitle 按当前播放位置加上字幕查询偏移更新字幕信号；
// 只有文本变化时才写 Signal，避免无谓重绘。
func (c *Controller) syncSubtitle() {
	if c.Player == nil || c.subtitleText == nil || !c.subtitleOn.Get() || len(c.subtitleCues) == 0 {
		return
	}
	at := c.Player.Position() + c.subtitleOffset
	if at < 0 {
		at = 0
	}
	text := domain.SubtitleAt(c.subtitleCues, at)
	if text != c.subtitleText.Peek() {
		c.subtitleText.Set(text)
		c.subtitleSpans = domain.SubtitleSpansAt(c.subtitleCues, at)
		c.subtitleAppearance = domain.SubtitleAppearanceAt(c.subtitleCues, at)
		c.subtitleVer.Update(func(v int) int { return v + 1 })
	}
}

// subtitleUISpans 把当前字幕片段转成 MyGo 富文本片段。
func (c *Controller) subtitleUISpans() []ui.Span {
	if len(c.subtitleSpans) == 0 {
		return nil
	}
	baseSize := float32(c.subtitleFont.Get())
	if app := c.subtitleAppearance; app.FontSize > 0 {
		baseSize = max(12, min(48, float32(app.FontSize)))
	}
	out := make([]ui.Span, 0, len(c.subtitleSpans))
	for _, sp := range c.subtitleSpans {
		if sp.Alpha >= 250 && sp.Text != "\n" {
			continue
		}
		out = append(out, ui.Span{Text: sp.Text, Style: subtitleSpanAttr(sp, baseSize, c.subtitleColor, c.subtitleOutline)})
	}
	return out
}

// RefreshAudioTracks 从当前媒体引擎重新枚举音频流（菜单打开时按需调用）。
func (c *Controller) RefreshAudioTracks() {
	if c.Player == nil {
		c.audioTracks = nil
		return
	}
	c.audioTracks = platform.AudioTracks(c.Player.NativePlayer())
}

// SelectAudioTrack 切换到指定索引的原生音轨；切换期间短暂暂停以让流选择生效。
func (c *Controller) SelectAudioTrack(index uint32) {
	if c.Player == nil {
		return
	}
	var label string
	for _, t := range c.audioTracks {
		if t.Index == index {
			label = domain.AudioTrackLabel(t.Name, t.Language, int(index))
			break
		}
	}
	wasPlaying := c.Player.Playing()
	if wasPlaying {
		c.Player.Pause()
	}
	err := platform.SelectAudioTrack(c.Player.NativePlayer(), index)
	if wasPlaying {
		c.Player.Play()
	}
	if err != nil {
		c.notice("切换音轨失败：" + err.Error())
		return
	}
	c.RefreshAudioTracks()
	if label == "" {
		label = "音轨 " + fmt.Sprint(index+1)
	}
	c.notice("音轨：" + label)
}

// RefreshEmbeddedSubtitleStreams 枚举当前媒体的流级内嵌字幕轨（仅菜单展开时调用）。
func (c *Controller) RefreshEmbeddedSubtitleStreams() {
	if c.Player == nil {
		c.subtitleTracks = nil
		return
	}
	c.subtitleTracks = platform.SubtitleTracks(c.Player.NativePlayer())
}

// SelectEmbeddedSubtitleTrack 开启/关闭某条内嵌字幕流（系统渲染，不进截图烧录）。
func (c *Controller) SelectEmbeddedSubtitleTrack(index uint32, selected bool) {
	if c.Player == nil {
		return
	}
	wasPlaying := c.Player.Playing()
	if wasPlaying {
		c.Player.Pause()
	}
	err := platform.SelectSubtitleTrack(c.Player.NativePlayer(), index, selected)
	if wasPlaying {
		c.Player.Play()
	}
	if err != nil {
		c.notice("切换内嵌字幕轨失败：" + err.Error())
		return
	}
	c.RefreshEmbeddedSubtitleStreams()
	state := "开启"
	if !selected {
		state = "关闭"
	}
	c.notice("内嵌字幕轨已" + state)
}

// CaptionStyle 返回当前字幕烧录到截图时使用的样式（颜色/描边/位置）。
func (c *Controller) CaptionStyle() CaptionStyle {
	st := CaptionStyle{
		Color:    captionColorFromHex(c.subtitleColor),
		Outline:  c.subtitleOutline,
		Position: domain.SubtitlePositionLabel(c.subtitlePosition),
	}
	if app := c.subtitleAppearance; st.Color == nil && app.Color != "" {
		st.Color = captionColorFromHex(app.Color)
	}
	if st.Color == nil {
		for _, sp := range c.subtitleSpans {
			if sp.Color != "" {
				st.Color = captionColorFromHex(sp.Color)
				break
			}
		}
	}
	if st.Outline == 0 && c.subtitleAppearance.Outline > 0 {
		st.Outline = min(2, c.subtitleAppearance.Outline)
	}
	return st
}

// SubtitleOffset 返回当前字幕查询偏移（毫秒）；正=字幕提前，负=字幕延后。
func (c *Controller) SubtitleOffset() int { return c.subtitleOffsetMs() }

func (c *Controller) subtitleOffsetMs() int { return int(c.subtitleOffset.Milliseconds()) }

// subtitleOffsetDelta 以 delta 调整字幕查询偏移（正=字幕提前，负=字幕延后），
// 夹进 ±10 秒、同步偏好与 OSD，并立即按新偏移重算当前字幕。
func (c *Controller) subtitleOffsetDelta(delta time.Duration) {
	ms := domain.ClampSubtitleOffsetMs(c.subtitleOffsetMs() + int(delta.Milliseconds()))
	c.subtitleOffset = time.Duration(ms) * time.Millisecond
	c.prefs.SubtitleOffsetMs = ms
	// 即使文本恰好没变，也先清空再重算，确保浮层按新偏移刷新位置。
	if c.subtitleText != nil {
		c.subtitleText.Set("")
	}
	c.syncSubtitle()
	c.bumpActivity()
	delay := -ms // 正延迟表示字幕延后
	if delay != 0 {
		c.notice("字幕延迟 " + domain.FormatSubtitleOffset(delay))
	} else {
		c.notice("字幕延迟已重置")
	}
}

// resetSubtitleOffset 把字幕偏移归零（中键点击或菜单重置）。
func (c *Controller) resetSubtitleOffset() {
	c.subtitleOffsetDelta(-c.subtitleOffset)
}

// SetSubtitleCandidates 注入同目录匹配字幕列表，供 N 键循环切换。
func (c *Controller) SetSubtitleCandidates(subs []string) {
	c.subtitleCandidates = append([]string(nil), subs...)
}

// cycleSubtitle 循环切换到同目录的下一个匹配字幕，无需重开文件对话框。
func (c *Controller) cycleSubtitle() {
	candidates := c.subtitleCandidates
	if len(candidates) == 0 && c.Path != "" {
		candidates = domain.FindSubtitles(c.Path)
	}
	if len(candidates) == 0 {
		c.notice("当前目录没有匹配字幕")
		return
	}
	idx := -1
	for i, p := range candidates {
		if strings.EqualFold(p, c.subtitlePath) {
			idx = i
			break
		}
	}
	next := candidates[(idx+1)%len(candidates)]
	c.LoadSubtitle(next)
	if c.subtitlePath == next {
		c.notice("已切换字幕：" + filepath.Base(next))
	}
}

// setSeekProgress 同步进度条比例信号（由 Dynamic 绑定读取，无需手动 Repaint）。
func (c *Controller) setSeekProgress(pos, dur float64) {
	r := domain.SeekRatio(pos, dur)
	c.seekFill.Set(r)
	c.seekKnob.Set(r)
}

// seekPreviewAt 是进度条预览/跳转的可测纯逻辑：按 ratio 算出目标时间并更新
// posLbl 与进度条比例；commit 为 true 时把目标交给 commit 回调跳转。
func (c *Controller) seekPreviewAt(ratio, dur float64, commit func(time.Duration)) time.Duration {
	target := domain.ClampSeek(ratio*dur, dur)
	if c.hudPulled && dur > 0 {
		// 上拉 HUD 模式按整秒吸附，每跨一秒解一帧精确画面，避免关键帧间隔的几秒跳。
		target = domain.ClampSeek(domain.SnapSecond(target), dur)
	}
	c.seekTarget = time.Duration(target * float64(time.Second))
	c.setSeekProgress(target, dur)
	c.posLbl.Set(domain.Clock(target) + " / " + domain.Clock(dur))
	c.syncSubtitle()
	// 点击与拖动时浮层同步显示当前进度与缩略图（复用 scrubBmp，无额外解码）；
	// 上拉 HUD 出现时隐藏普通浮层，避免两个浮层重叠。
	if c.trackWidth > 0 {
		if c.hudPulled {
			c.hoverLabel.Set("")
		} else {
			c.hoverRatio.Set(domain.HoverBubbleLeft(domain.SeekRatio(target, dur), domain.HoverBubbleMargin(c.trackWidth)))
			c.hoverLabel.Set(domain.Clock(target))
			if c.scrubBmp != nil {
				c.hoverThumb.Set(c.scrubBmp)
			}
		}
	}
	wasHUD := c.hudPulled
	if commit != nil {
		commit(c.seekTarget)
		c.seeking = false
		c.clearScrubPreview()
		if !wasHUD && c.hoverLabel.Peek() != "" {
			c.scheduleFloatHide()
		}
	} else {
		c.seeking = true
		if c.hudPulled {
			c.updateHUD(target, dur)
		} else {
			// 普通拖动先秒显最近关键帧，再由精确帧解码覆盖，拖动立刻跟手。
			c.showPreviewYUV(c.scrubFrame, &c.scrubBmp, c.keyframes.nearest(c.seekTarget))
			if c.scrubBmp != nil {
				c.hoverThumb.Set(c.scrubBmp)
			}
		}
		c.requestPreview(domain.PreviewScrub, c.seekTarget)
	}
	return c.seekTarget
}

// scheduleFloatHide 让点击后的进度/缩略图浮层短暂保留再淡出，避免一闪而过。
func (c *Controller) scheduleFloatHide() {
	if c.floatHideTimer != nil {
		c.floatHideTimer.Stop()
	}
	c.floatHideTimer = time.AfterFunc(1200*time.Millisecond, func() {
		apply := func() {
			if !c.disposed && !c.seeking && !c.barHovered && !c.hudPulled {
				c.clearHoverPreview()
			}
		}
		if c.postUpdate != nil {
			c.postUpdate(apply)
		} else {
			apply()
		}
	})
}

// updateHUD 同步上拉 HUD 的详细时间码、夹边位置与当前秒 ±5 秒刻度。
func (c *Controller) updateHUD(target, dur float64) {
	sec := int(math.Round(target))
	c.hudSec.Set(domain.HudClock(target))
	c.hudRatio.Set(domain.HoverBubbleLeft(domain.SeekRatio(target, dur), domain.HudMargin(c.trackWidth)))
	c.hudTicks.Set(domain.HudTickSeconds(dur, sec, domain.HudTickHalfSpan))
	c.hudCurrent.Set(sec)
}

// clearHUD 关闭上拉 HUD、停掉逐秒节拍器并清空刻度信号。
func (c *Controller) clearHUD() {
	c.stopHUDTicker()
	c.hudPulled = false
	c.hudOn.Set(false)
	c.hudCurrent.Set(-1)
	c.hudTicks.Set(nil)
}

// startHUDTicker 以 8ms 节拍驱动 hudStepper 按 HudStepIntervalFor 自适应间隔逐秒逼近目标，
// 经 postUpdate 回主线程（无窗口测试直接执行）；退出 HUD 或 Dispose 时停止。
func (c *Controller) startHUDTicker() {
	c.stopHUDTicker()
	stop := make(chan struct{})
	c.hudStop = stop
	go func() {
		t := time.NewTicker(8 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-t.C:
				apply := func() {
					if c.disposed || !c.hudPulled {
						return
					}
					dur := c.durationSeconds()
					if dur <= 0 {
						return
					}
					interval := domain.HudStepIntervalFor(c.hudStepper.Target() - c.hudStepper.Current())
					sec, changed, _ := c.hudStepper.Tick(now, interval)
					if changed {
						c.seekPreviewAt(float64(sec)/dur, dur, nil)
					}
				}
				if c.postUpdate != nil {
					c.postUpdate(apply)
				} else {
					apply()
				}
			}
		}
	}()
}

func (c *Controller) stopHUDTicker() {
	if c.hudStop != nil {
		close(c.hudStop)
		c.hudStop = nil
	}
}

// seekPreview 把进度条比例交给了 seekPreviewAt，并在松手时用 Player.Seek 跳转。
func (c *Controller) seekPreview(ratio float64, commit bool) {
	dur := c.durationSeconds()
	// 上拉 HUD 松手时以鼠标最终指向的目标秒提交，不受逐秒追击动画进度影响。
	if commit && c.hudPulled && dur > 0 {
		ratio = float64(c.hudStepper.Target()) / dur
	}
	var doSeek func(time.Duration)
	if commit {
		if c.Player != nil {
			doSeek = c.Player.Seek
		} else {
			doSeek = func(time.Duration) {}
		}
	}
	c.seekPreviewAt(ratio, dur, doSeek)
	if commit {
		c.updatePosition()
	}
}

// seekAtPointer 把进度条命中点的局部坐标换算成比例；width 为轨道可用宽度。
func (c *Controller) seekAtPointer(x, width float32, commit bool) {
	c.trackWidth = float64(width)
	c.seekPreview(domain.SeekRatio(float64(x), float64(width)), commit)
}

// seekAtPointerY 在拖动中按指针相对轨道顶部的 Y 坐标切换上拉 HUD：
// 向上拉超过 domain.HudPullThreshold 即进入整秒吸附 + 逐秒追击 + 秒级刻度尺，拉回轨道则退出。
func (c *Controller) seekAtPointerY(x, y, width float32, commit bool) {
	pulled := y < -float32(domain.HudPullThreshold)
	if pulled != c.hudPulled {
		c.hudPulled = pulled
		c.hudOn.Set(pulled)
		if pulled {
			dur := c.durationSeconds()
			cur := int(math.Round(c.seekTarget.Seconds()))
			c.hudStepper = domain.NewSecondStepper(cur, int(math.Floor(dur)))
			c.startHUDTicker()
		} else {
			c.stopHUDTicker()
		}
	}
	if c.hudPulled {
		c.trackWidth = float64(width)
		dur := c.durationSeconds()
		if dur > 0 {
			ratio := domain.SeekRatio(float64(x), float64(width))
			c.hudStepper.SetTarget(int(math.Round(ratio * dur)))
			// 显示的是逐秒追击游标，而不是指针瞬间跨到的目标秒。
			c.seekPreview(float64(c.hudStepper.Current())/dur, commit)
			return
		}
	}
	c.seekAtPointer(x, width, commit)
}

// cancelSeekPointer 取消拖动时恢复真实播放进度。
func (c *Controller) cancelSeekPointer() {
	if !c.seeking {
		return
	}
	c.seeking = false
	c.clearScrubPreview()
	c.updatePosition()
}

func (c *Controller) recordProgress() {
	if c.Player == nil || c.Path == "" {
		return
	}
	pos := c.Player.Position().Seconds()
	dur := c.durationSeconds()
	if dur <= 0 || pos < 10 || pos >= dur*0.95 {
		return // ≥10s 且 <95% 才记，与 Rust 一致
	}
	// 直接改持有副本的进度表，关闭时由 Dispose 整体写回。
	c.prefs.Record(c.Path, pos, dur, uint64(time.Now().Unix()))
}

// ensureToasts 懒初始化本窗口的通知栈（无窗口单测直接构造 Controller 时也能用）。
func (c *Controller) ensureToasts() *toast.Stack {
	if c.Toasts == nil {
		c.Toasts = toast.New(3)
		c.Toasts.Subscribe(c.syncOSD)
	}
	return c.Toasts
}

// syncOSD 把通知栈最新一条文本镜像到 osd 信号，兼容既有文本断言。
func (c *Controller) syncOSD() {
	msg := ""
	if c.Toasts != nil {
		if items := c.Toasts.Items(); len(items) > 0 {
			msg = items[len(items)-1].Text
		}
	}
	if c.osd != nil && c.osd.Peek() != msg {
		c.osd.Set(msg)
	}
}

func (c *Controller) notice(msg string) {
	c.ensureToasts().Push(msg)
	c.syncOSD()
}

// noticeCaptureSaved 在截图落盘后显示带「打开截图 / 打开截图文件夹」按钮的提示，
// 并延长停留时间；必须在主线程调用。
func (c *Controller) noticeCaptureSaved(path string) {
	c.ensureToasts().Push("已保存截图："+filepath.Base(path),
		toast.WithDuration(toast.ActionDuration),
		toast.WithActions(
			toast.Action{Label: "打开截图", Tooltip: "用默认程序打开截图",
				OnClick: func() error { c.openCapturePath(path); return nil }},
			toast.Action{Label: "打开截图文件夹", Tooltip: "在资源管理器中定位截图",
				OnClick: func() error { c.openCaptureFolder(path); return nil }},
		))
	c.syncOSD()
}

// bumpActivity 唤出控件条并重置自动隐藏计时。
func (c *Controller) bumpActivity() {
	c.autoHide.Bump(time.Now())
	c.controlsOn.Set(true)
}

func (c *Controller) overlayVisible() bool {
	// 迷你小窗控件条常驻，避免自动隐藏后小窗里无从操作。
	return c.mini || c.helpOn.Peek() || c.infoOn.Peek() || c.seeking || c.barHovered
}

// showPreviewYUV 把 YUV 帧直接交给复用的 Bitmap 上传（NV12 原生，跳过逐帧 RGBA 分配）。
// 必须在主线程调用；yuv 为 nil 时清空信号并释放位图对帧平面的引用。
func (c *Controller) showPreviewYUV(sig *ui.Signal[ui.ImageSource], bmp **ui.Bitmap, yuv *ui.YUVImage) {
	if yuv == nil {
		*bmp = nil
		sig.Set(nil)
		return
	}
	if *bmp == nil {
		*bmp = ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1)))
	}
	(*bmp).UpdateYUV(yuv)
	sig.Set(*bmp)
}

// updateHoverPreview 按进度条悬停比例更新气泡时间、位置与实时缩略图请求。
func (c *Controller) updateHoverPreview(ratio, trackW float64) {
	if c.seeking {
		return // 拖动中让出全部解码资源给实时画面
	}
	if c.floatHideTimer != nil {
		c.floatHideTimer.Stop()
		c.floatHideTimer = nil
	}
	dur := c.durationSeconds()
	at, label := domain.HoverPreview(ratio, dur)
	c.hoverRatio.Set(domain.HoverBubbleLeft(ratio, domain.HoverBubbleMargin(trackW)))
	c.hoverLabel.Set(label)
	c.showPreviewYUV(c.hoverThumb, &c.hoverBmp, c.keyframes.nearest(at))
	c.requestPreview(domain.PreviewHover, at)
}

// clearHoverPreview 取消悬停缩略图与待解码请求，立刻隐藏气泡与缩略图。
func (c *Controller) clearHoverPreview() {
	if c.floatHideTimer != nil {
		c.floatHideTimer.Stop()
		c.floatHideTimer = nil
	}
	c.previewMu.Lock()
	c.hoverGen++
	c.previewQueue.ClearHover()
	c.previewMu.Unlock()
	c.hoverLabel.Set("")
	c.showPreviewYUV(c.hoverThumb, &c.hoverBmp, nil)
}

// clearScrubPreview 取消拖动实时画面预览与待解码请求。
func (c *Controller) clearScrubPreview() {
	c.previewMu.Lock()
	c.scrubGen++
	c.previewQueue.ClearScrub()
	c.previewMu.Unlock()
	c.showPreviewYUV(c.scrubFrame, &c.scrubBmp, nil)
	c.clearHUD()
}

// requestPreview 把请求并入单 worker 预览队列，并按 CPU 空闲度与上次解码耗时决定派发延迟：
// CPU 有余量时立即解码（实时），忙时按耗时退避、由队列合并中间目标，避免抢占播放线程。
func (c *Controller) requestPreview(kind domain.PreviewKind, at time.Duration) {
	if c.Path == "" || c.disposed {
		return
	}
	c.previewMu.Lock()
	var gen uint64
	if kind == domain.PreviewScrub {
		c.scrubGen++
		gen = c.scrubGen
	} else {
		c.hoverGen++
		gen = c.hoverGen
	}
	delay := domain.PreviewDelay(c.lastDecodeCost, platform.CPUIdleRatio(), kind)
	c.previewQueue.Push(domain.PreviewRequest{Kind: kind, Path: c.Path, At: at, Gen: gen})
	if c.previewTimer != nil {
		c.previewTimer.Stop()
		c.previewTimer = nil
	}
	wake := func() {
		select {
		case c.previewWake <- struct{}{}:
		default:
		}
	}
	if delay > 0 {
		c.previewTimer = time.AfterFunc(delay, wake)
	}
	c.previewMu.Unlock()
	if delay <= 0 {
		wake()
	}
}

// previewWorker 串行复用两档 Reader（低清悬停 160×90 / 拖动画面 640×360），
// 拖动优先于悬停，按代际序号丢弃过期结果；不并发解码，CPU 占用受单 worker 约束。
func (c *Controller) previewWorker() {
	var hoverR, scrubR *videoreader.Reader
	var hoverPath, scrubPath string
	defer func() {
		if hoverR != nil {
			_ = hoverR.Close()
		}
		if scrubR != nil {
			_ = scrubR.Close()
		}
	}()
	post := c.postUpdate
	// 久未拖动/悬停时回收两档 MF 解码器，避免空闲窗口常驻解码资源；
	// 下次预览由关键帧秒显占位，重建 Reader 不影响跟手。
	const readerIdle = 60 * time.Second
	idle := time.NewTimer(readerIdle)
	defer idle.Stop()
	for {
		select {
		case <-c.previewStop:
			return
		case <-c.previewWake:
			if !idle.Stop() {
				select {
				case <-idle.C:
				default:
				}
			}
		case <-idle.C:
			if hoverR != nil {
				_ = hoverR.Close()
				hoverR, hoverPath = nil, ""
			}
			if scrubR != nil {
				_ = scrubR.Close()
				scrubR, scrubPath = nil, ""
			}
			idle.Reset(readerIdle)
			continue
		}
		for {
			c.previewMu.Lock()
			req, ok := c.previewQueue.Take()
			c.previewMu.Unlock()
			if !ok {
				break
			}
			if req.Path == "" {
				continue
			}
			var r **videoreader.Reader
			var rp *string
			var opts videoreader.ReaderOptions
			if req.Kind == domain.PreviewScrub {
				r, rp = &scrubR, &scrubPath
				opts = videoreader.ReaderOptions{MaxWidth: domain.ScrubMaxW, MaxHeight: domain.ScrubMaxH}
			} else {
				r, rp = &hoverR, &hoverPath
				// 用硬件解码优先，配置好的机器上缩略图几乎与鼠标同步。
				opts = videoreader.ReaderOptions{
					MaxWidth: domain.HoverThumbMaxW, MaxHeight: domain.HoverThumbMaxH,
				}
			}
			if *r == nil || *rp != req.Path {
				if *r != nil {
					_ = (*r).Close()
					*r = nil
				}
				nr, err := videoreader.NewReader(req.Path, opts)
				if err != nil {
					continue
				}
				*r, *rp = nr, req.Path
			}
			start := time.Now()
			yuv, _, err := (*r).Frame(req.At)
			cost := time.Since(start)
			c.previewMu.Lock()
			c.lastDecodeCost = cost
			c.previewMu.Unlock()
			if err != nil || yuv == nil {
				continue
			}
			apply := func() {
				if c.disposed {
					return
				}
				if req.Kind == domain.PreviewScrub {
					if req.Gen == c.scrubGen && c.seeking {
						c.showPreviewYUV(c.scrubFrame, &c.scrubBmp, yuv)
						// 浮层缩略图直接复用同一位图，点击/拖动时即时刷新且零额外解码。
						if !c.hudPulled && c.scrubBmp != nil {
							c.hoverThumb.Set(c.scrubBmp)
						}
					}
				} else if req.Gen == c.hoverGen && c.hoverLabel.Peek() != "" {
					c.showPreviewYUV(c.hoverThumb, &c.hoverBmp, yuv)
				}
			}
			if post != nil {
				post(apply)
			} else {
				apply()
			}
		}
		idle.Reset(readerIdle)
	}
}

// dispatch 是快捷键与控件共用的动作分发。
func (c *Controller) dispatch(action string) {
	// 打开/复制路径/显示于文件夹不依赖播放器状态，先于 Player 空检查处理。
	switch action {
	case "open-file":
		c.openFileDialog()
		return
	case "reveal":
		if c.Path != "" {
			path := c.Path
			go func() {
				if err := platform.OpenInExplorer(path); err != nil {
					mygo.RunOnMain(func() {
						if !c.disposed {
							c.notice("无法打开所在文件夹：" + err.Error())
						}
					})
				}
			}()
		}
		return
	case "copy-path":
		if c.Path != "" {
			mygo.Clipboard.WriteText(c.Path)
			c.notice("已复制文件路径")
		}
		return
	case "toggle-on-top":
		// 置顶是窗口属性，不依赖播放器是否就绪，可在 Player 空检查之前处理。
		c.ToggleOnTop()
		return
	case "toggle-mini":
		// 迷你小窗同样是窗口属性，不依赖播放器是否就绪。
		c.toggleMini()
		return
	case "subtitle-offset-back":
		// 字幕提前 0.5 秒：把查询时间向后再移半秒，使字幕更早出现。
		c.subtitleOffsetDelta(domain.SubtitleOffsetStepMs * time.Millisecond)
		return
	case "subtitle-offset-forward":
		// 字幕延后 0.5 秒：把查询时间向前移半秒，使字幕更晚出现。
		c.subtitleOffsetDelta(-domain.SubtitleOffsetStepMs * time.Millisecond)
		return
	case "subtitle-offset-reset":
		c.resetSubtitleOffset()
		return
	case "cycle-subtitle":
		c.cycleSubtitle()
		return
	case "toggle-bookmarks":
		c.toggleBookmarkSidebar()
		return
	}
	if c.Player == nil {
		return
	}
	c.bumpActivity()
	switch action {
	case "toggle-play":
		if c.Player.Ended() {
			c.Player.Seek(0)
			c.Player.Play()
			c.endedHandled = false
		} else if c.Player.Playing() {
			c.Player.Pause()
			c.recordProgress()
		} else {
			c.Player.Play()
		}
	case "seek-back":
		c.seekBy(-domain.SeekStep())
	case "seek-forward":
		c.seekBy(domain.SeekStep())
	case "volume-up":
		c.setVolume(c.volume + domain.VolumeStep())
	case "volume-down":
		c.setVolume(c.volume - domain.VolumeStep())
	case "mute":
		c.muted = !c.muted
		c.mutedOn.Set(c.muted)
		c.Player.SetMuted(c.muted)
		c.notice(map[bool]string{true: "已静音", false: "已取消静音"}[c.muted])
	case "speed-down", "speed-up":
		c.setSpeed(c.speed.Step(action == "speed-up"))
	case "prev-file":
		c.nextFile(-1, false)
	case "next-file":
		c.nextFile(1, false)
	case "toggle-loop":
		// L 键在「同目录连播」与「播完停止」间切换；单文件循环时按 L 回到连播。
		// 不把 SetLoop 交给底层播放器：MyGo 的 loop 是单文件无限重播，
		// VLite 的连播/循环/停止由 Ended 心跳按模式分派。
		target := domain.PlayModeStop
		if c.prefs.PlayMode != domain.PlayModeSequential {
			target = domain.PlayModeSequential
		}
		c.setPlayMode(target)
	case "ab-set-a", "ab-set-b", "ab-clear":
		c.setAB(action)
	case "frame-step", "frame-step-back":
		c.frameStepDir(map[string]int{"frame-step": 1, "frame-step-back": -1}[action])
	case "toggle-bookmark":
		c.toggleBookmark()
	case "bookmark-prev":
		c.jumpBookmark(-1)
	case "bookmark-next":
		c.jumpBookmark(1)
	case "clear-bookmarks":
		c.clearBookmarks()
	case "toggle-playlist":
		if c.mini {
			c.notice("请先退出迷你模式")
			return
		}
		c.playlistOn.Update(func(b bool) bool { return !b })
		open := c.playlistOn.Get()
		c.prefs.PlaylistOpen = &open
		if c.savePrefs != nil {
			c.savePrefs(c.prefs)
		}
		// 重建条目：展开时顺便把当前播放项滚入可视区。
		c.playlistVer.Update(func(v int) int { return v + 1 })
		c.bumpActivity()
	case "load-subtitle":
		c.openSubtitleDialog()
	case "toggle-subtitle":
		c.toggleSubtitle()
	case "subtitle-size":
		c.setSubtitleSize((c.subtitleSize % 3) + 1)
	case "subtitle-style-cycle":
		c.setSubtitleStyle(domain.NextSubtitleStyle(c.subtitleStyle))
	case "capture":
		c.captureFrame()
	case "capture-clipboard":
		c.copyFrameToClipboard()
	case "fullscreen":
		c.setFullscreen(!c.fullscreen)
	case "help":
		c.helpOn.Update(func(b bool) bool { return !b })
	case "info":
		c.infoOn.Update(func(b bool) bool { return !b })
	case "escape":
		switch {
		case c.helpOn.Peek():
			c.helpOn.Set(false)
		case c.infoOn.Peek():
			c.infoOn.Set(false)
		case c.fullscreen:
			c.setFullscreen(false)
		default:
			c.close()
		}
	case "close":
		c.close()
	}
	c.updatePosition()
}

// setSpeed 切倍速并持久化到视频私有偏好。
func (c *Controller) setSpeed(s domain.Speed) {
	c.speed = s
	c.prefs.Rate = s.Value()
	c.rateApplied = true
	c.rateRecovered = false
	if c.Player != nil {
		c.Player.SetRate(s.Value())
	}
	c.speedLbl.Set(s.Label())
	c.notice("倍速：" + s.Label())
}

// setAB 处理 AB 循环的 A/B 点设定与清除，并用 OSD 反馈当前区间。
func (c *Controller) setAB(action string) {
	pos := c.Player.Position().Seconds()
	dur := c.durationSeconds()
	switch action {
	case "ab-set-a":
		c.ab.SetA(pos)
		c.notice("AB 循环起点 " + domain.Clock(pos) + "，按 B 设定终点")
	case "ab-set-b":
		if !c.ab.SetB(pos, dur) {
			c.notice("B 点须晚于 A 点，且不超过视频时长")
			return
		}
		c.notice("AB 循环 " + domain.Clock(c.ab.A) + " – " + domain.Clock(c.ab.B))
	case "ab-clear":
		c.ab.Clear()
		c.notice("已清除 AB 循环")
	}
	c.abOn.Set(c.ab.Active())
}

// frameStep 暂停并按视频帧率前进一帧；MyGo 没有逐帧 API，用 Seek 近似实现。
func (c *Controller) frameStepDir(dir int) {
	if c.Player.Playing() {
		c.Player.Pause()
	}
	at := domain.FrameStepAt(c.Player.Position().Seconds(), c.fps, c.durationSeconds(), dir)
	c.Player.Seek(time.Duration(at * float64(time.Second)))
	c.notice("逐帧：" + domain.Clock(at))
}

// seekBy 按秒跳转并提示当前位置 / 总长。
func (c *Controller) seekBy(seconds float64) {
	at := domain.ClampSeek(c.Player.Position().Seconds()+seconds, c.durationSeconds())
	c.Player.Seek(time.Duration(at * float64(time.Second)))
	c.notice(domain.Clock(at) + " / " + domain.Clock(c.durationSeconds()))
}

func (c *Controller) setVolume(v float64) {
	c.volume = domain.ClampVolume(v)
	c.prefs.Volume = c.volume
	c.volumeVal.Set(c.volume)
	if c.muted && c.volume > 0 {
		c.muted = false
		c.mutedOn.Set(false)
		c.Player.SetMuted(false)
	}
	c.Player.SetVolume(c.volume)
	c.volLbl.Set(fmt.Sprintf("%d%%", int(c.volume*100)))
	c.notice(fmt.Sprintf("音量 %d%%", int(c.volume*100)))
}

// volumeWheel 处理音量条上的滚轮：按行累积步长。
func (c *Controller) volumeWheel(e ui.ScrollEvent) {
	steps := domain.WheelSteps(&c.wheelAcc, wheelLines(e))
	if steps == 0 {
		return
	}
	c.setVolume(c.volume + steps*domain.VolumeStep())
	c.bumpActivity()
}

// onStageScroll 分区滚轮：音量条/进度条各自消费，其余画布滚轮调音量，Shift+滚轮快进/快退。
func (c *Controller) onStageScroll(e ui.ScrollEvent) bool {
	steps := domain.WheelSteps(&c.wheelAcc, wheelLines(e))
	if steps == 0 {
		return true
	}
	if e.Mods&ui.Shift != 0 {
		for range int(steps) {
			if steps > 0 {
				c.seekBy(domain.SeekStep())
			} else {
				c.seekBy(-domain.SeekStep())
			}
		}
	} else {
		c.setVolume(c.volume + steps*domain.VolumeStep())
	}
	c.bumpActivity()
	return true
}

// onCanvasPrimary 处理画布单击/双击：单击播放暂停，400ms 内双击切全屏并撤销首击翻转。
func (c *Controller) onCanvasPrimary() {
	if c.overlayVisible() {
		c.helpOn.Set(false)
		c.infoOn.Set(false)
		c.bumpActivity()
		return
	}
	now := time.Now()
	if domain.IsDoubleClick(c.lastClick, now) {
		if c.lastToggle {
			c.dispatch("toggle-play")
		}
		c.lastClick = time.Time{}
		c.lastToggle = false
		c.setFullscreen(!c.fullscreen)
		return
	}
	c.lastClick = now
	playing := c.Player != nil && c.Player.Playing()
	c.dispatch("toggle-play")
	c.lastToggle = !playing
}

// runMenu 执行右键菜单动作。
func (c *Controller) runMenu(action domain.MenuAction) {
	switch action {
	case "":
	case domain.MenuPlayPause, domain.MenuPrevFile, domain.MenuNextFile,
		domain.MenuMute, domain.MenuToggleLoop, domain.MenuCapture, domain.MenuCopyFrame,
		domain.MenuToggleBookmark, domain.MenuBookmarkPrev, domain.MenuBookmarkNext, domain.MenuClearBookmarks,
		domain.MenuFullscreen, domain.MenuOnTop, domain.MenuMini, domain.MenuOpenFile, domain.MenuSubtitle,
		domain.MenuCycleSubtitle, domain.MenuOffsetBack, domain.MenuOffsetForward, domain.MenuOffsetReset,
		domain.MenuHelp:
		c.dispatch(string(action))
	case domain.MenuReveal:
		c.dispatch("reveal")
	case domain.MenuCopyPath:
		c.dispatch("copy-path")
	}
}

// setFullscreen 同步自身状态与平台窗口状态。
func (c *Controller) setFullscreen(on bool) {
	c.fullscreen = on
	c.fullscreenOn.Set(on)
	c.prefs.Fullscreen = on
	if c.onFullscreen != nil {
		c.onFullscreen()
	}
	c.bumpActivity()
}

// Fullscreen 返回当前平台全屏状态。
func (c *Controller) Fullscreen() bool { return c.fullscreen }

// Notice 显示一条 3 秒后自动消失的底部提示。
func (c *Controller) Notice(msg string) { c.notice(msg) }

// SetFullscreenState 由 opener 在平台全屏事件里回写，避免与窗口切换形成递归。
func (c *Controller) SetFullscreenState(on bool) {
	c.fullscreen = on
	c.fullscreenOn.Set(on)
	c.prefs.Fullscreen = on
	c.bumpActivity()
}

// ShowMediaInfo 在后台读取当前视频的尺寸/帧率/时长/文件大小，并回主线程展示信息卡片。
func (c *Controller) ShowMediaInfo() {
	if c.Path == "" {
		return
	}
	path := c.Path
	c.infoOn.Set(true)
	c.infoText.Set("正在读取媒体信息…")
	go func() {
		text := mediaInfoText(path)
		apply := func() {
			if !c.disposed {
				c.infoText.Set(text)
			}
		}
		if c.postUpdate != nil {
			c.postUpdate(apply)
		} else {
			apply()
		}
	}()
}

// mediaInfoText 在后台用 MyGo 的 Reader 读取文件元数据（不解码帧）。
func mediaInfoText(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return "无法读取文件信息：" + err.Error()
	}
	r, err := videoreader.NewReader(path, videoreader.ReaderOptions{})
	if err != nil {
		return "无法读取媒体信息：" + err.Error()
	}
	defer r.Close()
	w, h := r.Size()
	var lines []string
	if w > 0 && h > 0 {
		lines = append(lines, fmt.Sprintf("分辨率    %d × %d", w, h))
	}
	if fps := r.FrameRate(); fps > 0 {
		lines = append(lines, fmt.Sprintf("帧率      %.2f fps", fps))
	}
	if dur := r.Duration(); dur > 0 {
		lines = append(lines, fmt.Sprintf("时长      %s", domain.Clock(dur.Seconds())))
	}
	lines = append(lines, fmt.Sprintf("文件大小  %s", domain.FormatBytes(st.Size())))
	lines = append(lines, fmt.Sprintf("路径      %s", path))
	return strings.Join(lines, "\n")
}

// SetPostUpdate 注入把后台回调送回主线程并请求重绘的窗口更新函数。
func (c *Controller) SetPostUpdate(fn func(func())) { c.postUpdate = fn }

// VideoSize 返回当前视频的显示尺寸（宽, 高），未知时返回 0,0。
func (c *Controller) VideoSize() (int, int) {
	if c.videoSize[0] > 0 && c.videoSize[1] > 0 {
		return c.videoSize[0], c.videoSize[1]
	}
	if c.Player == nil {
		return 0, 0
	}
	return c.Player.Size()
}

// SetVideoSize 由 opener 探测写入视频尺寸，供首开几何与信息卡使用。
func (c *Controller) SetVideoSize(w, h int) { c.videoSize = [2]int{w, h} }

// SetVideoInfo 写入视频尺寸、帧率与时长，供逐帧步进及拖动时长兜底使用。
func (c *Controller) SetVideoInfo(w, h int, fps float64, dur time.Duration) {
	c.videoSize = [2]int{w, h}
	c.fps = fps
	c.probedDur = dur
}

// durationSeconds 优先用播放器的时长；播放器尚未报告时长（刚开窗或解码中）时
// 退回文件头探测值，避免拖动进度条算出 0 而像没反应。
func (c *Controller) durationSeconds() float64 {
	if c.Player != nil {
		if d := c.Player.Duration().Seconds(); d > 0 {
			return d
		}
	}
	return c.probedDur.Seconds()
}

// ProbeVideoInfo 只读视频流信息拿 upright 尺寸、帧率与时长（不解码帧），失败返回零值交由兜底。
func ProbeVideoInfo(path string) (int, int, float64, time.Duration) {
	r, err := videoreader.NewReader(path, videoreader.ReaderOptions{})
	if err != nil {
		return 0, 0, 0, 0
	}
	defer r.Close()
	w, h := r.Size()
	return w, h, r.FrameRate(), r.Duration()
}

// SwitchPath 在当前窗口内换片：关闭旧播放器、绑定新播放器并重置播放/字幕/书签/列表状态。
// 只在主线程调用；失败时保留旧播放器继续播放，不打断当前画面。
func (c *Controller) SwitchPath(path string) error {
	if c.disposed {
		return nil
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	if samePlaybackPath(abs, c.Path) {
		c.notice("正在播放中：" + filepath.Base(abs))
		c.bumpActivity()
		return nil
	}
	if domain.IsEncryptedMedia(abs) {
		c.notice("视频经过加密保护，无法播放")
		return domain.ErrEncryptedMedia
	}
	player, err := videoreader.Open(abs)
	if err != nil {
		c.notice("无法打开视频：" + err.Error())
		return err
	}
	old := c.Player
	c.Path = abs
	c.Player = player
	w, h, fps, dur := ProbeVideoInfo(abs)
	c.SetVideoInfo(w, h, fps, dur)
	c.keyframes.reset()
	go c.keyframes.build(abs, c.previewStop)

	dir := filepath.Dir(abs)
	c.siblings = domain.SiblingsCustom(dir, c.prefs.OrderFor(dir), c.prefs.PlaylistSort)
	c.titleLbl.Set(filepath.Base(abs))
	if c.setTitle != nil {
		c.setTitle("VLite · " + filepath.Base(abs))
	}
	// 延续当前窗口的音量/静音/循环设置；倍速在首帧就绪后再下发，避免速率竞态。
	player.SetVolume(c.volume)
	player.SetMuted(c.muted)
	player.SetLoop(c.loop)
	c.rateApplied = c.speed.Value() == 1
	c.rateRecovered = false
	c.ab = domain.NewABLoop()
	c.abOn.Set(false)
	c.seeking = false
	c.seekTarget = 0
	c.endedHandled = false
	c.errReported = false
	c.posLbl.Set("0:00 / 0:00")
	c.seekFill.Set(0)
	c.seekKnob.Set(0)
	c.hoverLabel.Set("")
	c.hudOn.Set(false)
	c.subtitleCues = nil
	c.subtitlePath = ""
	c.embeddedTrackIndex = -1
	c.embeddedTrackPath = ""
	c.embeddedTracks = nil
	c.subtitleOn.Set(false)
	c.subtitleText.Set("")
	if subs := domain.FindSubtitles(abs); len(subs) > 0 {
		c.SetSubtitleCandidates(subs)
		if c.prefs.AutoSubtitle {
			c.LoadSubtitle(subs[0])
		}
	} else {
		c.SetSubtitleCandidates(nil)
	}
	c.bookmarks = c.prefs.BookmarksFor(abs)
	c.bumpBookmarkVer()
	c.syncBookmarkRatios(dur.Seconds())
	// 续播：与首次开窗一致的 10s / 95% / 30 天条件。
	if at, ok := c.prefs.Resume(abs, uint64(time.Now().Unix())); ok && at > 0 && at == at {
		seek := time.Duration(at * float64(time.Second))
		if seek > 0 && (dur <= 0 || seek < dur) {
			player.Seek(seek)
			c.notice("已从上次位置继续")
		}
	}
	// 通知 ui.Video 与播放列表条目重建：前者绑定新播放器，后者刷新当前高亮。
	// 旧播放器在视图 detach 之后再关闭，避免仍被 ui.Video 引用时提前停引擎。
	c.playerVer.Update(func(v int) int { return v + 1 })
	c.playlistVer.Update(func(v int) int { return v + 1 })
	if old != nil {
		old.Close()
	}
	if c.pendingSwitchNotice != "" {
		c.notice(c.pendingSwitchNotice)
		c.pendingSwitchNotice = ""
	}
	if c.noteOpened != nil {
		c.noteOpened(abs)
	}
	return nil
}

func (c *Controller) nextFile(step int, wrap bool) {
	next := domain.Neighbor(c.siblings, c.Path, step, wrap)
	if next == "" || next == c.Path {
		if step < 0 {
			c.notice("已经是第一个视频")
		} else {
			c.notice("已经是最后一个视频")
		}
		return
	}
	if c.onOpenPath != nil {
		c.onOpenPath(next)
	}
}

// openFileDialog 打开视频选择器，并校验返回的确实是本工具支持的视频路径。
// 部分系统文件对话框在 OnlyRead/虚拟项等情况下可能返回非视频路径，直接交给 opener
// 会以错误路径开窗；这里由 domain.IsVideo 兜底，且传入当前目录作为默认位置。
func (c *Controller) openFileDialog() {
	opts := mygo.OpenDialogOptions{
		Title:   "打开视频",
		Filters: []mygo.FileFilter{{Name: "视频", Extensions: domain.VideoExtensions}},
	}
	if c.Path != "" {
		opts.DefaultPath = filepath.Dir(c.Path)
	}
	paths, err := mygo.Dialog.Open(opts)
	if err != nil || len(paths) == 0 {
		return
	}
	for _, p := range paths {
		if !domain.IsVideo(p) {
			continue
		}
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		if c.onOpenPath != nil {
			c.onOpenPath(p)
		}
		return
	}
	c.notice("所选文件不是支持的视频")
}

// subtitleFontSize 把 1/2/3 档映射为字幕字号（DIP）。
func subtitleFontSize(size int) float64 {
	switch size {
	case 1:
		return 18
	case 3:
		return 28
	default:
		return 22
	}
}

// LoadSubtitle 解析并启用外挂字幕；文件损坏或没有有效条目时给可见提示。
func (c *Controller) LoadSubtitle(path string) {
	cues, err := domain.LoadSubtitle(path)
	if err != nil {
		c.notice("无法读取字幕：" + err.Error())
		return
	}
	if len(cues) == 0 {
		c.notice("字幕文件里没有可用字幕")
		return
	}
	c.subtitleCues = cues
	c.subtitlePath = path
	c.embeddedTrackIndex = -1
	c.subtitleOn.Set(true)
	c.subtitleText.Set("")
	c.syncSubtitle()
	c.notice("已加载字幕：" + filepath.Base(path))
}

// RefreshEmbeddedSubtitleTracks 从当前视频容器（MKV / MP4）提取内嵌字幕轨，按路径缓存。
func (c *Controller) RefreshEmbeddedSubtitleTracks() {
	if c.Path == "" {
		c.embeddedTracks = nil
		c.embeddedTrackPath = ""
		return
	}
	if c.embeddedTrackPath == c.Path {
		return
	}
	c.embeddedTrackPath = c.Path
	c.embeddedTracks = domain.ExtractEmbeddedSubtitles(c.Path)
}

// LoadEmbeddedSubtitle 把容器里的内嵌字幕轨接入同一套富文本渲染与截图烧录链路。
func (c *Controller) LoadEmbeddedSubtitle(index int) {
	c.RefreshEmbeddedSubtitleTracks()
	if index < 0 || index >= len(c.embeddedTracks) {
		return
	}
	tr := c.embeddedTracks[index]
	c.subtitleCues = tr.Cues
	c.subtitlePath = ""
	c.embeddedTrackIndex = index
	c.subtitleOn.Set(true)
	c.subtitleText.Set("")
	c.subtitleSpans = nil
	c.subtitleAppearance = domain.SubtitleAppearance{}
	c.subtitleVer.Update(func(v int) int { return v + 1 })
	c.syncSubtitle()
	c.notice("已加载" + tr.Label())
}

// toggleSubtitle 开关当前字幕；未加载时引导用户按 S 选择字幕文件。
func (c *Controller) toggleSubtitle() {
	if len(c.subtitleCues) == 0 {
		c.notice("未加载字幕，按 S 选择 .srt / .ass 文件")
		return
	}
	on := !c.subtitleOn.Get()
	c.subtitleOn.Set(on)
	if on {
		c.syncSubtitle()
	}
	c.notice(map[bool]string{true: "已显示字幕", false: "已隐藏字幕"}[on])
}

// setSubtitleSize 切换字号并记入视频私有偏好。
func (c *Controller) setSubtitleSize(size int) {
	if size < 1 || size > 3 {
		size = 2
	}
	c.subtitleSize = size
	c.prefs.SubtitleSize = size
	c.subtitleFont.Set(subtitleFontSize(size))
	c.notice("字幕字号：" + []string{"", "小", "中", "大"}[size])
}

// setSubtitleStyle 切换字幕样式预设并持久化。
func (c *Controller) setSubtitleStyle(style int) {
	c.subtitleStyle = domain.ClampSubtitleStyle(style)
	c.prefs.SubtitleStyle = c.subtitleStyle
	c.subtitleVer.Update(func(v int) int { return v + 1 })
	if c.savePrefs != nil {
		c.savePrefs(c.prefs)
	}
	c.notice("字幕样式：" + domain.SubtitleStyleLabel(c.subtitleStyle))
}

// openSubtitleDialog 打开字幕选择器，校验扩展名后加载。
func (c *Controller) openSubtitleDialog() {
	opts := mygo.OpenDialogOptions{
		Title:   "加载字幕",
		Filters: []mygo.FileFilter{{Name: "字幕", Extensions: []string{"srt", "ass", "ssa"}}},
	}
	if c.Path != "" {
		opts.DefaultPath = filepath.Dir(c.Path)
	}
	paths, err := mygo.Dialog.Open(opts)
	if err != nil || len(paths) == 0 {
		return
	}
	for _, p := range paths {
		if !domain.IsSubtitle(p) {
			continue
		}
		c.LoadSubtitle(p)
		return
	}
	c.notice("所选文件不是支持的字幕（.srt / .ass / .ssa）")
}

func (c *Controller) close() {
	if c.onClose != nil {
		c.onClose()
	}
}

func (c *Controller) registerShortcuts() {
	for _, def := range domain.Shortcuts {
		action := def.Action
		for _, chord := range domain.SplitKeys(c.Keys.KeysWith(action)) {
			mods, key, ok := chordToKeys(chord)
			if !ok {
				continue
			}
			ui.Shortcut(mods, key, func() { c.dispatch(action) })
		}
	}
}

func chordToKeys(chord string) (ui.Modifiers, ui.Key, bool) {
	chord = strings.ToLower(strings.TrimSpace(chord))
	if chord == "+" {
		return ui.Shift, ui.KeyEqual, true
	}
	if chord == "?" {
		return ui.Shift, ui.KeySlash, true
	}
	// MyGo 的 ParseKeyShortcut 不认识字符 '<' / '>'，按 Shift+逗号 / Shift+句号映射。
	if chord == "<" {
		return ui.Shift, ui.KeyComma, true
	}
	if chord == ">" {
		return ui.Shift, ui.KeyPeriod, true
	}
	// MyGo 的 ParseKeyShortcut 不认识字面 "[", "]"，按 KeyBracketLeft/Right 映射。
	if chord == "[" {
		return 0, ui.KeyBracketLeft, true
	}
	if chord == "]" {
		return 0, ui.KeyBracketRight, true
	}
	ks, err := ui.ParseKeyShortcut(chord)
	if err != nil || ks.IsZero() {
		return 0, ui.KeyUnknown, false
	}
	return ks.Mods, ks.Key, true
}
