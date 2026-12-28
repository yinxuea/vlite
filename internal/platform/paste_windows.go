//go:build windows

package platform

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32                  = windows.NewLazySystemDLL("user32.dll")
	procGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procShowWindow          = user32.NewProc("ShowWindow")
	procKeybdEvent          = user32.NewProc("keybd_event")
	procGetWindowPlacement  = user32.NewProc("GetWindowPlacement")
	procGetCursorPos        = user32.NewProc("GetCursorPos")
)

const (
	swRestore = 9
	vkControl = 0x11
	vkV       = 0x56
	keyEvtUp  = 0x0002
)

type winPlacement struct {
	Length           uint32
	Flags            uint32
	ShowCmd          uint32
	PtMinPosition    struct{ X, Y int32 }
	PtMaxPosition    struct{ X, Y int32 }
	RcNormalPosition struct{ Left, Top, Right, Bottom int32 }
}

// ForegroundWindow 返回当前前台窗口句柄（供快选小窗记住呼出前的目标窗口）。
func ForegroundWindow() uintptr {
	r, _, _ := procGetForegroundWindow.Call()
	return r
}

// CursorPos 返回当前鼠标光标位置（快选小窗在光标附近弹出）。
func CursorPos() (int, int) {
	var pt struct{ X, Y int32 }
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	return int(pt.X), int(pt.Y)
}

// PasteIntoForeground 尽力把焦点还给 hwnd 并发送 Ctrl+V。
// Windows 前台锁可能拒绝 SetForegroundWindow；调用方须在失败时提示用户手动粘贴。
func PasteIntoForeground(hwnd uintptr) error {
	if hwnd == 0 {
		return errors.New("没有记录呼出前的前台窗口")
	}
	// 若目标窗口最小化，先恢复再尝试置前。
	var wp winPlacement
	wp.Length = uint32(unsafe.Sizeof(wp))
	if r, _, _ := procGetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&wp))); r != 0 && wp.ShowCmd == 6 /* SW_MINIMIZE */ {
		_, _, _ = procShowWindow.Call(hwnd, swRestore)
	}
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	fg, _, _ := procGetForegroundWindow.Call()
	if fg != hwnd {
		return errors.New("Windows 拒绝了前台窗口切换，请手动按 Ctrl+V")
	}
	pressKey(vkControl, 0)
	pressKey(vkV, 0)
	pressKey(vkV, keyEvtUp)
	pressKey(vkControl, keyEvtUp)
	return nil
}

func pressKey(vk, flags uintptr) {
	_, _, _ = procKeybdEvent.Call(vk, 0, flags, 0)
}
