//go:build windows

package hotreload

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

const (
	helperMarkerEnv = "VLITE_HOTRELOAD_TEST_MARKER"
	wmDestroy       = 0x0002
	swShowMinNoAct  = 7
)

var (
	testUser32              = syscall.NewLazyDLL("user32.dll")
	testProcRegisterClassW  = testUser32.NewProc("RegisterClassW")
	testProcCreateWindowExW = testUser32.NewProc("CreateWindowExW")
	testProcShowWindow      = testUser32.NewProc("ShowWindow")
	testProcGetMessageW     = testUser32.NewProc("GetMessageW")
	testProcTranslateMsg    = testUser32.NewProc("TranslateMessage")
	testProcDispatchMsg     = testUser32.NewProc("DispatchMessageW")
	testProcDefWindowProcW  = testUser32.NewProc("DefWindowProcW")
	testProcPostQuitMessage = testUser32.NewProc("PostQuitMessage")
)

type wndClassW struct {
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
}

type msg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      [2]int32
}

var helperWndProc uintptr

// TestRequestChildShutdownWindows 用真实 Win32 窗口验证 WM_CLOSE 能到达子进程的
// 窗口过程（对应 MyGo 的 OnClose / OnWillQuit 落盘路径），而不是被强杀跳过。
func TestRequestChildShutdownWindows(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "closed.txt")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestShutdownHelperWindows$")
	cmd.Env = append(os.Environ(), helperMarkerEnv+"="+marker)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()

	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(marker + ".ready"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("辅助窗口未在 5 秒内创建")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !requestChildShutdown(cmd.Process) {
		t.Fatal("requestChildShutdown 没有找到并通知子进程窗口")
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("辅助进程未正常退出: %v", err)
		}
	case <-time.After(shutdownGrace):
		t.Fatal("辅助进程未在优雅退出窗口内响应 WM_CLOSE")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("WM_CLOSE 回调未执行（未写入标记文件）: %v", err)
	}
}

// TestShutdownHelperWindows 仅作为 TestRequestChildShutdownWindows 的子进程运行。
func TestShutdownHelperWindows(t *testing.T) {
	marker := os.Getenv(helperMarkerEnv)
	if marker == "" {
		return
	}
	helperWndProc = syscall.NewCallback(func(hwnd, m, wp, lp uintptr) uintptr {
		switch uint32(m) {
		case wmClose:
			_ = os.WriteFile(marker, []byte("closed"), 0o644)
			testProcPostQuitMessage.Call(0)
			return 0
		case wmDestroy:
			return 0
		}
		r, _, _ := testProcDefWindowProcW.Call(hwnd, m, wp, lp)
		return r
	})
	name, err := syscall.UTF16PtrFromString("VLiteHotreloadShutdownTest")
	if err != nil {
		t.Fatal(err)
	}
	cls := wndClassW{LpfnWndProc: helperWndProc, LpszClassName: name}
	if r, _, _ := testProcRegisterClassW.Call(uintptr(unsafe.Pointer(&cls))); r == 0 {
		t.Fatal("RegisterClassW 失败")
	}
	hwnd, _, _ := testProcCreateWindowExW.Call(0, uintptr(unsafe.Pointer(name)), 0,
		0, 0, 0, 100, 100, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal("CreateWindowExW 失败")
	}
	testProcShowWindow.Call(hwnd, swShowMinNoAct)
	if err := os.WriteFile(marker+".ready", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var m msg
	for {
		r, _, _ := testProcGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		testProcTranslateMsg.Call(uintptr(unsafe.Pointer(&m)))
		testProcDispatchMsg.Call(uintptr(unsafe.Pointer(&m)))
	}
}
