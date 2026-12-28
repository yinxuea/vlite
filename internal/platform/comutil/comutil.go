//go:build windows

// Package comutil 封装 Windows COM 的 vtable 调用与 GUID。
// 这里集中放 unsafe.Pointer 转换，go vet 的 unsafeptr 检查无法建模 COM vtable
// 调用，故本包不进 go vet（与 internal/platform/wic 同样处理）。
package comutil

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// GUID 是 COM 接口/类标识符。
type GUID struct {
	D1 uint32
	D2 uint16
	D3 uint16
	D4 [8]byte
}

var (
	ole32     = windows.NewLazySystemDLL("ole32.dll")
	pCoInit   = ole32.NewProc("CoInitializeEx")
	pCoCreate = ole32.NewProc("CoCreateInstance")
	pCoUninit = ole32.NewProc("CoUninitialize")
)

// CoInitialize 以单线程套间初始化 COM，返回是否需要 CoUninitialize。
func CoInitialize() bool {
	r, _, _ := pCoInit.Call(0, 2) // COINIT_APARTMENTTHREADED
	return int32(uint32(r)) >= 0
}

// CoUninitialize 反初始化 COM。
func CoUninitialize() { pCoUninit.Call() }

// CreateInstance 创建 COM 对象。
func CreateInstance(cls, iid *GUID) (uintptr, bool) {
	var obj uintptr
	hr, _, _ := pCoCreate.Call(
		uintptr(unsafe.Pointer(cls)), 0, 1,
		uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&obj)),
	)
	return obj, !Failed(hr)
}

// Call 调用对象 vtable 的第 i 个方法（IUnknown 的 0-2 之后从 3 开始）。
//
//go:uintptrescapes
func Call(obj uintptr, i int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Add(unsafe.Pointer(vtbl), i*int(unsafe.Sizeof(uintptr(0)))))
	var a [8]uintptr
	a[0] = obj
	n := copy(a[1:], args)
	r, _, _ := syscall.SyscallN(fn, a[:n+1]...)
	return r
}

// Failed 判断 HRESULT 是否失败。
func Failed(hr uintptr) bool { return int32(uint32(hr)) < 0 }
