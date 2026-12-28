// Package viewer 的 MyGo 视图：显示单图，支持档位缩放 / 平移 / 取色 / 旋转 / 导航图。
// 视图函数只运行一次；文本绑定 Signal，画布用 Draw 回调读纯状态并 Repaint。
package viewerui

import (
	"fmt"
	"image"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
)

// AppState 是视图背后、由信号驱动的状态。bitmap 由宿主在开窗前解码好传入。
type AppState struct {
	State   *ui.Signal[domain.ViewState]
	ZoomLbl *ui.Signal[string]
	PickLbl *ui.Signal[string]

	rgba      *domain.RGBAStore // 当前显示/取色用的整图底图像素（含 EXIF 方向与手动旋转）
	baseStore *domain.RGBAStore // 原始方向像素，用于旋转档位循环
	bm        *ui.Bitmap
	baseBmp   *ui.Bitmap
	turn      domain.Turn

	// 放大后按视口区域解出的高清块：叠在整图底图之上，只覆盖 tileRegion（显示坐标）。
	tileStore  *domain.RGBAStore
	tileBmp    *ui.Bitmap
	tileRegion domain.Region

	// onChange 视图变化（缩放/平移/尺寸）时由 Controller 注入，用于安排高清块重解。
	onChange func(domain.ViewState)

	// zoomAnim 是缩放平滑过渡：在 Draw 里按帧采样，动画期间跳过 ROI 解码。
	zoomAnim *domain.ZoomAnim
	// nowFn 由 View 注入 ui.Current().Now，保证事件时刻与 Painter.Now 同源。
	nowFn func() time.Time

	minimap *ui.Bitmap

	canvas ui.Element
	drag   bool
	lastX  float32
	lastY  float32
	moved  float32
}

var (
	pageStyle      = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background), s.TextColor(s.Palette.Text))
	barStyle       = s.Of(s.Height(44), s.Gap(6), s.Padding(0, 10), s.Align(s.Center), s.NoShrink(true), s.Background(s.Palette.Surface), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border))
	statusBarStyle = s.Of(s.Height(32), s.Gap(16), s.Padding(0, 12), s.Align(s.Center), s.NoShrink(true), s.Background(s.Palette.Surface), s.BorderWidth(1, 0, 0, 0), s.BorderColor(s.Palette.Border))
	canvasStyle    = s.Of(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Height(s.Fill), s.Overflow(s.Clip), s.Background(s.Palette.Background))
	hintStyle      = s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
	labelStyle     = s.Of(s.FontSize(12), s.TextColor(s.Palette.Text))
	flatButton     = s.Of(
		s.Height(30), s.Padding(0, 10), s.Radius(4), s.BorderWidth(0),
		s.Background(s.Transparent), s.FontSize(12), s.TextColor(s.Palette.Text),
		s.Hover(s.Background(s.Palette.SurfaceHover)), s.Pressed(s.Background(s.Palette.SurfacePressed)),
	)
)

// NewAppState 造视图状态；rgba 可为 nil（没有解码像素时禁用取色）。
func NewAppState(initial domain.ViewState, store *domain.RGBAStore) *AppState {
	a := &AppState{
		State:   ui.NewSignal(initial),
		ZoomLbl: ui.NewSignal(initial.ZoomLabel()),
		PickLbl: ui.NewSignal("—"),
		rgba:    store,
	}
	if store != nil {
		a.baseStore = store
		a.baseBmp = ui.NewBitmap(store.RGBAImage())
		a.bm = a.baseBmp
	}
	return a
}

// NewAppStateForTest 供无窗口测试用，不加载任何图片。
func NewAppStateForTest(w, h float64) *AppState {
	return NewAppState(domain.NewViewState(w, h, 800, 600), nil)
}

// SetBitmap 把宿主解码好的位图交给画布（兼容旧接口）。
func (a *AppState) SetBitmap(bm *ui.Bitmap) {
	a.bm = bm
	a.baseBmp = bm
}

// SetFrame 替换当前显示的动图帧：不动 baseStore/baseBmp（旋转仍能回到原始帧）。
// 取色缓存同步指向当前帧，取到的颜色与画面一致。
func (a *AppState) SetFrame(store *domain.RGBAStore) {
	if store == nil {
		return
	}
	a.ClearTile() // 动图帧是整图，高清区域块会挡住新帧，先清掉
	a.rgba = store
	a.bm = ui.NewBitmap(store.RGBAImage())
	if a.canvas.Valid() {
		a.canvas.Repaint()
	}
}

// SetStore 把解码好的像素存储交给画布，并生成位图。
func (a *AppState) SetStore(store *domain.RGBAStore) {
	a.ClearTile() // 新图换入，旧图的高清区域块立即作废
	a.baseStore = store
	a.rgba = store
	a.turn = domain.TurnNone
	if store != nil {
		a.baseBmp = ui.NewBitmap(store.RGBAImage())
		a.bm = a.baseBmp
	} else {
		a.baseBmp, a.bm = nil, nil
	}
}

// SetTile 把按视口区域解出的高清块交给画布：叠在整图底图之上，与显示同步缩放/平移。
// region 是显示坐标系下的源图区域（EXIF 方向 1 时与原始坐标一致）。
func (a *AppState) SetTile(store *domain.RGBAStore, region domain.Region) {
	if store == nil || region.Empty() {
		a.ClearTile()
		return
	}
	a.tileStore = store
	a.tileBmp = ui.NewBitmap(store.RGBAImage())
	a.tileRegion = region
	if a.canvas.Valid() {
		a.canvas.Repaint()
	}
}

// ClearTile 释放高清区域块，画面回落到整图底图（换图/缩小/旋转/关窗）。
func (a *AppState) ClearTile() {
	if a.tileStore == nil && a.tileBmp == nil && a.tileRegion.Empty() {
		return
	}
	a.tileStore = nil
	a.tileBmp = nil
	a.tileRegion = domain.Region{}
	if a.canvas.Valid() {
		a.canvas.Repaint()
	}
}

// Dispose 断开对大块像素/位图的引用，供窗口关闭时释放内存。
// 调用后不再绘制该视图，字段置 nil 是安全的。
func (a *AppState) Dispose() {
	a.rgba = nil
	a.baseStore = nil
	a.bm = nil
	a.baseBmp = nil
	a.minimap = nil
	a.tileStore = nil
	a.tileBmp = nil
	a.tileRegion = domain.Region{}
	a.onChange = nil
	a.zoomAnim = nil
	a.nowFn = nil
}

// now 返回窗口帧时钟：优先用最近一帧 Painter.Now，避免事件时钟与帧时钟错位。
func (a *AppState) now() time.Time {
	if a.nowFn != nil {
		return a.nowFn()
	}
	return time.Now()
}

// cancelZoomAnim 取消进行中的缩放过渡（换图/拖动/重置时调用）。
// State 始终保存目标视图，因此取消后画面直接落在终态。
func (a *AppState) cancelZoomAnim() {
	a.zoomAnim = nil
}

// beginZoomAnim 启动一次缩放过渡；anchor 为画布坐标锚点，reframe 表示结束后夹回视口。
// State 立刻更新到目标视图（档位/标签/连续滚轮都以目标为基准），
// 画面倍率与原点在 paint 里从起点按缓动追上（对齐 Rust begin_zoom_anim）。
func (a *AppState) beginZoomAnim(target domain.ViewState, anchorX, anchorY float64, reframe bool) {
	cur := a.State.Peek()
	a.zoomAnim = &domain.ZoomAnim{
		FromScale:   cur.Zoom,
		ToScale:     target.Zoom,
		AnchorX:     anchorX,
		AnchorY:     anchorY,
		OriginFromX: cur.OffsetX,
		OriginFromY: cur.OffsetY,
		Duration:    150 * time.Millisecond,
		Reframe:     reframe,
		From:        cur,
		Target:      target,
	}
	a.zoomAnim.Start(a.now())
	a.changed(target)
}

// changed 同步缩放文本并请求画布重绘（MyGo 的 Draw 回调不会自动跟踪 Signal）。
func (a *AppState) changed(v domain.ViewState) {
	a.State.Set(v)
	a.ZoomLbl.Set(v.ZoomLabel())
	if a.canvas.Valid() {
		a.canvas.Repaint()
	}
	if a.onChange != nil {
		a.onChange(v)
	}
}

// fit 回到适应窗口并居中。
func (a *AppState) fit() {
	a.cancelZoomAnim()
	v := a.State.Get()
	v.Fit()
	a.changed(v)
}

// actualSize 设为 1:1。
func (a *AppState) actualSize() {
	a.cancelZoomAnim()
	v := a.State.Get()
	v.ActualSize()
	a.changed(v)
}

// fitWidth 让图片宽度铺满视口。
func (a *AppState) fitWidth() {
	a.cancelZoomAnim()
	v := a.State.Get()
	v.SetZoomMode(domain.ZoomFitWidth)
	a.changed(v)
}

// toggleFit 在适应窗口与 1:1 之间切换（带平滑过渡）。
func (a *AppState) toggleFit() {
	v := a.State.Get()
	wasFit := v.Mode != domain.ZoomScale
	v.ToggleFit()
	a.beginZoomAnim(v, v.ViewW/2, v.ViewH/2, wasFit || v.Mode == domain.ZoomFitWindow)
}

// zoomAt 以画布上某点为锚点缩放；滚轮和按钮共用同一套几何（带平滑过渡）。
func (a *AppState) zoomAt(factor float64, px, py float64) {
	v := a.State.Get()
	if v.Zoom <= 0 {
		return
	}
	v.ZoomAt(factor, px, py)
	a.beginZoomAnim(v, px, py, false)
}

// rotate 顺时针旋转 90°，只影响显示不写回文件。
func (a *AppState) rotate() {
	a.cancelZoomAnim()
	a.ClearTile() // 旋转后显示坐标变了，区域块坐标对不上，先退回整图
	prev := a.turn
	a.turn = a.turn.Next()
	if a.baseStore != nil {
		rotated := domain.RotateStore(a.baseStore, a.turn)
		a.rgba = rotated
		a.bm = ui.NewBitmap(rotated.RGBAImage())
	}
	v := a.State.Get()
	// 源尺寸跟着旋转档位交换宽高，不能用底图像素尺寸：底图是缩放后的预览。
	w, h := v.ImgW, v.ImgH
	if prev.SwapsAxes() {
		w, h = h, w // 还原到未手动旋转的基方向
	}
	if a.turn.SwapsAxes() {
		w, h = h, w
	}
	v.ImgW, v.ImgH = w, h
	v.Reset()
	v.Resolve()
	v.Center()
	a.changed(v)
}

// sampleAt 在画布坐标取色，更新取色标签（纯采样，无 IO）。
func (a *AppState) sampleAt(px, py float64) {
	v := a.State.Get()
	sx, sy := v.CanvasToSource(px, py)
	if a.rgba == nil && a.tileStore == nil {
		a.PickLbl.Set("取色不可用（无解码像素）")
		return
	}
	if p, ok := a.pickSource(int(sx), int(sy)); ok {
		a.PickLbl.Set(p.Hex() + " " + p.RGB() + " " + p.HSL())
	} else {
		a.PickLbl.Set("—")
	}
}

// pickSource 按显示源坐标取色：点落在高清区域块内时取块内像素（更清晰），
// 否则回落到整图底图。返回的 SX/SY 始终是整图显示坐标（取色放大镜用）。
func (a *AppState) pickSource(sx, sy int) (domain.Picked, bool) {
	if a.rgba == nil && a.tileStore == nil {
		return domain.Picked{}, false
	}
	v := a.State.Peek()
	if v.ImgW <= 0 || v.ImgH <= 0 || sx < 0 || sy < 0 || float64(sx) >= v.ImgW || float64(sy) >= v.ImgH {
		return domain.Picked{}, false
	}
	if a.tileStore != nil && a.tileRegion.ContainsPoint(sx, sy) {
		if p, ok := a.tileStore.Sample(sx-a.tileRegion.X, sy-a.tileRegion.Y); ok {
			p.SX, p.SY = uint32(sx), uint32(sy)
			return p, true
		}
	}
	if a.rgba == nil {
		return domain.Picked{}, false
	}
	bx, by := a.basePixel(sx, sy)
	if p, ok := a.rgba.Sample(bx, by); ok {
		p.SX, p.SY = uint32(sx), uint32(sy) // 始终回报显示源坐标
		return p, true
	}
	return domain.Picked{}, false
}

// basePixel 把显示源坐标映射到整图底图的像素坐标（底图是视口 2× 的缩放预览）。
func (a *AppState) basePixel(sx, sy int) (int, int) {
	if a.rgba == nil {
		return sx, sy
	}
	v := a.State.Peek()
	bw, bh := a.rgba.Bounds()
	if bw <= 0 || bh <= 0 || v.ImgW <= 0 || v.ImgH <= 0 {
		return sx, sy
	}
	x := int(float64(sx) * float64(bw) / v.ImgW)
	y := int(float64(sy) * float64(bh) / v.ImgH)
	if x < 0 {
		x = 0
	} else if x >= bw {
		x = bw - 1
	}
	if y < 0 {
		y = 0
	} else if y >= bh {
		y = bh - 1
	}
	return x, y
}

// magnify 以显示源坐标为中心取 5×5 像素放大图；有高清块时从块内读，放大镜更清晰。
func (a *AppState) magnify(sx, sy int) *image.RGBA {
	if a.tileStore != nil && a.tileRegion.ContainsPoint(sx, sy) {
		return a.tileStore.MagnifyPixels(sx-a.tileRegion.X, sy-a.tileRegion.Y, 2, 16)
	}
	if a.rgba == nil {
		return nil
	}
	bx, by := a.basePixel(sx, sy)
	return a.rgba.MagnifyPixels(bx, by, 2, 16)
}

// pickAt 返回画布坐标下的源像素。
func (a *AppState) pickAt(px, py float64) (domain.Picked, bool) {
	if a.rgba == nil && a.tileStore == nil {
		return domain.Picked{}, false
	}
	v := a.State.Peek()
	sx, sy := v.CanvasToSource(px, py)
	return a.pickSource(int(sx), int(sy))
}

// paint 按 domain.ViewState 把位图画在元素框内，并绘制右下角导航图。
func (a *AppState) paint(p *ui.Painter, r ui.Rect) {
	v := a.State.Get()
	if a.zoomAnim != nil && a.zoomAnim.Active() {
		sampled, moving := a.zoomAnim.Sample(p.Now(), p.ReduceMotion())
		v = sampled
		if moving {
			p.AnimationFrame() // 逐帧请求重绘，不依赖 Signal 或定时器
		}
	}
	box := ui.Rect{
		X: r.X + float32(v.OffsetX),
		Y: r.Y + float32(v.OffsetY),
		W: float32(v.ImgW * v.Zoom),
		H: float32(v.ImgH * v.Zoom),
	}
	if a.bm != nil {
		// 只把图片与画布相交的部分画到画布内。MyGo 的 Overflow(Clip) 不会裁剪
		// Draw 回调里的直接绘制，放大/平移后整张 Bitmap 会溢出并盖住标题栏；
		// 用 ImageRegion 按可见矩形取样，既不溢出，也省掉视口外像素的绘制。
		// box 按显示源尺寸算，位图源矩形要按位图自身像素尺寸映射（底图可能是缩放预览）。
		visible := box.Intersect(r)
		if !visible.Empty() && box.W > 0 && box.H > 0 {
			if bw, bh := a.bm.Size(); bw > 0 && bh > 0 {
				src := visibleSourceRect(box, visible, float32(bw), float32(bh))
				p.ImageRegion(a.bm, src, visible)
			}
		}
	}
	// 高清区域块叠在底图之上：只覆盖它对应的源区域，其余部分继续由底图兜底。
	if a.tileBmp != nil && !a.tileRegion.Empty() && a.turn == domain.TurnNone {
		tb := tileDestRect(box, a.tileRegion, v.Zoom)
		visible := tb.Intersect(r)
		if !visible.Empty() && tb.W > 0 && tb.H > 0 {
			src := visibleSourceRect(tb, visible, float32(a.tileRegion.W), float32(a.tileRegion.H))
			p.ImageRegion(a.tileBmp, src, visible)
		}
	}
	if domain.MinimapNeeded(v) {
		mx, my, mw, mh := domain.MinimapRect(v)
		rect := ui.Rect{X: r.X + float32(mx), Y: r.Y + float32(my), W: float32(mw), H: float32(mh)}
		p.Fill(rect, s.Palette.Surface, 4)
		fw, fh := domain.MinimapFrameSize(v.ImgW, v.ImgH)
		if a.minimap != nil {
			p.Image(a.minimap, ui.Rect{X: rect.X + 1, Y: rect.Y + 1, W: float32(fw), H: float32(fh)}, ui.FillBox)
		}
		p.Border(rect, s.Palette.Border, 1, 4)
		vx, vy, vw, vh := domain.MinimapViewportRect(v, fw, fh)
		vr := ui.Rect{X: rect.X + 1 + float32(vx), Y: rect.Y + 1 + float32(vy), W: float32(vw), H: float32(vh)}
		if vr.W > 0 && vr.H > 0 {
			// 视口框只描边不填充（对齐 Rust minimap.rs）：实心会盖住缩略图内容。
			p.Border(vr, s.Palette.Accent, 2, 2)
		}
	}
}

// visibleSourceRect 把画布内的可见矩形映射回位图源坐标。
// box 是整张图在画布坐标系里应占的矩形，visible 是它与画布的交集。
func visibleSourceRect(box, visible ui.Rect, iw, ih float32) ui.Rect {
	return ui.Rect{
		X: (visible.X - box.X) * iw / box.W,
		Y: (visible.Y - box.Y) * ih / box.H,
		W: visible.W * iw / box.W,
		H: visible.H * ih / box.H,
	}
}

// tileDestRect 把源图区域换算成画布矩形（跟随整图 box 的缩放/平移）。
func tileDestRect(box ui.Rect, region domain.Region, zoom float64) ui.Rect {
	return ui.Rect{
		X: box.X + float32(float64(region.X)*zoom),
		Y: box.Y + float32(float64(region.Y)*zoom),
		W: float32(float64(region.W) * zoom),
		H: float32(float64(region.H) * zoom),
	}
}

// View 返回视图函数，可直接交给 ui.NewTester 或包装成窗口 Content。
func View(a *AppState) func() {
	return func() {
		applyViewerTheme(ui.Current())
		ui.Column().Style(pageStyle).Children(func() {
			ui.Row().Style(barStyle).Children(func() {
				ui.Button("Fit").Label("Fit").Style(flatButton).OnClick(a.fit)
				ui.Button("Zoom In").Label("Zoom In").Style(flatButton).OnClick(func() {
					v := a.State.Get()
					a.zoomAt(1.25, v.ViewW/2, v.ViewH/2)
				})
				ui.Button("Zoom Out").Label("Zoom Out").Style(flatButton).OnClick(func() {
					v := a.State.Get()
					a.zoomAt(0.8, v.ViewW/2, v.ViewH/2)
				})
				ui.Spacer()
				ui.Text(a.ZoomLbl).Style(labelStyle).Label("Zoom level")
			})

			a.canvas = ui.Box().Style(canvasStyle).
				Draw(a.paint).
				Tooltip("滚轮缩放 · 拖动平移 · 单击取色").
				OnScroll(func(e ui.ScrollEvent) bool {
					f := 0.9
					if e.DY < 0 {
						f = 1.1
					}
					a.zoomAt(f, float64(e.X), float64(e.Y))
					return true
				}).
				OnPointer(func(e ui.PointerEvent) {
					switch e.Kind {
					case ui.PointerPress:
						if e.Button != 0 {
							return
						}
						a.drag, a.lastX, a.lastY, a.moved = true, e.X, e.Y, 0
					case ui.PointerMove:
						if !a.drag {
							return
						}
						dx, dy := e.X-a.lastX, e.Y-a.lastY
						a.moved += abs32(dx) + abs32(dy)
						a.lastX, a.lastY = e.X, e.Y
						v := a.State.Get()
						v.Pan(float64(dx), float64(dy))
						a.changed(v)
					case ui.PointerRelease:
						if !a.drag {
							return
						}
						a.drag = false
						if a.moved < 3 {
							a.sampleAt(float64(e.X), float64(e.Y))
						}
					case ui.PointerCancel:
						a.drag = false
					}
				})

			ui.Row().Style(statusBarStyle).Children(func() {
				ui.Textf("zoom %s", a.ZoomLbl).Style(labelStyle)
				ui.Textf("pick %s", a.PickLbl).Style(labelStyle).Label("domain.Picked color")
			})
			ui.Text("滚轮缩放 · 拖动平移 · 单击取色").Style(s.Of(hintStyle, s.Padding(8, 12)))
		})
	}
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// 保留 fmt 引用（测试辅助格式）。
var _ = fmt.Sprintf
