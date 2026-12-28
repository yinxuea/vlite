//go:build windows

package platform

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

var (
	user32RevealTest = windows.NewLazySystemDLL("user32.dll")
	procPostMessage  = user32RevealTest.NewProc("PostMessageW")
)

// 真机回归：资源管理器定位不得返回 explorer.exe /select 的 exit status 1，
// 且兼容含空格、逗号、@ 等特殊字符的路径。
func TestOpenInExplorerRevealsFile(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"shot.png", "my shot, 01@tag.png"} {
		t.Run(name, func(t *testing.T) {
			shot := filepath.Join(dir, name)
			if err := os.WriteFile(shot, []byte("png"), 0o644); err != nil {
				t.Fatal(err)
			}
			before := explorerWindows()
			if err := OpenInExplorer(shot); err != nil {
				t.Fatalf("OpenInExplorer(%s) = %v, want nil", shot, err)
			}
			// 关闭本次新开的资源管理器窗口，避免影响桌面。
			for h := range explorerWindows() {
				if !before[h] {
					procPostMessage.Call(uintptr(h), 0x0010, 0, 0) // WM_CLOSE
				}
			}
		})
	}
}

func explorerWindows() map[windows.HWND]bool {
	out := map[windows.HWND]bool{}
	cb := windows.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
		buf := make([]uint16, 256)
		n, err := windows.GetClassName(h, &buf[0], int32(len(buf)))
		if err == nil && n > 0 && windows.UTF16ToString(buf[:n]) == "CabinetWClass" {
			out[h] = true
		}
		return 1
	})
	_ = windows.EnumWindows(cb, nil)
	return out
}
