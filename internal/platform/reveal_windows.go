//go:build windows

package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/yinxuea/vlite-go/internal/platform/comutil"
)

var (
	modShell32             = windows.NewLazySystemDLL("shell32.dll")
	modOle32Reveal         = windows.NewLazySystemDLL("ole32.dll")
	procSHParseDisplayName = modShell32.NewProc("SHParseDisplayName")
	procSHOpenFolderSelect = modShell32.NewProc("SHOpenFolderAndSelectItems")
	procCoTaskMemFree      = modOle32Reveal.NewProc("CoTaskMemFree")
)

// OpenInExplorer 在资源管理器中打开 path 所在文件夹并尽量选中 path。
// 逐级回退，兼容不同桌面/会话状态与含空格、逗号、@ 等字符的路径：
//  1. Shell PIDL 定位并选中（SHParseDisplayName + SHOpenFolderAndSelectItems）；
//  2. ShellExecute 打开所在目录；
//  3. 直接启动 explorer.exe /select（不等待退出码，避免 /select 恒返回 1 的误报）。
func OpenInExplorer(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	var causes []string
	if err := selectInExplorer(abs); err != nil {
		causes = append(causes, err.Error())
	} else {
		return nil
	}
	dir := filepath.Dir(abs)
	if dir != abs {
		if err := OpenFolder(dir); err == nil {
			return nil
		} else {
			causes = append(causes, err.Error())
		}
	}
	// 最后兜底：把请求交给 explorer.exe，但绝不依据其退出码判定成败。
	// Windows 上 os.StartProcess 的 ProcAttr 不能为 nil（会解引用空指针），且 Files 必须恰好 3 个。
	proc, err := os.StartProcess("explorer.exe", []string{"explorer.exe", "/select,", `"` + abs + `"`}, &os.ProcAttr{
		Files: []*os.File{os.Stdin, os.Stdout, os.Stderr},
	})
	if err == nil {
		_ = proc.Release()
		return nil
	}
	causes = append(causes, err.Error())
	return fmt.Errorf("无法在资源管理器中定位：%v", causes)
}

// selectInExplorer 用 Shell 的 PIDL 接口打开所在文件夹并选中文件本身。
func selectInExplorer(abs string) error {
	name, err := windows.UTF16PtrFromString(abs)
	if err != nil {
		return err
	}
	// COM 单元绑定 OS 线程；后台 goroutine 调用时须锁住线程直到 COM 释放。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if comutil.CoInitialize() {
		defer comutil.CoUninitialize()
	}
	var pidl uintptr
	if hr, _, _ := procSHParseDisplayName.Call(
		uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&pidl)), 0, 0); comutil.Failed(hr) {
		return fmt.Errorf("SHParseDisplayName 0x%08x", uint32(hr))
	}
	defer procCoTaskMemFree.Call(pidl)
	if hr, _, _ := procSHOpenFolderSelect.Call(pidl, 0, 0, 0); comutil.Failed(hr) {
		return fmt.Errorf("SHOpenFolderAndSelectItems 0x%08x", uint32(hr))
	}
	return nil
}
