//go:build windows

package hotreload

import (
	"os"
	"syscall"
	"unsafe"
)

// WM_CLOSE：投递给窗口后走 MyGo 的 ShouldClose → OnClose → OnClosed → OnWillQuit，
// 让窗口几何与配置正常落盘（proc.Kill 是 TerminateProcess，不会走任何消息）。
const wmClose = 0x0010

var (
	reloadUser32                 = syscall.NewLazyDLL("user32.dll")
	reloadProcEnumWindows        = reloadUser32.NewProc("EnumWindows")
	reloadProcGetWindowThreadPID = reloadUser32.NewProc("GetWindowThreadProcessId")
	reloadProcIsWindowVisible    = reloadUser32.NewProc("IsWindowVisible")
	reloadProcPostMessageW       = reloadUser32.NewProc("PostMessageW")
)

// requestChildShutdown 向子进程所有顶层可见窗口投递 WM_CLOSE；
// 返回是否找到并通知了至少一个窗口（没有窗口时交由调用方强杀兜底）。
func requestChildShutdown(proc *os.Process) bool {
	if proc == nil {
		return false
	}
	pid := uint32(proc.Pid)
	posted := 0
	enum := syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		var owner uint32
		reloadProcGetWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&owner)))
		if owner != pid {
			return 1
		}
		if r, _, _ := reloadProcIsWindowVisible.Call(hwnd); r == 0 {
			return 1
		}
		reloadProcPostMessageW.Call(hwnd, wmClose, 0, 0)
		posted++
		return 1
	})
	reloadProcEnumWindows.Call(enum, 0)
	return posted > 0
}
