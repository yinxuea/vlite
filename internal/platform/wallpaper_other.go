//go:build !windows

package platform

import "errors"

// SetWallpaper 在非 Windows 上只是占位（本项目只面向 Windows）。
func SetWallpaper(path string) error {
	return errors.New("wallpaper: only supported on Windows")
}
