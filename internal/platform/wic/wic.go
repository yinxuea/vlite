// Package wicdecode 用 purego 直接调用 Windows WIC，复刻 Rust image_decode.rs
// 的 decode_scaled 路径：解码阶段就按目标分辨率出像素，不做"先整图再缩放"。
// 这是 Go 侧的性能优化上限对照，不依赖 MyGo 的 ui.DecodeBitmapScaled。
//go:build windows

package wic

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/windows"
)

// ErrUnsupported 表示 WIC 找不到能解码该文件的编解码器：格式不受支持、
// 系统缺少对应解码扩展（如 HEVC/AVIF），或文件本身损坏。上层据此给出
// 比「数据已损坏」更准确的提示。
var ErrUnsupported = errors.New("WIC 不支持该图片格式或缺少解码器")

// fitInto 等价于 Rust fit_into：只在原图超过 maxEdge 时缩小，不放大。
func fitInto(w, h, maxEdge uint32) (uint32, uint32) {
	if w == 0 || h == 0 || maxEdge == 0 {
		return 0, 0
	}
	s := math.Min(math.Min(float64(maxEdge)/float64(w), float64(maxEdge)/float64(h)), 1)
	nw := uint32(math.Max(1, math.Round(float64(w)*s)))
	nh := uint32(math.Max(1, math.Round(float64(h)*s)))
	return nw, nh
}

type guid struct {
	d1 uint32
	d2 uint16
	d3 uint16
	d4 [8]byte
}

func g(d1 uint32, d2 uint16, d3 uint16, b [8]byte) guid { return guid{d1, d2, d3, b} }

var (
	// IID_IWICImagingFactory = ec5ec8a9-c395-4314-9c77-54d7a935ff70
	iidFactory = g(0xec5ec8a9, 0xc395, 0x4314, [8]byte{0x9c, 0x77, 0x54, 0xd7, 0xa9, 0x35, 0xff, 0x70})
	// GUID_WICPixelFormat32bppBGRA = 6fddc324-4e03-4bfe-b185-3d77768dc90f
	fmtBGRA = g(0x6fddc324, 0x4e03, 0x4bfe, [8]byte{0xb1, 0x85, 0x3d, 0x77, 0x76, 0x8d, 0xc9, 0x0f})
)

var (
	ole32     = syscall.NewLazyDLL("ole32.dll")
	pCoInit   = ole32.NewProc("CoInitializeEx")
	pCoCreate = ole32.NewProc("CoCreateInstance")
	pCoUninit = ole32.NewProc("CoUninitialize")
)

func utf16(s string) (*uint16, error) {
	return windows.UTF16PtrFromString(s)
}

//go:uintptrescapes
func comCall(obj uintptr, i int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Add(unsafe.Pointer(vtbl), i*int(unsafe.Sizeof(uintptr(0)))))
	var a [12]uintptr
	a[0] = obj
	n := copy(a[1:], args)
	r, _, _ := syscall.SyscallN(fn, a[:n+1]...)
	return r
}

var floatCalls sync.Map

// callFloat 调用带 double 参数的 COM 方法。Windows amd64 用 XMM 传浮点，
// syscall.SyscallN 不支持，purego.RegisterFunc 可以。
func callFloat(obj uintptr, i int, f float64, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Add(unsafe.Pointer(vtbl), i*int(unsafe.Sizeof(uintptr(0)))))
	v, ok := floatCalls.Load(fn)
	if !ok {
		var call func(uintptr, uintptr, uintptr, uintptr, uintptr, float64, uintptr) uintptr
		purego.RegisterFunc(&call, fn)
		v, _ = floatCalls.LoadOrStore(fn, call)
	}
	call := v.(func(uintptr, uintptr, uintptr, uintptr, uintptr, float64, uintptr) uintptr)
	return call(obj, args[0], args[1], args[2], args[3], f, args[4])
}

func failed(hr uintptr) bool { return int32(uint32(hr)) < 0 }

// Result 是解码结果：目标边长内的 BGRA 像素，与 Rust DecodedImage 对齐。
type Result struct {
	Width, Height uint32
	BGRA          []byte
}

// DecodeScaled 从文件解码并缩放到 maxEdge 边长以内，等价于 Rust decode_scaled。
func DecodeScaled(path string, maxEdge uint32) (Result, error) {
	return decodeScaled(path, maxEdge, 3) // WICBitmapInterpolationModeFant
}

// Rect 是源图像素矩形（左闭右开），对应 Rust PixelRect。
type Rect struct {
	X, Y, Width, Height int32
}

type wicRect struct {
	X, Y, Width, Height int32
}

// DecodeRegion 从文件解码源图区域 rect 并缩放到 outW×outH（BGRA），
// 对齐 Rust decode_wic_region：Clipper 先裁区域，Scaler 再缩放到目标尺寸。
// 输出只覆盖可见区域，放大查看大图时内存恒定在视口量级，不随倍率增长。
func DecodeRegion(path string, rect Rect, outW, outH uint32) (Result, error) {
	return decodeRegion(path, rect, outW, outH, 3) // WICBitmapInterpolationModeFant
}

func decodeRegion(path string, rect Rect, outW, outH, interp uint32) (Result, error) {
	var res Result
	if outW == 0 || outH == 0 {
		return res, errors.New("解码目标尺寸不能为 0")
	}
	if rect.Width <= 0 || rect.Height <= 0 {
		return res, errors.New("解码区域不能为空")
	}
	// 与 decodeScaled 相同：后台 goroutine 必须把 COM 生命周期钉在同一 OS 线程。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	r, _, _ := pCoInit.Call(0, 2) // COINIT_APARTMENTTHREADED
	initialized := int32(uint32(r)) >= 0
	if initialized {
		defer pCoUninit.Call()
	}

	var factory uintptr
	clsidFactory := g(0xcacaf262, 0x9370, 0x4615, [8]byte{0xa1, 0x3b, 0x9f, 0x55, 0x39, 0xda, 0x4c, 0x0a})
	if hr, _, _ := pCoCreate.Call(uintptr(unsafe.Pointer(&clsidFactory)), 0, 1, uintptr(unsafe.Pointer(&iidFactory)), uintptr(unsafe.Pointer(&factory))); failed(hr) {
		return res, errors.New("CoCreateInstance WIC failed")
	}
	defer comCall(factory, 2)

	wpath, err := utf16(path)
	if err != nil {
		return res, err
	}
	var decoder uintptr
	if hr := comCall(factory, 3, uintptr(unsafe.Pointer(wpath)), 0, 0x80000000, 0, uintptr(unsafe.Pointer(&decoder))); failed(hr) {
		return res, fmt.Errorf("%w (0x%08X)", ErrUnsupported, hr)
	}
	defer comCall(decoder, 2)

	var frame uintptr
	if hr := comCall(decoder, 13, 0, uintptr(unsafe.Pointer(&frame))); failed(hr) {
		return res, errors.New("GetFrame failed")
	}
	defer comCall(frame, 2)

	var sw, sh uint32
	comCall(frame, 3, uintptr(unsafe.Pointer(&sw)), uintptr(unsafe.Pointer(&sh))) // GetSize(idx 3)
	if sw == 0 || sh == 0 {
		return res, errors.New("invalid size")
	}
	// 夹回源图内，越界矩形交给 clipper 只会失败。
	x, y := rect.X, rect.Y
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	if x > int32(sw) {
		x = int32(sw)
	}
	if y > int32(sh) {
		y = int32(sh)
	}
	rw, rh := rect.Width, rect.Height
	if rw > int32(sw)-x {
		rw = int32(sw) - x
	}
	if rh > int32(sh)-y {
		rh = int32(sh) - y
	}
	if rw <= 0 || rh <= 0 {
		return res, errors.New("解码区域超出图片范围")
	}

	var clipper uintptr
	// CreateBitmapClipper(idx 12): out
	if hr := comCall(factory, 12, uintptr(unsafe.Pointer(&clipper))); failed(hr) {
		return res, errors.New("CreateBitmapClipper failed")
	}
	defer comCall(clipper, 2)
	wr := wicRect{X: x, Y: y, Width: rw, Height: rh}
	// Initialize(idx 8): source, WICRect*
	if hr := comCall(clipper, 8, frame, uintptr(unsafe.Pointer(&wr))); failed(hr) {
		return res, errors.New("clipper Initialize failed")
	}

	var scaler uintptr
	// CreateBitmapScaler(idx 11): out
	if hr := comCall(factory, 11, uintptr(unsafe.Pointer(&scaler))); failed(hr) {
		return res, errors.New("CreateBitmapScaler failed")
	}
	defer comCall(scaler, 2)
	// Initialize(idx 8): source, width, height, interpolation
	if hr := comCall(scaler, 8, clipper, uintptr(outW), uintptr(outH), uintptr(interp)); failed(hr) {
		return res, errors.New("scaler Initialize failed")
	}

	var conv uintptr
	// CreateFormatConverter(idx 10): out
	if hr := comCall(factory, 10, uintptr(unsafe.Pointer(&conv))); failed(hr) {
		return res, errors.New("CreateFormatConverter failed")
	}
	defer comCall(conv, 2)
	// Initialize(idx 8): source, dstFormat, dither, palette, alphaThreshold(double), paletteTranslate
	if hr := callFloat(conv, 8, 0, scaler, uintptr(unsafe.Pointer(&fmtBGRA)), 0, 0, 0); failed(hr) {
		return res, errors.New("converter Initialize failed")
	}

	res.Width, res.Height = outW, outH
	res.BGRA = make([]byte, int(outW)*int(outH)*4)
	// CopyPixels(idx 7): rect, stride, bufsize, buffer
	if hr := comCall(conv, 7, 0, uintptr(outW*4), uintptr(len(res.BGRA)), uintptr(unsafe.Pointer(&res.BGRA[0]))); failed(hr) {
		return Result{}, errors.New("CopyPixels failed")
	}
	return res, nil
}

// decodeScaled 是解码核心，interp 为 WICBitmapInterpolationMode（0 最近邻 / 1 线性 / 2 三次 / 3 Fant）。
func decodeScaled(path string, maxEdge uint32, interp uint32) (Result, error) {
	var res Result
	if maxEdge == 0 {
		return res, errors.New("maxEdge 不能为 0")
	}
	// COM 单元绑定在线程上；解码可能跑在后台 goroutine（异步开窗 / 缩略图），
	// Go 调度器会在函数调用间迁移 goroutine。必须在 CoInitializeEx 之前锁定 OS
	// 线程，直到 CoUninitialize 之后再解锁，确保整个 COM 生命周期在同一线程。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	r, _, _ := pCoInit.Call(0, 2) // COINIT_APARTMENTTHREADED
	initialized := int32(uint32(r)) >= 0
	if initialized {
		defer pCoUninit.Call()
	}

	var factory uintptr
	clsidFactory := g(0xcacaf262, 0x9370, 0x4615, [8]byte{0xa1, 0x3b, 0x9f, 0x55, 0x39, 0xda, 0x4c, 0x0a})
	if hr, _, _ := pCoCreate.Call(uintptr(unsafe.Pointer(&clsidFactory)), 0, 1, uintptr(unsafe.Pointer(&iidFactory)), uintptr(unsafe.Pointer(&factory))); failed(hr) {
		return res, errors.New("CoCreateInstance WIC failed")
	}
	defer comCall(factory, 2)

	wpath, err := utf16(path)
	if err != nil {
		return res, err
	}
	var decoder uintptr
	// CreateDecoderFromFilename(idx 3): filename, vendor, access, options, out
	if hr := comCall(factory, 3, uintptr(unsafe.Pointer(wpath)), 0, 0x80000000, 0, uintptr(unsafe.Pointer(&decoder))); failed(hr) {
		return res, fmt.Errorf("%w (0x%08X)", ErrUnsupported, hr)
	}
	defer comCall(decoder, 2)

	var frame uintptr
	// GetFrame(idx 13): IUnknown 0-2 + 10 个 IWICBitmapDecoder 方法中的第 11 个(index 13)
	if hr := comCall(decoder, 13, 0, uintptr(unsafe.Pointer(&frame))); failed(hr) {
		return res, errors.New("GetFrame failed")
	}
	defer comCall(frame, 2)

	var sw, sh uint32
	comCall(frame, 3, uintptr(unsafe.Pointer(&sw)), uintptr(unsafe.Pointer(&sh))) // GetSize(idx 3)
	if sw == 0 || sh == 0 {
		return res, errors.New("invalid size")
	}
	// 与 Rust fit_into 一致：只在需要时缩小，绝不放大；保持宽高比并四舍五入。
	w, h := fitInto(sw, sh, maxEdge)

	var scaler uintptr
	// CreateBitmapScaler(idx 11): out
	if hr := comCall(factory, 11, uintptr(unsafe.Pointer(&scaler))); failed(hr) {
		return res, errors.New("CreateBitmapScaler failed")
	}
	defer comCall(scaler, 2)
	// Initialize(idx 8): IUnknown 0-2 + IWICBitmapSource 3-7, then Initialize
	if hr := comCall(scaler, 8, frame, uintptr(w), uintptr(h), uintptr(interp)); failed(hr) {
		return res, errors.New("scaler Initialize failed")
	}

	var conv uintptr
	// CreateFormatConverter(idx 10): out
	if hr := comCall(factory, 10, uintptr(unsafe.Pointer(&conv))); failed(hr) {
		return res, errors.New("CreateFormatConverter failed")
	}
	defer comCall(conv, 2)
	// Initialize(idx 8): source, dstFormat, dither, palette, alphaThreshold(double), paletteTranslate
	if hr := callFloat(conv, 8, 0, scaler, uintptr(unsafe.Pointer(&fmtBGRA)), 0, 0, 0); failed(hr) {
		return res, errors.New("converter Initialize failed")
	}

	res.Width, res.Height = w, h
	res.BGRA = make([]byte, int(w)*int(h)*4)
	// CopyPixels(idx 7): rect, stride, bufsize, buffer
	if hr := comCall(conv, 7, 0, uintptr(w*4), uintptr(len(res.BGRA)), uintptr(unsafe.Pointer(&res.BGRA[0]))); failed(hr) {
		return res, errors.New("CopyPixels failed")
	}
	return res, nil
}
