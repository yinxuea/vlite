// Package viewer 的显示加载路径：用 WIC 直解出目标分辨率的 BGRA，
// 应用 EXIF 方向后同时生成 MyGo 可绘制的 Bitmap 与供取色采样的像素缓存。
// 这条路径取代评估阶段"stdlib 整图解码 + 另存 RGBA"的临时方案。
package viewerui

import (
	"errors"
	"fmt"
	"image"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"strings"

	gavif "github.com/gen2brain/gav1d/avif"
	"github.com/yinxuea/vlite-go/internal/platform/wic"
	"github.com/yinxuea/vlite-go/internal/tools/viewer/domain"
	"github.com/yinxuea/vlite-go/internal/ui/window"

	"github.com/egoist/mygo/ui"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

// MaxFallbackPixels 是静态 WebP / AVIF 兜底整帧解码的像素预算：32MP ≈ 128MB RGBA 峰值。
// 超过就不试，免得把内存打满（对齐 Rust MAX_FALLBACK_PIXELS）。
const MaxFallbackPixels = 32_000_000

// errWebPTooLarge 是静态 WebP 兜底超出像素预算时的提示，文案对齐 Rust decode_webp_fallback。
var errWebPTooLarge = errors.New("图片过大，且当前系统缺少 WebP 解码器，无法解码")

// errAVIFTooLarge 是纯 Go AVIF 兜底超出像素预算时的提示。
var errAVIFTooLarge = errors.New("AVIF 图片过大，超出安全解码像素预算")

// isWebP 按扩展名判断是否走静态 WebP 兜底（解码分岔只在 UI 层，嗅探在 domain）。
func isWebP(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".webp")
}

// isAVIF 按扩展名判断是否走纯 Go AVIF 兜底（优先 WIC，缺 WIC 解码器时才进入）。
func isAVIF(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".avif")
}

// DecodeErrorText 把解码失败映射成面向用户的提示。
// WIC 找不到解码器时区分「格式不受支持 / 缺系统解码扩展」与「文件损坏」，
// 避免一律说「数据已损坏」误导用户。
func DecodeErrorText(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, errAVIFTooLarge) {
		return err.Error()
	}
	if errors.Is(err, wic.ErrUnsupported) {
		return "无法解码：格式不受支持，或系统缺少对应的图片解码扩展（如 HEVC）；文件也可能已损坏。"
	}
	msg := strings.TrimSpace(err.Error())
	if msg == "" {
		return "图片加载失败"
	}
	return "图片加载失败：" + msg
}

// DecodedView 是一次开窗所需的全部解码产物。
type DecodedView struct {
	State domain.ViewState
	Store *domain.RGBAStore
	Bmp   *ui.Bitmap
}

// MaxDisplayEdge 是底图解码目标长边的上限（物理像素）。
// 防止超高 DPI 或超宽视口下 longEdge * dpi * 2 失控，内存仍恒定在可控范围。
const MaxDisplayEdge = 4096

// LoadForDisplay 从文件解码出显示位图、取色像素与 fit 状态（scaleFactor=1 的包装）。
func LoadForDisplay(path string, viewW, viewH float64) (DecodedView, error) {
	return LoadForDisplayWithScale(path, viewW, viewH, 1)
}

// LoadForDisplayWithScale 按逻辑视口与 DPI 解码出显示位图、取色像素与 fit 状态。
// 目标长边取视口较长边 × max(scaleFactor,1) × 2：即 2× 物理像素余量，
// 保证 HiDPI 下 1:1 与适度放大时底图密度足够；上限 MaxDisplayEdge 防止内存失控。
// WIC 在解码阶段就按目标尺寸出像素，不做"先整图再缩放"；解码后按 EXIF 方向校正。
// State 的源尺寸取文件头真实显示尺寸（含 EXIF 方向），底图只是整图预览；
// 继续放大到超过底图密度时，Controller 会按视口 ROI 重解高清块叠在底图上。
func LoadForDisplayWithScale(path string, viewW, viewH, scaleFactor float64) (DecodedView, error) {
	longEdge := viewW
	if viewH > longEdge {
		longEdge = viewH
	}
	if longEdge < 1 {
		return DecodedView{}, fmt.Errorf("invalid viewport %.0fx%.0f", viewW, viewH)
	}
	dpi := scaleFactor
	if dpi < 1 || math.IsNaN(dpi) || math.IsInf(dpi, 0) {
		dpi = 1
	}
	edge := longEdge * dpi * 2
	if edge > MaxDisplayEdge {
		edge = MaxDisplayEdge
	}
	store, err := decodeStore(path, uint32(math.Round(edge)))
	if err != nil {
		return DecodedView{}, err
	}
	sw, sh := store.Bounds()
	if sw == 0 || sh == 0 {
		return DecodedView{}, fmt.Errorf("invalid decoded image %dx%d", sw, sh)
	}
	// ViewState 的源尺寸必须是图片真实显示尺寸（文件头 + EXIF 方向），不是
	// 视口 2× 的底图像素尺寸：否则大图 1:1 会被当成 1/3，ROI 与缩放百分比都错。
	// 底图只是整图预览，绘制/取色各自按 store 尺寸映射。
	srcW, srcH := sourceSizeFor(path, store)
	v := domain.NewViewState(float64(srcW), float64(srcH), viewW, viewH)
	v.ScaleFactor = dpi
	v.Resolve()
	v.Center()
	return DecodedView{
		State: v,
		Store: store,
		Bmp:   ui.NewBitmap(store.RGBAImage()),
	}, nil
}

// sourceSizeFor 取图片真实显示尺寸（文件头 + EXIF 方向）；宽高比与解码底图
// 不一致或读不到文件头时退回底图像素尺寸，避免把画面拉伸变形。
func sourceSizeFor(path string, store *domain.RGBAStore) (int, int) {
	sw, sh := store.Bounds()
	if w, h, ok := domain.ImageSize(path); ok && w > 0 && h > 0 && sameAspect(w, h, sw, sh) {
		return w, h
	}
	return sw, sh
}

// previewViewState 为预取的低清预览构造视图状态（源尺寸仍取真实显示尺寸）。
func previewViewState(path string, store *domain.RGBAStore, viewW, viewH float64) domain.ViewState {
	w, h := sourceSizeFor(path, store)
	return domain.NewViewState(float64(w), float64(h), viewW, viewH)
}

// loadPreviewStore 按目标长边解码整张低清预览，供邻居预取与翻页首帧占位。
func loadPreviewStore(path string, edge uint32) (*domain.RGBAStore, error) {
	if edge == 0 {
		edge = domain.PreviewEdge
	}
	return decodeStore(path, edge)
}

// sameAspect 判断文件头尺寸与解码底图宽高比是否一致（容忍缩放取整误差）。
// 不一致（如 ICO 目录条目与选中的帧尺寸不同）时退回底图尺寸，避免拉伸画面。
func sameAspect(w1, h1, w2, h2 int) bool {
	if w1 <= 0 || h1 <= 0 || w2 <= 0 || h2 <= 0 {
		return false
	}
	a1, a2 := float64(w1)/float64(h1), float64(w2)/float64(h2)
	return math.Abs(a1-a2) <= math.Max(a1, a2)*0.02
}

// LoadThumb 按目标边长解码缩略图（应用 EXIF 方向），供缩略图条与导航图使用。
func LoadThumb(path string, edge uint32) (*ui.Bitmap, error) {
	store, err := decodeStore(path, edge)
	if err != nil {
		return nil, err
	}
	return ui.NewBitmap(store.RGBAImage()), nil
}

// decodeStore 用 WIC 解码并按 EXIF 方向校正，返回 BGRA 存储。
// ICO 走专用解码：WIC 不认 PNG 载荷且只取第一帧（多尺寸图标会拿到最小的）。
func decodeStore(path string, maxEdge uint32) (*domain.RGBAStore, error) {
	if domain.IsICO(path) {
		if store, err := decodeICOStore(path, maxEdge); err == nil {
			return store, nil
		}
		// 自定义解不了的罕见 ICO（如压缩位深）再退回 WIC 的经典路径。
	}
	r, err := wic.DecodeScaled(path, maxEdge)
	if err != nil {
		// Win10 的 WIC 默认没有 WebP 解码器（要装 Store 扩展才有）：
		// 静态 WebP 退回 x/image/webp 整帧解码，再按 maxEdge 等比缩小。
		if isWebP(path) {
			sw, sh, ok := domain.ImageSize(path)
			if ok && sw > 0 && sh > 0 {
				region := domain.Region{X: 0, Y: 0, W: sw, H: sh}
				outW, outH := fitDisplayEdge(sw, sh, maxEdge)
				store, ferr := decodeStaticWebP(path, region, sw, sh, outW, outH)
				if ferr == nil {
					return fitRGBAStore(store, maxEdge), nil
				}
				if errors.Is(ferr, errWebPTooLarge) {
					return nil, ferr
				}
				return nil, fmt.Errorf("%w（WebP 兜底解码失败：%v）", err, ferr)
			}
			// 读不到文件头尺寸：先整帧解出实际尺寸，再按 maxEdge 等比缩小。
			store, ferr := decodeStaticWebP(path, domain.Region{}, 0, 0, 0, 0)
			if ferr == nil {
				return fitRGBAStore(store, maxEdge), nil
			}
			if errors.Is(ferr, errWebPTooLarge) {
				return nil, ferr
			}
			return nil, fmt.Errorf("%w（WebP 兜底解码失败：%v）", err, ferr)
		}
		// 多数 Windows 未安装 WIC AVIF 解码扩展：用纯 Go gav1d 兜底，
		// 先按目标显示尺寸等比缩小再返回 BGRA 存储。
		if isAVIF(path) {
			store, ferr := decodeStaticAVIF(path, domain.Region{}, 0, 0, 0, 0)
			if ferr == nil {
				return fitRGBAStore(store, maxEdge), nil
			}
			if errors.Is(ferr, errAVIFTooLarge) {
				return nil, ferr
			}
			return nil, fmt.Errorf("%w（AVIF 兜底解码失败：%v）", err, ferr)
		}
		return nil, err
	}
	w, h := int(r.Width), int(r.Height)
	if w == 0 || h == 0 || len(r.BGRA) < w*h*4 {
		return nil, fmt.Errorf("invalid decoded image %dx%d", w, h)
	}
	store := domain.NewBGRAStore(r.BGRA, w, h)
	orientation := domain.ExifOrientation(path)
	return domain.OrientStore(store, orientation), nil
}

// GeometryFromHeader 用文件头尺寸预构造 fit 状态；失败时用视口尺寸占位（不可见）。
func GeometryFromHeader(path string, viewW, viewH float64) domain.ViewState {
	w, h, ok := domain.ImageSize(path)
	if ok && w > 0 && h > 0 {
		return domain.NewViewState(float64(w), float64(h), viewW, viewH)
	}
	return domain.NewViewState(viewW, viewH, viewW, viewH)
}

// decodeICOStore 解码 ICO 最佳帧，并按底图目标边长等比缩小（不放大）。
func decodeICOStore(path string, maxEdge uint32) (*domain.RGBAStore, error) {
	img, err := domain.DecodeICO(path)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("invalid ICO image %dx%d", w, h)
	}
	nw, nh := fitDisplayEdge(w, h, maxEdge)
	if nw == w && nh == h {
		return domain.NewRGBAStore(img), nil
	}
	out := image.NewRGBA(image.Rect(0, 0, nw, nh))
	xdraw.ApproxBiLinear.Scale(out, out.Bounds(), img, b, xdraw.Src, nil)
	return domain.NewRGBAStore(out), nil
}

// decodeICORegionStore 解码 ICO 最佳帧后按 ROI 裁剪并缩放到目标尺寸（对照 Rust decode_ico）。
func decodeICORegionStore(path string, region domain.Region, outW, outH int) (*domain.RGBAStore, error) {
	img, err := domain.DecodeICO(path)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("invalid ICO image %dx%d", w, h)
	}
	// region 按显示源尺寸算；若实际选中的帧与目录最佳项尺寸不同则按比例映射。
	sw, sh := w, h
	if hw, hh, ok := domain.ImageSize(path); ok && hw > 0 && hh > 0 {
		sw, sh = hw, hh
	}
	scale := func(v, from, to int) int {
		return int(int64(v) * int64(to) / int64(from))
	}
	x0 := scale(region.X, sw, w)
	y0 := scale(region.Y, sh, h)
	x1 := scale(region.X+region.W, sw, w)
	y1 := scale(region.Y+region.H, sh, h)
	if x1 <= x0 {
		x1 = x0 + 1
	}
	if y1 <= y0 {
		y1 = y0 + 1
	}
	crop := image.Rect(x0, y0, x1, y1).Intersect(b)
	if crop.Empty() {
		return nil, fmt.Errorf("ICO 区域 %+v 超出图片范围", region)
	}
	out := image.NewRGBA(image.Rect(0, 0, outW, outH))
	xdraw.ApproxBiLinear.Scale(out, out.Bounds(), img, crop, xdraw.Src, nil)
	return domain.NewRGBAStore(out), nil
}

// fitDisplayEdge 只在源图超过 maxEdge 时等比缩小（不放大），与 WIC fitInto 一致。
func fitDisplayEdge(w, h int, maxEdge uint32) (int, int) {
	if maxEdge == 0 || w <= 0 || h <= 0 {
		return w, h
	}
	s := math.Min(math.Min(float64(maxEdge)/float64(w), float64(maxEdge)/float64(h)), 1)
	nw := int(math.Max(1, math.Round(float64(w)*s)))
	nh := int(math.Max(1, math.Round(float64(h)*s)))
	return nw, nh
}

// fitRGBAStore 把整图存储按 maxEdge 等比缩小（不放大），读不到文件头尺寸时用。
func fitRGBAStore(store *domain.RGBAStore, maxEdge uint32) *domain.RGBAStore {
	w, h := store.Bounds()
	nw, nh := fitDisplayEdge(w, h, maxEdge)
	if nw == w && nh == h {
		return store
	}
	src := store.RGBAImage()
	out := image.NewRGBA(image.Rect(0, 0, nw, nh))
	xdraw.ApproxBiLinear.Scale(out, out.Bounds(), src, src.Bounds(), xdraw.Src, nil)
	return domain.NewRGBAStore(out)
}

// decodeStaticWebP 用 x/image/webp 整帧兜底解码静态 WebP（WIC 失败时用）：
// 按显示源尺寸 sourceW×sourceH 把 region 比例映射到实际帧，裁切并缩放到
// outW×outH，返回 RGBA 存储。region 为空表示整图；outW/outH <= 0 时保持裁切后
// 的原尺寸。预算按显示源尺寸在解码前拦截，解码后再按实际帧尺寸兜底校验。
// 与 Rust decode_via_image_crate 对齐：ICO 与静态 WebP 共用“整帧解码 + ROI 裁切缩放”思路。
func decodeStaticWebP(path string, region domain.Region, sourceW, sourceH, outW, outH int) (*domain.RGBAStore, error) {
	if sourceW > 0 && sourceH > 0 && int64(sourceW)*int64(sourceH) > MaxFallbackPixels {
		return nil, errWebPTooLarge
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("WebP 解码失败：%w", err)
	}
	defer f.Close()
	img, err := webp.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("WebP 解码失败：%w", err)
	}
	b := img.Bounds()
	actualW, actualH := b.Dx(), b.Dy()
	if actualW <= 0 || actualH <= 0 {
		return nil, fmt.Errorf("WebP 解码失败：无效尺寸 %dx%d", actualW, actualH)
	}
	// 文件头尺寸可能不可信：整帧解码后再按实际像素挡一次预算。
	if int64(actualW)*int64(actualH) > MaxFallbackPixels {
		return nil, errWebPTooLarge
	}
	if sourceW <= 0 || sourceH <= 0 {
		sourceW, sourceH = actualW, actualH
	}
	return cropScaleStore(img, region, sourceW, sourceH, outW, outH), nil
}

// decodeStaticAVIF 用纯 Go gav1d 兜底解码 AVIF（WIC 缺 AVIF 解码扩展时启用）。
// 与 WebP 兜底同样受 MaxFallbackPixels 预算约束，并支持按显示源尺寸映射 ROI；
// AutoRotate 应用 clap/irot/imir 变换，保证旋转后的 AVIF 朝向正确。
func decodeStaticAVIF(path string, region domain.Region, sourceW, sourceH, outW, outH int) (*domain.RGBAStore, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("AVIF 解码失败：%w", err)
	}
	defer f.Close()
	//  DecodeConfig 只读容器头，先按文件头尺寸挡一次超大图，避免盲目分配像素。
	if cfg, cerr := gavif.DecodeConfig(f); cerr == nil && cfg.Width > 0 && cfg.Height > 0 {
		if int64(cfg.Width)*int64(cfg.Height) > MaxFallbackPixels {
			return nil, errAVIFTooLarge
		}
	}
	if _, serr := f.Seek(0, 0); serr != nil {
		return nil, fmt.Errorf("AVIF 解码失败：%w", serr)
	}
	img, err := gavif.Decode(f, gavif.Options{AutoRotate: true})
	if err != nil {
		return nil, fmt.Errorf("AVIF 解码失败：%w", err)
	}
	b := img.Bounds()
	actualW, actualH := b.Dx(), b.Dy()
	if actualW <= 0 || actualH <= 0 {
		return nil, fmt.Errorf("AVIF 解码失败：无效尺寸 %dx%d", actualW, actualH)
	}
	if int64(actualW)*int64(actualH) > MaxFallbackPixels {
		return nil, errAVIFTooLarge
	}
	if sourceW <= 0 || sourceH <= 0 {
		sourceW, sourceH = actualW, actualH
	}
	return cropScaleStore(img, region, sourceW, sourceH, outW, outH), nil
}

// cropScaleStore 按显示源尺寸把 region 比例映射到实际帧，裁切并缩放到 outW×outH。
func cropScaleStore(img image.Image, region domain.Region, sourceW, sourceH, outW, outH int) *domain.RGBAStore {
	b := img.Bounds()
	actualW, actualH := b.Dx(), b.Dy()
	if region.Empty() {
		region = domain.Region{X: 0, Y: 0, W: sourceW, H: sourceH}
	}
	// region 按显示源尺寸给；实际帧尺寸可能与显示源尺寸不同，按比例映射到实际帧。
	mapCoord := func(v, from, to int) int {
		if from <= 0 {
			return 0
		}
		return int(int64(v) * int64(to) / int64(from))
	}
	x := window.ClampInt(mapCoord(region.X, sourceW, actualW), 0, actualW-1)
	y := window.ClampInt(mapCoord(region.Y, sourceH, actualH), 0, actualH-1)
	w := window.ClampInt(mapCoord(region.W, sourceW, actualW), 1, actualW-x)
	h := window.ClampInt(mapCoord(region.H, sourceH, actualH), 1, actualH-y)
	crop := image.Rect(x, y, x+w, y+h).Add(b.Min)
	if outW <= 0 || outH <= 0 {
		outW, outH = w, h
	}
	if crop == b && outW == w && outH == h {
		// 整帧原尺寸：省掉缩放，直接转成 *image.RGBA。
		return domain.NewRGBAStore(toRGBA(img))
	}
	out := image.NewRGBA(image.Rect(0, 0, outW, outH))
	xdraw.ApproxBiLinear.Scale(out, out.Bounds(), img, crop, xdraw.Src, nil)
	return domain.NewRGBAStore(out)
}

// toRGBA 把任意 image.Image 转成同尺寸、原点为 0 的 *image.RGBA（预乘 alpha）。
func toRGBA(img image.Image) *image.RGBA {
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Bounds(), img, b.Min, draw.Src)
	return out
}

// decodeRegionStore 只解码显示坐标系下的源图区域 region 并缩放到 outW×outH，
// 返回 BGRA 存储。仅用于 EXIF 方向为 1 的静态图（带方向的图 ROI 坐标对不上）。
func decodeRegionStore(path string, region domain.Region, outW, outH int) (*domain.RGBAStore, error) {
	if region.Empty() || outW < 1 || outH < 1 {
		return nil, fmt.Errorf("invalid region %dx%d at %d,%d -> %dx%d", region.W, region.H, region.X, region.Y, outW, outH)
	}
	if domain.IsICO(path) {
		if store, err := decodeICORegionStore(path, region, outW, outH); err == nil {
			return store, nil
		}
		// 自定义 ICO 区域裁剪失败时退回 WIC 区域解码（经典 BMP 载荷可能仍可用）。
	}
	r, err := wic.DecodeRegion(path, wic.Rect{
		X:      int32(region.X),
		Y:      int32(region.Y),
		Width:  int32(region.W),
		Height: int32(region.H),
	}, uint32(outW), uint32(outH))
	if err != nil {
		// 静态 WebP 兜底：整帧解码后按显示源尺寸把 ROI 比例映射到实际帧，
		// 裁切并缩放到 outW×outH（对齐 Rust decode_via_image_crate）。
		if isWebP(path) {
			sw, sh, ok := domain.ImageSize(path)
			if !ok || sw <= 0 || sh <= 0 {
				sw, sh = 0, 0
			}
			store, ferr := decodeStaticWebP(path, region, sw, sh, outW, outH)
			if ferr == nil {
				return store, nil
			}
			if errors.Is(ferr, errWebPTooLarge) {
				return nil, ferr
			}
			return nil, fmt.Errorf("%w（WebP 兜底解码失败：%v）", err, ferr)
		}
		// AVIF 区域解码同样走纯 Go 兜底，按显示源尺寸映射 ROI 后裁切缩放。
		if isAVIF(path) {
			sw, sh, ok := domain.ImageSize(path)
			if !ok || sw <= 0 || sh <= 0 {
				sw, sh = 0, 0
			}
			store, ferr := decodeStaticAVIF(path, region, sw, sh, outW, outH)
			if ferr == nil {
				return store, nil
			}
			if errors.Is(ferr, errAVIFTooLarge) {
				return nil, ferr
			}
			return nil, fmt.Errorf("%w（AVIF 兜底解码失败：%v）", err, ferr)
		}
		return nil, err
	}
	w, h := int(r.Width), int(r.Height)
	if w <= 0 || h <= 0 || len(r.BGRA) < w*h*4 {
		return nil, fmt.Errorf("invalid decoded region %dx%d", w, h)
	}
	return domain.NewBGRAStore(r.BGRA, w, h), nil
}

// ThumbFromStore 直接从已解码像素缩放出缩略图，不再对同一文件跑第二次 WIC 解码。
// store.RGBAImage() 有缓存，调用方先解码主图后这里是纯内存缩放，成本可忽略。
func ThumbFromStore(store *domain.RGBAStore, edge uint32) *ui.Bitmap {
	if store == nil {
		return nil
	}
	src := store.RGBAImage()
	if src == nil {
		return nil
	}
	w, h := store.Bounds()
	if w <= 0 || h <= 0 || edge == 0 {
		return nil
	}
	s := math.Min(math.Min(float64(edge)/float64(w), float64(edge)/float64(h)), 1)
	nw, nh := uint32(math.Max(1, math.Round(float64(w)*s))), uint32(math.Max(1, math.Round(float64(h)*s)))
	if nw >= uint32(w) && nh >= uint32(h) {
		return ui.NewBitmap(src)
	}
	dst := image.NewRGBA(image.Rect(0, 0, int(nw), int(nh)))
	// 直接按 Pix 行读源像素，避免 SetRGBA/At 的接口开销；RGBA 缓存已在此前生成。
	for y := 0; y < int(nh); y++ {
		sy := int(math.Min(float64(y)*float64(h)/float64(nh), float64(h-1)))
		srcRow := src.Pix[(sy+src.Rect.Min.Y)*src.Stride+src.Rect.Min.X*4:]
		dstRow := dst.Pix[y*dst.Stride:]
		for x := 0; x < int(nw); x++ {
			sx := int(math.Min(float64(x)*float64(w)/float64(nw), float64(w-1))) * 4
			copy(dstRow[x*4:x*4+4], srcRow[sx:sx+4])
		}
	}
	return ui.NewBitmap(dst)
}
