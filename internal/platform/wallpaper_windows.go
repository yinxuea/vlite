//go:build windows

package platform

import (
	"errors"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procSystemParametersInfoW = windows.NewLazySystemDLL("user32.dll").NewProc("SystemParametersInfoW")

const (
	spiSetDeskWallpaper = 0x0014
	spifUpdateIniFile   = 0x01
	spifSendChange      = 0x02
)

// SetWallpaper 把图片设为 Windows 桌面壁纸（SystemParametersInfoW）。
func SetWallpaper(path string) error {
	if path == "" {
		return errors.New("wallpaper: empty path")
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	r, _, e := procSystemParametersInfoW.Call(
		spiSetDeskWallpaper, 0, uintptr(unsafe.Pointer(p)), spifUpdateIniFile|spifSendChange,
	)
	if r == 0 {
		if e != nil && e != syscall.Errno(0) {
			return e
		}
		return errors.New("wallpaper: SystemParametersInfoW failed")
	}
	return nil
}
