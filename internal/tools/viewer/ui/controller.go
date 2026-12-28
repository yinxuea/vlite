// Package viewer 的控制器：把纯逻辑（集合导航 / 快捷键 / 幻灯片 / 菜单 / 信息面板 /
// 缩略图条 / 导航图 / 取色 / 旋转）接到 MyGo 视图上，功能对齐 Rust tool-viewer。
package viewerui

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/fluent"
	"github.com/yinxuea/vlite-go/internal/platform"
	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
	"github.com/yinxuea/vlite-go/internal/ui/toast"
)

// Controller 是查看器窗口的完整状态：显示（AppState）+ 文件集合 + 动作。
type Controller struct {
	*AppState

	Path          string
	Coll          domain.Collection
	Keys          domain.KeyMap
	Slide         domain.SlideState
	lastColor     string
	wrapNav       bool
	ctrlWheelZoom bool
	slideStop     chan struct{}
	anim          *Animation // 当前动图播放句柄，换图/旋转/关窗时停掉

	prefs     domain.ViewerPrefs
	savePrefs func(domain.ViewerPrefs)
	disposed  bool   // 窗口已关闭：后台回调据此跳过解码，避免重新分配像素
	loadGen   uint64 // 解码代数：快速翻页时只让最后一次请求落地，防止旧图后到覆盖新图

	// 放大高清区域块：按视口 ROI 重解，世代守卫只让最新请求落地。
	// tileStatic/tileExifOK 区分可 ROI 的静态图（EXIF 方向 1）与只能整图拉伸的图。
	tileGen             uint64
	tilePending         bool
	tileLoadedPath      string // 已装配像素的图片路径：异步换图期间不按新路径解 ROI
	tilePath            string
	tileRegion          domain.Region
	tileDensity         float64
	tileInflightPath    string
	tileInflightRegion  domain.Region
	tileInflightDensity float64
	tileStatic          bool
	tileExifOK          bool
	tileDelay           time.Duration
	decodeTile          func(path string, region domain.Region, outW, outH int) (*domain.RGBAStore, error)

	// 邻居预取：翻页前先解一张低清整图预览，LoadPaged 时立刻占位，
	// 完整底图解码完成后再替换；缓存只保留当前附近 ±2 张。
	// previewPending 标记正在占位的低清预览路径：完整底图装配前不排 ROI 解码，
	// 避免为会被 LoadDecoded 作废的预览白跑一次 WIC 区域解码。
	previewGen     uint64
	previewPending string
	previews       map[string]*domain.RGBAStore
	previewLoading map[string]bool

	// 宿主回调：打开图片后的副作用（记最近文件）、全屏、关闭窗口。可为 nil。
	onOpened     func(string)
	onFullscreen func(bool)
	onClose      func()
	// postUpdate 把后台线程的结果送回主线程并唤醒窗口重绘，由 opener 注入 win.Update。
	// 注意：mygo.RunOnMain 只在主线程执行回调，不会请求新帧——解码完成后画面不会刷新，
	// 必须走 Window.Update（它执行完 fn 会 contentChanged 请求新帧）。未注入时退回直接执行。
	postUpdate func(func())

	// 面板与窗口状态信号。
	InfoOn        *ui.Signal[bool]
	HistOn        *ui.Signal[bool]
	HistMode      *ui.Signal[int] // 0=RGB 三通道叠加，1=亮度
	Hist          *ui.Signal[domain.Histogram]
	PathbarOn     *ui.Signal[bool]
	StripOn       *ui.Signal[bool]
	PickOn        *ui.Signal[bool]
	HelpOn        *ui.Signal[bool]
	FullScreen    *ui.Signal[bool]
	WheelGuide    *ui.Signal[bool]
	RenameOn      *ui.Signal[bool]
	MenuOn        *ui.Signal[bool] // 自定义右键菜单（两列）
	MenuConfirm   *ui.Signal[bool] // 删除确认态
	MenuX         *ui.Signal[float32]
	MenuY         *ui.Signal[float32]
	Loading       *ui.Signal[bool]   // 首图后台解码中：显示轻量加载提示
	CanvasHovered *ui.Signal[bool]   // 鼠标是否在画布内：驱动左右翻页箭头显隐
	LoadErr       *ui.Signal[string] // 当前图片无法显示的原因（空表示正常）

	// 文本信号。
	FileLbl    *ui.Signal[string]
	PosLbl     *ui.Signal[string]
	InfoLbl    *ui.Signal[string]
	SlideLbl   *ui.Signal[string]
	NoticeLbl  *ui.Signal[string] // 底栏状态文本（兼容既有契约）；浮层通知见 Toasts
	Toasts     *toast.Stack       // 本窗口的多条通知栈
	pathLbl    *ui.Signal[string]
	PickHex    *ui.Signal[string]
	PickCoord  *ui.Signal[string] // 当前取色点的源坐标（"X:123 Y:456"，无取色时 "—"）
	PickRGB    *ui.Signal[string]
	PickHSL    *ui.Signal[string]
	PickCMYK   *ui.Signal[string]
	HasPick    *ui.Signal[bool]
	PickTick   *ui.Signal[int]
	PickZoom   *ui.Signal[*ui.Bitmap] // 取色点附近的像素放大预览（放大镜）
	RenameVal  *ui.Signal[string]
	RenameErr  *ui.Signal[string]
	MetaLbl    *ui.Signal[string]
	MetaOK     *ui.Signal[bool]
	MetaStruct *ui.Signal[domain.ImageMeta]

	// 尺寸/布局信号。
	WinW   *ui.Signal[int]
	WinH   *ui.Signal[int]
	StripH *ui.Signal[float64]
	Index  *ui.Signal[int]
	Thumb  *ui.Signal[int]

	// 缩略图条：横向滚动位置与当前图居中状态。
	StripScroll        *ui.ScrollState
	StripHovered       *ui.Signal[bool]
	stripCenteredIndex int
	stripCenteredW     float64
	stripCenteredThumb float64
	stripCenteredStart int // 上次居中时当前窗口的起始下标：窗口滑动后也要重新居中

	// 缓存与内部状态。
	meta         domain.ImageMeta
	metaOK       bool
	picked       domain.Picked
	hasPick      bool
	locked       []domain.Picked
	thumbs       map[string]*ui.Bitmap
	thumbLoading map[string]bool
	thumbFail    map[string]bool
	minimapPath  string

	dragKind     string // "", "pan", "minimap", "strip"
	lastX, lastY float32
	moved        float32
	stripStartY  float32
	stripStartH  float64
	wheelAccum   float32
	renameOld    string
}

// NewController 造控制器。initial/store 通常由 LoadForDisplay 得到；path 可为空（空画布）。
func NewController(initial domain.ViewState, store *domain.RGBAStore, path string, keys domain.KeyMap) *Controller {
	c := &Controller{
		AppState:       NewAppState(initial, store),
		Path:           path,
		Keys:           keys,
		Slide:          domain.NewSlideState(),
		prefs:          domain.DefaultPrefs(),
		wrapNav:        true,
		ctrlWheelZoom:  true,
		InfoOn:         ui.NewSignal(false),
		HistOn:         ui.NewSignal(false),
		HistMode:       ui.NewSignal(0),
		Hist:           ui.NewSignal(domain.Histogram{}),
		PathbarOn:      ui.NewSignal(true),
		StripOn:        ui.NewSignal(true),
		PickOn:         ui.NewSignal(false),
		HelpOn:         ui.NewSignal(false),
		FullScreen:     ui.NewSignal(false),
		WheelGuide:     ui.NewSignal(false),
		RenameOn:       ui.NewSignal(false),
		MenuOn:         ui.NewSignal(false),
		MenuConfirm:    ui.NewSignal(false),
		MenuX:          ui.NewSignal[float32](0),
		MenuY:          ui.NewSignal[float32](0),
		Loading:        ui.NewSignal(false),
		CanvasHovered:  ui.NewSignal(false),
		LoadErr:        ui.NewSignal(""),
		FileLbl:        ui.NewSignal("—"),
		PosLbl:         ui.NewSignal("0 / 0"),
		InfoLbl:        ui.NewSignal(""),
		SlideLbl:       ui.NewSignal(""),
		NoticeLbl:      ui.NewSignal(""),
		Toasts:         toast.New(3),
		pathLbl:        ui.NewSignal("—"),
		PickHex:        ui.NewSignal("—"),
		PickCoord:      ui.NewSignal("—"),
		PickRGB:        ui.NewSignal("—"),
		PickHSL:        ui.NewSignal("—"),
		PickCMYK:       ui.NewSignal("—"),
		HasPick:        ui.NewSignal(false),
		PickTick:       ui.NewSignal(0),
		PickZoom:       ui.NewSignal[*ui.Bitmap](nil),
		RenameVal:      ui.NewSignal(""),
		RenameErr:      ui.NewSignal(""),
		MetaLbl:        ui.NewSignal("无法读取图片信息"),
		MetaOK:         ui.NewSignal(false),
		MetaStruct:     ui.NewSignal(domain.ImageMeta{}),
		WinW:           ui.NewSignal(800),
		WinH:           ui.NewSignal(600),
		StripH:         ui.NewSignal(domain.StripHeightDefault),
		Index:          ui.NewSignal(0),
		Thumb:          ui.NewSignal(0),
		StripScroll:    ui.NewScrollState(),
		StripHovered:   ui.NewSignal(false),
		thumbs:         map[string]*ui.Bitmap{},
		thumbLoading:   map[string]bool{},
		thumbFail:      map[string]bool{},
		previews:       map[string]*domain.RGBAStore{},
		previewLoading: map[string]bool{},
	}
	c.decodeTile = decodeRegionStore
	c.tileDelay = defaultTileDebounce
	c.AppState.onChange = c.afterViewChange
	c.AppState.nowFn = func() time.Time {
		if cur := ui.Current(); cur != nil {
			return cur.Now()
		}
		return time.Now()
	}
	if store != nil {
		c.tileStatic = true
		c.tileExifOK = domain.ExifOrientation(path) <= 1
		c.tileLoadedPath = path
	}
	if path != "" {
		c.Coll = domain.CollectionFromPath(path)
	}
	c.refreshMeta()
	return c
}

// defaultTileDebounce 是缩放/拖动停下后再重解高清块的去抖时间，
// 避免滚轮连续滚动时每个事件都发一次 WIC 解码。
const defaultTileDebounce = 120 * time.Millisecond

// NewControllerForTest 供无窗口测试用，不加载真实文件。
func NewControllerForTest(w, h float64) *Controller {
	return NewController(domain.NewViewState(w, h, 800, 600), nil, "", domain.NewKeyMap(nil))
}

// Dispose 停掉后台 goroutine、清空位图缓存并断开大块图像像素引用。
// 由 opener 在窗口关闭时调用；调用后该 Controller 不再使用。
func (c *Controller) Dispose() {
	c.disposed = true
	c.stopSlide()
	c.stopAnim()
	c.tileGen++
	c.tilePending = false
	c.tileLoadedPath = ""
	c.tilePath = ""
	c.tileRegion = domain.Region{}
	c.tileDensity = 0
	c.tileInflightPath = ""
	c.tileInflightRegion = domain.Region{}
	c.tileInflightDensity = 0
	c.previewGen++
	c.previewPending = ""
	for k := range c.previews {
		delete(c.previews, k)
	}
	c.previews = nil
	c.previewLoading = nil
	for k := range c.thumbs {
		delete(c.thumbs, k)
	}
	c.thumbs = nil
	c.thumbLoading = nil
	c.thumbFail = nil
	c.clearLivePick()
	c.clearLockedPicks() // 换目录：释放旧目录的锁定色历史
	c.AppState.Dispose()
}

// SetCallbacks 注入宿主回调；在开窗前调用。
func (c *Controller) SetCallbacks(onOpened func(string), onFullscreen func(bool), onClose func()) {
	c.onOpened, c.onFullscreen, c.onClose = onOpened, onFullscreen, onClose
}

// SetPostUpdate 注入"回主线程并唤醒重绘"的投递器（opener 传 win.Update）。
func (c *Controller) SetPostUpdate(fn func(func())) { c.postUpdate = fn }

// runOnUI 把 fn 投递到主线程并请求重绘。测试未注入 postUpdate 时直接执行，
// 保证无窗口测试里后台装配仍可断言。
func (c *Controller) runOnUI(fn func()) {
	if c.postUpdate != nil {
		c.postUpdate(fn)
		return
	}
	fn()
}

// SetPrefs 注入持久化偏好与保存回调（宿主在开窗前调用）。
func (c *Controller) SetPrefs(p domain.ViewerPrefs, save func(domain.ViewerPrefs)) {
	p.Sanitize()
	c.prefs = p
	c.savePrefs = save
	c.wrapNav = p.WrapNav
	c.ctrlWheelZoom = p.CtrlWheelZoom
	c.Slide.Interval = p.SlideInterval
	c.Slide.Shuffle = p.SlideShuffle
	c.StripOn.Set(p.Strip)
	c.PathbarOn.Set(p.Pathbar)
	c.StripH.Set(p.StripHeight)
	c.WheelGuide.Set(!p.WheelPrompted)
	if !p.Fit {
		applyActualSize(c, c.State.Peek())
	}
}

// applyActualSize 把当前视图切到 1:1 并居中。开窗占位与解码完成后的装配都要用，
// 否则开了「默认 1:1」的用户会在解码完成后看到画面突然跳回 fit。
func applyActualSize(c *Controller, v domain.ViewState) {
	v.Mode = domain.ZoomScale
	v.Factor = 1
	v.Resolve()
	v.Center()
	c.changed(v)
}

func (c *Controller) persistPrefs() {
	if c.savePrefs != nil {
		c.savePrefs(c.prefs)
	}
}

// SetPath 设置当前文件并从所在目录建立自然序集合（宿主在开窗后补调用）。
func (c *Controller) SetPath(path string) {
	c.Path = path
	if path != "" {
		c.Coll = domain.CollectionFromPath(path)
	}
	c.refreshMeta()
}

// OpenPath 在现有窗口内切换到另一张图片（拖入文件用）：重建自然序集合，
// 后台解码并更新标题与最近文件；失败时保留原状态并给出提示。
// 文件头校验是同步的（只读魔数，很快），像素解码走 LoadPaged 异步，拖入大图不卡 UI。
func (c *Controller) OpenPath(path string) error {
	newColl := domain.CollectionFromPath(path)
	if err := domain.ValidateFile(path); err != nil {
		c.notice(err.Error())
		return err
	}
	// 同步切换轻量状态：文件名 / 页码 / 元信息（只读文件头，很快），
	// 这样拖放后标题与信息面板立即正确；像素解码仍走 LoadPaged 异步，大图不卡 UI。
	// 新图像素还没装配前禁用 ROI：否则会按旧图状态去解新文件的区域。
	dirChanged := !strings.EqualFold(c.Coll.Dir, newColl.Dir)
	c.clearTile()
	if dirChanged {
		// 换目录：回收旧目录的缩略图缓存，避免浏览多个目录时无限累积；同目录翻页保留。
		for k := range c.thumbs {
			delete(c.thumbs, k)
		}
		for k := range c.thumbLoading {
			delete(c.thumbLoading, k)
		}
		for k := range c.thumbFail {
			delete(c.thumbFail, k)
		}
		c.Thumb.Update(func(v int) int { return v + 1 })
		c.clearLivePick()
		c.clearLockedPicks() // 换目录：锁定色历史不跨目录沿用
	}
	c.tileLoadedPath = ""
	c.clearPreviews() // 换目录：旧集合的邻居预览作废
	c.previewPending = ""
	c.Coll = newColl
	c.Path = path
	c.refreshMeta()
	c.LoadPaged(path)
	return nil
}

// handleFileDrop 接收拖入查看器窗口的文件：打开首个可识别的图片。
func (c *Controller) handleFileDrop(files []string) {
	for _, f := range files {
		if domain.IsImage(f) {
			_ = c.OpenPath(f)
			return
		}
	}
	c.notice("拖入的内容里没有图片")
}

// refreshMeta 刷新状态栏、信息面板、缩略图条与导航图缩略图。
func (c *Controller) refreshMeta() {
	if c.Path == "" {
		c.FileLbl.Set("—")
		c.PosLbl.Set("0 / 0")
		c.InfoLbl.Set("")
		c.pathLbl.Set("—")
		c.meta, c.metaOK = domain.ImageMeta{}, false
		c.MetaOK.Set(false)
		c.MetaLbl.Set("无法读取图片信息")
		c.Hist.Set(domain.Histogram{})
		return
	}
	c.FileLbl.Set(filepath.Base(c.Path))
	c.pathLbl.Set(c.Path)
	c.PosLbl.Set(c.Coll.Position())
	c.Index.Set(c.Coll.Index)
	// 元信息报图片的显示尺寸：优先读文件头（含 EXIF 方向校正），与 Rust 一致；
	// 这样拖放后同步刷新时即使像素还没解码完，也能显示真实尺寸而非占位视口尺寸。
	w, h := 0, 0
	if fw, fh, ok := domain.ImageSize(c.Path); ok {
		w, h = fw, fh
	} else if c.rgba != nil {
		w, h = c.rgba.Bounds()
	} else {
		st := c.State.Peek()
		w, h = int(st.ImgW), int(st.ImgH)
	}
	c.meta, c.metaOK = domain.CollectMeta(c.Path, w, h)
	c.MetaOK.Set(c.metaOK)
	c.MetaStruct.Set(c.meta)
	if c.metaOK {
		c.MetaLbl.Set(domain.MetaText(c.meta, true, domain.DensityFull))
	} else {
		c.MetaLbl.Set("无法读取图片信息")
	}
	rows := domain.DetailRows(c.Path, c.meta, c.metaOK, c.Coll.Index, len(c.Coll.Files))
	var b strings.Builder
	for _, r := range rows {
		fmt.Fprintf(&b, "%s：%s\n", r.Label, r.Value)
	}
	c.InfoLbl.Set(strings.TrimRight(b.String(), "\n"))
	c.ensureMinimap()
}

// Load 解码并原地替换位图与几何：同一窗口内翻页不新开窗口。
// 同步版本供无窗口测试与非开窗路径使用；开窗首图用 LoadAsync 不阻塞界面。
func (c *Controller) Load(path string) error {
	if c.disposed {
		return nil
	}
	c.Loading.Set(false)
	c.nextLoadGen() // 使尚未落地的异步解码失效，避免旧图后到覆盖这次加载
	if err := domain.ValidateFile(path); err != nil {
		c.showDecodeError(path, err)
		return err
	}
	st := c.State.Peek()
	loaded, err := LoadForDisplayWithScale(path, st.ViewW, st.ViewH, st.ScaleFactor)
	if err != nil {
		c.showDecodeError(path, err)
		return errors.New(DecodeErrorText(err))
	}
	c.LoadDecoded(path, loaded)
	return nil
}

// showDecodeError 是加载/解码失败的统一收尾（对齐 Rust viewer.rs 的 load_error /
// commit_ready_image 与 canvas.rs::error_panel）：释放旧图的大块像素、高清块、
// 预览与取色，把视图复位为占位状态并写错误原因；画布只显示错误面板，不再画旧图。
func (c *Controller) showDecodeError(path string, err error) {
	reason := DecodeErrorText(err)
	if reason == "" {
		reason = "图片加载失败"
	}
	c.Loading.Set(false)
	c.stopAnim()
	c.clearTile()
	c.tileLoadedPath = ""
	c.tileStatic = false
	c.tileExifOK = false
	c.previewPending = ""
	c.clearPreviews() // 旧预览缓存作废，避免错误面板上残留旧图信息
	c.Path = path
	c.turn = domain.TurnNone
	c.AppState.SetStore(nil) // 释放旧图位图/像素，画布不再画旧图
	c.AppState.minimap = nil
	c.minimapPath = ""
	c.clearLivePick()
	c.clearLockedPicks()
	st := c.State.Peek()
	vw, vh := st.ViewW, st.ViewH
	c.changed(domain.NewViewState(vw, vh, vw, vh)) // 复位缩放/偏移，撤销旧导航图几何
	c.refreshMeta()
	c.AppState.minimap = nil
	c.minimapPath = ""
	c.LoadErr.Set(reason)
	c.notice(reason)
}

// LoadAsync 在后台解码并回主线程装配。开窗时先显示占位视图，
// 解码完成后图像「淡入」到已经存在的窗口，而不是让用户干等。
func (c *Controller) LoadAsync(path string) {
	if c.disposed {
		return
	}
	st := c.State.Peek()
	viewW, viewH, sf := st.ViewW, st.ViewH, st.ScaleFactor
	gen := c.nextLoadGen()
	c.Loading.Set(true)
	go func() {
		loaded, err := LoadForDisplayWithScale(path, viewW, viewH, sf)
		c.runOnUI(func() {
			if c.disposed || gen != c.loadGen {
				return // 窗口已关闭，或已有更新的加载请求，丢弃这次结果
			}
			c.Loading.Set(false)
			if err != nil {
				c.showDecodeError(path, err)
				return
			}
			c.LoadDecoded(path, loaded)
		})
	}()
}

// LoadPaged 在后台解码换图：翻页 / 跳张 / 幻灯片都走这里。
// 与开窗首图不同，换图时保留当前位图直到新图解码完成，避免闪空白；
// 文件名、页码、缩略图高亮这些轻量信息立即更新，界面不再被解码卡住。
func (c *Controller) LoadPaged(path string) {
	if c.disposed {
		return
	}
	c.stopAnim() // 换图时立刻停掉上一张的动图，避免解码期间继续播旧帧
	st := c.State.Peek()
	viewW, viewH, sf := st.ViewW, st.ViewH, st.ScaleFactor
	gen := c.nextLoadGen()

	// 轻量信息不等解码：文件名 / 页码 / 地址 / 缩略图高亮立刻跟上按键。
	c.Path = path
	c.pathLbl.Set(path)
	c.FileLbl.Set(filepath.Base(path))
	c.PosLbl.Set(c.Coll.Position())
	c.Index.Set(c.Coll.Index)
	c.notice("")

	// 预取命中：先显示低清预览把画面接上，完整底图仍在后台解码，
	// 完成后 LoadDecoded 替换；未命中时保持旧图直到完整底图就绪（原有行为）。
	if store := c.takePreview(path); store != nil {
		c.showPreview(path, store)
	}

	go func() {
		// 若排队期间用户又翻了页，连解码都不用做，省掉无谓的 WIC 开销。
		if gen != c.loadGen {
			return
		}
		loaded, err := LoadForDisplayWithScale(path, viewW, viewH, sf)
		c.runOnUI(func() {
			if c.disposed || gen != c.loadGen {
				return // 已关窗，或用户又翻了页，丢弃这次结果
			}
			if err != nil {
				c.showDecodeError(path, err)
				return
			}
			c.LoadDecoded(path, loaded)
		})
	}()
}

// nextLoadGen 递增解码代数，返回本次请求的代号。快速翻页时旧请求的结果会被丢弃。
func (c *Controller) nextLoadGen() uint64 {
	c.loadGen++
	return c.loadGen
}

// LoadDecoded 把一次解码结果装配到控制器：替换位图/几何、刷新元信息与最近文件。
// 必须在主线程调用（Bitmap 与 Signal 都由 UI 线程持有）。
func (c *Controller) LoadDecoded(path string, loaded DecodedView) {
	c.previewPending = ""
	c.Loading.Set(false)
	c.LoadErr.Set("")
	c.stopAnim()
	c.Path = path
	c.clearTile()
	c.tileLoadedPath = path
	c.tileStatic = true
	c.tileExifOK = domain.ExifOrientation(path) <= 1
	c.AppState.SetStore(loaded.Store)
	c.Hist.Set(domain.ComputeHistogram(loaded.Store, 0))
	c.turn = domain.TurnNone
	// 用真实画布尺寸重新摆位：开窗解码可能在首帧布局前完成（loaded.State 里的
	// ViewW/ViewH 是窗口占位尺寸而非画布视口），直接采用会让小图偏离画布中心。
	v := c.State.Peek()
	v.ImgW, v.ImgH = loaded.State.ImgW, loaded.State.ImgH
	// ScaleFactor 以控制器当前（UI 实时）的 DPI 为准：后台解码期间用户可能跨屏，
	// 不能回退到解码启动时捕获的 loaded.State.ScaleFactor。
	if !c.prefs.Fit {
		applyActualSize(c, v)
	} else {
		v.Fit()
		c.changed(v)
	}
	c.clearLivePick() // 换图只清当前悬停态，锁定色历史留给用户跨图对比
	c.refreshMeta()
	if c.onOpened != nil {
		c.onOpened(path)
	}
	// GIF / WebP 动图：WIC 只解首帧，动图帧交给逐帧解码器装配。
	// 帧输出按当前视口与 DPI 收敛（不放大），减少每帧像素与 Bitmap 上传开销；
	// ReduceMotion 由窗口上下文读取，无窗口上下文时按 false 处理。
	animOpts := animationOptionsForCurrentView(path, c.State.Peek())
	c.anim = StartAnimationWithOptions(path, c.runOnUI, func(store *domain.RGBAStore, w, h int) {
		if c.disposed {
			return
		}
		c.AppState.SetFrame(store)
		c.clearLivePick() // 动图换帧保留锁定色历史
	}, animOpts)
	if c.anim != nil {
		// 动图帧是整图装配，放大时由 GPU 拉伸；取消 changed() 期间排队的静态区域解码。
		c.tileStatic = false
		c.clearTile()
	}
	c.prunePreviews()
	c.prefetchNeighbors()
}

// afterViewChange 由 AppState.changed 触发：缩放/平移/视口变化后决定是否重解高清块。
func (c *Controller) afterViewChange(v domain.ViewState) {
	if c.disposed || c.zoomAnim != nil && c.zoomAnim.Active() {
		return // 缩放过渡期间不排高清块解码（对齐 Rust decode_due）
	}
	if c.dragKind == "pan" || c.dragKind == "minimap" {
		return // 拖动/导航图平移期间不排 ROI，松手后补一次；不清已有块，画面继续用已解码块/底图兜底
	}
	if !c.tileNeeded(v) {
		c.clearTile()
		return
	}
	want, _, _, density := domain.NeededRegion(v, int(v.ImgW), int(v.ImgH))
	if want.Empty() || density <= 0 {
		c.clearTile()
		return
	}
	if c.tilePath == c.Path && domain.RegionCovers(c.tileRegion, c.tileDensity, want, density) {
		return
	}
	if c.tileInflightPath == c.Path && domain.RegionCovers(c.tileInflightRegion, c.tileInflightDensity, want, density) {
		return
	}
	c.scheduleTile(c.Path)
}

// tileNeeded 判断当前视图是否值得按区域重解：整图底图密度不够、静态图、
// EXIF 方向 1（方向旋转后 ROI 坐标对不上）、未手动旋转、未在播动图。
func (c *Controller) tileNeeded(v domain.ViewState) bool {
	if c.previewPending != "" {
		return false // 低清预览占位期间不排 ROI，完整底图装配后再按真实视口补
	}
	if c.Path == "" || c.tileLoadedPath != c.Path || !c.tileStatic || !c.tileExifOK || c.anim != nil || c.AppState.turn != domain.TurnNone {
		return false
	}
	base := c.AppState.baseStore
	if base == nil {
		return false
	}
	bw, bh := base.Bounds()
	if bw <= 0 || bh <= 0 || v.ImgW <= 0 || v.ImgH <= 0 {
		return false
	}
	_, _, _, density := domain.NeededRegion(v, int(v.ImgW), int(v.ImgH))
	if density <= 0 {
		return false
	}
	baseDensity := math.Min(float64(bw)/v.ImgW, float64(bh)/v.ImgH)
	// 底图已经够清晰（例如小图或适应窗口的 2× 解码）就不再重解。
	return density > baseDensity*1.01
}

// scheduleTile 去抖后发起区域解码；每次调度递增 tileGen，旧请求的结果会被丢弃。
func (c *Controller) scheduleTile(path string) {
	c.tileGen++
	gen := c.tileGen
	c.tilePending = true
	delay := c.tileDelay
	if delay <= 0 {
		delay = defaultTileDebounce
	}
	go func() {
		time.Sleep(delay)
		c.runOnUI(func() { c.beginTileDecode(gen, path) })
	}()
}

// beginTileDecode 在主线程确认视图仍然有效并启动后台区域解码。
func (c *Controller) beginTileDecode(gen uint64, path string) {
	if c.disposed || gen != c.tileGen || c.Path != path || c.tileLoadedPath != path || !c.tileStatic {
		return
	}
	c.tilePending = false
	v := c.State.Peek()
	if !c.tileNeeded(v) {
		c.clearTile()
		return
	}
	want, outW, outH, density := domain.NeededRegion(v, int(v.ImgW), int(v.ImgH))
	if want.Empty() || outW < 1 || outH < 1 || density <= 0 {
		return
	}
	if c.tilePath == path && domain.RegionCovers(c.tileRegion, c.tileDensity, want, density) {
		return
	}
	if c.tileInflightPath == path && domain.RegionCovers(c.tileInflightRegion, c.tileInflightDensity, want, density) {
		return
	}
	c.tileInflightPath = path
	c.tileInflightRegion = want
	c.tileInflightDensity = density
	decode := c.decodeTile
	if decode == nil {
		decode = decodeRegionStore
	}
	go func() {
		store, err := decode(path, want, outW, outH)
		c.runOnUI(func() { c.finishTileDecode(gen, path, want, density, store, err) })
	}()
}

// finishTileDecode 在主线程装配高清区域块；过期请求、失败或已换图都丢弃，
// 失败时继续用整图底图拉伸，不打断观看。
func (c *Controller) finishTileDecode(gen uint64, path string, region domain.Region, density float64, store *domain.RGBAStore, err error) {
	if c.disposed || gen != c.tileGen || c.Path != path || !c.tileStatic {
		return
	}
	c.tileInflightPath = ""
	c.tileInflightRegion = domain.Region{}
	c.tileInflightDensity = 0
	if err != nil || store == nil {
		return
	}
	if w, h := store.Bounds(); w <= 0 || h <= 0 {
		return
	}
	c.tilePath = path
	c.tileRegion = region
	c.tileDensity = density
	c.AppState.SetTile(store, region)
}

// clearTile 取消排队/在途的区域解码并释放已有高清块。
func (c *Controller) clearTile() {
	c.tileGen++
	c.tilePending = false
	c.tilePath = ""
	c.tileRegion = domain.Region{}
	c.tileDensity = 0
	c.tileInflightPath = ""
	c.tileInflightRegion = domain.Region{}
	c.tileInflightDensity = 0
	c.AppState.ClearTile()
}

// showPreview 把预取到的低清整图立刻装配到窗口：翻页时不用等完整底图解码，
// 完整解码完成后 LoadDecoded 再替换；期间缩放/取色仍按真实源尺寸工作。
func (c *Controller) showPreview(path string, store *domain.RGBAStore) {
	if store == nil {
		return
	}
	v := c.State.Peek()
	st := previewViewState(path, store, v.ViewW, v.ViewH)
	st.ScaleFactor = v.ScaleFactor
	st.Resolve()
	if st.ImgW <= 0 || st.ImgH <= 0 {
		st.Center()
	}
	c.LoadErr.Set("")
	c.stopAnim()
	c.clearTile()
	c.Path = path
	c.previewPending = path
	c.tileLoadedPath = path
	c.tileStatic = true
	c.tileExifOK = domain.ExifOrientation(path) <= 1
	c.AppState.SetStore(store)
	c.turn = domain.TurnNone
	if !c.prefs.Fit {
		applyActualSize(c, st)
	} else {
		c.changed(st)
	}
	c.clearLivePick() // 预览占位只清当前悬停态，锁定色历史留给用户跨图对比
	c.refreshMeta()
	c.prefetchNeighbors()
}

// prefetchNeighbors 为前后各一张邻居解低清整图预览（上限 PreviewEdge），
// 用户按方向键翻页时能立刻出画面；失败静默跳过，不影响当前图。
func (c *Controller) prefetchNeighbors() {
	if c.disposed || c.Path == "" || len(c.Coll.Files) < 2 || c.previews == nil || c.previewLoading == nil {
		return
	}
	v := c.State.Peek()
	type previewTarget struct {
		path string
		edge uint32
	}
	var targets []previewTarget
	for _, offset := range []int{1, -1} {
		idx := c.Coll.Index + offset
		if idx < 0 || idx >= len(c.Coll.Files) {
			continue
		}
		path := c.Coll.Files[idx]
		if path == "" || path == c.Path {
			continue
		}
		if _, ok := c.previews[path]; ok {
			continue
		}
		if c.previewLoading[path] {
			continue
		}
		var edge uint32
		if w, h, ok := domain.ImageSize(path); ok && w > 0 && h > 0 {
			edge = domain.PreviewEdgeFor(v.ViewW, v.ViewH, v.ScaleFactor, w, h)
		} else {
			edge = domain.PreviewEdge
		}
		c.previewLoading[path] = true
		targets = append(targets, previewTarget{path: path, edge: edge})
	}
	if len(targets) == 0 {
		return
	}
	gen := c.previewGen
	go func() {
		type previewResult struct {
			path  string
			store *domain.RGBAStore
			ok    bool
		}
		results := make([]previewResult, 0, len(targets))
		for _, t := range targets {
			store, err := loadPreviewStore(t.path, t.edge)
			results = append(results, previewResult{path: t.path, store: store, ok: err == nil && store != nil})
		}
		c.runOnUI(func() {
			if c.disposed || gen != c.previewGen || c.previews == nil || c.previewLoading == nil {
				return
			}
			for _, r := range results {
				delete(c.previewLoading, r.path)
				if r.ok {
					c.previews[r.path] = r.store
				}
			}
			c.prunePreviews()
		})
	}()
}

// prunePreviews 只保留当前前后两张的预览缓存，避免浏览大目录时每张 1MB 地累积。
func (c *Controller) prunePreviews() {
	if c.previews == nil || len(c.previews) == 0 {
		return
	}
	start := c.Coll.Index - 2
	if start < 0 {
		start = 0
	}
	end := c.Coll.Index + 3
	if end > len(c.Coll.Files) {
		end = len(c.Coll.Files)
	}
	keep := make(map[string]bool, end-start)
	for i := start; i < end; i++ {
		keep[c.Coll.Files[i]] = true
	}
	for path := range c.previews {
		if !keep[path] {
			delete(c.previews, path)
		}
	}
}

// takePreview 取走并删除某张图的预取预览（Used once，避免重复占内存）。
func (c *Controller) takePreview(path string) *domain.RGBAStore {
	if c.previews == nil {
		return nil
	}
	store, ok := c.previews[path]
	if !ok {
		return nil
	}
	delete(c.previews, path)
	return store
}

// clearPreviews 作废所有预取结果（换目录/关闭窗口），在途解码回主线程后会被丢弃。
func (c *Controller) clearPreviews() {
	c.previewGen++
	for k := range c.previews {
		delete(c.previews, k)
	}
	c.previews = map[string]*domain.RGBAStore{}
	c.previewLoading = map[string]bool{}
}

// stopAnim 停掉当前动图播放，换图/旋转/关窗时调用。
func (c *Controller) stopAnim() {
	if c.anim != nil {
		c.anim.Stop()
		c.anim = nil
	}
}

// ensureMinimap 为当前图准备导航图缩略图。直接从已解码的主图像素缩放，
// 不再对同一文件跑第二次 WIC 解码——这是开窗「人性化/速度」的关键一点。
func (c *Controller) ensureMinimap() {
	if c.Path == "" {
		c.AppState.minimap = nil
		c.minimapPath = ""
		return
	}
	if c.minimapPath == c.Path && c.AppState.minimap != nil {
		return
	}
	c.minimapPath = c.Path
	c.AppState.minimap = ThumbFromStore(c.AppState.rgba, domain.MinimapThumb)
	if c.AppState.canvas.Valid() {
		c.AppState.canvas.Repaint()
	}
}

// Step 按 delta 翻页；循环与否取 wrapNav。
func (c *Controller) Step(delta int) {
	if len(c.Coll.Files) < 2 {
		return
	}
	if !c.Coll.Move(delta, c.wrapNav) {
		return
	}
	c.LoadPaged(c.Coll.Current())
}

// First / Last 跳到首末张。
func (c *Controller) First() {
	if c.Coll.First() {
		c.LoadPaged(c.Coll.Current())
	}
}
func (c *Controller) Last() {
	if c.Coll.Last() {
		c.LoadPaged(c.Coll.Current())
	}
}

// gotoIndex 跳到绝对下标。
func (c *Controller) gotoIndex(index int) {
	if index < 0 || index >= len(c.Coll.Files) || index == c.Coll.Index {
		return
	}
	c.Coll.Index = index
	c.LoadPaged(c.Coll.Current())
}

// dispatch 是快捷键与菜单共用的动作分发入口。
func (c *Controller) dispatch(action string) {
	switch domain.Action(action) {
	case domain.ActClose:
		c.stopSlide()
		if c.onClose != nil {
			c.onClose()
		}
	case domain.ActEscape:
		c.handleEscape()
	case domain.ActPrev:
		c.Step(-1)
	case domain.ActNext:
		c.Step(1)
	case domain.ActFirst:
		c.First()
	case domain.ActLast:
		c.Last()
	case domain.ActToggleFit:
		c.toggleFit()
	case domain.ActFitWindow:
		c.AppState.fit()
	case domain.ActActual:
		c.actualSize()
	case domain.ActFitWidth:
		c.fitWidth()
	case domain.ActZoomIn:
		c.zoomAtCenter(1.25)
	case domain.ActZoomOut:
		c.zoomAtCenter(0.8)
	case domain.ActSlideshow:
		c.toggleSlide()
	case domain.ActInfo:
		c.InfoOn.Update(func(b bool) bool { return !b })
	case domain.ActHistogram:
		c.HistOn.Update(func(b bool) bool { return !b })
	case "histogram-mode":
		c.HistMode.Update(func(v int) int { return (v + 1) % 2 })
	case domain.ActStrip:
		c.toggleStrip()
	case domain.ActPathbar:
		c.togglePathbar()
	case domain.ActFullscreen:
		c.setFullScreen(!c.FullScreen.Peek())
	case domain.ActCopyImage:
		c.copyImage()
	case domain.ActPick:
		c.togglePick()
	case domain.ActCopyColor:
		c.copyCurrentPick()
	case domain.ActHelp:
		c.HelpOn.Update(func(b bool) bool { return !b })
	case "copy-filename":
		c.copyText(filepath.Base(c.Path))
		c.notice("已复制文件名：" + filepath.Base(c.Path))
	case "copy-file":
		c.copyFileToClipboard()
	case "copy-path":
		c.copyCurrentPath()
	case "reveal":
		c.reveal()
	case "open-folder":
		if c.Path != "" {
			if err := platform.OpenFolder(filepath.Dir(c.Path)); err != nil {
				c.notice("无法打开所在文件夹")
			}
		}
	case "open-default":
		c.openDefault()
	case "open-with-dialog":
		if c.Path != "" {
			if err := platform.OpenWithDialog(c.Path); err != nil {
				c.notice("无法打开“打开方式”对话框")
			}
		}
	case "print":
		if c.Path != "" {
			if err := platform.PrintFile(c.Path); err != nil {
				c.notice("无法打印：没有可用的打印程序")
			}
		}
	case "properties":
		if c.Path != "" {
			if err := platform.ShowProperties(c.Path); err != nil {
				c.notice("无法显示文件属性")
			}
		}
	case "set-wallpaper":
		c.setWallpaper()
	case "save-as":
		c.saveAs()
	case "copy-to-folder":
		c.copyToFolder()
	case "rename":
		c.openRename()
	case "delete":
		// 第一下切确认态（菜单里变成"删除到回收站？/取消"），第二下才执行。
		c.MenuConfirm.Set(true)
	case "confirm-delete":
		p := c.Path
		c.MenuConfirm.Set(false)
		c.deleteConfirmed(p)
	case "cancel-delete":
		c.MenuConfirm.Set(false)
	case "shuffle":
		c.Slide.ToggleShuffle()
		c.prefs.SlideShuffle = c.Slide.Shuffle
		c.persistPrefs()
	case "interval":
		c.Slide.NextInterval()
		c.prefs.SlideInterval = c.Slide.Interval
		c.persistPrefs()
		c.notice("播放间隔：" + c.Slide.IntervalText())
		if c.Slide.Playing {
			c.restartSlideTimer()
		}
	case "wrap-nav":
		c.wrapNav = !c.wrapNav
		c.prefs.WrapNav = c.wrapNav
		c.persistPrefs()
	case "reset-view":
		c.AppState.fit()
	}
}

func (c *Controller) notice(msg string) {
	c.NoticeLbl.Set(msg)
	if msg == "" {
		return
	}
	if c.Toasts == nil {
		c.Toasts = toast.New(3)
	}
	c.Toasts.Push(msg)
}

func (c *Controller) handleEscape() {
	switch {
	case c.MenuOn.Peek():
		c.MenuOn.Set(false)
	case c.RenameOn.Peek():
		c.RenameOn.Set(false)
	case c.WheelGuide.Peek():
		c.WheelGuide.Set(false)
		c.prefs.WheelPrompted = true
		c.persistPrefs()
	case c.PickOn.Peek():
		c.setPickMode(false)
	case c.InfoOn.Peek():
		c.InfoOn.Set(false)
	case c.HistOn.Peek():
		c.HistOn.Set(false)
	case c.HelpOn.Peek():
		c.HelpOn.Set(false)
	case c.FullScreen.Peek():
		c.setFullScreen(false)
	default:
		if c.onClose != nil {
			c.onClose()
		}
	}
}

func (c *Controller) setFullScreen(on bool) {
	c.FullScreen.Set(on)
	if c.onFullscreen != nil {
		c.onFullscreen(on)
	}
}

func (c *Controller) toggleStrip() {
	on := !c.StripOn.Peek()
	c.StripOn.Set(on)
	c.prefs.Strip = on
	c.persistPrefs()
	if on {
		c.notice("缩略图条已显示（T 切换）")
	} else {
		c.notice("缩略图条已隐藏（T 切换）")
	}
}

func (c *Controller) togglePathbar() {
	on := !c.PathbarOn.Peek()
	c.PathbarOn.Set(on)
	c.prefs.Pathbar = on
	c.persistPrefs()
	if on {
		c.notice("地址已显示（P 切换）")
	} else {
		c.notice("地址已隐藏（P 切换）")
	}
}

func (c *Controller) copyCurrentPath() {
	if c.Path == "" {
		c.notice("没有可复制的路径")
		return
	}
	text := filepath.Clean(c.Path)
	c.copyText(text)
	c.notice("已复制路径：" + text)
}

func (c *Controller) openDefault() {
	if c.Path == "" {
		c.notice("没有可打开的图片")
		return
	}
	if err := mygo.Shell.OpenPath(c.Path); err != nil {
		c.notice("没有可用的默认程序")
		return
	}
	c.notice("已用默认程序打开：" + filepath.Base(c.Path))
}

func (c *Controller) setWallpaper() {
	if c.Path == "" {
		c.notice("没有可设为壁纸的图片")
		return
	}
	if err := platform.SetWallpaper(c.Path); err != nil {
		c.notice("设置壁纸失败（格式可能不受支持）")
		return
	}
	c.notice("已设为桌面壁纸")
}

// saveAs 另存为：把当前文件复制到用户选择的路径。
func (c *Controller) saveAs() {
	if c.Path == "" {
		c.notice("没有可另存的图片")
		return
	}
	dst, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "另存为",
		DefaultPath: filepath.Base(c.Path),
		Filters:     []mygo.FileFilter{{Name: "图片", Extensions: domain.ImageExts}},
	})
	if err != nil || dst == "" {
		return
	}
	if samePath(c.Path, dst) {
		c.notice("目标与原文件相同，没有复制")
		return
	}
	if err := copyFile(c.Path, dst); err != nil {
		c.notice("复制失败：" + err.Error())
		return
	}
	c.notice("已另存为：" + filepath.Base(dst))
}

// copyToFolder 复制到文件夹：不覆盖已有文件，自动加序号。
func (c *Controller) copyToFolder() {
	if c.Path == "" {
		c.notice("没有可复制的图片")
		return
	}
	dirs, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:     "复制到文件夹",
		Directory: true,
	})
	if err != nil || len(dirs) == 0 {
		return
	}
	dst := uniquePath(filepath.Join(dirs[0], filepath.Base(c.Path)))
	if samePath(c.Path, dst) {
		c.notice("目标与原文件相同，没有复制")
		return
	}
	if err := copyFile(c.Path, dst); err != nil {
		c.notice("复制失败：" + err.Error())
		return
	}
	c.notice("已复制到：" + dst)
}

// openRename 打开重命名浮层。
func (c *Controller) openRename() {
	if c.Path == "" {
		c.notice("没有可重命名的图片")
		return
	}
	c.renameOld = c.Path
	c.RenameVal.Set(filepath.Base(c.Path))
	c.RenameErr.Set("")
	c.RenameOn.Set(true)
}

// applyRename 校验并执行重命名。
func (c *Controller) applyRename() {
	if c.renameOld == "" {
		c.RenameOn.Set(false)
		return
	}
	name := strings.TrimSpace(c.RenameVal.Peek())
	if err := validateFileName(name); err != nil {
		c.RenameErr.Set(err.Error())
		return
	}
	dst := filepath.Join(filepath.Dir(c.renameOld), name)
	if samePath(c.renameOld, dst) {
		c.RenameOn.Set(false)
		return
	}
	if _, err := os.Stat(dst); err == nil {
		c.RenameErr.Set("已存在同名文件：" + name)
		return
	}
	if err := os.Rename(c.renameOld, dst); err != nil {
		c.RenameErr.Set("重命名失败：" + err.Error())
		return
	}
	old := c.renameOld
	for i, f := range c.Coll.Files {
		if samePath(f, old) {
			c.Coll.Files[i] = dst
			break
		}
	}
	c.Path = dst
	c.renameOld = ""
	c.RenameOn.Set(false)
	c.refreshMeta()
	if c.onOpened != nil {
		c.onOpened(dst)
	}
	c.notice("已重命名为：" + name)
}

// deleteConfirmed 在菜单确认态点「删除到回收站」后执行：移到回收站，
// 集合里还有图就翻到下一张，删光了则关闭窗口。
func (c *Controller) deleteConfirmed(path string) {
	if path == "" {
		c.notice("没有可删除的图片")
		return
	}
	name := filepath.Base(path)
	if err := mygo.Shell.TrashItem(path); err != nil {
		c.notice("删除失败：" + name + "（文件可能正在被占用）")
		return
	}
	if !c.Coll.Remove(path) {
		if c.onClose != nil {
			c.onClose()
		}
		return
	}
	_ = c.OpenPath(c.Coll.Current())
	c.notice("已删除到回收站：" + name)
}

// toggleFit 在适应窗口与 1:1 之间切换。
func (c *Controller) toggleFit() {
	c.AppState.toggleFit()
}

// zoomAtCenter 以视口中心为锚点缩放。
func (c *Controller) zoomAtCenter(factor float64) {
	v := c.State.Peek()
	c.AppState.zoomAt(factor, v.ViewW/2, v.ViewH/2)
}

// toggleSlide 起停幻灯片；只有一张图时提示且不启动。
func (c *Controller) toggleSlide() {
	if c.Slide.Playing {
		c.stopSlide()
		c.notice("幻灯片已停止")
		return
	}
	if len(c.Coll.Files) < 2 {
		c.notice("只有一张图片，没有可播放的内容")
		return
	}
	c.startSlideTimer()
	c.Slide.Toggle()
	c.SlideLbl.Set(c.slideStatus())
	c.notice(fmt.Sprintf("幻灯片播放中（每 %d 秒）", c.Slide.Interval))
}

func (c *Controller) restartSlideTimer() {
	if c.slideStop != nil {
		close(c.slideStop)
		c.slideStop = nil
	}
	c.startSlideTimer()
	c.SlideLbl.Set(c.slideStatus())
}

func (c *Controller) startSlideTimer() {
	if c.slideStop != nil {
		close(c.slideStop)
	}
	stop := make(chan struct{})
	c.slideStop = stop
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				c.runOnUI(func() {
					if !c.Slide.Playing || !c.Slide.Tick() {
						return
					}
					n := len(c.Coll.Files)
					if n == 0 {
						return
					}
					if c.Slide.Shuffle {
						if c.Coll.Jump(c.Slide.NextIndex(c.Coll.Index, n)) {
							c.LoadPaged(c.Coll.Current())
						}
					} else {
						c.Coll.Index = (c.Coll.Index + 1) % n
						c.LoadPaged(c.Coll.Current())
					}
				})
			}
		}
	}()
}

func (c *Controller) stopSlide() {
	if c.Slide.Stop() {
		c.SlideLbl.Set("")
	}
	if c.slideStop != nil {
		close(c.slideStop)
		c.slideStop = nil
	}
}

func (c *Controller) slideStatus() string {
	if !c.Slide.Playing {
		return ""
	}
	return fmt.Sprintf("播放中 · %s", c.Slide.IntervalText())
}

// copyText / copyImage / copyColor 走 MyGo 剪贴板。
func (c *Controller) copyText(text string) {
	if text == "" {
		return
	}
	mygo.Clipboard.WriteText(text)
}

// copyImage 复制图片像素到剪贴板（PNG）；>30M 像素拒绝并提示改用复制文件。
func (c *Controller) copyImage() {
	if c.Path == "" {
		return
	}
	w, h := 0, 0
	if c.rgba != nil {
		w, h = c.rgba.Bounds()
	}
	if w*h > 30_000_000 {
		c.notice("图片过大，请改用「复制文件」")
		return
	}
	if c.rgba == nil {
		c.notice("剪贴板被占用，复制失败")
		return
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, c.rgba.RGBAImage()); err != nil {
		c.notice("剪贴板被占用，复制失败")
		return
	}
	data := transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, buf.Bytes())))
	if err := mygo.Clipboard.Write(data); err != nil {
		c.notice("剪贴板被占用，复制失败")
		return
	}
	c.notice("已复制图片到剪贴板")
}

// copyFileToClipboard 把文件本身放进剪贴板（CF_HDROP），可以粘到资源管理器、
// 聊天工具、邮件里——与「复制路径」只复制一行文字是两回事。
func (c *Controller) copyFileToClipboard() {
	if c.Path == "" {
		c.notice("没有可复制的文件")
		return
	}
	if err := mygo.Clipboard.WriteFiles(c.Path); err != nil {
		c.notice("复制文件失败：" + err.Error())
		return
	}
	c.notice("已复制文件：" + filepath.Base(c.Path))
}

func (c *Controller) copyColor() {
	if c.lastColor != "" {
		c.copyText(c.lastColor)
		c.notice("已复制颜色：" + c.lastColor)
	}
}

func (c *Controller) copyCurrentPick() {
	if !c.hasPick {
		return
	}
	hex := c.picked.Hex()
	c.lastColor = hex
	c.copyText(hex)
	c.notice("已复制颜色：" + hex)
}

func (c *Controller) copyPickFormat(format string) {
	if !c.hasPick {
		return
	}
	var text string
	switch format {
	case "rgb":
		text = c.picked.RGB()
	case "hsl":
		text = c.picked.HSL()
	case "cmyk":
		text = c.picked.CMYK()
	default:
		text = c.picked.Hex()
	}
	c.lastColor = c.picked.Hex()
	c.copyText(text)
	c.notice("已复制颜色：" + text)
}

func (c *Controller) setPickMode(on bool) {
	c.PickOn.Set(on)
	// 退出取色只清掉当前悬停态，保留锁定的颜色历史供下次对比复用
	// （主流看图工具的历史列表不随模式退出而清空）。
	if !on {
		c.clearLivePick()
	}
}

// closePickMode 供 HUD 关闭按钮调用。
func (c *Controller) closePickMode() { c.setPickMode(false) }

func (c *Controller) togglePick() {
	c.setPickMode(!c.PickOn.Peek())
}

// clearLivePick 只清当前取色点（含放大镜与源坐标），不动锁定色历史；
// 换图、动图换帧与退出取色模式都走这里。
func (c *Controller) clearLivePick() {
	c.hasPick = false
	c.HasPick.Set(false)
	c.PickZoom.Set(nil) // 旧图的放大镜不能残留在取色 HUD 上
	c.PickCoord.Set("—")
	c.AppState.PickLbl.Set("—")
}

// clearLockedPicks 清空锁定色列表并通知 HUD 重建；仅解码失败复位与 HUD「清空」按钮调用。
func (c *Controller) clearLockedPicks() {
	c.locked = nil
	c.PickTick.Update(func(v int) int { return v + 1 })
}

func (c *Controller) setLivePick(p domain.Picked) {
	c.picked = p
	c.hasPick = true
	c.HasPick.Set(true)
	c.PickHex.Set(p.Hex())
	c.PickCoord.Set(fmt.Sprintf("X:%d Y:%d", p.SX, p.SY))
	c.PickRGB.Set(p.RGB())
	c.PickHSL.Set(p.HSL())
	c.PickCMYK.Set(p.CMYK())
	c.lastColor = p.Hex()
	c.AppState.PickLbl.Set(p.Hex() + " " + p.RGB() + " " + p.HSL())
}

func (c *Controller) updateLivePick(px, py float32) {
	if !c.PickOn.Peek() {
		return
	}
	p, ok := c.pickAt(float64(px), float64(py))
	if !ok {
		return
	}
	if !c.hasPick || p != c.picked {
		c.setLivePick(p)
		// 放大镜：以取样点为中心取 5×5 像素放大（有高清块时优先从块内读）。
		if mag := c.AppState.magnify(int(p.SX), int(p.SY)); mag != nil {
			c.PickZoom.Set(ui.NewBitmap(mag))
		}
	}
}

func (c *Controller) lockPick() {
	if !c.hasPick {
		return
	}
	if len(c.locked) >= 8 {
		c.notice("锁定颜色已满 8 个，请先清空")
		return
	}
	c.locked = append(c.locked, c.picked)
	c.PickTick.Update(func(v int) int { return v + 1 })
	// 看图类工具惯例：点一下即把该颜色复制到剪贴板，并给出明确反馈。
	c.copyText(c.picked.Hex())
	c.notice("已取色并复制：" + c.picked.Hex())
}

// reveal 用系统默认文件管理器定位当前文件。
func (c *Controller) reveal() {
	if c.Path == "" {
		return
	}
	go func() { _ = platform.OpenInExplorer(c.Path) }()
}

// sampleAt 覆盖基类取色：额外记住最后一次颜色供 Ctrl+C 复制。
func (c *Controller) sampleAt(px, py float64) {
	if c.AppState.rgba == nil {
		c.AppState.PickLbl.Set("取色不可用（无解码像素）")
		return
	}
	if p, ok := c.pickAt(px, py); ok {
		c.setLivePick(p)
	} else {
		c.AppState.PickLbl.Set("—")
	}
}

// menuContext 组装菜单所需的当前状态。
func (c *Controller) menuContext() domain.MenuContext {
	v := c.State.Peek()
	return domain.MenuContext{
		HasFile:       c.Path != "",
		MultiFile:     len(c.Coll.Files) > 1,
		Playing:       c.Slide.Playing,
		Shuffle:       c.Slide.Shuffle,
		SlideInterval: c.Slide.Interval,
		WrapNav:       c.wrapNav,
		StripOn:       c.StripOn.Peek(),
		PathbarOn:     c.PathbarOn.Peek(),
		HistOn:        c.HistOn.Peek(),
		Fullscreen:    c.FullScreen.Peek(),
		ZoomMode:      v.Mode,
		Keys:          c.Keys,
	}
}

// menuItems 返回当前上下文的菜单条目（删除确认态单独一组）。
func (c *Controller) menuItems() []domain.MenuItem {
	if c.MenuConfirm.Peek() {
		return domain.BuildMenu(c.menuContext(), true)
	}
	return domain.BuildMenu(c.menuContext(), false)
}

// contextMenuOverlay 自绘右键菜单：按窗口宽度分 1 或 2 列，光标处弹出并越界翻转，
// 点遮罩或 Esc 关闭。MyGo 原生 ui.Menu 只支持单列，故这里自己画。
func (c *Controller) contextMenuOverlay() {
	ui.Show(c.MenuOn, func() {
		// 遮罩：点空白关闭菜单；面板是兄弟节点，点条目不会被遮罩吞掉。
		ui.Box().Style(overlayBackdrop).OnPointer(func(e ui.PointerEvent) {
			if e.Kind == ui.PointerPress {
				c.closeMenu()
			}
		})
		// 面板：绝对定位，宽度按列数，高度按窗口夹取并内部滚动（矮窗口也能访问底部条目）。
		ui.Box().Style(s.Dynamic(func() s.Attr {
			w, h := float64(c.WinW.Peek()), float64(c.WinH.Peek())
			items := c.menuItems()
			mw, mh := domain.MenuWidth(w), domain.MenuFittedHeight(items, w, h)
			x, y := domain.MenuPlace(float64(c.MenuX.Peek()), float64(c.MenuY.Peek()), mw, mh, w, h)
			return s.Of(menuPanelStyle, s.Left(float32(x)), s.Top(float32(y)), s.Width(float32(mw)), s.Height(float32(mh)))
		})).Children(func() {
			ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill))).Children(func() {
				ui.Row().Style(s.Of(s.Gap(domain.MenuColGap), s.Align(s.Start), s.Width(s.Fill))).Children(func() {
					w := float64(c.WinW.Peek())
					for _, col := range domain.SplitMenuColumns(c.menuItems(), domain.MenuColumns(w)) {
						ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(1))).Children(func() {
							for _, it := range col {
								c.menuRow(it)
							}
						})
					}
				})
			})
		})
	})
}

// menuRow 渲染一条菜单项：说明 / 分隔线 / 普通项（快捷键提示 + 勾选 + 危险色）。
func (c *Controller) menuRow(it domain.MenuItem) {
	if it.Sep {
		ui.Box().Style(s.Of(s.Height(domain.MenuSepH-4), s.Width(s.Fill), s.Padding(0, 4))).Children(func() {
			ui.Box().Style(s.Of(s.Height(1), s.Width(s.Fill), s.Background(s.Palette.Border)))
		})
		return
	}
	if it.Label == "" {
		return
	}
	if it.Action == "" && !it.HasCheck { // 说明行
		ui.Text(it.Label).Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Padding(4, 8)))
		return
	}
	label, action := it.Label, it.Action
	st := menuItemStyle
	if it.Danger {
		st = s.Of(menuItemStyle, s.TextColor(s.Palette.Danger))
	}
	ui.Button("").Label(label).Style(st).OnClick(func() {
		// 删除要先在菜单里切成确认态，不能关掉菜单（确认面板挂在 MenuOn 下）；
		// 其余动作照常关菜单再执行。
		if action == "delete" {
			c.MenuConfirm.Set(true)
			return
		}
		c.closeMenu()
		c.dispatch(action)
	}).Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Text(func() string {
				if it.HasCheck && it.Checked {
					return "✓"
				}
				return " "
			}).Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.Accent), s.Width(12)))
			ui.Text(label).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true)))
			if it.Hint != "" {
				ui.Text(it.Hint).Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.NoShrink(true)))
			}
		})
	})
}

func (c *Controller) closeMenu() {
	c.MenuOn.Set(false)
	c.MenuConfirm.Set(false)
}

// chordToKeys 把一个等价键串翻译成 MyGo 的 (修饰键, 主键)。
func chordToKeys(chord string) (mods ui.Modifiers, key ui.Key, ok bool) {
	chord = strings.ToLower(strings.TrimSpace(chord))
	// "+" 本身是键名，ParseKeyShortcut 会把它当分隔符，单独认领。
	if chord == "+" {
		return ui.Shift, ui.KeyEqual, true
	}
	// "?" 是 Shift+/ 的展示形式。
	if chord == "?" {
		return ui.Shift, ui.KeySlash, true
	}
	// 用 MyGo 的解析器覆盖任意键（含自定义录制的 F5、Ctrl+K 等），
	// 不再维护一份会漏键的对照表。
	ks, err := ui.ParseKeyShortcut(chord)
	if err != nil || ks.IsZero() {
		return 0, ui.KeyUnknown, false
	}
	return ks.Mods, ks.Key, true
}

// registerShortcuts 用 domain.SHORTCUTS 表注册窗口级快捷键。
// overlayOpen 报告是否有浮层挡住画面。此时窗口级快捷键不应穿透触发翻页/播放等动作，
// 否则在重命名输入框里按空格会开始幻灯片、按方向键会换图。
// overlayBlockingAlt 是 Alt 取色开关的浮层闸门：取色自身不算阻挡（否则无法再按 Alt 退出）。
func (c *Controller) overlayBlockingAlt() bool {
	return c.MenuOn.Peek() || c.InfoOn.Peek() || c.HistOn.Peek() || c.HelpOn.Peek() ||
		c.RenameOn.Peek() || c.WheelGuide.Peek()
}

func (c *Controller) overlayOpen() bool {
	return c.overlayBlockingAlt() || c.PickOn.Peek()
}

// dispatchFromShortcut 是快捷键入口：浮层打开时吞掉按键，只留
// escape（逐层关闭）、pick（裸 Alt 由画布接，这里兼容组合键）与 copy-color
// （取色模式下必须能用 c 复制）通过。
func (c *Controller) dispatchFromShortcut(action string) {
	if c.overlayOpen() && action != "escape" && action != "pick" && action != "copy-color" {
		return
	}
	c.dispatch(action)
}

func (c *Controller) registerShortcuts() {
	for _, def := range domain.SHORTCUTS {
		action := def.Action
		// 用生效键位表（默认值 + 用户覆盖），不要用 def.Keys 默认表：
		// 否则设置页改键后旧键仍生效、新键无反应。
		// pick 是裸 Alt 键，ui.Shortcut 不处理裸修饰键，改由画布 OnKey 承担。
		if action == "pick" {
			continue
		}
		for _, chord := range domain.SplitKeys(c.Keys.KeysWith(action)) {
			mods, key, ok := chordToKeys(chord)
			if !ok {
				continue
			}
			ui.Shortcut(mods, key, func() { c.dispatchFromShortcut(action) })
		}
	}
}

// View 返回查看器窗口的视图函数。
func (c *Controller) View() func() {
	return func() {
		applyViewerTheme(ui.Current())
		c.registerShortcuts()
		bar := ui.Current().TitleBar()
		size := ui.Current().Size()
		scale := ui.Current().Scale()
		ui.Effect(func() {
			sz := size.Get()
			c.WinW.Set(int(sz.Width))
			c.WinH.Set(int(sz.Height))
			c.syncLayout()
		})
		ui.Watch(scale.Get, func(sf float32, _ float32) {
			c.setScaleFactor(float64(sf))
		})
		// 裸 Alt 取色不依赖画布焦点：Windows 的 Alt 走系统键，首次开窗时画布
		// 还没有键盘焦点，OnKey 收不到；监听窗口级修饰键变化即可立即响应。
		ui.Watch(func() bool { return ui.Current().Modifiers()&ui.Alt != 0 }, func(down, _ bool) {
			if down && !c.overlayBlockingAlt() {
				c.setPickMode(!c.PickOn.Peek())
			}
		})
		c.syncLayout()
		ui.Column().Style(pageStyle).OnFileDrop(c.handleFileDrop).Children(func() {
			ui.Show(func() bool { return !c.FullScreen.Get() }, func() {
				c.titleBar(bar)
			})
			ui.Box().Style(canvasWrapStyle).OnHover(func(in bool) {
				c.CanvasHovered.Set(in)
			}).Children(func() {
				c.canvasBox()
				c.errorPanel()
				c.navArrows()
				c.loadingOverlay()
				c.pickerHUD()
				c.infoPanel()
				c.histogramPanel()
				c.helpPanel()
				c.wheelGuide()
				c.renameOverlay()
				c.contextMenuOverlay()
				if c.Toasts == nil {
					c.Toasts = toast.New(3)
				}
				c.Toasts.View(44)()
			})
			ui.Show(c.stripVisible, func() {
				c.stripView()
			})
			ui.Show(c.barVisible, func() {
				c.bottomBar()
			})
		})
	}
}

// setScaleFactor 同步设备像素/DIP 到视图状态：DPI 变化（跨屏 / 缩放）时
// 重算倍率并保住画面中心对应的源像素、夹回视口，居中和用户位置不跳。
func (c *Controller) setScaleFactor(sf float64) {
	if sf <= 0 || math.IsNaN(sf) || math.IsInf(sf, 0) {
		sf = 1
	}
	v := c.State.Peek()
	if math.Abs(v.ScaleFactor-sf) < 1e-6 {
		return
	}
	// 先记下旧倍率下画面中心对应的源像素；适应档中心由 Clamp 决定。
	cx, cy := v.ViewW/2, v.ViewH/2
	srcX, srcY := v.CanvasToSource(cx, cy)
	v.ScaleFactor = sf
	v.Resolve()
	if v.Mode == domain.ZoomScale {
		v.OffsetX = cx - srcX*v.Zoom
		v.OffsetY = cy - srcY*v.Zoom
	} else {
		v.Center()
	}
	v.Clamp()
	c.changed(v)
	c.syncLayout()
}

// syncLayout 按当前窗口尺寸/偏好重算界面带与画布尺寸。
func (c *Controller) syncLayout() {
	w, h := float64(c.WinW.Peek()), float64(c.WinH.Peek())
	l := domain.ComputeLayout(w, h, c.FullScreen.Peek(), c.StripOn.Peek(), c.StripH.Peek())
	vw, vh := l.Viewport(w, h)
	v := c.State.Peek()
	if v.ViewW != vw || v.ViewH != vh {
		v.Resize(vw, vh)
		c.changed(v)
	}
}

func (c *Controller) stripVisible() bool {
	l := domain.ComputeLayout(float64(c.WinW.Get()), float64(c.WinH.Get()), c.FullScreen.Get(), c.StripOn.Get(), c.StripH.Get())
	return l.Strip
}

func (c *Controller) barVisible() bool {
	l := domain.ComputeLayout(float64(c.WinW.Get()), float64(c.WinH.Get()), c.FullScreen.Get(), c.StripOn.Get(), c.StripH.Get())
	return l.Bar
}

// titleBar 是自绘标题栏：应用名 + 当前文件名，右侧让开系统窗口按钮。
func (c *Controller) titleBar(bar ui.Reader[ui.TitleBar]) {
	ui.Row().DragWindow().Style(s.Dynamic(func() s.Attr {
		b := bar.Get()
		h := float32(domain.TitleBarHeight)
		if b.Height > 0 {
			h = b.Height
		}
		return s.Of(titleBarStyle, s.Height(h), s.Padding(0, b.Right+12, 0, 12))
	})).Children(func() {
		ui.Spacer()
	})
}

// navArrows 是画布左右两侧的悬浮翻页箭头：鼠标在画布内且文件数 >= 2 时出现。
// 容器绝对定位铺满画布但 PassThrough，不拦画布的拖动/滚轮/取色/双击；
// 只有两个圆形按钮接收点击，并直接 Step 翻页（对齐 Rust nav.rs）。
// 显隐用 Opacity 淡入淡出，悬停/按下颜色由同一 Transition 平滑过渡。
func (c *Controller) navArrows() {
	ui.Show(func() bool {
		return c.CanvasHovered.Get() && len(c.Coll.Files) > 1
	}, func() {
		ui.Row().Style(s.Of(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
			s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.SpaceBetween),
			s.Padding(0, 16),
			fluent.Motion(navArrowMotion), s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)),
		)).PassThrough(true).Children(func() {
			c.navArrowButton(true)
			c.navArrowButton(false)
		})
	})
}

// navArrowButton 是单侧圆形翻页按钮；图标用 SVG chevron，几何居中不受字体基线影响。
func (c *Controller) navArrowButton(prev bool) {
	icon := iconViewerChevronRight
	label := "画布下一张"
	delta := 1
	if prev {
		icon = iconViewerChevronLeft
		label = "画布上一张"
		delta = -1
	}
	ui.Button("").Label(label).Style(navArrowStyle).OnClick(func() { c.Step(delta) }).Children(func() {
		ui.Icon(icon).Style(s.Of(s.Width(24), s.Height(24), s.TextColor(s.Palette.Text)))
	})
}

func (c *Controller) canvasBox() {
	// 取色模式切十字光标：给出明确视觉反馈，让用户一眼知道进入了取色。
	c.AppState.canvas = ui.Box().Style(s.Dynamic(func() s.Attr {
		if c.PickOn.Get() {
			return s.Of(canvasStyle, s.Cursor(s.CursorCrosshair))
		}
		return canvasStyle
	})).
		Draw(c.AppState.paint).
		Focusable().
		OnScroll(c.handleScroll).
		OnKey(func(e ui.KeyEvent) bool {
			// 裸 Alt 是取色开关：ui.Shortcut 只认组合键，裸修饰键在这里接。
			if (e.Code == ui.CodeAltLeft || e.Code == ui.CodeAltRight) && !e.Repeat {
				c.togglePick()
				return true
			}
			return false
		}).
		OnPointer(c.handleCanvasPointer)
}

// errorPanel 是解码失败时的画布内容（对齐 Rust canvas.rs::error_panel）：
// 铺满画布并居中显示标题与面向用户的原因；旧图已由 showDecodeError 释放。
// 浮层与箭头仍在更高层级，保持与 Rust 只替换 canvas content 的行为一致；
// PassThrough 让画布继续接收悬停/拖动，不因错误面板挡住事件。
func (c *Controller) errorPanel() {
	ui.Show(func() bool { return c.LoadErr.Get() != "" }, func() {
		ui.Column().Style(errorPanelStyle).PassThrough(true).Children(func() {
			ui.Text("无法显示这张图片").Style(errorTitleStyle)
			ui.Text(c.LoadErr).Style(errorReasonStyle)
		})
	})
}

// loadingOverlay 是首图后台解码时的轻量提示：一个居中的小胶囊，
// 窗口已经可见、占位视图已摆好，这里只补一句状态反馈，不铺满遮罩。
func (c *Controller) loadingOverlay() {
	ui.Show(c.Loading, func() {
		ui.Box().Style(s.Of(
			s.Position(s.Absolute), s.Align(s.Center), s.Justify(s.Center),
			s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
		)).Children(func() {
			ui.Text("正在加载图片…").Style(s.Of(
				s.FontSize(12), s.TextColor(s.Palette.TextMuted),
				s.Padding(8, 14), s.Radius(18), s.Background(s.Palette.Surface),
			))
		})
	})
}

func (c *Controller) handleScroll(e ui.ScrollEvent) bool {
	// 光标在缩略图条上时，滚轮先横向滚条；到边界退回翻页/缩放。
	if c.scrollStrip(e.DY) {
		return true
	}
	ctrl := e.Mods&ui.Ctrl != 0
	zoomWheel := ctrl == c.ctrlWheelZoom
	if zoomWheel {
		c.wheelAccum = 0 // 切回缩放模式时清掉翻页的残留累积，避免下一次滚动立刻翻页
		f := 0.9
		if e.DY < 0 {
			f = 1.1
		}
		c.AppState.zoomAt(f, float64(e.X), float64(e.Y))
		return true
	}
	c.wheelAccum += e.DY
	if c.wheelAccum <= -36 {
		c.wheelAccum = 0
		c.Step(-1)
		return true
	}
	if c.wheelAccum >= 36 {
		c.wheelAccum = 0
		c.Step(1)
		return true
	}
	return true
}

func (c *Controller) handleCanvasPointer(e ui.PointerEvent) {
	switch e.Kind {
	case ui.PointerPress:
		c.cancelZoomAnim() // 拖动/点击/双击前先落到终态，避免和过渡打架
		if e.Button == 1 { // 右键：打开自定义两列菜单
			c.MenuX.Set(e.X)
			c.MenuY.Set(e.Y)
			c.MenuOn.Set(true)
			return
		}
		if e.Button != 0 {
			return
		}
		v := c.State.Peek()
		if _, _, ok := domain.MinimapHit(v, float64(e.X), float64(e.Y)); ok {
			c.dragKind = "minimap"
			c.lastX, c.lastY, c.moved = e.X, e.Y, 0
			c.panFromMinimap(e.X, e.Y)
			return
		}
		if e.Clicks >= 2 && !c.PickOn.Peek() {
			c.dragKind = ""
			c.toggleFit()
			return
		}
		c.dragKind = "pan"
		c.lastX, c.lastY, c.moved = e.X, e.Y, 0
		if c.PickOn.Peek() {
			c.updateLivePick(e.X, e.Y)
		}
	case ui.PointerMove:
		if c.dragKind == "pan" {
			dx, dy := e.X-c.lastX, e.Y-c.lastY
			c.moved += abs32(dx) + abs32(dy)
			c.lastX, c.lastY = e.X, e.Y
			if c.PickOn.Peek() {
				c.updateLivePick(e.X, e.Y)
				return
			}
			v := c.State.Peek()
			v.Pan(float64(dx), float64(dy))
			c.changed(v)
			return
		}
		if c.dragKind == "minimap" {
			c.panFromMinimap(e.X, e.Y)
			return
		}
		if c.PickOn.Peek() {
			c.updateLivePick(e.X, e.Y)
		}
	case ui.PointerRelease:
		kind := c.dragKind
		c.dragKind = ""
		if e.Button != 0 {
			return
		}
		if kind == "pan" && c.moved < 3 {
			if c.PickOn.Peek() {
				c.updateLivePick(e.X, e.Y)
				c.lockPick()
			} else {
				c.sampleAt(float64(e.X), float64(e.Y))
			}
		}
		if kind == "pan" || kind == "minimap" {
			c.afterViewChange(c.State.Peek()) // 松手后补一次 ROI 解码
		}
	case ui.PointerCancel:
		kind := c.dragKind
		c.dragKind = ""
		if kind == "pan" || kind == "minimap" {
			c.afterViewChange(c.State.Peek())
		}
	}
}

// panFromMinimap 把导航图上的点移到视口中心。
func (c *Controller) panFromMinimap(px, py float32) {
	v := c.State.Peek()
	if !domain.MinimapNeeded(v) {
		return
	}
	x, y, _, _ := domain.MinimapRect(v)
	fw, fh := domain.MinimapFrameSize(v.ImgW, v.ImgH)
	fx := float64(px) - x - domain.MinimapBorder
	fy := float64(py) - y - domain.MinimapBorder
	if fx < 0 {
		fx = 0
	} else if fx > fw {
		fx = fw
	}
	if fy < 0 {
		fy = 0
	} else if fy > fh {
		fy = fh
	}
	ox, oy := domain.MinimapOriginForPoint(v, fx, fy)
	v.OffsetX, v.OffsetY = ox, oy
	c.changed(v)
}

// stripView 是缩略图导航条（当前图附近 ±N 张 + 省略块），支持横向滚动与当前图居中。
func (c *Controller) stripView() {
	ui.Column().Style(s.Dynamic(func() s.Attr {
		return s.Of(stripStyle, s.Height(float32(c.StripH.Get())))
	})).OnHover(func(in bool) { c.StripHovered.Set(in) }).Children(func() {
		ui.Box().Style(stripHandleStyle).OnPointer(func(e ui.PointerEvent) {
			switch e.Kind {
			case ui.PointerPress:
				c.dragKind = "strip"
				c.stripStartY = e.Y
				c.stripStartH = c.StripH.Peek()
			case ui.PointerMove:
				if c.dragKind == "strip" {
					h := c.stripStartH - float64(e.Y-c.stripStartY)
					c.StripH.Set(domain.ClampStripHeight(h))
				}
			case ui.PointerRelease, ui.PointerCancel:
				if c.dragKind == "strip" {
					c.dragKind = ""
					c.prefs.StripHeight = c.StripH.Peek()
					c.persistPrefs()
				}
			}
		}).Children(func() {
			ui.Box().Style(s.Of(s.Width(40), s.Height(2), s.Radius(1), s.Background(s.Palette.Border)))
		})
		ui.DynamicOn(func() stripKey {
			return stripKey{Index: c.Index.Get(), Width: c.WinW.Get(), Tick: c.Thumb.Get(), H: int(c.StripH.Get())}
		}, func(k stripKey) {
			c.stripContent(k.Width)
		})
	})
}

type stripKey struct{ Index, Width, Tick, H int }

func (c *Controller) stripContent(width int) {
	if len(c.Coll.Files) == 0 {
		ui.Text("无图片").Style(s.Of(hintStyle, s.Padding(0, 16))).Label("缩略图条")
		return
	}
	thumb := domain.ThumbSize(c.StripH.Peek())
	win := domain.StripWindow(float64(width), thumb)
	start, end := domain.StripRange(c.Coll.Index, len(c.Coll.Files), win)

	// 两侧留半屏留白，让当前图始终可滚到视口正中：
	// 切下一张时内容向左滚、当前图留在中心，不会把条子往右推。
	half := float64(width) / 2
	pad := math.Max(0, half-thumb/2)
	currentX := domain.CurrentThumbX(c.Coll.Index, start, int(thumb))
	target := domain.StripPadding + pad + currentX + thumb/2 - half
	if target < 0 {
		target = 0
	}
	// 只在换图、窗口滑动或视口/条高变化时居中，避免打断用户手动滚动。
	if c.stripCenteredIndex != c.Coll.Index ||
		c.stripCenteredStart != start ||
		c.stripCenteredW != float64(width) ||
		c.stripCenteredThumb != thumb {
		c.stripCenteredIndex = c.Coll.Index
		c.stripCenteredStart = start
		c.stripCenteredW = float64(width)
		c.stripCenteredThumb = thumb
		c.StripScroll.ScrollTo(float32(target), 0)
	}

	ui.Row().TrackScroll(c.StripScroll).OnScroll(c.handleScroll).ScrollbarStyle(ui.ScrollbarStyle{TrackWidth: 3, ThumbWidth: 3}).Style(s.Of(
		s.Width(s.Fill), s.Grow(1), s.Align(s.Center), s.Justify(s.Start),
		s.Gap(domain.ThumbGap), s.Padding(0, float32(domain.StripPadding+pad), 0, float32(domain.StripPadding+pad)),
		s.Overflow(s.ScrollX),
	)).Children(func() {
		if start > 0 {
			c.moreCell(start, domain.MoreTarget(c.Coll.Index, win, false, len(c.Coll.Files)), thumb)
		}
		for i := start; i <= end; i++ {
			c.thumbCell(i, thumb)
		}
		if end+1 < len(c.Coll.Files) {
			c.moreCell(len(c.Coll.Files)-end-1, domain.MoreTarget(c.Coll.Index, win, true, len(c.Coll.Files)), thumb)
		}
	})
}

// scrollStrip 用滚轮横向滚动缩略图条；到边界或没得滚时返回 false 让调用方退回翻页。
// dy 为画布滚轮量（向上为负），向上滚 = 往回看（内容右移，X 减小）。
func (c *Controller) scrollStrip(dy float32) bool {
	if !c.StripHovered.Peek() || c.StripScroll == nil {
		return false
	}
	max := c.StripScroll.MaxX()
	if max <= 0 || dy == 0 {
		return false
	}
	want := c.StripScroll.X() + dy
	if want < 0 {
		want = 0
	} else if want > max {
		want = max
	}
	if math.Abs(float64(want-c.StripScroll.X())) < 0.5 {
		return false
	}
	c.StripScroll.ScrollTo(want, 0)
	return true
}

func (c *Controller) thumbCell(index int, thumb float64) {
	if index < 0 || index >= len(c.Coll.Files) {
		return
	}
	path := c.Coll.Files[index]
	selected := index == c.Coll.Index
	st := thumbCellStyle
	if selected {
		st = thumbCellSelected
	}
	ui.Button("").Label(filepath.Base(path)).Style(st, s.Width(float32(thumb)), s.Height(float32(thumb))).
		OnClick(func() { c.gotoIndex(index) }).
		Children(func() {
			if bm := c.thumbs[path]; bm != nil {
				ui.Image(bm).Style(s.Of(s.Width(s.Fill), s.Height(s.Fill)))
			} else {
				c.requestThumb(path)
				ui.Box().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.SurfaceHover)))
			}
		})
}

func (c *Controller) moreCell(count, target int, thumb float64) {
	ui.Button(fmt.Sprintf("+%d", count)).Label(fmt.Sprintf("更多 %d 张", count)).
		Style(moreCellStyle, s.Width(float32(thumb)), s.Height(float32(thumb))).
		OnClick(func() { c.gotoIndex(target) })
}

// requestThumb 后台解码缩略图；完成后回主线程写缓存并触发条子重建。
func (c *Controller) requestThumb(path string) {
	if c.thumbLoading[path] || c.thumbFail[path] {
		return
	}
	c.thumbLoading[path] = true
	go func() {
		bm, err := LoadThumb(path, 64)
		c.runOnUI(func() {
			if c.thumbs == nil {
				return // 窗口已关闭并 Dispose，丢弃结果
			}
			delete(c.thumbLoading, path)
			if err != nil {
				c.thumbFail[path] = true
				return
			}
			c.thumbs[path] = bm
			c.Thumb.Update(func(v int) int { return v + 1 })
		})
	}()
}

// bottomBar 是底栏：左侧提示/地址/信息，右侧播放状态、工具栏与页码（对齐 Rust）。
func (c *Controller) bottomBar() {
	ui.Row().Style(bottomBarStyle).Children(func() {
		ui.Row().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(10), s.Overflow(s.Clip))).Children(func() {
			ui.Show(func() bool { return c.NoticeLbl.Get() != "" }, func() {
				ui.Text(c.NoticeLbl).Style(s.Of(hintStyle, s.SingleLine(true), s.Grow(1), s.MinWidth(0)))
			}, func() {
				ui.Show(c.PathbarOn, func() {
					c.pathSegment()
				})
				ui.Text(func() string {
					if c.NoticeLbl.Get() != "" {
						return ""
					}
					d := domain.DensityFor(float64(c.WinW.Get()), c.PathbarOn.Get())
					return domain.MetaText(c.MetaStruct.Get(), c.MetaOK.Get(), d)
				}).Style(s.Of(hintStyle, s.NoShrink(true)))
				ui.Show(func() bool {
					if c.NoticeLbl.Get() != "" {
						return false
					}
					d := domain.DensityFor(float64(c.WinW.Get()), c.PathbarOn.Get())
					return d != domain.DensityMinimal && domain.IsPortrait(c.MetaStruct.Get(), c.MetaOK.Get())
				}, func() {
					ui.Text("竖").Style(s.Of(s.FontSize(10), s.TextColor(s.Palette.TextMuted), s.Padding(1, 5), s.Radius(3), s.Background(s.Palette.SurfaceHover), s.NoShrink(true)))
				})
			})
		})
		ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8), s.NoShrink(true))).Children(func() {
			ui.Text(c.SlideLbl).Style(s.Of(hintStyle, s.TextColor(s.Palette.Accent), s.NoShrink(true)))
			c.toolbar()
			ui.Text(c.PosLbl).Style(s.Of(hintStyle, s.NoShrink(true)))
		})
	})
}

func (c *Controller) pathSegment() {
	// 绑定 pathLbl 信号而不是直接读 c.Path 字段：切图后地址栏才能立刻刷新。
	ui.Button("").Label(c.pathLbl).Style(pathSegmentStyle).OnClick(c.copyCurrentPath).Children(func() {
		ui.Text(func() string {
			p := c.pathLbl.Get()
			if p == "" || p == "—" {
				return "无图片"
			}
			return domain.DirWithSep(filepath.Dir(p))
		}).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.MinWidth(0)))
		ui.Text(func() string {
			p := c.pathLbl.Get()
			if p == "" || p == "—" {
				return ""
			}
			return filepath.Base(p)
		}).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.Text), s.NoShrink(true)))
	})
}

// toolbar 对齐 Rust 底栏工具栏：‹ − 档位 + › ⟳ ⌀。
func (c *Controller) toolbar() {
	pickBtn := s.Of(toolbarBtnStyle, s.Dynamic(func() s.Attr {
		if c.PickOn.Get() {
			return s.TextColor(s.Palette.Accent) // 取色模式激活态
		}
		return s.TextColor(s.Palette.Text)
	}))
	ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(2), s.NoShrink(true))).Children(func() {
		ui.Button("‹").Label("上一张").Style(toolbarBtnStyle).OnClick(func() { c.Step(-1) })
		ui.Button("−").Label("缩小").Style(toolbarBtnStyle).OnClick(func() { c.zoomAtCenter(0.8) })
		ui.Button(func() string { return c.ZoomLbl.Get() }).Label("适应窗口 ↔ 原始大小").Style(zoomPillStyle).OnClick(c.toggleFit)
		ui.Button("+").Label("放大").Style(toolbarBtnStyle).OnClick(func() { c.zoomAtCenter(1.25) })
		ui.Button("›").Label("下一张").Style(toolbarBtnStyle).OnClick(func() { c.Step(1) })
		ui.Button("⟳").Label("旋转").Style(toolbarBtnStyle).OnClick(func() {
			// 动图旋转期间暂停播放：帧装配会覆盖旋转后的画面（对齐 Rust 的处理）。
			if c.anim != nil {
				c.stopAnim()
				c.notice("旋转期间已暂停动图播放")
			}
			c.AppState.rotate()
			c.clearLivePick()
			c.clearLockedPicks() // 手动旋转按既有行为清空锁定色
			c.refreshMeta()
		})
		ui.Button("⌀").Label("取色（Alt）").Style(pickBtn).OnClick(c.togglePick)
	})
}

// pickerHUD 是取色模式浮层：实时颜色、四种格式复制、锁定色串。
func (c *Controller) pickerHUD() {
	ui.Show(c.PickOn, func() {
		ui.Column().Style(pickerPanelStyle).Children(func() {
			// 标题行 + 关闭按钮：明确这是取色面板、明确怎么退出。
			ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8), s.Width(s.Fill))).Children(func() {
				ui.Text("取色").Style(s.Of(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text), s.Grow(1)))
				ui.Text(c.PickCoord).Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.NoShrink(true)))
				ui.Button("×").Label("关闭取色").Style(flatSmallBtn).OnClick(c.closePickMode)
			})
			ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8))).Children(func() {
				ui.Box().Style(s.Of(s.Width(28), s.Height(20), s.Radius(4), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
					s.Dynamic(func() s.Attr {
						hex := c.PickHex.Get()
						if !c.HasPick.Get() || len(hex) != 7 {
							return s.Background(s.Palette.SurfaceHover)
						}
						return s.Background(s.Hex(hex))
					})))
				// 放大镜：取色点周围 5×5 像素放大，中心描边，方便精准取单像素。
				ui.Box().Style(s.Of(s.Width(52), s.Height(52), s.Radius(4), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Overflow(s.Clip))).Children(func() {
					ui.DynamicOn(c.PickZoom.Get, func(bm *ui.Bitmap) {
						if bm != nil {
							ui.Image(bm.Pixelated()).Style(s.Of(s.Width(52), s.Height(52)))
						}
					})
				})
				ui.Text("点击复制").Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted)))
			})
			pickRow("HEX", c.PickHex, "hex", c)
			pickRow("RGB", c.PickRGB, "rgb", c)
			pickRow("HSL", c.PickHSL, "hsl", c)
			pickRow("CMYK", c.PickCMYK, "cmyk", c)
			ui.DynamicOn(c.PickTick.Get, func(_ int) {
				if len(c.locked) == 0 {
					return
				}
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(4), s.Wrap(true))).Children(func() {
					for _, p := range c.locked {
						p := p
						ui.Button("").Label(p.Hex()).Style(s.Of(s.Width(20), s.Height(20), s.Padding(0), s.Radius(4), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(s.Hex(p.Hex())))).
							OnClick(func() {
								c.copyText(p.Hex())
								c.notice("已复制颜色：" + p.Hex())
							})
					}
					ui.Button("清空").Label("清空锁定").Style(flatSmallBtn).OnClick(c.clearLockedPicks)
				})
			})
			ui.Text("点击锁定并复制 · Alt/Esc 退出").Style(s.Of(s.FontSize(10), s.TextColor(s.Palette.TextMuted)))
		})
	})
}

func pickRow(name string, sig *ui.Signal[string], format string, c *Controller) {
	ui.Button("").Label("复制 " + name).Style(pickerRowStyle).OnClick(func() { c.copyPickFormat(format) }).Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Text(name).Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Width(44)))
			ui.Text(sig).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.Text), s.SingleLine(true)))
		})
	})
}

// infoPanel 是图片信息浮层（I 开关）。
func (c *Controller) infoPanel() {
	ui.Show(c.InfoOn, func() {
		ui.Box().Style(overlayBackdrop).OnPointer(func(e ui.PointerEvent) {
			if e.Kind == ui.PointerPress {
				c.InfoOn.Set(false)
			}
		})
		ui.Box().Style(overlayCenterStyle).Children(func() {
			ui.Column().Style(overlayPanelStyle).Children(func() {
				ui.Text("图片信息").Style(panelTitleStyle)
				ui.ScrollView().Style(s.Of(s.MaxHeight(360))).Children(func() {
					ui.Text(c.InfoLbl).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.LineHeight(1.6)))
				})
			})
		})
	})
}

// histogramPanel 是 RGB / 亮度直方图浮层（G 开关，面板内按钮切换通道）。
// 柱形直接读取解码缓存统计，不额外解码原图；无样本时给出提示而不画空图。
func (c *Controller) histogramPanel() {
	ui.Show(c.HistOn, func() {
		ui.Box().Style(overlayBackdrop).OnPointer(func(e ui.PointerEvent) {
			if e.Kind == ui.PointerPress {
				c.HistOn.Set(false)
			}
		})
		ui.Box().Style(overlayCenterStyle).Children(func() {
			ui.Column().Style(overlayPanelStyle).Children(func() {
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8))).Children(func() {
					ui.Text("直方图").Style(panelTitleStyle)
					ui.Spacer()
					ui.Button("切换通道").Label("RGB / 亮度").Style(flatSmallBtn).OnClick(func() {
						c.dispatch("histogram-mode")
					})
				})
				// 用 Dynamic 跟踪 Hist / HistMode：换图或切通道时浮层内容即时重建。
				ui.Dynamic(func() {
					h := c.Hist.Get()
					mode := c.HistMode.Get()
					if h.Empty() {
						ui.Text("当前没有可统计的像素").Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted)))
						return
					}
					ui.Box().Style(s.Of(s.Width(s.Fill), s.Height(140), s.Radius(4), s.Background(s.Palette.SurfaceHover))).Draw(func(p *ui.Painter, r ui.Rect) {
						for i := 1; i < 4; i++ {
							y := r.Y + r.H*float32(i)/4
							p.Fill(ui.Rect{X: r.X, Y: y, W: r.W, H: 1}, s.Palette.Border, 0)
						}
						channels := []int{0, 1, 2}
						if mode == 1 {
							channels = []int{3}
						}
						innerH := r.H - 8
						slot := r.W / float32(domain.HistogramBins)
						for _, ch := range channels {
							vals := h.BinValues(ch)
							col := histogramChannelColor(ch)
							for i, v := range vals {
								if v <= 0 {
									continue
								}
								bh := float32(v) * innerH
								if bh < 1 {
									bh = 1
								}
								p.Fill(ui.Rect{
									X: r.X + float32(i)*slot, Y: r.Y + r.H - 4 - bh,
									W: max(1, slot-0.5), H: bh,
								}, col, 0)
							}
						}
					})
					ui.Column().Style(s.Of(s.Gap(4))).Children(func() {
						for _, row := range h.StatsRows() {
							ui.Row().Style(s.Of(s.Gap(8))).Children(func() {
								ui.Text(row.Label).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.MinWidth(72)))
								ui.Text(row.Value).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.Text)))
							})
						}
						ui.Text(fmt.Sprintf("采样 %d 像素", h.Samples)).Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted)))
					})
				})
			})
		})
	})
}

// helpPanel 是快捷键帮助浮层（? / H）。
func (c *Controller) helpPanel() {
	ui.Show(c.HelpOn, func() {
		ui.Box().Style(overlayBackdrop).OnPointer(func(e ui.PointerEvent) {
			if e.Kind == ui.PointerPress {
				c.HelpOn.Set(false)
			}
		})
		ui.Box().Style(overlayCenterStyle).Children(func() {
			ui.Column().Style(overlayPanelStyle).Children(func() {
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8))).Children(func() {
					ui.Icon(iconViewerKeys).Style(s.Of(s.Width(16), s.Height(16), s.TextColor(s.Palette.Accent)))
					ui.Text("快捷键").Style(panelTitleStyle)
				})
				ui.Divider()
				ui.ScrollView().Style(s.Of(s.MaxHeight(360))).Children(func() {
					ui.Column().Style(s.Of(s.Gap(8))).Children(func() {
						for _, d := range domain.SHORTCUTS {
							ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(10))).Children(func() {
								ui.Text(domain.PrettyKeys(c.Keys.KeysWith(d.Action))).Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.Text), s.Padding(2, 6), s.Radius(4), s.Background(s.Palette.SurfaceHover), s.NoShrink(true)))
								ui.Text(d.Label).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Grow(1)))
							})
						}
					})
				})
			})
		})
	})
}

// wheelGuide 是首次滚轮分工引导（只弹一次，写回 prefs.wheel_prompted）。
func (c *Controller) wheelGuide() {
	ui.Show(c.WheelGuide, func() {
		ui.Box().Style(overlayBackdrop).OnPointer(func(e ui.PointerEvent) {
			if e.Kind == ui.PointerPress {
				c.setWheelPref(true) // 点遮罩按默认（Ctrl+滚轮缩放）关闭
			}
		})
		ui.Box().Style(overlayCenterStyle).Children(func() {
			ui.Column().Style(overlayPanelStyle).Children(func() {
				ui.Text("滚轮怎么用？").Style(panelTitleStyle)
				ui.Button("Ctrl + 滚轮缩放").Label("Ctrl + 滚轮缩放").OnClick(func() {
					c.setWheelPref(true)
				})
				ui.Button("滚轮直接缩放").Label("滚轮直接缩放").OnClick(func() {
					c.setWheelPref(false)
				})
			})
		})
	})
}

func (c *Controller) setWheelPref(ctrlZoom bool) {
	c.ctrlWheelZoom = ctrlZoom
	c.prefs.CtrlWheelZoom = ctrlZoom
	c.prefs.WheelPrompted = true
	c.WheelGuide.Set(false)
	c.persistPrefs()
}

// renameOverlay 是重命名浮层。
func (c *Controller) renameOverlay() {
	ui.Show(c.RenameOn, func() {
		ui.Box().Style(overlayBackdrop).OnPointer(func(e ui.PointerEvent) {
			if e.Kind == ui.PointerPress {
				c.RenameOn.Set(false)
			}
		})
		ui.Box().Style(overlayCenterStyle).Children(func() {
			ui.Column().Style(overlayPanelStyle).Children(func() {
				ui.Text("重命名").Style(panelTitleStyle)
				ui.TextInput(c.RenameVal).OnSubmit(func() { c.applyRename() })
				ui.Text(c.RenameErr).Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.Danger)))
				ui.Row().Style(s.Of(s.Gap(8), s.Justify(s.End))).Children(func() {
					ui.Button("取消").Label("取消重命名").OnClick(func() { c.RenameOn.Set(false) })
					ui.PrimaryButton("重命名").Label("确认重命名").OnClick(c.applyRename)
				})
			})
		})
	})
}

// 查看器窗口的 Fluent 界面样式。悬停/按压颜色与浮层淡入淡出均通过
// fluent.WithMotion 接上公共动效令牌，并在 ReduceMotion 下即时到位。
var (
	titleBarStyle   = s.Of(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(10), s.Padding(0, 12), s.Background(s.Palette.Surface))
	titleNameStyle  = s.Of(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
	canvasWrapStyle = s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Position(s.Relative))
	bottomBarStyle  = s.Of(s.Height(domain.BarHeight), s.Width(s.Fill), s.NoShrink(true), s.Padding(0, 12), s.Gap(12), s.Align(s.Center), s.Background(s.Palette.Surface), s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.Border))
	toolbarBtnStyle = fluent.WithMotion(s.Of(
		s.Width(24), s.Height(22), s.Padding(0), s.Radius(4), s.BorderWidth(0),
		s.Background(s.Transparent), s.FontSize(13), s.TextColor(s.Palette.Text),
		s.Hover(s.Background(s.Palette.SurfaceHover)), s.Pressed(s.Background(s.Palette.SurfacePressed)),
	), fluent.HoverMotion)
	navArrowStyle = fluent.WithMotion(s.Of(
		s.Width(44), s.Height(44), s.Padding(0), s.Radius(22), s.BorderWidth(1),
		s.BorderColor(s.Palette.Border), s.Background(s.Palette.Surface),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Justify(s.Center),
		s.TextColor(s.Palette.Text), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.Palette.SurfaceHover)), s.Pressed(s.Background(s.Palette.SurfacePressed)),
	), navArrowMotion)
	zoomPillStyle = fluent.WithMotion(s.Of(
		s.Height(22), s.Padding(0, 8), s.Radius(4), s.BorderWidth(0),
		s.Background(s.Transparent), s.FontSize(12), s.TextColor(s.Palette.Text),
		s.Hover(s.Background(s.Palette.SurfaceHover)), s.Pressed(s.Background(s.Palette.SurfacePressed)),
	), fluent.HoverMotion)
	pathSegmentStyle = fluent.WithMotion(s.Of(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(0), s.Height(24), s.Padding(0, 4),
		s.Radius(4), s.BorderWidth(0), s.Background(s.Transparent), s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.Grow(1), s.MinWidth(0), s.Justify(s.Start), s.Overflow(s.Clip),
	), fluent.HoverMotion)
	stripStyle       = s.Of(s.Width(s.Fill), s.NoShrink(true), s.Background(s.Palette.Surface), s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.Border), s.Overflow(s.Clip))
	stripHandleStyle = fluent.WithMotion(s.Of(s.Width(s.Fill), s.Height(domain.StripHandleH), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Hover(s.Background(s.Palette.SurfaceHover))), fluent.HoverMotion)
	thumbCellStyle   = fluent.WithMotion(s.Of(
		s.Padding(0), s.Radius(4), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Background(s.Palette.SurfaceHover), s.Overflow(s.Clip), s.NoShrink(true),
		s.Hover(s.Background(s.Palette.SurfacePressed)),
	), fluent.HoverMotion)
	thumbCellSelected = fluent.WithMotion(s.Of(thumbCellStyle, s.BorderWidth(2), s.BorderColor(s.Palette.Accent)), fluent.HoverMotion)
	moreCellStyle     = fluent.WithMotion(s.Of(s.Padding(0), s.Radius(4), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(s.Palette.SurfaceHover), s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.NoShrink(true), s.Hover(s.Background(s.Palette.SurfacePressed))), fluent.HoverMotion)
	panelTitleStyle   = s.Of(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
	pickerPanelStyle  = fluent.WithMotion(s.Of(s.Position(s.Absolute), s.Top(12), s.Left(12), s.Width(240), s.Padding(10), s.Gap(6), s.Radius(8), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Shadow(s.BoxShadow{Y: 4, Blur: 16, Color: s.LightDark(s.RGBA(0, 0, 0, 0.14), s.RGBA(0, 0, 0, 0.45))}), s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0))), fluent.FadeMotion)
	pickerRowStyle    = fluent.WithMotion(s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Height(26), s.Padding(0, 6), s.Radius(4), s.BorderWidth(0), s.Background(s.Transparent), s.Justify(s.Start), s.Hover(s.Background(s.Palette.SurfaceHover))), fluent.HoverMotion)
	flatSmallBtn      = fluent.WithMotion(s.Of(s.Height(20), s.Padding(0, 6), s.Radius(4), s.BorderWidth(0), s.Background(s.Transparent), s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Hover(s.Background(s.Palette.SurfaceHover))), fluent.HoverMotion)
	errorPanelStyle   = fluent.WithMotion(s.Of(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Direction(s.Vertical), s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Padding(0, 24), s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0))), fluent.FadeMotion)
	errorTitleStyle   = s.Of(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text), s.TextAlign(s.Center))
	errorReasonStyle  = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.MaxWidth(460), s.TextAlign(s.Center), s.Wrap(true))
	// 遮罩不加动画，避免点遮罩关浮层时淡出中的节点继续拦截点击。
	overlayBackdrop = s.Of(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Background(s.LightDark(s.RGBA(0, 0, 0, 0.25), s.RGBA(0, 0, 0, 0.35))))
	// 居中容器是 ui.Show 的直接子节点，淡入淡出挂在这里才能被 MyGo 识别为 Enter/Exit。
	overlayCenterStyle = fluent.WithMotion(s.Of(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Align(s.Center), s.Justify(s.Center), s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0))), fluent.FadeMotion)
	overlayPanelStyle  = s.Of(s.Width(440), s.MaxWidth(s.Percent(86)), s.Padding(18), s.Gap(12), s.Radius(8), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Shadow(s.BoxShadow{Y: 8, Blur: 28, Color: s.LightDark(s.RGBA(0, 0, 0, 0.16), s.RGBA(0, 0, 0, 0.5))}))
	menuPanelStyle     = fluent.WithMotion(s.Of(s.Position(s.Absolute), s.Padding(domain.MenuPad), s.Radius(8), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Shadow(s.BoxShadow{Y: 8, Blur: 28, Color: s.LightDark(s.RGBA(0, 0, 0, 0.16), s.RGBA(0, 0, 0, 0.5))}), s.Overflow(s.Clip), s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0))), fluent.FadeMotion)
	menuItemStyle      = fluent.WithMotion(s.Of(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Height(domain.MenuItemH),
		s.Padding(0, 4), s.Radius(4), s.BorderWidth(0), s.Background(s.Transparent),
		s.TextColor(s.Palette.Text), s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.Pressed(s.Background(s.Palette.SurfacePressed)),
	), fluent.HoverMotion)
)

// 工具函数。

func samePath(a, b string) bool {
	aa, err1 := filepath.Abs(a)
	bb, err2 := filepath.Abs(b)
	if err1 == nil && err2 == nil {
		return strings.EqualFold(aa, bb)
	}
	return strings.EqualFold(a, b)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func uniquePath(path string) string {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return path
	}
	ext := filepath.Ext(path)
	base := strings.TrimSuffix(path, ext)
	for i := 1; i < 10000; i++ {
		cand := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if _, err := os.Stat(cand); os.IsNotExist(err) {
			return cand
		}
	}
	return path
}

func validateFileName(name string) error {
	if name == "" {
		return fmt.Errorf("文件名不能为空")
	}
	if name == "." || name == ".." {
		return fmt.Errorf("文件名不能是 . 或 ..")
	}
	if strings.ContainsAny(name, `\/:*?"<>|`) {
		return fmt.Errorf(`文件名不能包含 \ / : * ? " < > |`)
	}
	for _, r := range name {
		if r < 32 {
			return fmt.Errorf("文件名不能包含控制字符")
		}
	}
	return nil
}
